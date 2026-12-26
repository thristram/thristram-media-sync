# Phase 2 技术设计 · Mac 客户端（SwiftUI，非沙盒）

> **目标**：打造单机自用、界面清晰的 macOS 原生应用，将“比较 → 本端整理 → 打包 → 搬运 → 恢复”全部收进同一个 App，无独立后台守护进程，无 App Sandbox 权限包袱。

---

## 1. 应用形态与模块划分

- **分发形态**：Non-Sandboxed + Developer ID / 本地自签（不上架 Mac App Store），直接读写用户选择的本地目录、外接 SSD 和 Finder 挂载的 SMB 共享，避开 Security-Scoped Bookmark 在 SMB 休眠/重连后频繁失效的问题。
- **代码组织（`macOS/`）**：
  - `MediaSyncCore`（Swift Package，无 UI 依赖，可独立跑单元测试）：
    - `Storage`：本地 SQLite 读写、迁移、事务封装（如 `GRDB.swift` 或直接封装 SQLite3）。
    - `SnapshotIO`：读取与验证 Agent 导出的 `{scanId}.db.zst` + `latest.json`（Zstd 解压 + BLAKE3 校验 + `PRAGMA integrity_check`）。
    - `SMBScanner`：无 Agent 降级时的本地/SMB 扫描器，采用共同祖先批量预检优化。
    - `Planner`：三方比较引擎、唯一内容配对、目录改名分组、冲突管理、`Local Plan` 生成与 `Transfer Batch` 成组打包。
    - `Executor`：中转文件夹管理、SMB 写入/暂存/回收/发布、16 MiB 断点续传、Journal 崩溃恢复与 `receipts.jsonl`。
    - `Hashing`：BLAKE3-256 流式计算（复用与 Agent 相同的测试向量）。
  - `MediaSyncApp`（SwiftUI 界面层）：严格禁止主线程同步文件 I/O，通过 actor/Task 调度异步任务并实时汇报吞吐与进度。

---

## 2. 本地数据模型（Mac 私有 SQLite）

Mac 维护一份私有 SQLite 数据库（位于 `~/Library/Application Support/MediaSync/mediasync.db`），大表按 `(profile_id, side, path_key)` 和 `(size, hash)` 建索引，分批分页查询，不在内存中一次性加载全库 Swift 对象。

| 表 | 唯一键 | 用途与关键字段 |
|---|---|---|
| `profiles` | `profile_id` | 名称、`epoch`、规则摘要 `rule_hash`、排他规则、云策略（`localOnly`/`snapshot`）、暂停状态、打包优先级 |
| `endpoints` | `side` | `SEA`/`ATL` 共享配置：单台 NAS 的统一导出根目录 `export_dir`（可留空，留空则降级为 Mac SMB 扫描）、`smb_hint`、`last_online_at`、`last_snapshot_at` |
| `bindings` | `(profile_id, side)` | 该 Profile 在指定 NAS 上的**媒体根目录**路径提示、卷能力标记、以及强校验身份 `root_id`（不重复保存导出目录） |
| `transfer_folders` | `folder_id` | 最近路径、是否为默认目录、可选容量上限与安全余量设置、上次可用空间 |
| `scans` | `scan_id` | `profile_id`、`side`、`source`（`agent_smb`/`mac_smb`/`cloud`）、`status`（`COMPLETE`/`PARTIAL`）、`observed_at`、`entry_count` |
| `observed` | `(profile_id, side, path_key)` | 原始相对 `path`、`size`、`mtime_ns`、`hash`、`scan_id`、状态（`PRESENT`/`ABSENT`/`UNKNOWN`） |
| `base` | `(profile_id, item_id)` | `base_rev`、`state`（`ALIVE`/`TOMBSTONE`）、上次确认 `path`/`size`/`hash`、`sea_evidence`、`atl_evidence`、`last_receipt_id` |
| `conflicts` | `conflict_id` | `profile_id`、`item_id`、`kind`（`CONTENT`/`PATH`/`DELETE_EDIT`/`FIRST_RUN`）、`B`/`S`/`A` 快照、用户决定、决定依赖指纹 |
| `local_plans` | `local_plan_id` | **本端就地计划**（`side`、`op`：`LOCAL_MOVE`/`LOCAL_REMOVE`/`LOCAL_RENAME_COPY`、`before`/`after`、状态） |
| `transfer_batches` | `batch_id` | `folder_id`、`from_side`、`to_side`、`created_at`、`status`（`PACKING`/`READY`/`PARTIAL`/`DONE`/`ABORTED`）、manifest 摘要 |
| `operations` | `op_id` | `batch_id`/`local_plan_id`、`profile_id`、`item_id`、`op`、`base_rev`、`source`/`before`/`after`、`payload_hash`、`stage`、`error` |
| `journal` | `(op_id, seq)` | 写前意图、暂存路径、回收路径、目标路径、16 MiB 已验证偏移与块摘要、时间戳 |
| `receipts` | `op_id` | 权威本地回执（用于幂等去重与补写中转文件夹 `receipts.jsonl`） |
| `cloud_outbox` | `request_id` | Phase 3 预留：待上传快照队列与重试状态 |

---

## 3. 快照读取与无 Agent SMB 降级

### 3.1 读取 Agent 导出快照（默认路径 + 离线导入）
Mac App 在 **`endpoints`** 表中为每台 NAS 维护一个共享的导出根目录（对应 Docker 挂载的 `/export`）：
- **在线自动读取 / `Refresh`**：当 `SEA` 或 `ATL` 在线且已配置 `export_dir` 时，启动或点击 `Refresh` 自动读取 `<export_dir>/<profileId>/latest.json` 与 `{scanId}.db.zst`。
- **离线 / 远端手动导入（`Import Snapshot…` · `⌘I`）**：支持从任意本地目录或下载文件夹（如 `~/Downloads/ATL-export/`）手动导入 `latest.json` + `{scanId}.db.zst`，**自动识别**其中的 `profileId`、`side`、`rootId` 归属，无需手动输入 UUID。

导入校验流水线：
1. 读取 `latest.json`，核对 `profileId`、`side`、`rootId`、`ruleHash`、`epoch`。
2. 复制 `{scanId}.db.zst` 至本机临时目录，校验 `compressedBytes` 和 `compressedHash`（BLAKE3-256）。
3. 限长流式 Zstd 解压（默认压缩上限 1 GiB，解压上限 8 GiB）。
4. 只读打开 SQLite，校验 `user_version = 1`、`PRAGMA integrity_check`、必要 `meta` 键与 `entryCount` 一致。
5. 分批导入 `observed` 暂存集合，全部校验通过后原子切换当前 `HEAD`；任何一步失败均保留上一完整 `HEAD`。

> 若某台 NAS 的 `export_dir` 留空，且当前无手动导入快照，则自动降级走 §3.2 Mac SMB 直接扫描。

### 3.2 Mac SMB 直接扫描（降级路径）
- 适用于未部署 Agent 或容器临时不可用的情况。
- 在单次只读预检/扫描中按根共享祖先缓存目录存在性与类型检查结果（构建 URL 时显式标记 directory/file），减少海量小文件在 SMB 上的重复 stat 往返。
- 实际写入/回收/发布前**必须重新核验**，不复用只读阶段的旧缓存。
- 若读取途中 SMB 断连、权限拒绝或根标记异常，结果标记 `PARTIAL`，绝不生成 `ABSENT`。

---

## 4. 三方比较、首轮对账与 Local Plan

### 4.1 路径规范化与身份匹配
- **比较键（`path_key`）**：逐段 UTF-8 NFC 规范化；若任一端大小写不敏感或不确定，再做 Unicode case folding。实际 I/O 始终使用原始拼写 `path`。发生键冲突时列出全部原名并暂停相关条目。
- **改名配对**：优先保持同路径连续性；对消失与新增的候选文件，仅在**同 Profile 内 `hash + size` 唯一 1:1 匹配**时认定为改名/移动。遇到重复封面、多份相同文件等情况时保留多条路径，不猜测误删。

### 4.2 首次盘点（无共同 `Base`）
- 同路径同内容 → 自动建立 `Base`（`baseRev = 1`）。
- 单侧独有 → 默认加入待搬运队列（`CREATE`）。
- 同路径异内容 → 转 `FIRST_RUN` 冲突，人工选 `Keep SEA` / `Keep ATL` / `Keep Both` / `Skip`。
- 同内容不同路径 → **按目录前缀聚合**提出候选组（如“整季文件夹改名：36 个文件一致”），供用户选择：统一到 SEA 路径、统一到 ATL 路径、保留两份、跳过。
- **自动删除数恒为 0**。

### 4.3 已有 `Base` 的三方真值表

`B` = 上次双方确认状态；`S` / `A` = 当前 Seattle / Atlanta 观察值；`X`、`Y` = 不同于 `B` 且互不相同的内容；`∅` = 确认缺失（`ABSENT`）。

| `B` | `S` | `A` | 动作与确认条件 |
|---|---|---|---|
| 任意 | 任一端 `UNKNOWN` | — | `HOLD`，禁止删除或覆盖 |
| 已存在 | `B` | `B` | 无操作 |
| 已存在 | `X` | `X` | 同路径且内容一致 → 直接推进共同新 `Base` |
| 已存在 | `X` | `B` | 计划 `S → A`（`REPLACE`），执行前复核目标仍为 `B` |
| 已存在 | `B` | `X` | 计划 `A → S`（`REPLACE`），执行前复核目标仍为 `B` |
| 已存在 | `X` | `Y` | 内容冲突（绝不按 mtime 自动选赢家） |
| 已存在 | `∅` | `B` | 计划将 `A` 的旧文件移入回收区（`REMOVE`） |
| 已存在 | `B` | `∅` | 计划将 `S` 的旧文件移入回收区（`REMOVE`） |
| 已存在 | `∅` | `X` 或改名 | 删除与变更冲突（反向同理），保留现场待裁决 |
| 已存在 | `∅` | `∅` | 记录 `TOMBSTONE`，防旧批次复活 |
| `TOMBSTONE` | `X` | `∅` | 新世代新增（反向同理） |
| `TOMBSTONE` | `X` | `Y` | 新世代同名冲突；若同内容则重新确认 `Base` |

### 4.4 本端就地计划（Local Plan）与两步合并
为避免把不需要中转盘的操作硬塞进跨端 `manifest.json`，引入独立 **Local Plan**：
- 适用场景：
  1. 首轮“统一到对端路径”时，对**当前所在地**直接执行就地改名（`LOCAL_MOVE`）；
  2. `Keep Both` 冲突决定时，对当前所在端保留副本改名（如 `文件名 (SEA-a1b2c3d4).mkv`）；
  3. **双向“改名 + 改内容”合并**（例如 S 把 `P1 → P2` 但内容仍是 `B`，A 在 `P1` 把内容改成了 `X`）：
     - 第一步（在**拥有新内容 `X` 的 A 端**执行）：`Local Plan` 做 `LOCAL_MOVE (P1 → P2, hash=X)`；
     - 第二步（向 S 端发送标准跨端清单）：`REPLACE (P2, before=B, after=X, payloadHash=X)`。
     - **约束**：跨端清单始终保持 `source.hash == after.hash` 的简洁不变量；在两步均确认完成前，不推进该 `itemId` 的共同 `Base`。

---

## 5. 任意中转文件夹与按番剧成组打包

### 5.1 任意目录管理
- 通过标准目录选择器选取任意位置，支持非空目录与新建文件夹。
- 首次确认后仅在选定目录下创建 `.mediasync/`（`folder.json` 含 `v: 1` 与随机 `folderId`），原有文件零改动。
- 安全边界检查：拒绝与任何媒体根、Agent 状态库或其他已绑定中转目录相同或互相嵌套；同一卷上的多个并列独立中转目录互不干扰。
- 提示风险：若目录位于已知会自动上传云盘的同步文件夹内，弹出明确警告并要求确认或重选。

### 5.2 按番剧勾选与成组打包（Prepare Transfer）
- **预算计算**：取文件系统剩余空间与用户可选上限的最小值，减去尚未计入的在途批次占用与安全余量（默认 `max(64 MiB, min(1 GiB, 可用量的 1%))`）。
- **组（Bundle）概念**：预览页按顶级/剧集目录树展示（如 `/TV版/咒术回战/咒术回战 S1/`）。用户可手动勾选本趟要带走的番剧并拖拽调整优先级。
- **默认成组策略**：同目录下同主文件名（stem）的视频与伴随 `.ass`、`.srt`、`.nfo`、封面图默认捆绑为一个原子打包单元——如果正片装不下，**整组延期到下一趟**，避免把孤立字幕和封面塞满剩余空间。
- **载荷去重**：相同 BLAKE3-256 的内容在 `.mediasync/objects/{h[0:2]}/{hash}` 中只存一份；边读取边流式算哈希，写完后重命名发布到最终对象路径。
- 全部本批操作就绪后，写 `manifest.json` 并最后发布 `READY`（清单原始字节 BLAKE3 + `\n`）。**打包不推进 `Base`。**

---

## 6. 类 Finder 体验的 SMB 写入、回收与恢复

### 6.1 实用写入流水线（Apply Changes）
按“跟手动拖入 SMB 一样可靠又顺滑”的原则设计：
1. **单写者锁**：Mac 端按 `(profileId, side)` 加锁，防止自身多任务并发修改同一目标根。
2. **执行前复核**：核对目标盘根身份、`manifest.json` 摘要、以及目标路径当前元数据/预期旧文件（覆盖或删除前核对旧文件存在且符合预期，若发现目标已被外部改成未知新版本则 `HOLD`）。
3. **暂存与断点续传**：载荷写入目标卷 `.mediasync-stage/{opId}.part`，每 **16 MiB** 在 `journal` 记录已完成偏移与分块摘要。若 SMB 中途断流，重连后核验前缀与来源一致性即可继续写入。
4. **回收旧文件**：如果是 `REPLACE` / `MOVE_REPLACE` / `REMOVE`，先将旧目标移动至目标卷 `.mediasync-trash/{batchId}/{opId}/<原始相对路径>` 并记录 `OLD_SAFE`。
5. **发布新文件**：使用标准 `rename` 将暂存文件发布到正式路径（**不强依赖 `RENAME_EXCL`**）。若遇到大小写改名或循环改名，先经唯一中间名中转。
6. **校验策略**：
   - **默认模式（快速 / 类 Finder）**：传输时流式比对源 BLAKE3，写入完成并关闭句柄后核对目标文件**存在且字节大小完全一致**（2.5GbE 下 1 TB ≈ 1.1 小时，无多余双倍网络读）。
   - **严格模式（用户可选开关）**：发布后对目标执行**单次**完整 BLAKE3 回读校验（适合首次使用或遇到不稳定网卡时按需开启）。
7. **提交与回执**：在 Mac 本地 SQLite 同一事务内更新 `receipts`、`observed` 与满足双端证据的 `base`，并向中转文件夹 `.mediasync/batches/{batchId}/{profileId}/receipts.jsonl` 追加一行 NDJSON 回执。

### 6.2 崩溃恢复状态机

```mermaid
flowchart LR
    P[PLANNED] --> S[STAGED]
    S --> I[INTENT]
    I --> T[TEMP_OK]
    T --> B[OLD_SAFE]
    B --> F[PUBLISHED]
    F --> C[COMMITTED]
    I -.-> H[HOLD]
    B -.-> H
    F -.-> H
```

| 重启时发现的现场 | 恢复策略 |
|---|---|
| 只有 `.part`，正式路径仍是旧文件 | 核验 16 MiB 检查点前缀与来源一致后续传；否则重新开始该文件 |
| 旧文件已在回收区，正式路径为空 | 确认 `.mediasync-stage` 临时文件完整则继续发布；临时文件损坏则在原位空闲时从回收区还原 |
| 正式路径已是目标文件，但无回执 | 对照 Journal 与大小（或严格模式哈希）补提交一次；证据不足则 `HOLD` |
| 本地已提交回执，但 `receipts.jsonl` 缺失该行 | 不重写媒体，直接从 Mac 本机补写回执并按引用数清理载荷 |
| 发现未知新文件或回收副本丢失 | 立即标记 `HOLD`，列出所有现存路径交由人工处理 |

### 6.3 删除保护与回收区
- **大批量删除确认**：单 Profile 单批 `REMOVE` ≥ 20 个文件或 ≥ 已确认存活文件 10% 时，弹出明确二次确认框，列出目标卷、样例路径与总容量。
- **全空异常阻断**：原本非空的库扫描结果突然为空时，直接阻止任何自动删除。
- **回收区保留**：默认至少保留 **30 天**（未闭合 `HOLD` 任务关联文件永久保留）。清空回收区必须是独立可预览的显式动作，不会因为空间不足而自动清空。还原采用无覆盖方式。

---

## 7. 界面结构、性能与用户体验
- **原生导航（5 项侧栏 + 独立设置）**：采用 `NavigationSplitView`，侧栏精简为 `Overview`、`Conflicts`（含首次盘点 `PATH_MATCH` 同内容目录改名与就地 `Local Plan`）、`Prepare`（Finder 风格可展开目录树，直接标注 `+ Add / ~ Replace / - Delete`）、`Apply`、`History & Trash`；`Overview` 按当前是否已有入站 `READY` 批次智能突出单个主按钮；`Settings (⌘,)` 为独立弹窗（含 `General` 与 `Profiles` 双端挂载及 `rootId` 绑定）。
- **国际化**：默认 **English**，在 `Settings (⌘,) → General → Language` 提供实时切换至 **中文（简体）**。
- **总体进度与 ETA**：`Apply`（及 `Prepare`）主视图顶部展示醒目的总体进度条、已传/总字节数、基于指数移动平均（EMA）吞吐速率计算的动态 **ETA** 预估。主界面使用通俗状态文案（`Queued` / `Copying…` / `Staged` / `Backing up old…` / `Publishing…` / `Done` / `Interrupted`），底层 Journal 状态码（`STAGED / INTENT / TEMP_OK / OLD_SAFE / PUBLISHED / COMMITTED`）默认折叠于 `Technical Details (Journal)` 排障区域。
- 默认按 `batchId` 聚合 `receipts.jsonl`，避免海量小文件场景下单个目录堆积数万 JSON。
- 所有文件扫描、哈希与 SMB I/O 运行在后台线程，UI 保持流畅并提供随时暂停/恢复控制按钮。
- 针对持续满速 SMB 敏感的网卡，预留可配置的并发/限速参数。
- 交互原型见 [`../mockups/mediasync-mac-mockup.html`](../mockups/mediasync-mac-mockup.html)。
