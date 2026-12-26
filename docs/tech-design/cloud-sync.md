# Phase 3 技术设计 · 精简云端索引（R2 + MongoDB + Vercel）

> **定位**：仅在 Phase 1–2 离线闭环跑通后实施的可选增强。只用于交换压缩后的动画索引快照（`.db.zst`），让用户在异地（如身处 Atlanta 时）无需手动拷盘即可预览一直开机的 Seattle 最新变化。**永远不上传媒体文件字节。**

---

## 1. 架构与核心简化

相对 v1.1 的 10 接口多租户提案，v1.2 收束为**个人自用级极简架构**：
- **私有 Cloudflare R2**：保存有版本的不可变 `{snapshotId}.db.zst` 快照对象（禁止公开读取）。
- **MongoDB Atlas**：仅保存每个 `(owner, profileId, epoch, stream)` 的当前 `HEAD` 指针、待确认预留记录（`PENDING`）和少量版本历史。不创建逐文件文档。
- **Vercel API（`/v1/mediasync`）**：校验静态作用域 Token、做版本指针 CAS 原子更新、签发短时 R2 Presigned URL。**Vercel Serverless 全程不下载、不中转快照字节。**

---

## 2. 四个核心接口

权威 OpenAPI 3.1 定义见 [`../contracts/cloud-api.openapi.yaml`](../contracts/cloud-api.openapi.yaml)。

| 方法与路径 | `operationId` | 调用方 | 职责 |
|---|---|---|---|
| `GET /profiles/{profileId}/heads` | `readHeads` | Mac / Agent | 查询当前 `HEAD` 列表（支持 `If-None-Match` / `304 Not Modified`） |
| `POST /snapshots` | `reserveSnapshot` | Agent（或 Mac 仅 `BASE`） | 校验 `parentVersion`、`epoch`、`ruleHash`，创建 `PENDING` 记录，返回带 SHA-256 校验的 R2 暂存 PUT URL |
| `POST /snapshots/{snapshotId}/complete` | `publishSnapshot` | 原上传方 | 触发 R2 `HeadObject` + `CopyObject` 冻结至最终 key，再原子 CAS 切换 MongoDB `HEAD` 指针 |
| `POST /snapshots/{snapshotId}/download` | `requestDownload` | Mac | 为已发布快照签发短时 R2 GET URL |

---

## 3. 认证与授权

- **静态作用域 Token**（替代 v1.1 的一次性配对码/兑换/多设备撤销流程）：
  - `user` Token：仅供 Mac 使用，可读取全部已启用云同步的动画 Profile、请求下载；仅在开启 `BASE` 备份时可写 `BASE` 流。
  - `device` Token：每个 `(profileId, side)` 独立签发，仅能读写自身被授权的 `SEA` 或 `ATL` 流。
- Token 存储：Mac 放 Keychain，Agent 通过只读挂载的 `tokenFile` 注入。如需轮换/吊销，直接在服务环境变量/MongoDB 配置中移除并重启对应客户端。
- 日志脱敏：禁止记录 Bearer Token、R2 Presigned URL 查询参数、绝对路径或媒体文件名。

---

## 4. 上传校验与原子发布流程（避开 Vercel 超时死结）

> **关键修正**：Cloudflare R2 原生支持 `SHA-256` 校验，但不支持 `BLAKE3`；Vercel Serverless 也无法在超时与内存限制内拉回 1 GB 快照重算哈希。因此**上传链路完整性校验交由 R2 原生 SHA-256 完成**，端到端快照语义校验仍由 Mac 下载后的 BLAKE3 负责。

1. **本地导出**：Agent 导出 `{scanId}.db.zst`，同时算出：
   - `compressedHash`（BLAKE3-256 hex，端到端内容指纹）
   - `compressedSha256`（SHA-256 hex / 对应 base64，供 R2 PUT 校验）
2. **预留（`reserveSnapshot`）**：客户端提交 `profileId`、`stream`、`epoch`、`ruleHash`、`parentVersion`、`scanId`、`observedAt`、`entryCount`、`compressedBytes`、`rawBytes`、`compressedHash`、`compressedSha256`。
   - 服务端检查 `parentVersion` 等于当前版本（否则 `409 STALE`）且 `ruleHash` 与当前 Profile 一致（否则 `422 INVALID`）。
   - 服务端创建 `PENDING` 文档，分配唯一暂存 key `staging/{snapshotId}.db.zst`，签发 **15 分钟**有效的 Presigned PUT URL（绑定 `Content-Length` 与 `x-amz-checksum-sha256`）。
3. **直传 R2**：客户端直接向 R2 发送 PUT 请求（带上签发的 headers，不带 Vercel Bearer）。若网络传输损坏，**R2 直接拒绝写入**。
4. **冻结发布（`publishSnapshot`）**：
   - 服务端调用 R2 `HeadObject` 确认暂存对象存在且字节数等于 `compressedBytes`。
   - 服务端调用 R2 `CopyObject` 将暂存对象冻结复制到客户端无权覆盖的最终 key `final/{snapshotId}.db.zst`（并校验复制成功）。
   - 服务端对 MongoDB 中对应流的指针执行 **Compare-And-Swap**（条件 `currentVersion == parentVersion`），成功后标记该快照为 `PUBLISHED`。
   - 重复调用 `complete` 幂等返回首次成功结果。
5. **Mac 下载与复核**：Mac 通过 `GET heads` 发现新版本（`304` 时零流量）→ `POST download` 取短时 GET URL → 流式下载 → 本地校验 `compressedHash`（BLAKE3-256）+ Zstd 解压 + SQLite `integrity_check` → 切换本地 `observed`。

---

## 5. 离线降级与生命周期管理

- **离线优先**：断网、超时、429/5xx 时，Mac 保留并继续展示本地最后一次已验证快照，界面明确标注“截至某时间”。
- **上传节流**：Agent 在有实际内容变化时默认最多每 6 小时自动发布一次；首扫完成、手动触发或出发前可立即发布。有效内容无变化时不重传。
- **保留策略**：每个流保留最近 **7 个**未引用历史快照；超期未完成的 `staging/` 对象 **24 小时**后由定时清理任务回收。
- **Base 备份（默认关闭）**：若将来需要防 Mac 丢失历史，可按需开启仅上传 `BASE` 快照（不含操作日志或凭证），恢复后仍须重扫两地现场确认。
