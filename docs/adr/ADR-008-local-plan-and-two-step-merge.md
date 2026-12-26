# ADR-008 · 引入 Local Plan 与“改名 + 改内容”两步合并模型

- **状态**：已采纳（v1.2）

## 背景
v1.1 存在两处结构性矛盾：
1. 首次盘点遇到“同内容不同路径”或 `Keep Both` 时，若用户在当前所在地选择“统一到对端路径”，这本质是**不需要中转盘的本端改名**，但旧契约只定义了跨端（`fromSide != toSide`）Manifest；
2. 双向合并“S 只改路径 `P1→P2`（内容 `B`）+ A 只改内容 `P1`（`B→X`）”时，无法在不违反 `source.hash == after.hash` 不变量的情况下直接从 S 往 A 发操作。

## 决策
1. 在 `MediaSyncCore` 中正式拆分 **Local Plan（本端就地计划）** 与 **Transfer Batch（跨端运输批次）**。凡是只在当前所在地 NAS 上执行的改名、副本重命名或本端回收，直接走 `Local Plan` 与本地 Journal。
2. 对于“一端改路径 + 另一端改内容”的两步合并，统一规定执行顺序：
   - 第一步：在**拥有新内容 `X` 的一端**执行 `Local Plan` 的 `LOCAL_MOVE (P1 → P2, hash=X)`；
   - 第二步：再通过跨端 `Transfer Batch` 向另一端发送标准的 `REPLACE (P2, before=B, after=X, payloadHash=X)`。
   - 两步全部确认前不推进该 `itemId` 的共同 `Base`。

## 影响与代价
- **优点**：彻底消除 v1.1 协议矛盾，保持跨端清单 `source.hash == after.hash` 严格成立；首轮整理不用白白搬运几十 GB 数据绕道中转盘。
- **代价**：需要在 UI 上区分展示“本端可立即执行”与“需打包带去对端”两类计划。

## 重新评估条件
无。
