# ADR · 架构决策记录索引

本目录记录 MediaSync v1.2 定稿的核心架构决策。所有文档遵循统一结构：**状态 → 背景 → 决策 → 影响与代价 → 重新评估条件**。

| 编号 | 标题 | 状态 |
|---|---|---|
| [ADR-001](ADR-001-single-writer-mac.md) | 同步与写入逻辑集中在单台 Mac App（无独立 Core 服务） | 已采纳 |
| [ADR-002](ADR-002-three-way-merge-over-git.md) | 自研逐文件三方比较，不用 Git / libgit2 管理 20 TB 媒体 | 已采纳 |
| [ADR-003](ADR-003-blake3-content-identity.md) | 使用 BLAKE3-256 流式摘要标识文件内容 | 已采纳 |
| [ADR-004](ADR-004-go-linux-docker-agent.md) | 升级 TrueNAS SCALE 后仍选 Go + 多架构 Linux Docker 镜像 | 已采纳 |
| [ADR-005](ADR-005-non-sandboxed-macos-app.md) | Mac 客户端采用非沙盒（Non-Sandboxed）自用构建 | 已采纳 |
| [ADR-006](ADR-006-arbitrary-transfer-folder.md) | 支持任意中转文件夹、按番剧成组打包与干净 `v: 1` 协议 | 已采纳 |
| [ADR-007](ADR-007-smb-practical-write-and-trash.md) | 类 Finder 的实用 SMB 写入、回收区与可选单次回读校验 | 已采纳 |
| [ADR-008](ADR-008-local-plan-and-two-step-merge.md) | 引入 Local Plan 与“改名 + 改内容”两步合并模型 | 已采纳 |
| [ADR-009](ADR-009-lean-cloud-snapshot-r2-sha256.md) | 精简 4 接口云端索引，使用 R2 原生 SHA-256 校验与冻结复制 | 已采纳 |
| [ADR-010](ADR-010-phased-ecosystem-integration.md) | 四阶段交付与生态集成后置（Anime / MangaReader） | 已采纳 |
