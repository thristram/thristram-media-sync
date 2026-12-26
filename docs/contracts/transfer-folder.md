# 中转文件夹运输契约（`v: 1`）

用户在 Mac 上选择的任意文件夹内部，仅 `.mediasync/` 子目录归 MediaSync 管理，外部原有用户文件零改动。

## 1. 目录结构

```text
<用户所选中转文件夹>/
└── .mediasync/
    ├── folder.json                                  # {"v": 1, "folderId": "<uuid>"}
    ├── objects/
    │   └── <hash[0:2]>/
    │       └── <blake3-hex>                         # 按内容指纹去重的载荷（无扩展名）
    ├── batches/
    │   └── <batchId>/
    │       └── <profileId>/
    │           ├── manifest.json                    # 不可变运输清单（v: 1）
    │           ├── READY                            # manifest.json 原始字节 BLAKE3 hex + "\n"
    │           └── receipts.jsonl                   # NDJSON，每行一条已核验回执（v: 1）
    └── partial/                                     # 打包过程中的临时对象
```

> 说明：相对 v1.1 取消了平铺的 `.mediasync/receipts/{opId}.json`，改为按 `(batchId, profileId)` 聚合为 `receipts.jsonl`，避免海量小文件场景下单个目录堆积数万文件。

## 2. `folder.json`

遵循 [schemas/folder.schema.json](schemas/folder.schema.json)：

```json
{
  "v": 1,
  "folderId": "12345678-1234-4234-8234-000000000006"
}
```

## 3. `manifest.json`（跨端运输清单）

遵循 [schemas/transfer.schema.json](schemas/transfer.schema.json)。单清单最多 `10,000` 条操作；超出时自动拆分为新 `batchId`。

### 操作类型约束

| `op` | `source` | `before` | `after` | `payloadHash` | 说明 |
|---|---|---|---|---|---|
| `CREATE` | 有 | `null` | 有 | `== after.hash` | 目标路径应不存在 |
| `REPLACE` | 有 | 有 | 有 | `== after.hash` | 同路径替换不同内容 |
| `MOVE` | 有 | 有 | 有 | `null` | 路径变化，大小与摘要不变，零中转载荷 |
| `MOVE_REPLACE` | 有 | 有 | 有 | `== after.hash` | 路径和内容同时变更 |
| `REMOVE` | `null` | 有 | `null` | `null` | 无载荷，移入目标卷 `.mediasync-trash/` |

**核心不变量**（由业务校验保证）：
1. `fromSide != toSide` 且 `sourceRootId != targetRootId`（本端就地操作走 Mac 内部 `Local Plan`，不写入 `manifest.json`）。
2. 所有非 `REMOVE` 操作均满足 **`source.size == after.size` 且 `source.hash == after.hash`**（双向“改名 + 改内容”通过 [ADR-008](../adr/ADR-008-local-plan-and-two-step-merge.md) 的两步合并保证该不变量成立）。
3. 打包完成且所有载荷就绪后，最后原子写入 `READY`（内容为 `manifest.json` 原始字节的小写 BLAKE3-256 + 单个 `\n`）。

## 4. `receipts.jsonl`（批次追加回执）

每完成一条操作并在 Mac 本地 SQLite 提交事务后，向对应目录的 `receipts.jsonl` 追加一行符合 [schemas/receipt.schema.json](schemas/receipt.schema.json) 的 JSON：

```json
{"v":1,"batchId":"...","profileId":"...","opId":"...","manifestHash":"...","result":{"path":"TV版/示例/E01.mkv","size":1048576,"hash":"..."},"baseRevAfter":1,"verifiedAt":"2026-12-25T20:00:00Z"}
```

- `result` 为目标端实际核验后的路径/大小/摘要；`REMOVE` 操作时 `result` 为 `null`。
- 若该操作只是两步合并中的第一步（双端证据尚未齐全），`baseRevAfter` 为 `null`。
- 若写入中转文件夹失败，不影响 Mac 本地已提交状态，可随时从 Mac 本机补写 `receipts.jsonl`。
- 同一 `opId` 在消费时按幂等处理。
