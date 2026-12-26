# UI Mockups · Phase 2 原型讨论区

本目录用于存放 **Phase 2（Mac SwiftUI App）** 启动前的界面草图、交互说明与截图。建议先一起敲定以下核心界面的信息架构与操作流，再开始编写 SwiftUI 代码。

## 待设计界面清单

| 编号 | 拟定文件名 | 页面 / 弹窗 | 关键交互与信息 |
|---|---|---|---|
| `01` | `01-dashboard.md` | 首页总览（Dashboard） | SEA / ATL 在线状态与最后完整快照时间、当前所在地识别、待运输数量/体积、当前中转文件夹及可用空间、快捷入口（Prepare Transfer / Apply Changes） |
| `02` | `02-first-run-reconcile.md` | 首次对账与存量整理 | 四分类视图（一致 / 单侧独有 / 同名异版 / 疑似目录改名）、按文件夹折叠批量选命名方向、标注“就地执行”与“跨端搬运” |
| `03` | `03-prepare-transfer-picker.md` | 打包选择器（Prepare Transfer） | 任意中转文件夹选择器、可用预算与安全余量条、**按番剧/目录勾选与优先级排序**、成组打包提示（正片+字幕+NFO）、超出空间延期列表 |
| `04` | `04-conflicts-resolver.md` | 冲突裁决器（Conflicts） | `Base / SEA / ATL` 三列对比（路径、大小、Hash、mtime）、单条/批量选择（`Keep SEA` / `Keep ATL` / `Keep Both` / `Skip`）、两步合并可视化提示 |
| `05` | `05-apply-progress-and-recovery.md` | 执行进度与恢复 | 实时吞吐速率、剩余时间、当前阶段（暂存 / 回收 / 发布）、16 MiB 续传状态、`HOLD` 与失败条目排查及一键重试 |
| `06` | `06-history-and-trash.md` | 历史回执与回收区 | 按批次/Profile 查看 `receipts.jsonl` 结果、回收区按保留天数浏览、非覆盖还原、独立“预览并清空回收区”入口 |
| `07` | `07-profiles-and-settings.md` | Profile 与设置 | 多 Profile 管理与排除规则、中转文件夹默认绑定、SMB 危险字符告警列表、可选“写后单次 BLAKE3 回读校验”开关、云端快照开关（Phase 3 预留） |

## 讨论约定

- 可使用 Markdown 线框图、Mermaid 流程图或 PNG 截图存放在本目录下。
- 涉及设计取舍的重大结论同步记录到 [`../adr/`](../adr/README.md)。
