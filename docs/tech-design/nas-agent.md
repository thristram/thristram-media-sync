# Phase 1 技术设计 · NAS Index Agent（Go）

> **目标**：打造一个零外部依赖、极低内存占用、可交叉编译为 `linux/arm64` 与 `linux/amd64` 双架构容器的轻量只读索引程序，尽早部署到 Seattle（UGREEN DH4300 Plus）与 Atlanta（TrueNAS SCALE 25.10.10 - Goldeye）上完成首次 20 TB BLAKE3 盘点。

---

## 1. 技术栈与核心依赖

- **语言与构建**：Go 1.24+（或实现时最新稳定版），`CGO_ENABLED=0` 纯静态编译，一套源码构建 `linux/arm64` + `linux/amd64` 多架构镜像。
- **核心库选型**：
  - **BLAKE3-256**：`lukechampine.com/blake3`（纯 Go，自带 AVX2/NEON 路径或高性能实现；也可评估带汇编优化的成熟 Go 库，以标准向量测试为准）。
  - **Zstandard**：`github.com/klauspost/compress/zstd`（纯 Go 单帧压缩，默认 Level 3，无外部字典）。
  - **SQLite**：纯 Go 驱动（如 `modernc.org/sqlite`，零 CGO 依赖），用于本地活库 `agent.db` 和导出干净的单文件快照。
  - **文件监听**：`github.com/fsnotify/fsnotify`（Linux `inotify` 实时发现新增/修改/删除/移动）。
  - **配置解析**：`gopkg.in/yaml.v3`。
  - **定时任务**：轻量 cron 调度或内置 ticker（默认每日当地 04:00 触发一次增量对账）。

---

## 2. CLI 入口与退出码

统一二进制名 `mediasync-agent`，全局参数 `--config /config/config.yaml`。

| 子命令 | 作用 |
|---|---|
| `scan [--profile <id>]` | 执行增量扫描（命中缓存跳过读盘）；全部稳定无遗漏后自动更新 `current_entries` 并触发 `export` |
| `verify [--profile <id>]` | 绕过哈希缓存，强制重新流式读取并计算所有文件的完整 BLAKE3-256，校验缓存一致性 |
| `watch` | 常驻模式：启动先执行一次增量 `scan`，随后监听 `fsnotify` 事件（忽略纯 `Chmod` 与排除文件，防抖合并后触发增量扫）并按 `scheduleCron` 定期全量对账 |
| `export [--profile <id>] [--force]` | 基于最近一次完整 `current_entries` 导出 `{scanId}.db.zst` 与 `latest.json`；若条目集合与元数据未变，默认复用现有 `.db.zst` 并仅刷新 `latest.json` 的 `observedAt`（传 `--force` 强制重建） |
| `status [--json]` | 打印各 Profile 的最后完整扫描时间、文件数、总字节数、待重试任务、以及 SMB 危险字符告警汇总 |

**退出码约定**：
- `0`：成功
- `2`：配置不合法（如路径重叠、缺少 `profileId`/`rootId`）
- `3`：部分扫描（`PARTIAL`，存在不可读目录或不稳定文件，保留上一完整快照）
- `4`：I/O 或数据库严重错误
- `5`：本地扫描导出成功，但云端上传待重试（Phase 3 使用）

---

## 3. 配置文件（`config.yaml`）

```yaml
deviceId: "11111111-1111-4111-8111-000000000001"
stateDir: "/state"              # 存放 agent.db 与断点状态，必须为本地持久化可写目录
exportDir: "/export"            # 存放 {profileId}/{scanId}.db.zst 与 latest.json（位于媒体树外）
workers: 1                      # BLAKE3 并发 worker 数，默认 1（保护机械硬盘顺序吞吐），可调至 2
stabilityWaitSeconds: 10        # 新文件/变更文件两次 stat 稳定等待窗口
scheduleCron: "0 4 * * *"       # 每日 04:00 自动增量对账（留空则关闭定时）
keepExports: 3                  # 每个 Profile 本地保留最近几份导出快照

profiles:
  - profileId: "22222222-2222-4222-8222-000000000001"
    name: "Anime"
    side: "SEA"                 # SEA 或 ATL
    rootId: "33333333-3333-4333-8333-000000000001"
    mediaRoot: "/media/anime"   # 容器内只读挂载路径
    epoch: 1
    ruleFile: ""                # 可选；留空表示默认规则 "{}"（见 contracts/README.md）
    excludePatterns: []         # 追加自定义排除项（默认内置保留名）
    cloudPolicy: "localOnly"    # Phase 1 固定 localOnly；Phase 3 可切换 snapshot
```

> 原则：Agent 不把 `mediaRoot` 的宿主机绝对路径写入导出快照，快照内只存相对 `mediaRoot` 的 UTF-8 路径。

### 3.1 多 Profile 配置与映射
只需运行**一个容器**即可同时管理多个独立媒体库（例如 Anime 与 Manga）：
- 在 `docker-compose.yml` 中将每个媒体库根目录以只读 `:ro` 挂入容器内不同路径（如 `/media/anime`、`/media/manga`）；
- 在 `config.yaml` 的 `profiles` 列表中分别登记对应条目：同一媒体库在两台 NAS 上**共享相同 `profileId`**，每台 NAS 各自使用独立的 **`rootId`**；
- 不同 Profile 的 `mediaRoot` 禁止互相嵌套，`stateDir` 与 `exportDir` 必须位于所有 `mediaRoot` 之外；
- `watch` 模式按目录分别触发局部重扫，`exportDir` 自动按 `/export/<profileId>/` 隔离输出；手动执行 `scan` / `verify` / `status` 时可通过 `--profile <profileId>` 单独操作某一库。

---

## 4. 本地状态库（`agent.db`）

只存放于容器本地 `/state/agent.db`（WAL 模式），**禁止放在 SMB 共享上让 Mac 共同打开**。

| 表 | 唯一键 / 索引 | 核心字段与用途 |
|---|---|---|
| `hash_cache` | `(profile_id, path)` | `size`, `mtime_ns`, `dev`, `inode`, `hash` (32B BLOB), `verified_at`；断点续扫与增量扫描的核心缓存 |
| `scan_runs` | `scan_id` | `profile_id`, `mode` (`scan`/`verify`), `started_at`, `finished_at`, `status` (`RUNNING`/`COMPLETE`/`PARTIAL`/`FAILED`), `entry_count`, `hashed_count`, `reused_count`, `issue_count` |
| `current_entries` | `(profile_id, path)` | 最近一次 **COMPLETE** 扫描的结果集（`size`, `mtime_ns`, `hash`, `scan_id`），用于导出快照 |
| `staging_entries` | `(scan_id, path)` | 当前运行中扫描的暂存结果；全部无错完成才事务切换进 `current_entries` |
| `scan_issues` | `(scan_id, path, code)` | `code`（如 `PERMISSION_DENIED`、`UNSTABLE`、`SYMLINK_SKIPPED`、`SMB_UNSAFE_CHAR`、`READ_ERROR`）、`severity`（`WARN`/`ERROR`）、`detail` |

---

## 5. 扫描、缓存与 SMB 兼容性设计

### 5.1 根身份与默认排除项
- 每次扫描开始和结束时校验 `mediaRoot` 存在、可读且可列举（若存在可选 `.mediasync-root` 标记文件则同时核对 `rootId`）。若前后状态不一致，将本轮标为 `PARTIAL`，**绝不覆盖 `current_entries`**。
- 内置排除规则（命中不算遗漏、不推导删除）：
  - 保留目录/文件：`.mediasync`、`.mediasync-trash`、`.mediasync-stage`、`@eaDir`、`#recycle`、`.DS_Store`、`._*`、`Thumbs.db`
  - 常见下载半成品后缀：`*.part`、`*.tmp`、`*.aria2`、`*.!qB`、`*.crdownload`
- 符号链接、FIFO、Socket、设备文件：跳过并记为 `SYMLINK_SKIPPED`（`WARN`），不跟随跳转。

### 5.2 稳定期与流式哈希
1. **元数据遍历**：按字典序遍历目录树，记录 `path`、`size`、`mtime_ns`、`dev`、`inode`。
2. **缓存命中条件**（仅 `scan` 模式）：`path`、`size`、`mtime_ns`、`dev`、`inode` 完全一致且 `hash_cache` 已有 32B 摘要。命中则**零文件内容读取**。
3. **稳定期检查**：未命中缓存的文件（新增或变化），若距离上次观察未满 `stabilityWaitSeconds`，先记录并在本轮末尾统一二次 `stat`；期间大小或 `mtime_ns` 发生变化则标记 `UNSTABLE`，留待下一轮扫描，不阻断其他文件的哈希缓存落盘。
4. **流式 BLAKE3-256**：使用 **4 MiB 固定缓冲**流式读取并计算，读前读后各 `stat` 一次确认 `size`/`mtime_ns`/`inode` 未变；若读完发现变化则丢弃结果并记为 `UNSTABLE`。
5. **断点续扫**：每完成一个文件（或每批 50 个文件）立即事务提交写入 `hash_cache` 与 `staging_entries`。重启容器后再次执行 `scan` 时，已完成的文件直接命中 `hash_cache`，无需重新读取数 TB 数据。
6. **并发控制**：默认 `workers = 1`，避免在机械硬盘 RAID/ZFS 上并发随机读导致寻道抖动和吞吐下降；SSD 或高并发需求时可在配置中调至 `2`。

### 5.3 SMB 兼容字符诊断（R10）
动画标题常见 `:`、`?`、`*`、`"` 等字符（如 `K: Return of Kings` 或 `...`）。这些在 Linux 上合法，但 macOS 经 Samba 挂载时可能触发 8.3 短名转义（`RE~1`）或打开失败。
- Agent **保留并正常索引原始 UTF-8 路径**（不静默拒绝或改写）；
- 扫描时对每段路径检查以下规则并写入 `scan_issues`（`severity = WARN`, `code = SMB_UNSAFE_CHAR`）：
  - 包含 `:`, `*`, `?`, `"`, `<`, `>`, `|` 之一
  - 目录或文件名以空格或句点 `.` 结尾
  - 含有控制字符（`< 0x20` 或 `0x7F`）
- `status` 与未来 Mac 界面集中显示告警清单，方便用户决定是否在源端整理命名，或核对 Samba `vfs_fruit` / `mangled names` 配置。

---

## 6. 快照导出流程

严格遵循 [snapshot-sqlite.md](../contracts/snapshot-sqlite.md) 契约：
1. 在 `exportDir/{profileId}/` 创建临时 SQLite 文件，只投影干净的 `meta`、`entries` 和 `by_content` 索引（**绝不直接复制活库 `agent.db`**，避免带入空闲页、本地路径或哈希缓存私有信息）。
2. 执行 `PRAGMA user_version = 1` 与 `PRAGMA integrity_check`，关闭连接。
3. 使用 Zstd（单帧、Level 3、无外部字典）流式压缩为 `.{scanId}.db.zst.tmp`，同时计算压缩文件的 `compressedHash`（BLAKE3-256）和 `compressedSha256`（SHA-256，供 Phase 3 R2 直传复用）。
4. 原子 `rename` 为 `{scanId}.db.zst`。
5. 生成 `latest.json.tmp` 并原子 `rename` 为 `latest.json`。
6. 按 `keepExports` 清理更早的历史 `.db.zst` 文件（不删除正在引用的 `latest.json` 指向对象）。
7. **零变更复用优化**：若本轮 `COMPLETE` 扫描的条目集合（`path`、`size`、`mtime_ns`、`hash`）及 Profile 元数据（`profileId`、`side`、`rootId`、`epoch`、`ruleHash`）与上次导出的 `.export-state.json` 完全一致，且现存 `{scanId}.db.zst` 文件大小匹配，则跳过重建 `.db.zst`，仅原子更新 `latest.json` 中的 `observedAt` 时间戳（`export --force` 可强制重建）。

---

## 7. 容器化与双平台部署

### 7.1 多架构 Dockerfile
- 使用 `golang:alpine` 作为 builder 阶段，设置 `CGO_ENABLED=0` 通过 Buildx 输出 `linux/arm64` 与 `linux/amd64` 镜像。
- 运行阶段使用极简 `alpine` 或 `gcr.io/distroless/static-debian12:nonroot`，包含 CA 证书（为 Phase 3 HTTPS 预留）和 `tzdata`（让 `scheduleCron` 准确匹配当地时间）。
- 无任何 `EXPOSE` 入站端口；配置 `USER` 与 NAS 数据集 UID/GID 匹配。

### 7.2 Docker Compose 示例（Seattle & Atlanta 通用）

```yaml
services:
  mediasync-agent:
    image: ghcr.io/<owner>/mediasync-agent:latest
    container_name: mediasync-agent
    restart: unless-stopped
    user: "1000:1000"   # 按 UGOS Pro / TrueNAS SCALE 实际媒体可读 UID:GID 调整
    environment:
      - TZ=America/Los_Angeles   # Atlanta 设为 America/New_York
    volumes:
      - ./config.yaml:/config/config.yaml:ro
      - ./state:/state
      - /path/to/export:/export
      - /path/to/anime:/media/anime:ro
    command: ["watch", "--config", "/config/config.yaml"]
```

- **Seattle（UGREEN DH4300 Plus / UGOS Pro）**：在 Docker 项目中直接粘贴 Compose，确认 `/export` 位于可通过 SMB 共享给 Mac 读取但**在媒体树之外**的目录。
- **Atlanta（TrueNAS SCALE 25.10.10 - Goldeye）**：TrueNAS 系统盘（`boot-pool`）禁止存放 Apps 数据，因此可将 Apps Pool 与持久化目录统一放在数据池（`Atlanta` 或把第二块 L2ARC NVMe 转为独立 `nvme` 池）。推荐结构：`apps`（Dataset）→ `apps/mediasync`（Dataset）→ `state/` 与 `export/`（普通 Folder），只对 `export/` 开启只读 SMB 共享；`/media/anime` 保持 Read-Only Mount（`:ro`）。Agent 按每 32 个文件批量提交一次 SQLite 事务，`/state` 放在 HDD 池上也不会明显争抢机械盘顺序读带宽。

### 7.3 未来 Phase 3 扩展点
Agent 预留 `uploader` 接口：当 `cloudPolicy == "snapshot"` 且配置了 `cloudEndpoint` 与只读挂载的 `tokenFile` 时，在每次 `export` 完成后异步触发上传（失败仅记入 `pending_upload` 并返回退出码 `5` 或后台退避重试，不影响本地导出）。
