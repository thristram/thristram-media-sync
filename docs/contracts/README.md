# MediaSync 协议契约（v1.2 · 统一 `v: 1`）

本目录定义 MediaSync 各组件之间的数据交换格式。由于此前未发布过生产版本，**所有格式统一从干净的 `v: 1` 起步**，无旧版迁移包袱。

## 文档与 Schema 导航

| 文件 | 适用阶段 | 内容 |
|---|---|---|
| [snapshot-sqlite.md](snapshot-sqlite.md) | Phase 1–3 | Agent 导出 SQLite 快照结构（`meta` / `entries`）、Zstd 打包与 `latest.json` |
| [transfer-folder.md](transfer-folder.md) | Phase 2 | 中转文件夹 `.mediasync/` 目录布局、`folder.json`、`manifest.json`、`READY`、`receipts.jsonl` |
| [cloud-api.openapi.yaml](cloud-api.openapi.yaml) | Phase 3 | 精简 4 接口 OpenAPI 3.1 规范（Vercel + MongoDB + R2） |
| [schemas/latest.schema.json](schemas/latest.schema.json) | Phase 1–2 | `latest.json` JSON Schema（Draft 2020-12） |
| [schemas/folder.schema.json](schemas/folder.schema.json) | Phase 2 | `.mediasync/folder.json` JSON Schema（Draft 2020-12） |
| [schemas/transfer.schema.json](schemas/transfer.schema.json) | Phase 2 | `manifest.json` JSON Schema（Draft 2020-12） |
| [schemas/receipt.schema.json](schemas/receipt.schema.json) | Phase 2 | `receipts.jsonl` 单行回执 JSON Schema（Draft 2020-12） |

## 通用编码约定

- **JSON**：UTF-8（无 BOM），拒绝未知字段（`additionalProperties: false`）与重复键。
- **UUID**：标准带连字符小写 UUID 字符串。
- **时间**：UTC RFC 3339（如 `2026-12-25T20:00:00Z`）。
- **整数**：JSON 计数/字节范围 `0` 至 `2^53 - 1`；内部数据库使用 `Int64`。
- **内容指纹**：
  - **BLAKE3-256**：端到端文件与清单指纹。JSON 中为 64 位小写十六进制；SQLite 中为 32 字节 BLOB。
  - **SHA-256**：仅用于 Phase 3 Cloudflare R2 上传校验（`compressedSha256`，JSON 中为 64 位小写十六进制，PUT 请求头转为标准 Base64 `x-amz-checksum-sha256`）。
- **规则摘要（`ruleHash`）**：规则文件原始 UTF-8 字节的 BLAKE3-256；默认空规则 `{}`（2 字节）的摘要为 `6e46dd10defc9b56c29a6ec56b508c21f54c08192194e4df25bf36f0c9c3c279`。

## 路径安全校验 vs SMB 兼容诊断

这两类检查明确分离：

1. **安全校验（硬拒绝，写入 JSON Schema）**：相对路径以 `/` 分隔，非空，最大长度 4096 字符；拒绝前导 `/`、尾随 `/`、空段 `//`、`.` 与 `..` 段、反斜线 `\` 及控制字符（`0x00–0x1F`、`0x7F`）。
   - **修正说明**：不再使用 `(?![A-Za-z]:)` 拦截盘符，以免误杀 `K: Return of Kings`、`X: 1999` 等单字母加冒号开头的合法动画目录名。
2. **SMB 兼容诊断（软告警，扫描期记录）**：若路径段包含 `:`, `*`, `?`, `"`, `<`, `>`, `|` 或以空格/句点 `.` 结尾，Agent 仍原样收录路径，同时在 `scan_issues` 中标记 `SMB_UNSAFE_CHAR` 供用户核查或整理。
