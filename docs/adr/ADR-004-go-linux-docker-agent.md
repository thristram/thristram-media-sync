# ADR-004 · 升级 TrueNAS SCALE 后仍选 Go + 多架构 Linux Docker 镜像

- **状态**：已采纳（v1.2）

## 背景
早期方案设计时，Seattle 为 UGREEN DH4300 Plus（UGOS Pro Linux `arm64` Docker），Atlanta 为 TrueNAS CORE 13.0-U4（FreeBSD 13.1，无 Docker）。2026-12-25 用户已将 Atlanta 升级为 **TrueNAS SCALE 25.10.10 - Goldeye**（Linux `amd64` Docker / Custom Apps），两台 NAS 现在都支持统一运行 Linux Docker 容器。需要重新评估 NAS Agent 的实现语言（Go vs Rust vs Node.js/TS vs Python）。

## 决策
**继续选择 Go**，使用 `CGO_ENABLED=0` 构建一份统一的多架构 Linux Docker 镜像（`linux/arm64` + `linux/amd64`）。

### 语言对比摘要
- **Go（选中）**：单静态二进制零依赖、镜像极小（~15–25 MB）、常驻内存仅几十 MB（适合绿联 4 盘位 ARM64 NAS）；`lukechampine.com/blake3`、`klauspost/compress/zstd`、纯 Go SQLite（`modernc.org/sqlite`）、`fsnotify` 均成熟稳定；代码直观易维护，同时保留未来需要交叉编译到其他平台的退路。
- **Rust**：性能上限略高，但对于机械硬盘 I/O 瓶颈的 20 TB 扫盘几乎无实质耗时优势（瓶颈在硬盘顺序读而非 CPU），交叉编译与迭代心智成本更高。
- **Node.js / TS**：虽与用户的 Web 栈一致，但在扫描 20 TB + 潜在数十万小文件、流式 SQLite/Zstd/BLAKE3 与常驻内存控制方面不如 Go 稳健轻量。
- **Python**：算力、内存与二进制打包体验均不如 Go。

## 影响与代价
- **优点**：UGREEN 与 TrueNAS SCALE 完全共用同一套代码、Dockerfile 与配置格式，部署运维最省心。
- **代价**：Phase 1 需额外维护一小段 Go 工程（预计核心仅 ~1,500 行，结构简单）。

## 重新评估条件
如果未来需要把 Agent 能力直接合并进某个已有的 Node/Rust 守护进程中。
