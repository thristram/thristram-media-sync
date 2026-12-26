# UI Mockups · Phase 2 原型讨论区

本目录用于存放 **Phase 2（Mac SwiftUI App）** 启动前的界面草图、交互说明与原型。

## 可交互原型

- **[mediasync-mac-mockup.html](mediasync-mac-mockup.html)**（v2.4 · Apple macOS HIG · English 默认 / 可切中文）：
  - **English 默认界面**：在 **`⌘,` Settings → General → Language** 中可实时切换 `English` / `中文`。
  - 采用原生 `NavigationSplitView` 结构：统一工具栏、可折叠 5 项侧栏（**Overview · Conflicts · Prepare · Apply · History & Trash**）、智能单主按钮（自动判断执行到达批次或准备出发）、**Overview `Import Snapshot… (⌘I)` / `Refresh` 快照导入入口**，以及独立 **`⌘,` Settings** 弹窗（`Profiles` 标签页已拆分为 **NAS Snapshot Export Folders** 与 **Profile Media Folders**，每台 NAS 仅配置一次共享导出目录）。
  - **Apply 总进度条与 ETA 预估**：醒目的整体进度条、已传/总字节、实时吞吐速率（`MB/s`）与动态剩余时间估算（`ETA`）；主界面使用通俗状态文案（`Queued / Copying… / Backing up old… / Publishing… / Done`），底层 Journal 阶段码收纳在可折叠的 `Technical Details (Journal)` 排障区中。
  - **严格遵循 v1 仅路径模型**：仅展示相对路径、文件数、字节大小、mtime 与 BLAKE3 前缀；`Conflicts` Master-Detail 统一处理内容冲突、删改冲突、两步合并与首次目录改名（`Local Plan` 0 B）。

## 待定稿界面清单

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
