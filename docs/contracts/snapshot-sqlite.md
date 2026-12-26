# SQLite 快照契约（Agent → Mac / 云端）

## 1. 数据库格式

- 标准 SQLite 3 单文件，UTF-8 编码，`PRAGMA user_version = 1`，**无外部 WAL/SHM 依赖**。
- 必须创建干净的独立导出文件（不直接复制运行中的活库），仅包含以下两张表和一个索引，不包含绝对路径、日志或凭证：

```sql
CREATE TABLE meta (
    k TEXT PRIMARY KEY NOT NULL,
    v TEXT NOT NULL
);

CREATE TABLE entries (
    item_key TEXT PRIMARY KEY NOT NULL,
    path     TEXT NOT NULL,
    size     INTEGER NOT NULL,
    mtime_ns INTEGER,
    hash     BLOB,
    rev      INTEGER NOT NULL,
    deleted  INTEGER NOT NULL CHECK (deleted IN (0, 1))
);

CREATE INDEX by_content ON entries (size, hash);
```

## 2. 列语义

- **`HEAD` 快照**（Agent 导出）：
  - `item_key` = 原始相对路径 `path`
  - `rev` = `0`，`deleted` = `0`
  - `size` ≥ 0，`mtime_ns` 为 Unix epoch 纳秒（可为空），`hash` 为 32 字节 BLAKE3-256（存活文件必填）
- **`BASE` 备份快照**（Phase 3 可选）：
  - `item_key` = 稳定 UUID `itemId`
  - `rev` ≥ 1
  - 删除墓碑行（`deleted = 1`）：保留旧 `path`，`size = 0`，`mtime_ns = NULL`，`hash = NULL`

## 3. 必需 `meta` 键

| 键 | 示例 / 约束 |
|---|---|
| `kind` | `HEAD` 或 `BASE` |
| `profileId` | UUID |
| `epoch` | 十进制正整数文本（如 `"1"`） |
| `side` | `SEA`、`ATL` 或 `BASE` |
| `rootId` | 对应端点 UUID（`BASE` 时取 `profileId`） |
| `scanId` | 每次导出唯一 UUID |
| `observedAt` | UTC RFC 3339 |
| `complete` | 固定 `"1"` |
| `algo` | 固定 `"blake3-256"` |
| `ruleHash` | 64 位小写十六进制 BLAKE3-256 |
| `entryCount` | `entries` 表总行数（含墓碑）十进制文本 |

## 4. 压缩与 `latest.json` 发布

- 压缩格式：Zstandard 单帧、无外部字典、默认 Level 3，文件名 `{scanId}.db.zst`。
- 同目录先完整写入并原子重命名 `{scanId}.db.zst`，再原子重命名发布 `latest.json`。
- 若新一轮 `COMPLETE` 扫描的条目集合与元数据同上次完全一致且现存 `{scanId}.db.zst` 有效，Agent 可保留原有 `{scanId}.db.zst` 不变，仅原子刷新 `latest.json` 的 `observedAt` 为最新完成扫描时间。
- `latest.json` 遵循 [schemas/latest.schema.json](schemas/latest.schema.json)，包含：
  `v`（`1`）、`profileId`、`side`、`rootId`、`scanId`、`epoch`、`ruleHash`、`entryCount`、`observedAt`、`rawBytes`、`compressedBytes`、`compressedHash`（BLAKE3-256）、`compressedSha256`（SHA-256）。

## 5. 读端验证顺序

1. 核对 `latest.json` 中的 `v`、`profileId`、`side`、`rootId`、`epoch`、`ruleHash`。
2. 复制/下载 `{scanId}.db.zst` 至私有临时目录，核对 `compressedBytes` 和 `compressedHash`（BLAKE3-256）。
3. 限长流式解压（默认压缩上限 1 GiB，解压上限 8 GiB）。
4. 只读打开 SQLite，验证 `user_version = 1`、`PRAGMA integrity_check == ok`、必需 `meta` 键齐全、`COUNT(*) == entryCount`、相对路径合法且存活文件 `length(hash) == 32`。
5. 分批导入 staging 表，全部通过后原子切换本地观察值；失败则保留上一完整 `HEAD`。
