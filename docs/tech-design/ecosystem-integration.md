# Phase 4 技术设计 · 生态集成边界与展望

> **原则**：Phase 1–2（NAS Agent + Mac 离线同步闭环）与 Phase 3（精简云索引）完全独立交付，**不改动以下任何外部仓库**。以下记录与现有项目的职责边界及 Phase 4 的初步切入思路，具体协议将在 Phase 4 直接阅读对应仓库代码后定稿。

---

## 1. 动画生态：`Anime-host-service` & `Anime-React-Download-Helper`

相关仓库：
- `https://github.com/thristram/Anime-host-service`
- `https://github.com/thristram/Anime-React-Download-Helper`

### 职责划分
| 层次 | 归属 | 负责内容 |
|---|---|---|
| 知识库与搜索 | `Anime-host-service`（或未来与 Kita 评估复用） | Bangumi / TMDB 元数据、作品与分集搜索、跨来源 ID 映射 |
| 个人追番与下载 | `Anime-React-Download-Helper` | 收藏、观看进度、下载任务管理 |
| 物理文件同步 | **MediaSync** | 文件实际存在性、路径、BLAKE3 内容指纹、SEA↔ATL 差异与搬运结果 |

### Phase 4 可选集成点
1. **共享云端部署**：Phase 3 的 Vercel + MongoDB + R2 路由可直接作为独立路径前缀 `/v1/mediasync` 部署进现有 Vercel 服务（使用独立集合和鉴权作用域，不污染业务表）。
2. **只读库存/同步状态展示**：向 Download Helper 提供只读状态接口（例如“某部番在 SEA 与 ATL 是否已对齐 / 是否有待同步集数 / 最后快照时间”），帮助用户在下载前或出发前一眼看清两地现状。
3. **完全解耦保证**：即使缺少作品元数据匹配，MediaSync 仍按文件路径和内容指纹正常工作。

---

## 2. 漫画生态：`MangaReader`

相关仓库：`https://github.com/thristram/MangaReader`

### 为什么不在 Phase 1–2 预先定死漫画事件契约？
v1.1 曾预先设计了一套复杂的 App Group `events.db` + `acks/` + 缺号恢复 + 回声抑制协议。但鉴于你本身就是 `MangaReader` 的作者，且它当前尚未实现事件生产者：
- **在 Phase 4 直接查看 `MangaReader` 最新源码并拓展它**，远比现在凭空写一套跨 App 契约文档更准确、更省力。
- 到时候可以直接评估最轻量的方案（对比：① `MangaReader` 写入简洁变更日志供 MediaSync 消费；② 漫画目录也走本地 `localOnly` Go Agent 扫盘，只在 `MangaReader` 内触发刷新/提示）。

### 保持不变的隐私约束
- 无论 Phase 4 选择哪种集成方式，漫画文件索引、路径与内容均保持 **默认 `localOnly`，不上传至公开云端索引**。
- `MangaReader` 现有的阅读进度、标签、集合元数据继续由其自身管理，MediaSync 不代写业务数据库。
