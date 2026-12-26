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

## 3. 生成配置文件里的 UUID & 多 Profile（如 Anime + Manga）配置

### 3.1 UUID 规则
在 Mac 终端执行 `uuidgen`：
- 每台 NAS 一个独立的 **`deviceId`**（SEA 一个、ATL 一个）；
- 每个媒体库（Profile）一个**两地共享的 `profileId`**（例如 Anime 两端填同一个，Manga 两端填另一个）；
- 每台 NAS 的每个媒体库各自一个独立的 **`rootId`**（用于防止挂错盘）。

### 3.2 一个容器扫描多个 Profile
无需部署多个容器：在 `docker-compose.yml` 里多挂载一行 `:ro` 目录，再在 `config.yaml` 的 `profiles:` 列表里多加一条即可。

| 字段 | Anime (SEA) | Anime (ATL) | Manga (SEA) | Manga (ATL) |
|---|---|---|---|---|
| `profileId` | **UUID-Anime** | **UUID-Anime（同左）** | **UUID-Manga** | **UUID-Manga（同左）** |
| `rootId` | UUID-1（独立） | UUID-2（独立） | UUID-3（独立） | UUID-4（独立） |
| `mediaRoot` | `/media/anime` | `/media/anime` | `/media/manga` | `/media/manga` |

- `watch` 启动时会依次扫描所有 Profile；之后哪个目录变动，就只触发对应 Profile 增量重扫。
- 导出快照自动按 `/export/<profileId>/` 分开存放（`latest.json` + `<scanId>.db.zst`），互不干扰。
- 手动只扫某一个 Profile 时加上 `--profile <profileId>`。
- > 注意：同一台 NAS 上不同 Profile 的 `mediaRoot` **不能互相嵌套**，`stateDir` 和 `exportDir` 必须位于所有媒体目录之外，媒体目录务必挂载为 **`:ro`（只读）**。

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

模板文件位于 [`deploy/atlanta-truenas/`](deploy/atlanta-truenas/)。已确认硬件：AMD Ryzen 5 4600G（6C12T AVX2）、16 GB 内存、2.5GbE、4×12TB RAIDZ1 池（`Atlanta`）+ 2×250GB WD_BLACK SN770 NVMe（`boot-pool` 与 L2ARC cache）。

### 5.1 存储与 Dataset 规划
- **系统盘限制**：TrueNAS 的 `boot-pool` 不能装 Apps 或存放容器数据，因此直接把 Apps Pool 选在 **`Atlanta`** 池即可（Agent 每 32 个文件批量提交一次 SQLite 事务，放在 HDD 池上几乎不争抢机械盘顺序读带宽）。
- *可选*：若以后想利用第二块 250GB NVMe，可在 WebUI **Storage → Manage Devices** 中安全移除 `Atlanta` 池下的 `cache`（L2ARC 只读缓存，移除不丢数据），用该盘新建独立 `nvme` 池作为 Apps Pool。
- **推荐目录结构**（避免池根目录堆满容器目录）：
  ```text
  Atlanta/
  ├── Movies/                  # 原有媒体库（只读挂载 :ro）
  └── apps/                    # 总收纳 Dataset
      └── mediasync/           # 本容器专属 Dataset
          ├── config.yaml      # 配置文件（必须先创建文件！）
          ├── state/           # 普通 Folder（agent.db 与缓存）
          └── export/          # 普通 Folder（仅对此目录开只读 SMB 共享供 Mac 读取）
  ```

### 5.2 准备文件与权限（两个常见避坑点）
1. **必须先创建 `config.yaml` 文件**：Docker 挂载单个文件时，如果宿主机不存在该文件，会自动把它建成空文件夹导致启动报错。
   ```bash
   mkdir -p /mnt/Atlanta/apps/mediasync/state /mnt/Atlanta/apps/mediasync/export
   nano /mnt/Atlanta/apps/mediasync/config.yaml   # 参考 deploy/atlanta-truenas/config.yaml.example
   sudo chown -R 568:568 /mnt/Atlanta/apps/mediasync
   ```
2. **如果 `sudo chown` 仍报 `Operation not permitted`**：说明该 Dataset 开启了 NFSv4 Restricted ACL（SMB Preset 默认开启）。请在 WebUI 打开 **Datasets → `Atlanta/apps/mediasync` → Permissions → Edit**，将 Owner 和 Owner Group 都改为 `apps`（`568`），勾选 **Apply permissions recursively** 后保存。同时确认媒体目录 `/mnt/Atlanta/Movies` 对该 UID/GID 具备只读权限。

### 5.3 使用 WebUI Install via YAML 部署
1. 打开 TrueNAS SCALE WebUI → **Apps**（首次使用先点 **Configuration → Choose Pool** 选定池子）；
2. 点击 **Discover Apps** → 右上角 **Custom App** 旁 **`⋮` → Install via YAML**；
3. **Application Name** 填 `mediasync-agent`；
4. 粘贴 [`deploy/atlanta-truenas/docker-compose.yml`](deploy/atlanta-truenas/docker-compose.yml)（替换 `<your-github-username>` 与实际挂载路径）并点击 **Save**。
5. 部署完成后，在 Apps 页面选中 `mediasync-agent`，可直接点右侧 **Logs** 看实时日志，或点 **Shell (`>_`)** 运行 `mediasync-agent status --config /config/config.yaml`。

---

## 6. 20 TB 首扫前的 1 分钟 Smoke Test（强烈推荐）

在启动常驻 `watch` 扫整个媒体库前，先用独立的 `/tmp/ms-smoke` 挑**一季真实番剧（约 10–25 GB）**做一次只读冒烟测试，验证镜像架构、权限、实际读取速度和导出格式：

```bash
mkdir -p /tmp/ms-smoke/state /tmp/ms-smoke/export
chmod 777 /tmp/ms-smoke/state /tmp/ms-smoke/export

cat > /tmp/ms-smoke/config.yaml <<'EOF'
deviceId: "11111111-1111-4111-8111-000000000001"
stateDir: "/state"
exportDir: "/export"
workers: 1
stabilityWaitSeconds: 10
keepExports: 3
profiles:
  - profileId: "22222222-2222-4222-8222-000000000001"
    name: "SmokeTest"
    side: "ATL"
    rootId: "33333333-3333-4333-8333-000000000001"
    mediaRoot: "/media/sample"
    epoch: 1
    cloudPolicy: "localOnly"
EOF

# 第 1 次扫描（替换用户名、UID:GID 和某一部番的真实路径）
docker run --rm --user 568:568 -e TZ=America/New_York \
  -v /tmp/ms-smoke/config.yaml:/config/config.yaml:ro \
  -v /tmp/ms-smoke/state:/state \
  -v /tmp/ms-smoke/export:/export \
  -v "/mnt/Atlanta/Movies/<某一部番>:/media/sample:ro" \
  ghcr.io/<your-github-username>/mediasync-agent:latest \
  scan --config /config/config.yaml

# 第 2 次扫描：应看到 hashed=0、瞬间完成（验证增量缓存命中）
# 查看汇总与 SMB 危险字符告警
docker run --rm --user 568:568 \
  -v /tmp/ms-smoke/config.yaml:/config/config.yaml:ro \
  -v /tmp/ms-smoke/state:/state \
  -v /tmp/ms-smoke/export:/export \
  ghcr.io/<your-github-username>/mediasync-agent:latest \
  status --config /config/config.yaml

# 确认无误后清理临时目录，再启动正式 docker-compose.yml
rm -rf /tmp/ms-smoke
```

> 不要用正式 `/state` 目录去挂载子目录做测试，否则缓存里的相对路径会缺少上层前缀。

---

## 7. 常用运维命令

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
