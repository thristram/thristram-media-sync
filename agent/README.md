# MediaSync NAS Index Agent（Go）

轻量、只读、零 CGO 依赖的 NAS 文件索引程序，支持同时打包为 **`linux/arm64`**（Seattle UGREEN DH4300 Plus）和 **`linux/amd64`**（Atlanta TrueNAS SCALE 25.10.10 - Goldeye）双架构 Docker 镜像。

---

## 1. 功能与 CLI 命令速查

| 命令 | 说明 |
|---|---|
| `watch --config /config/config.yaml` | 常驻模式（默认）：启动先做一次增量扫描，随后监听文件变化并按 cron（默认每日 04:00）全量对账 |
| `scan --config /config/config.yaml [--profile <id>]` | 执行一次增量扫描（命中缓存不重读文件），完整完成后导出快照 |
| `verify --config /config/config.yaml [--profile <id>]` | 绕过缓存，全量重新读取计算 BLAKE3-256 并更新快照 |
| `export --config /config/config.yaml [--profile <id>]` | 基于最近一次 `COMPLETE` 扫描重新导出 `{scanId}.db.zst` 与 `latest.json` |
| `status --config /config/config.yaml [--profile <id>] [--json]` | 查看扫描状态、文件数量、总大小、最新快照信息及 **SMB 危险字符告警** |

**退出码**：`0` 成功 · `2` 配置错误 · `3` 部分扫描（保留旧快照） · `4` I/O 或数据库错误。

---

## 2. 配置 GitHub Actions 自动构建并推送 Docker 镜像（GHCR）

仓库已内置 [`.github/workflows/agent-docker.yml`](../.github/workflows/agent-docker.yml)，推送代码或打标签后会自动跑单元测试并构建推送 `linux/amd64` + `linux/arm64` 多架构镜像到 **GitHub Container Registry（GHCR）**：

镜像地址固定为（注意用户名必须全小写）：
```text
ghcr.io/<your-github-username>/mediasync-agent:latest
```

### 第 1 步：初始化并推送仓库到 GitHub
如果当前目录还不是 Git 仓库，在仓库根目录执行：

```bash
git init -b main
git add .
git commit -m "feat: add MediaSync v1.2 docs and Phase 1 Go NAS Agent"
git remote add origin https://github.com/<your-github-username>/<repo-name>.git
git push -u origin main
```

### 第 2 步：开启 GitHub Actions 写入 Package 权限
打开你的 GitHub 仓库页面：
1. 进入 **Settings → Actions → General**；
2. 拉到最下方 **Workflow permissions**；
3. 选择 **Read and write permissions**，点击 **Save**。

### 第 3 步：触发构建
以下任意方式都会自动运行：
- 推送 `main` 分支且改动了 `agent/` 或 workflow 文件（自动打 `:latest` 与 `:sha-xxxx` 标签）；
- 推送版本标签：`git tag agent-v0.1.0 && git push origin agent-v0.1.0`（同时打 `:0.1.0` 标签）；
- 在仓库 **Actions** 页面选择 **Build and Push Agent Docker Image → Run workflow** 手动触发。

构建完成后，在 GitHub 仓库右侧 **Packages** 即可看到 `mediasync-agent`。

### 第 4 步：设置镜像可见性（决定 NAS 拉取要不要登录）
进入 **Packages → mediasync-agent → Package settings**：
- **方式 A（最省心）：设为 Public**  
  镜像本身不含任何私人配置或密钥，设为 Public 后两台 NAS 无需登录即可直接 `docker pull`。
- **方式 B（保持 Private）：创建只读 PAT 登录 `ghcr.io`**  
  1. 在 GitHub 打开 **Settings → Developer settings → Personal access tokens → Tokens (classic)**；
  2. 生成一个只勾选 **`read:packages`** 权限的 Token；
  3. 在两台 NAS 的 SSH 终端执行：
     ```bash
     echo "<YOUR_PAT>" | docker login ghcr.io -u <your-github-username> --password-stdin
     ```

---

## 3. 生成配置文件里的 UUID（两台 NAS 共用一次）

在 Mac 终端执行 5 次 `uuidgen`：
- 1 个 **Seattle `deviceId`**
- 1 个 **Atlanta `deviceId`**
- 1 个 **共享的 Anime `profileId`**（**两台 NAS 必须填同一个！**）
- 1 个 **Seattle `rootId`**（防止挂错盘）
- 1 个 **Atlanta `rootId`**（必须与 Seattle 不同）

> 注意：务必将媒体目录挂载为 **`:ro`（只读）**，`stateDir` 和 `exportDir` 必须位于媒体目录之外。

---

## 4. 部署到 Seattle NAS（UGREEN DH4300 Plus · UGOS Pro · `linux/arm64`）

模板文件位于 [`deploy/seattle-ugreen/`](deploy/seattle-ugreen/)：

1. 在绿联共享文件夹下创建：
   - `/volume1/docker/mediasync/`（放 `docker-compose.yml`、`config.yaml` 和 `state/`）
   - `/volume1/mediasync-export/`（放导出的 `.db.zst` 和 `latest.json`，建议开 SMB 只读共享供 Phase 2 Mac App 读取）
2. 复制 [`deploy/seattle-ugreen/config.yaml.example`](deploy/seattle-ugreen/config.yaml.example) 为 `config.yaml`，填入 UUID；确保 `side: "SEA"`。
3. 复制 [`deploy/seattle-ugreen/docker-compose.yml`](deploy/seattle-ugreen/docker-compose.yml)，将 `<your-github-username>` 改为全小写 GitHub 用户名，按实际目录和对媒体有只读权限的 `UID:GID` 修改（可通过 SSH 执行 `id` 或 `ls -ln` 查看）。
4. 在 UGOS Pro 打开 **Docker → 项目 → 创建**，粘贴 Compose 内容并启动；或者 SSH 进入目录执行：
   ```bash
   cd /volume1/docker/mediasync
   docker compose pull
   docker compose up -d
   ```
5. 查看首扫日志：
   ```bash
   docker logs -f mediasync-agent
   ```

---

## 5. 部署到 Atlanta NAS（TrueNAS SCALE 25.10.10 - Goldeye · `linux/amd64`）

模板文件位于 [`deploy/atlanta-truenas/`](deploy/atlanta-truenas/)。由于你的 Atlanta 是 **NVMe + 4×12TB 机械盘 ZFS 池 + AMD Ryzen 5 4600G**：

1. **推荐 Dataset 规划**：
   - **NVMe 池**：`/mnt/<nvme-pool>/apps/mediasync/state`（放 `agent.db` 缓存库，避免与机械盘扫盘抢 I/O）和 `config.yaml`
   - **HDD 池（导出区）**：`/mnt/<tank-pool>/mediasync-export`（独立 Dataset，开启 SMB 供 Mac 读取）
   - **HDD 池（媒体库）**：`/mnt/<tank-pool>/Anime`（只读挂载 `:ro`）
2. 复制 [`deploy/atlanta-truenas/config.yaml.example`](deploy/atlanta-truenas/config.yaml.example) 为 `config.yaml`：
   - `side` 填 `"ATL"`
   - `profileId` **必须与 Seattle 完全一致**
   - `deviceId` 和 `rootId` 使用 Atlanta 独立生成的 UUID
3. **部署方式（二选一）**：
   - **Web UI 方式**：TrueNAS SCALE 打开 **Apps → Discover Apps → 右上角 `⋮` → Install via YAML**，粘贴 [`deploy/atlanta-truenas/docker-compose.yml`](deploy/atlanta-truenas/docker-compose.yml) 修改路径和用户名后启动；
   - **SSH 方式**：在 `/mnt/<nvme-pool>/apps/mediasync/` 放置 `docker-compose.yml` 与 `config.yaml`，执行：
     ```bash
     docker compose pull && docker compose up -d
     ```
4. 确认 `docker logs -f mediasync-agent` 已开始扫描。首扫 20 TB 时可保持默认 `workers: 1`（保护机械盘顺序吞吐）；Ryzen 5 4600G 的 BLAKE3 算力远超机械盘带宽，中断重启也会自动续扫。

---

## 6. 常用运维命令

```bash
# 查看扫描进度、最新快照与 SMB 危险字符告警
docker exec mediasync-agent mediasync-agent status --config /config/config.yaml

# 导出 JSON 格式状态（方便脚本查看）
docker exec mediasync-agent mediasync-agent status --config /config/config.yaml --json

# 手动触发一次增量扫描
docker exec mediasync-agent mediasync-agent scan --config /config/config.yaml

# 绕过缓存做一次全量 BLAKE3 校验（verify）
docker exec mediasync-agent mediasync-agent verify --config /config/config.yaml

# 升级到 GitHub Actions 新构建的镜像
docker compose pull && docker compose up -d
```

> **关于导出快照**：首次 `COMPLETE` 扫描完成后，导出目录下会生成 `<profileId>/<scanId>.db.zst` 和 `<profileId>/latest.json`。Mac 通过 SMB 可直接读取，Phase 3 云端上线后也直接复用同一份文件上传到 R2。
