# OpenAtlas 服务器部署指南（RC3）

本目录提供 Linux 服务器部署文件。**Source 包**包含源码构建用 `deploy/Dockerfile`（多阶段 Go 构建）；**Server 包**自包含，根目录含预编译 `openatlas`，`deploy/Dockerfile` 是运行时 Dockerfile 的副本（`Dockerfile.runtime` 原样保留）。

| 文件 | 用途 |
|---|---|
| `Dockerfile`（Server 包） | 运行时镜像：`FROM alpine:3.21`，COPY 预编译 `openatlas`，非 root uid 10001；基础镜像自带 ca-certificates-bundle 与 BusyBox wget，**无需构建时联网 apk** |
| `Dockerfile`（Source 包） | 多阶段源码构建：`golang:1.26-alpine` 编译静态二进制（`CGO_ENABLED=0`）→ Alpine 运行时 |
| `docker-compose.yml` | `openatlas`（仅内部网络、不映射宿主端口）+ `caddy`（80/443 TLS 反代）+ 命名数据卷；Docker 日志限制 10 MB × 3/容器 |
| `Caddyfile` | Caddy 反向代理（自动 HTTPS；`localhost` 时使用内部自签证书），自动设置 `X-Forwarded-Proto`/`X-Forwarded-For` |
| `.env.example` | 环境变量模板（域名、Host 白名单、GitHub Token、刷新间隔、1 GiB 总预算/700 MiB 软上限、时区） |
| `setup.sh` | 裸机 Linux 引导脚本：系统用户、数据目录、`auth.json`、systemd 单元（启用可信代理边界与 Cookie Secure） |
| `openatlas.service` | systemd 单元示例（与 setup.sh 生成的单元一致，含 `TRUST_PROXY=1`、`TRUSTED_PROXY_CIDRS=127.0.0.1/32,::1/128`） |

> 目标环境：Docker Engine 24+、Docker Compose v2；域名解析到服务器（公网自动 HTTPS）或仅本机评估用 `localhost`（Caddy 内部自签证书）。需放行 80/443 与 443/udp；服务器需能访问 `api.github.com:443` 与基础镜像源（或配置镜像加速）。**RC2 实测环境**：Ubuntu 22.04 cloud image（QEMU TCG 虚拟化 guest，真实 systemd PID1），Docker 29.1.3 / Compose 2.40.3、nginx 1.18、Caddy 2；因测试网络 HTTPS 被网关 MITM，guest 信任了网关 CA、Docker 构建阶段使用注入该测试 CA 的本地 Go 镜像，产品 Dockerfile 本身不依赖任何私有源或测试 CA。**RC3 实测环境**：Ubuntu 22.04.5 LTS（QEMU guest，2 vCPU / 2 GiB）、Docker 29.10.2（overlayfs / cgroup v2 / systemd）；`openatlas:1.0.0-rc3` 运行时镜像在容器内完成真实匿名 GitHub 80/80 同步（详见第三节与 Review 包 `evidence/linux/`）。

## 一、Docker Compose 部署（推荐）

**以下命令均在包含 `deploy/` 的包根目录执行**（Server ZIP 解压目录或 Source 项目根目录均可；两者布局一致）。

### 1. 准备配置

```bash
cp deploy/.env.example deploy/.env
# 编辑 deploy/.env：
#   OPENATLAS_DOMAIN=atlas.example.com
#   OPENATLAS_ALLOWED_HOSTS=atlas.example.com
#   GITHUB_TOKEN=            # 可选；匿名搜索限速 10 次/分钟
#   OPENATLAS_REFRESH_HOURS=12
#   OPENATLAS_TOTAL_BUDGET_MB=1024   # 1 GiB 应用数据总预算
#   OPENATLAS_DB_SOFT_LIMIT_MB=700
```

`OPENATLAS_DOMAIN` 应与 `OPENATLAS_ALLOWED_HOSTS` 一致；Host 白名单支持 `*.example.com`。服务器模式下 loopback 与 IP 字面量始终允许，非 loopback 域名必须命中白名单，否则 403 `forbidden_host`。仅本机评估可将两者设为 `localhost`（Caddy 内部 CA，自签证书，浏览器需手动信任或被测试客户端跳过校验）。

### 2. 构建镜像

```bash
docker compose -f deploy/docker-compose.yml --env-file deploy/.env build
```

- **Server 包**：使用交付的 Linux amd64 二进制；仅需本地可用的 `alpine:3.21` 基础镜像（或网络可拉取）；无 apk 网络步骤、无 Go/Node 源码需求；镜像 `openatlas:1.0.0-rc3`。
- **Source 包**：多阶段构建，`golang:1.26-alpine` 构建阶段会执行 `go mod download`，需网络/代理访问 Go 模块源；`web/dist` 已内嵌于仓库，无需 Node.js。

### 3. 初始化管理员口令（生成 `/data/auth.json`）

```bash
# 交互（输入两次不回显；TTY 可用时）
docker compose -f deploy/docker-compose.yml --env-file deploy/.env run --rm \
  --entrypoint /usr/local/bin/openatlas openatlas passwd --data-dir /data
# 非交互（例如 CI/无 TTY；注意 shell 历史）
docker compose -f deploy/docker-compose.yml --env-file deploy/.env run --rm \
  -e OPENATLAS_PASSWORD='请替换为至少12字符的口令' \
  --entrypoint /usr/local/bin/openatlas openatlas passwd --data-dir /data
```

- 口令至少 12 字符，以 Argon2id（64 MiB, t=3, p=2）写入卷内 `/data/auth.json`（0600）。
- 忘记口令：重新执行会覆盖 `auth.json`（已有会话需重新登录）。

### 4. 启动与验证

```bash
docker compose -f deploy/docker-compose.yml --env-file deploy/.env up -d
docker compose -f deploy/docker-compose.yml --env-file deploy/.env ps        # openatlas 应显示 (healthy)
docker compose -f deploy/docker-compose.yml --env-file deploy/.env logs -f openatlas
# 宿主健康检查（Caddy 终止 TLS；localhost 自签需 -k）
curl -fsS http://127.0.0.1/api/health || curl -kfsS https://localhost/api/health
docker compose -f deploy/docker-compose.yml --env-file deploy/.env exec openatlas \
  wget -qO- http://127.0.0.1:8080/api/health
```

浏览器打开 `https://<OPENATLAS_DOMAIN>`，用户名 `admin` + 口令登录。

> 端口边界：`openatlas` 服务只在 compose 内部网络 `web` 暴露 8080，**不映射宿主端口**；只有 `caddy` 映射 80/443。Compose 已固定 `OPENATLAS_TRUST_PROXY=1`、`OPENATLAS_COOKIE_SECURE=true`；应用只可能被 compose 私有网络的容器直连，未发布到宿主/公网。不要添加 `ports:` 将 openatlas 暴露公网，也不要绕过 Caddy 用 HTTP 访问（Cookie `Secure` 不会被浏览器发送）。`openatlas` 容器 `cap_drop: ALL`、`no-new-privileges`、`mem_limit: 1g`、`pids_limit: 128`，以 uid 10001 非 root 运行；Docker json-file 日志限制 10 MB × 3。

### 5. 日常运维

```bash
# 状态/日志
docker compose -f deploy/docker-compose.yml --env-file deploy/.env ps
docker compose -f deploy/docker-compose.yml --env-file deploy/.env logs --tail=100 openatlas

# 离线维护（容器内 app 运行时 maint 会因数据目录单实例锁被拒绝；建议先 stop openatlas）
docker compose -f deploy/docker-compose.yml --env-file deploy/.env stop openatlas
docker compose -f deploy/docker-compose.yml --env-file deploy/.env run --rm \
  --entrypoint /usr/local/bin/openatlas openatlas \
  maint --data-dir /data --prune-sync --trim --vacuum --backup --backup-keep 3 --fts-rebuild --integrity --optimize
docker compose -f deploy/docker-compose.yml --env-file deploy/.env start openatlas

# 查看数据卷内备份
docker compose -f deploy/docker-compose.yml --env-file deploy/.env exec openatlas ls -lh /data/backups

# 升级：Server 包替换二进制与 deploy 文件（或 Source 包 git pull），重建镜像，数据卷保留
docker compose -f deploy/docker-compose.yml --env-file deploy/.env build
docker compose -f deploy/docker-compose.yml --env-file deploy/.env up -d
```

自动维护：每次同步结束执行同步记录裁剪（50 条）、25,000 条上限（仅删非收藏）、DB 700 MiB 软上限裁剪+VACUUM、**1 GiB 应用数据总预算检查**（DB+WAL/SHM+备份+日志+其他文件）、预算允许时创建一致性备份（最多 3 份，非无条件）、`PRAGMA optimize`。无法回收空间时进入 `storage_blocked`：同步/收藏写入返回 507，备份跳过，UI 显示明确提示，恢复后自动解除。日志按 5 MB × 3 轮转；Docker 自身日志 10 MB × 3/容器另计。

### 6. 备份与恢复

- 自动备份：`/data/backups/openatlas-YYYYMMDD-HHMMSS.mmm.db`（`VACUUM INTO` 一致性快照，最多 3 份；预算紧张时可能更少，至少保留一份可用旧备份）。
- 手动备份/导出：

```bash
docker compose -f deploy/docker-compose.yml --env-file deploy/.env stop openatlas
docker compose -f deploy/docker-compose.yml --env-file deploy/.env run --rm \
  --entrypoint /usr/local/bin/openatlas openatlas \
  maint --data-dir /data --backup --backup-keep 3 --integrity
CID=$(docker compose -f deploy/docker-compose.yml --env-file deploy/.env ps -aq openatlas)
docker cp "$CID":/data/backups ./openatlas-backups
```

- 恢复：

```bash
docker compose -f deploy/docker-compose.yml --env-file deploy/.env stop openatlas
CID=$(docker compose -f deploy/docker-compose.yml --env-file deploy/.env ps -aq openatlas)
docker cp ./openatlas-backups/<backup>.db "$CID":/data/openatlas.db
# 如备份时存在 WAL/SHM，建议删除卷内旧 -wal/-shm 再启动
docker compose -f deploy/docker-compose.yml --env-file deploy/.env start openatlas
```

恢复前先保留当前 `/data/openatlas.db` 副本；`auth.json` 独立于数据库，恢复数据库不会重置口令。RC3 已在 Windows 本地模式完成破坏数据库检测（`maint --integrity` 报 `file is not a database (26)` rc=1）→ 备份覆盖 → 离线完整性 ok → 启动版本 `1.0.0-rc3`、收藏/计数保留、维护 ok；RC2 曾在 Linux 裸机完成恢复验证（收藏保留、计数一致、`integrity=ok`），Docker 卷恢复步骤相同（恢复时停 app 容器）。

### 7. 卸载

```bash
docker compose -f deploy/docker-compose.yml --env-file deploy/.env down    # 保留数据卷
docker compose -f deploy/docker-compose.yml --env-file deploy/.env down -v # 同时删除数据卷（不可恢复）
docker rmi openatlas:1.0.0-rc3 caddy:2-alpine                            # 可选
```

## 二、裸机 Linux 部署（二进制 + systemd + Nginx/Caddy TLS）

适用于不便使用 Docker 的服务器。需要 Linux amd64、systemd、Nginx 或 Caddy 提供 TLS 终止。

1. 将 Server 包 `openatlas` 放到 `/opt/openatlas/openatlas` 并 `chmod 755`。
2. **推荐一键引导**：
   ```bash
   sudo bash ./deploy/setup.sh /opt/openatlas/openatlas /var/lib/openatlas atlas.example.com
   ```
   脚本会：创建 `openatlas` 系统用户；创建数据目录（0700/750）；在缺少 `auth.json` 时交互设置管理员口令（Argon2id，0600）；写入 `/etc/systemd/system/openatlas.service`（`User=openatlas`、`ProtectSystem=strict`、`NoNewPrivileges=true`、`PrivateTmp=true`、`ReadWritePaths=<数据目录>`、`UMask=0077`），并设置：
   - `ExecStart=... serve --data-dir <DIR> --listen 127.0.0.1:8080`（**仅回环监听**）
   - `OPENATLAS_ALLOWED_HOSTS=<DOMAIN>`
   - `OPENATLAS_TRUST_PROXY=1`
   - `OPENATLAS_TRUSTED_PROXY_CIDRS=127.0.0.1/32,::1/128`（仅本机反代可注入代理头）
   - `OPENATLAS_COOKIE_SECURE=true`
   - `OPENATLAS_TOTAL_BUDGET_MB=1024`、`OPENATLAS_DB_SOFT_LIMIT_MB=700`
   然后 `systemctl daemon-reload && systemctl enable --now openatlas`。
3. 若手工安装，复制 `deploy/openatlas.service` 并修改域名/路径，或使用 `openatlas passwd` 生成 `auth.json`。`OPENATLAS_PASSWORD` 可用于非交互初始化。
4. 配置 Nginx TLS 反代（实测示例）：
   ```nginx
   server {
       listen 443 ssl;
       server_name atlas.example.com;
       ssl_certificate     /etc/nginx/ssl/atlas.example.com.crt;
       ssl_certificate_key /etc/nginx/ssl/atlas.example.com.key;
       location / {
           proxy_pass http://127.0.0.1:8080;
           proxy_http_version 1.1;
           proxy_set_header Host $host;
           proxy_set_header X-Real-IP $remote_addr;
           proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
           proxy_set_header X-Forwarded-Proto https;
       }
   }
   ```
   或 Caddy：
   ```caddyfile
   atlas.example.com {
       encode zstd gzip
       reverse_proxy 127.0.0.1:8080
   }
   ```
   Caddy 会自动设置 `X-Forwarded-Proto`/`X-Forwarded-For`。**禁止将 8080 直接暴露公网**；若确需改变反代地址，同步修改 `OPENATLAS_TRUSTED_PROXY_CIDRS`。
5. 访问 `https://atlas.example.com` 登录；验证仅监听回环：`ss -ltnp | grep 8080` 应只显示 `127.0.0.1:8080`。
6. 日志：`journalctl -u openatlas -f` 与 `/var/lib/openatlas/logs/openatlas.log*`（5 MB × 3）。journald 与 Nginx/Caddy 访问日志不在应用 1 GiB 预算内，请按主机容量配置轮转（如 `SystemMaxUse`、logrotate）。
7. 可选环境变量文件：`/etc/openatlas/openatlas.env`（root 所有，0600），如 `GITHUB_TOKEN=...`、`OPENATLAS_REFRESH_HOURS=12`；在单元中取消 `EnvironmentFile` 注释。
8. 升级/回滚：停服务 → 替换二进制/恢复旧二进制 → 启动；schema 迁移自动完成（RC3 自动迁移至 schema v3 并建索引/ANALYZE），RC2→RC3 与 RC1→RC3 升级均已在 Windows 本地模式验证收藏保留与计数保留。卸载：`systemctl disable --now openatlas && rm /etc/systemd/system/openatlas.service && systemctl daemon-reload && rm -rf /opt/openatlas /var/lib/openatlas /etc/openatlas`（不可恢复）。

## 三、安全与验证状态

- 服务器模式仅在 HTTPS 后使用；`OPENATLAS_COOKIE_SECURE=true` 默认开启，纯 HTTP 登录会失败（预期）。
- `OPENATLAS_TRUST_PROXY=1` 必须配合可信反代边界：`setup.sh` 仅信任 loopback；Compose 应用端口不发布，仅在私有 compose 网络；自定义反代请设置 `OPENATLAS_TRUSTED_PROXY_CIDRS`。
- 镜像/进程非 root、`cap_drop: ALL`、`no-new-privileges`、内存 1 GB、pids 128；应用数据目录单实例锁防止 server 与 maint 并发写；本地/服务器均限制 Host、Origin、CSRF、登录频率与 Argon2 并发。
- 备份包含收藏/项目数据，不含 `auth.json`；测试证据与包内不含真实密码/Cookie/CSRF/Token。
- **RC3 实测（Ubuntu 22.04.5 LTS QEMU guest，Docker 29.10.2 / overlayfs / cgroup v2）**：
  - 镜像 `openatlas:1.0.0-rc3`（ID `f38c63953d23…`，`Config.User=openatlas:openatlas`，`CapDrop=ALL`，`no-new-privileges`，内存 1 GiB，pids 128，json-file 日志 10 MB × 3，仅绑定 guest `127.0.0.1:18080→8080`）运行容器 `openatlas-rc3-sync`。
  - 容器内真实匿名 GitHub 同步：`POST /api/sync` 202 → `status=success`、80/80 查询、`queries_failed=0`、requests 87、seen/upserted 7300、new 2、2026-12-26T13:24:06Z → 13:35:05Z（约 659 s）；自动维护 `status=ok`、`blocked=false`、`repos_remaining=5605`、`favorites=1`、`fts_stale=0`、生成备份 `/data/backups/openatlas-20261226-133458.769.db`，数据目录总占用 57.55 MB→62.09 MB（预算 1 GiB，DB 软上限 700 MiB），容器健康检查 healthy。
  - 同步期间可用性：15 轮每 4 s 探针（覆盖同步 `queries_done` 0→5 阶段）搜索/分类浏览/默认浏览/详情/收藏列表全部 HTTP 200；搜索延迟 109.9–164.0 ms，默认浏览最大 47.5 ms，详情最大 44.6 ms；第 3 轮退出（204，会话/接口 401）并重登成功（200）；第 5 轮同步中收藏写入 200（37.3 ms）且 meta/收藏列表一致；同步中搜索 total、分类/默认浏览 total 随新入库数据实时变化（如默认 5315→5316）。
  - TLS 校验：未关闭证书验证（Go 默认校验 + 基础镜像 CA）。QEMU 测试网络经环境出网网关 TLS 拦截，容器以只读文件挂载环境网关 CA bundle 到系统信任路径后通过；不挂载该 CA 时容器内 `wget` 访问 GitHub 报 `certificate verify failed`（证明未跳过校验）；guest 自身 `curl` `ssl_verify_result=0`。产品 Dockerfile/Compose 不包含任何测试 CA 或私有源配置。证据见 Review 包 `evidence/linux/`。
  - **待验证**：公网真实域名 ACME/Let's Encrypt 自动签发（无公网域名）；正常网络主机（不注入环境网关 CA）上的 Docker 容器真实同步（预期直接使用公共 CA 即可，需在真实服务器复验）；真实物理 Linux 性能。
- **RC2 历史实测（Ubuntu 22.04 QEMU guest，systemd PID1，沿用为历史证据，RC3 未重复完整反代套件）**：
  - 裸机 `setup.sh` + systemd + nginx 自签 TLS：仅 `127.0.0.1:8080` 监听、systemd active、登录/收藏/退出/错误 Host 403、重启收藏保留、数据目录权限符合；证据在 RC2 Review 包。
  - Docker Compose（Server 包自包含构建）+ Caddy 内部 CA TLS（localhost）：镜像 `openatlas:1.0.0-rc2` 构建、healthy、非 root、cap_drop ALL、数据卷持久；RC3 已重建 `openatlas:1.0.0-rc3` 镜像并完成真实同步，未再重复 Caddy 反代套件。
  - Source 包多阶段构建：在 guest 使用注入测试网关 CA 的本地 `golang:1.26-alpine` 基础镜像完成（产品 Dockerfile 保持标准公共基础镜像）；证据在 RC2 Review 包。
- **其它未验证项**：商业代码签名（未购买证书）；公开发布/GA（未授权）。详见 Review 包与 `docs/14_已知问题与后续优化清单.md`。