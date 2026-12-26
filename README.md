# MediaSync

**Seattle ↔ Atlanta 双向离线优先媒体同步系统（v1.2 定稿）**

> 用同一台 MacBook 和用户指定的任意中转文件夹，往返同步 Seattle 与 Atlanta 两台 NAS 上的媒体文件。两地平权，Mac 是唯一执行写操作并推进共同基线（Base）的设备；NAS 运行轻量只读 Go Agent 在本地完成全量盘点与 BLAKE3 缓存。媒体字节仅经本地存储与局域网 SMB 流转，索引快照可选经云端同步。

> [!IMPORTANT]
> 当前仓库处于 **文档定稿阶段（v1.2.0）**，尚未编写 `agent/` 或 `macOS/` 业务代码。确认文档无误后，按下方 **Phase 1 → 4** 路线启动实施。

## 运行环境

| 节点 | 硬件 / 系统 | 运行形态 | 角色 |
|---|---|---|---|
| **Seattle (SEA)** | UGREEN DH4300 Plus（UGOS Pro，`linux/arm64`） | Docker Compose | 常驻在线，支持远程管理；挂载媒体只读 + 本地状态目录 |
| **Atlanta (ATL)** | TrueNAS SCALE 25.10.10 - Goldeye（`linux/amd64`） | Docker / Custom App | 离开时通常关机；开机后扫描，离开前复核 |
| **MacBook** | macOS（非沙盒自用构建，无 App Store 分发） | SwiftUI 原生 App | 唯一写入者与规划者；通过 Finder 2.5GbE SMB 访问当前 NAS |
| **中转文件夹** | 任意用户选择的目录（内置盘 / 外接 SSD 子目录 / 局域网共享） | `.mediasync/` 管理区 | 承载不可变运输清单、内容去重载荷、批次 `receipts.jsonl` |

## 四阶段路线图

| 阶段 | 交付物 | 核心目标 | 状态 |
|---|---|---|---|
| **Phase 1** | `agent/`（Go 多架构 Docker 镜像） | 尽早部署到 Seattle 与 Atlanta 完成首次 20 TB BLAKE3 盘点，导出 `{scanId}.db.zst` + `latest.json` | 待确认开工 |
| **Phase 2** | `macOS/`（SwiftUI 非沙盒 App） | 离线往返闭环、三方比较与首轮对账、本端就地计划、按番剧成组打包、类 Finder SMB 写入 + 回收区 + 崩溃恢复 | 待设计 mockup |
| **Phase 3** | 精简云端索引（R2 + MongoDB + Vercel） | 4 个核心接口，R2 原生 SHA-256 校验与冻结复制，静态作用域 Token，异地预览快照 | 规划中 |
| **Phase 4** | 生态集成 | 对接 `Anime-host-service` / `Anime-React-Download-Helper`；直接扩展 `MangaReader` 实现漫画同步 | 规划中 |

## 仓库目录与文档导航

```text
thristram-media-sync/
├── README.md                       # 本文件：项目总览与导航
├── agent/                          # [Phase 1] Go NAS Index Agent（linux/arm64 + linux/amd64）
├── macOS/                          # [Phase 2] SwiftUI 非沙盒 Mac 客户端 + MediaSyncCore
└── docs/
    ├── requirements/               # 需求规格与 v1.1 -> v1.2 修订说明
    ├── user-stories/               # 端到端用户故事与验收标准
    ├── tech-design/                # 系统架构与各阶段技术设计
    ├── adr/                        # 架构决策记录（ADR-001 ~ ADR-010）
    ├── contracts/                  # 快照 SQLite、中转目录与云 API 契约及 JSON Schema
    ├── mockups/                    # Phase 2 UI 原型与交互讨论空间
    └── verification/               # 分阶段测试与验收计划
```

| 分类 | 文档 | 说明 |
|---|---|---|
| **需求** | [requirements.md](docs/requirements/requirements.md) | 运行约束、功能需求 `R01–R14`、非目标、v1.1→v1.2 精简摘要 |
| **用户故事** | [user-stories.md](docs/user-stories/user-stories.md) | `US01–US10` 端到端使用场景与验收条件 |
| **系统架构** | [system-architecture.md](docs/tech-design/system-architecture.md) | 边界图、职责矩阵、状态定义与里程碑 |
| **技术设计** | [nas-agent.md](docs/tech-design/nas-agent.md) | Phase 1 Go Agent：扫描缓存、SMB 字符诊断、快照导出、Docker 部署 |
| **技术设计** | [mac-app.md](docs/tech-design/mac-app.md) | Phase 2 Mac App：三方合并、Local Plan、成组打包、SMB 写入与恢复 |
| **技术设计** | [cloud-sync.md](docs/tech-design/cloud-sync.md) | Phase 3 云端索引：4 接口 OpenAPI、R2 SHA-256 校验、离线降级 |
| **技术设计** | [ecosystem-integration.md](docs/tech-design/ecosystem-integration.md) | Phase 4 与 Anime-host-service / Download-Helper / MangaReader 边界与集成 |
| **架构决策** | [adr/README.md](docs/adr/README.md) | `ADR-001` 至 `ADR-010` 索引与决策依据 |
| **协议契约** | [contracts/README.md](docs/contracts/README.md) | 编码约定、SQLite 快照、中转文件夹规范、OpenAPI 3.1 与 JSON Schema |
| **UI 原型** | [mockups/README.md](docs/mockups/README.md) | Phase 2 界面清单与后续讨论约定 |
| **验收计划** | [verification/test-plan.md](docs/verification/test-plan.md) | Phase 1 (`A01–A07`) / Phase 2 (`M01–M12`) / Phase 3 (`C01–C04`) |
