# 系统架构总览

## 1. 系统边界图

```mermaid
flowchart TD
    subgraph SEA["Seattle · UGREEN DH4300 Plus (linux/arm64)"]
        SA["Go Index Agent (Docker)"] -->|只读盘点 :ro| SN["Seattle 媒体库 (~20 TB)"]
        SA -->|导出| SE["/export/{scanId}.db.zst + latest.json"]
    end

    subgraph ATL["Atlanta · TrueNAS SCALE 25.10.10 (linux/amd64)"]
        AA["Go Index Agent (Docker)"] -->|只读盘点 :ro| AN["Atlanta 媒体库 (~20 TB)"]
        AA -->|导出| AE["/export/{scanId}.db.zst + latest.json"]
    end

    subgraph MAC["MacBook · MediaSync.app (SwiftUI, Non-Sandboxed)"]
        M["核心引擎 + 本地 SQLite\n(三方比较 / Local Plan / 执行器 / Journal)"]
    end

    TF["任意中转文件夹\n(.mediasync/ 清单 + 去重载荷 + receipts.jsonl)"]

    subgraph P3["Phase 3 · 精简云端索引（可选）"]
        V["Vercel API (/v1/mediasync)"] --> D["MongoDB Atlas\n(版本指针)"]
        V -.->|签发 SHA-256 PUT / GET| R["私有 Cloudflare R2\n(.db.zst)"]
    end

    subgraph P4["Phase 4 · 生态集成（规划中）"]
        AH["Anime-host-service /\nDownload-Helper"]
        MR["MangaReader"]
    end

    M <-->|2.5GbE SMB 现场核验与写入| SN
    M <-->|2.5GbE SMB 现场核验与写入| AN
    M -->|SMB 读取离线快照| SE
    M -->|SMB 读取离线快照| AE
    M <-->|打包 / 读取 / 回执| TF

    SA -.->|Phase 3 上传索引| R
    AA -.->|Phase 3 上传索引| R
    SA -.->|Phase 3| V
    AA -.->|Phase 3| V
    M -.->|Phase 3| V
    R -.->|Phase 3 下载索引| M

    M -.->|Phase 4| AH
    MR -.->|Phase 4| M
```

## 2. 职责边界与禁区

| 组件 | 数据所有权与职责 | 明确禁止 |
|---|---|---|
| **Go Index Agent**（Seattle / Atlanta） | 本端 `hash_cache`、稳定扫描结果、SMB 字符兼容告警、单文件快照导出（`{scanId}.db.zst` + `latest.json`）；Phase 3 增加快照上传 | 写入/删除媒体目录、推进共同基线 `Base`、远程执行任意命令 |
| **MediaSync Mac App**（含 `MediaSyncCore`） | Profile 与绑定、两端 `observed`、逐项 `Base`、`Local Plan`、运输批次、Journal、回执、冲突裁决、SMB 实际写入与回收 | 将媒体字节上传到互联网、把远端快照当作已交付回执、在未确认根身份时执行自动删除 |
| **中转文件夹（`.mediasync/`）** | `folder.json`、不可变运输清单 `manifest.json`、`READY`、内容去重载荷 `objects/`、批次 `receipts.jsonl`、断点 `partial/` | 修改或清理 `.mediasync/` 之外的任何用户文件 |
| **Phase 3 云端（Vercel + MongoDB + R2）** | 作用域 Token 校验、版本指针 CAS 更新、签发短时 R2 PUT/GET URL、保存不可变 `.db.zst` 快照 | 在 Vercel Serverless 中代理/下载大文件字节、公开暴露桶内容、存逐文件 Mongo 文档 |
| **Phase 4 外部生态** | `Anime-host-service` / `Download-Helper` 管作品元数据与下载队列；`MangaReader` 管漫画阅读与业务数据 | Phase 1–2 期间修改任何外部仓库或依赖外部服务才能运行 |

## 3. 核心状态语义

- **`HEAD`**：某一端点（`SEA` 或 `ATL`）最近一次完整扫描的观察集合。每个端点独立版本，比较只在同 `(profileId, epoch, side)` 流内有效。来源可以是 Agent 导出快照、Mac SMB 直接扫描或 Phase 3 云快照。
- **`Base`**：每个逻辑文件（`itemId`）上一次双方**确认一致**的状态（路径、大小、完整 BLAKE3、存在性、`baseRev`）。新 `HEAD` 绝不能覆盖 `Base`。
- **Observation 三态**：
  - `PRESENT`：完整扫描或现场复核确认文件存在并有有效元数据/摘要。
  - `ABSENT`：仅当覆盖该路径且通过根校验的**完整扫描**未见该文件，才允许标记为 `ABSENT`。
  - `UNKNOWN`：掉线、扫盘中断、权限拒绝、未扫描、排除规则变化、不稳定下载中文件均为 `UNKNOWN`。**`UNKNOWN` 永远禁止触发删除或覆盖。**
- **`UNSEEN` 与 `TOMBSTONE`**：从未建立共同基线的新项为 `UNSEEN`；双方确认删除的项保留为 `TOMBSTONE`（防止旧批次误复活），后续同路径新建按新一代处理。
- **`Committed`（传输成功）**：目标文件完成暂存、旧文件移入回收区、标准 `rename` 发布并满足校验条件后，在 Mac 本地 SQLite 同一事务内写入回执、更新目标 `observed`、以及在双端证据齐全时推进 `Base`。复制到中转文件夹不代表同步成功。

## 4. 四阶段交付与退出标准

| 阶段 | 目录 | 主要内容 | 退出标准 |
|---|---|---|---|
| **Phase 1** | `agent/` | Go 多架构 Docker 镜像（`linux/arm64` + `linux/amd64`）、本地 SQLite 哈希缓存、SMB 字符预警、快照导出 | `A01–A07` 通过；Seattle 与 Atlanta 均可独立运行并启动 20 TB 首扫 |
| **Phase 2** | `macOS/` | 非沙盒 SwiftUI App、`MediaSyncCore`、三方比较、Local Plan、按番剧成组打包、任意中转目录、SMB 写入/回收/续传 | `M01–M12` 通过；真实测试树完成双向往返收敛 |
| **Phase 3** | `agent/` + `macOS/` + 云端接口 | 4 接口 Vercel + MongoDB + R2（SHA-256 校验 + `CopyObject`）+ 静态作用域 Token | `C01–C04` 通过；断网可优雅回退离线模式 |
| **Phase 4** | 外部仓库协作 | 对接 `Anime-host-service` / `Anime-React-Download-Helper` 与 `MangaReader` | 基于外部仓库实际源码完成专项设计与联调 |

## 5. 延伸阅读

- [nas-agent.md](nas-agent.md) — Phase 1 Go Agent 详细设计
- [mac-app.md](mac-app.md) — Phase 2 Mac App 详细设计
- [cloud-sync.md](cloud-sync.md) — Phase 3 精简云端索引设计
- [ecosystem-integration.md](ecosystem-integration.md) — Phase 4 生态集成边界
