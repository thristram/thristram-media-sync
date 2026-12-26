# MediaSync 需求规格（v1.2.0 定稿）

**版本**：1.2.0（基于 v1.1 草案与 2026-12-25 架构评审定稿）  
**状态**：待用户最终确认后启动 Phase 1

---

## 1. 使用环境与首要约束

| 项目 | 约束与现状 |
|---|---|
| **Seattle (SEA)** | UGREEN DH4300 Plus，UGOS Pro，Linux `arm64` Docker Compose。通常持续在线，支持远程管理。首次 20 TB 全量扫描在 NAS 本地完成。 |
| **Atlanta (ATL)** | TrueNAS SCALE 25.10.10 - Goldeye，Linux `amd64` Docker / Custom App。硬件：AMD Ryzen 5 4600G（6C12T AVX2）、16 GB 内存、2.5GbE、4×12TB RAIDZ1 ZFS 池（`Atlanta`）+ 2×250GB WD_BLACK SN770 NVMe（`boot-pool` 与 L2ARC cache）。用户离开时通常关机；开机后扫描，离开前复核。（已从 TrueNAS CORE 升级为 Linux Docker 生态，与 Seattle 共用同一份多架构镜像。） |
| **Mac 客户端** | 同一台 MacBook 在两地间移动，通过 Finder 挂载的 2.5GbE SMB 访问当前所在地的 NAS。定位为**自用非沙盒（Non-Sandboxed）SwiftUI 应用**，不上架 Mac App Store。 |
| **中转存储** | 用户可选**任意文件夹**（Mac 内置盘目录、外接 1 TB SSD 子目录、或已挂载的局域网共享目录）。仅管理该目录下本应用创建的 `.mediasync/`，原有文件零改动。 |
| **数据规模** | 两地动画库各约 20 TB，单集约 1 GB，伴随字幕（`.ass/.srt`）、封面（`.jpg/.png`）、元数据（`.nfo`）。路径示例：`/TV版/咒术回战/咒术回战 S1/咒术回战 （2024） S01E01.mkv`。 |
| **网络与隐私** | 视频、字幕、封面、NFO 等**媒体字节仅经本地存储与局域网 SMB 传输**，不上传互联网。动画文件索引快照可选经云端交换（Phase 3）；漫画默认仅本地管理，零索引上传。 |
| **存量现状** | 两地尚未建立共同基线（Base），已存在文件夹改名、同名异版本、重复封面及单侧独有文件。 |

---

## 2. 功能需求（R01–R15）

| 编号 | 必须实现的行为 | 所属阶段 | 对应验收 |
|---|---|---|---|
| **R01** | 支持多个独立 Profile（如不同媒体库/目录），各自拥有稳定 `profileId`、两端 `rootId`、排除规则和暂停状态；一次运输批次可包含多个 Profile。 | Phase 1–2 | A01、M05 |
| **R02** | **首次盘点零自动删除**：无共同基线时，同路径同内容直接建立 Base；单侧独有默认补齐；同路径异内容人工裁决；同内容不同路径按目录成组提出“统一命名 / 保留两份 / 跳过”。 | Phase 2 | M01 |
| **R03** | **两地平权三方比较**：逐文件维护 `Base`、`SEA`、`ATL` 三态，严格区分 `ABSENT` 与 `UNKNOWN`。单边变更自动计划；双向冲突必须人工选择（`Keep SEA` / `Keep ATL` / `Keep Both` / `Skip`）。 | Phase 2 | M03 |
| **R04** | **NAS 本地 Go Agent**：只读挂载媒体目录，流式计算完整 BLAKE3-256 并维护本地 SQLite 哈希缓存；首次全量扫支持断点续扫，日常按元数据增量复核；支持 `scan`、`verify`、`watch`（Linux `fsnotify`）、`export`、`status`。 | Phase 1 | A01–A07 |
| **R05** | **本端就地计划（Local Plan）**：首轮统一命名、本端 `Keep Both` 改名、本端回收以及“一端改名 + 另一端改内容”的两步合并，支持直接在当前 NAS 安全执行，不绕道中转文件夹。 | Phase 2 | M02、M04 |
| **R06** | **任意中转文件夹与按番剧成组打包**：支持任意可访问目录，持久化绑定 `folderId` 并校验不与媒体根/其他中转目录重叠。`Prepare Transfer` 支持**按剧集/目录勾选与优先级排序**，同一集的媒体与字幕/NFO/封面默认成组打包，按实际可用空间自动切批、跨趟继续，相同内容按 Hash 自动去重。 | Phase 2 | M05、M06 |
| **R07** | **类 Finder 体验的 SMB 写入与回收**：`Apply Changes` 在目标卷 `.mediasync-stage/` 暂存 → 旧目标移入 `.mediasync-trash/` → 标准 `rename` 发布（保护机制为单写者锁 + 写前校验，不因 SMB 不支持 `RENAME_EXCL` 而阻塞）。默认传输流式哈希 + 写后核对大小，并提供**可选开关**支持写后单次完整 BLAKE3 回读校验。 | Phase 2 | M07、M09 |
| **R08** | **安全删除与异常保护**：单边已确认删除传播至回收区（默认保留 30 天，还原不覆盖）；单 Profile 回收 ≥ 20 个文件或 ≥ 存活文件 10% 需额外确认；非空库突然全空、挂错盘、权限异常、扫盘不完整均阻断自动破坏性操作。 | Phase 2 | M07 |
| **R09** | **崩溃恢复与断点续传**：写前持久化 Journal，支持每个阶段重启恢复、每 `opId` 至多提交一次回执；大文件写入支持 16 MiB 分块偏移检查点续传，应对 2.5GbE SMB 偶发断流。 | Phase 2 | M08、M10 |
| **R10** | **SMB 兼容字符诊断**：路径安全校验与 SMB 兼容性告警分离。扫描期检测 `: * ? " < > |`、尾部空格/句点及 Samba 8.3 转义风险，在 `status` 与 Mac 界面显式提示（不静默拒绝如 `K: Return of Kings` 之类的合法目录名）。 | Phase 1–2 | A04 |
| **R11** | **可扩展回执与幂等重放**：中转文件夹按批次+Profile 存储 `.mediasync/batches/{batchId}/{profileId}/receipts.jsonl`（NDJSON），避免海量小文件平铺单目录。重复导入已交付批次幂等跳过。 | Phase 2 | M10 |
| **R12** | **无 Agent 降级**：支持 Mac 通过 SMB 直接扫描未部署或暂不可用 Agent 的媒体根，生成与 Agent 快照等价的本地观察值（并采用共同祖先批量预检减少 SMB 查询）。 | Phase 2 | M11 |
| **R13** | **精简云端索引（Phase 3）**：可选启用动画索引快照云同步（私有 R2 + MongoDB + Vercel，4 个核心接口）。服务端上传校验基于 R2 原生 `x-amz-checksum-sha256` + R2 内部 `CopyObject`，Vercel 不中转大文件字节；断网/离线仍可使用本地历史快照预览。 | Phase 3 | C01–C04 |
| **R14** | **生态集成边界（Phase 4）**：与 `Anime-host-service` / `Anime-React-Download-Helper` 解耦并预留只读状态/库存接口；漫画同步在 Phase 4 直接基于 `MangaReader` 源码评估并扩展，不预先强制跨 App 协议。 | Phase 4 | 后续专项验收 |
| **R15** | **UI 语言与进度可观测性**：Mac App 默认界面语言为 **English**，在 `Settings (⌘,) → General` 提供可选切换至 **中文（简体）**。`Apply Changes`（及 `Prepare Transfer`）主视图必须提供**醒目的总体进度条、已传/总字节数、实时吞吐速率（MB/s）与剩余时间预估（ETA）**；主界面采用通俗状态文案（`Queued / Copying… / Backing up old… / Publishing… / Done`），内部 Journal 状态码（`STAGED / INTENT / TEMP_OK / OLD_SAFE / PUBLISHED / COMMITTED`）收纳在可折叠的排障详情中。 | Phase 2 | M08、M09 |

---

## 3. 非目标与范围排除

1. **不同步**：ACL、Unix 权限/属主、扩展属性（xattr）、Finder 标签、资源分叉、硬链接拓扑、符号链接目标（遇符号链接跳过并记为告警，不推导删除）。
2. **不理解业务语义**：同步器不解析季/集编号、Bangumi/TMDB ID、观看进度、漫画作者或阅读顺序；媒体与字幕/封面独立按文件路径和字节内容决策。
3. **不支持**：多台 Mac 并发写入、在线文件备份/任意历史版本恢复、跨趟拆分单个超大文件、上架 Mac App Store / App Sandbox 适配。
4. **不强依赖外部服务**：Phase 1–2 在零云端、零 MangaReader 改动的情况下独立完整闭环。

---

## 4. 相对 v1.1 的精简与修正摘要

| 主题 | v1.1 草案 | v1.2 定稿 | 决策依据 |
|---|---|---|---|
| **Atlanta 环境** | TrueNAS CORE 13.0-U4（FreeBSD 原生构建） | TrueNAS SCALE 25.10.10 - Goldeye（Linux `amd64` Docker） | [ADR-004](../adr/ADR-004-go-linux-docker-agent.md) |
| **协议版本** | 硬塞不存在的 `v1 → v2`（`volume.json`/`ssdId`）迁移逻辑 | 无历史包袱，全部从干净 `v: 1` 开始 | [ADR-006](../adr/ADR-006-arbitrary-transfer-folder.md) |
| **Mac 权限模型** | App Sandbox + SMB Security-Scoped Bookmark | Non-Sandboxed 自用构建（避开 SMB 书签失效） | [ADR-005](../adr/ADR-005-non-sandboxed-macos-app.md) |
| **SMB 写入与校验** | 强制 `RENAME_EXCL` + 两次整文件回读（3× I/O） | 单写者锁 + 回收旧文件 + 标准 `rename`；默认流式哈希+写后核对大小，可选单次 BLAKE3 回读 | [ADR-007](../adr/ADR-007-smb-practical-write-and-trash.md) |
| **本端改名与双向合并** | 只定义了跨端 Manifest，存在 `source.hash == after.hash` 矛盾 | 显式拆分 **Local Plan**；改名+改内容拆成“内容侧本端改名 + 跨端 REPLACE” | [ADR-008](../adr/ADR-008-local-plan-and-two-step-merge.md) |
| **中转打包体验** | 按字母表贪心塞小文件，可能拆散正片与字幕 | 按剧集/目录手动勾选排序 + 同目录成组打包 | [ADR-006](../adr/ADR-006-arbitrary-transfer-folder.md) |
| **路径校验** | 正则 `(?![A-Za-z]:)` 误杀 `K: ...` 番剧名，未检测 SMB 危险字符 | 安全校验与 SMB 兼容性告警分离，扫描期显式报告 `: * ? " < > |` 等 | [contracts/README.md](../contracts/README.md) |
| **回执存储** | 平铺 `.mediasync/receipts/{opId}.json` | 按批次聚合 `batches/{batchId}/{profileId}/receipts.jsonl` | [transfer-folder.md](../contracts/transfer-folder.md) |
| **云端 API** | 10 接口多租户 + 要求 Vercel 算 1 GB BLAKE3（会超时） | 4 核心接口 + 静态作用域 Token + R2 原生 SHA-256 + `CopyObject` + 补齐 `ruleHash` | [ADR-009](../adr/ADR-009-lean-cloud-snapshot-r2-sha256.md) |
| **反恶意攻击假设** | 防本地清单/SQLite 篡改，导致换 Mac 无法读取自备中转盘 | 保留完整性校验与 `rootId`/`folderId` 核对，砍掉过度防御 | [ADR-006](../adr/ADR-006-arbitrary-transfer-folder.md) |
| **推进顺序** | 一次性覆盖全部 26 场景 | 分 Phase 1（Agent）→ 2（Mac）→ 3（云）→ 4（生态集成） | [ADR-010](../adr/ADR-010-phased-ecosystem-integration.md) |
