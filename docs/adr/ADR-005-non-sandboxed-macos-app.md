# ADR-005 · Mac 客户端采用非沙盒（Non-Sandboxed）自用构建

- **状态**：已采纳（v1.2）

## 背景
v1.1 草案按 App Sandbox 模型要求通过 Security-Scoped Bookmarks 持久化授权。但在 macOS 实践中，沙盒对 Finder 挂载的 **SMB 共享** 书签兼容性很差（休眠、重连、重启后经常解析失效），且会增加真实挂载拓扑检测的复杂度。用户已明确本项目为纯自用工具，基本不考虑上架 Mac App Store。

## 决策
`MediaSync.app` 采用 **Non-Sandboxed + Developer ID / 本地自签** 方式构建与分发。直接访问用户选择的本地文件夹、外接 SSD 与 `/Volumes/...` 下的 SMB 共享，仅在应用层做好路径边界校验与根身份核对。

## 影响与代价
- **优点**：彻底避开 SMB Security-Scoped Bookmark 失效玄学，工程实现和日常使用都简单可靠。
- **代价**：无法直接上架 Mac App Store。

## 重新评估条件
若未来决定面向大众上架 Mac App Store，再单独评估 Sandbox 适配与权限引导。
