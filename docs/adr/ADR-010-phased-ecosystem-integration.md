# ADR-010 · 四阶段交付与生态集成后置

- **状态**：已采纳（v1.2）

## 背景
用户同时拥有动画服务（`Anime-host-service`、`Anime-React-Download-Helper`）和漫画阅读器（`MangaReader`）。如果一开始就把云端 API、26 项验收和跨仓库事件协议全部捆绑在第一版里，不仅战线过长，而且 `MangaReader` 尚未实现事件生产者，容易让核心文件同步被外部依赖阻塞。

## 决策
明确拆分为四个独立可验证的阶段：
1. **Phase 1 — NAS Agent（Go Docker）**：最先完成并部署到 Seattle 与 Atlanta，让 20 TB 首次全量扫盘提前跑起来。
2. **Phase 2 — Mac App（SwiftUI 非沙盒）**：独立跑通离线闭环（快照导入 + 三方合并 + Local Plan + 成组打包 + SMB 写入与恢复）。
3. **Phase 3 — 精简云端索引（R2 + MongoDB + Vercel）**：打通异地索引预览，保持断网可用。
4. **Phase 4 — 生态集成**：直接基于 `Anime-host-service`、`Anime-React-Download-Helper` 与 `MangaReader` 的实际最新源码设计并实现轻量集成，不提前强行冻结外部仓库协议。

## 影响与代价
- **优点**：每一步都能立即产生实际价值（Phase 1 交付即可启动首扫），零外部阻塞，风险可控。
- **代价**：Phase 1–3 期间漫画同步与下载管理页状态展示需等到 Phase 4 才接通。

## 重新评估条件
无。
