# ADR-009 · 精简 4 接口云端索引，使用 R2 原生 SHA-256 校验与冻结复制

- **状态**：已采纳（v1.2）

## 背景
v1.1 设计的云端 API 包含 10 个接口（含一次性配对码、设备兑换/撤销、全局幂等键表、批次统计），对单用户两台 NAS 场景过于繁重；且存在一个关键技术死结：要求 Vercel Serverless 在 `complete` 接口里验证最大 1 GiB 的 R2 对象 **BLAKE3** 哈希——但 Cloudflare R2 原生不支持 BLAKE3，Vercel Serverless 也无法在超时和内存限制内拉回几百 MB 至 1 GB 快照重算。此外 `Reserve`/`Object` 缺少 `ruleHash`，规则不一致要等下载后才能发现。

## 决策
1. **收束为 4 个核心接口**：`GET heads`、`POST reserve`、`POST complete`、`POST download`。
2. **静态作用域 Token**：每个 `(profileId, side)` 与 Mac 使用独立 Bearer Token，省掉一次性配对码与兑换流程。
3. **双层校验避开 Vercel 瓶颈**：
   - 上传传输层：客户端同时计算 `compressedSha256`（SHA-256）并在 `reserve` 提交，R2 Presigned PUT 绑定 `x-amz-checksum-sha256` 由 **R2 原生强校验**；
   - 冻结发布层：`complete` 只调 R2 `HeadObject` + `CopyObject` 复制到不可变最终 key，再对 MongoDB 执行 `parentVersion` CAS；**Vercel 全程不读取快照字节**；
   - 端到端语义层：Mac 下载后仍使用 `compressedHash`（BLAKE3-256）与 SQLite 完整性校验。
4. **补齐 `ruleHash`**：将 `ruleHash` 加入 `Reserve` 与 `Object`，在预留阶段即可拦截规则代次不匹配。

## 影响与代价
- **优点**：完全可运行在 Vercel Serverless + MongoDB Atlas + Cloudflare R2 免费/轻量额度内，零超时风险。
- **代价**：客户端导出压缩包时需同时算一遍 BLAKE3 与 SHA-256（对压缩后几十 MB 的索引文件仅耗时毫秒级）；Token 轮换需手动更新配置。

## 重新评估条件
若未来面向多用户开放注册，再补齐配对、自动轮换和租户管理接口。
