# OpenAtlas 服务器部署指南

本目录提供 Linux 服务器部署所需的配置文件与脚本，适用于 Docker Compose 部署与裸机 systemd 部署。

| 文件 | 用途 |
|---|---|
| `Dockerfile.runtime` | 基于 `alpine:3.21` 与预编译二进制的运行时镜像，非 root 运行（uid 10001） |
| `Dockerfile` | 源码构建用多阶段 Dockerfile（`golang:1.26-alpine` → Alpine 运行时） |
| `docker-compose.yml` | `openatlas` 应用服务 + `caddy` 反向代理 + 命名数据卷 |
| `Caddyfile` | Caddy 反向代理配置，自动管理 HTTPS 证书 |
| `.env.example` | 环境变量模板 |
| `setup.sh` | 裸机 Linux 初始化脚本（系统用户、数据目录、管理员口令、systemd 单元） |
| `openatlas.service` | systemd 单元模板 |

> 环境要求：Docker Engine 24+ 与 Docker Compose v2；或支持 systemd 的 Linux amd64 主机与 Nginx/Caddy。服务器需能访问 `api.github.com:443` 与基础镜像源。使用公网域名时需将域名解析到服务器并放行 80/443 端口。

## 一、Docker Compose 部署（推荐）

以下命令均在包含 `deploy/` 的目录中执行。

### 1. 准备配置

```bash
cp deploy/.env.example deploy/.env
```

编辑 `deploy/.env`：

```dotenv
OPENATLAS_DOMAIN=atlas.example.com
OPENATLAS_ALLOWED_HOSTS=atlas.example.com
GITHUB_TOKEN=
OPENATLAS_REFRESH_HOURS=12
OPENATLAS_TOTAL_BUDGET_MB=1024
OPENATLAS_DB_SOFT_LIMIT_MB=700
```

- `OPENATLAS_DOMAIN` 应与 `OPENATLAS_ALLOWED_HOSTS` 一致；Host 白名单支持 `*.example.com`。
- 服务器模式下 loopback 与 IP 字面量始终允许，其他域名必须命中白名单，否则返回 `403 forbidden_host`。
- 仅本机评估时可将两者设为 `localhost`，此时 Caddy 使用内部 CA 自签证书。
- `GITHUB_TOKEN` 为可选项，仅从环境变量读取，不写入数据库或日志。

### 2. 构建镜像

```bash
docker compose -f deploy/docker-compose.yml --env-file deploy/.env build
```

使用预编译二进制时，`deploy/Dockerfile` 为 `Dockerfile.runtime` 的副本，仅需基础镜像 `alpine:3.21`；从源码构建时使用 `golang:1.26-alpine` 构建阶段，需要访问 Go 模块源，`web/dist` 已包含在仓库中，无需 Node.js。

### 3. 初始化管理员口令

```bash
# 交互输入口令（不回显）
docker compose -f deploy/docker-compose.yml --env-file deploy/.env run --rm \
  --entrypoint /usr/local/bin/openatlas openatlas passwd --data-dir /data

# 非交互初始化
docker compose -f deploy/docker-compose.yml --env-file deploy/.env run --rm \
  -e OPENATLAS_PASSWORD='请替换为至少12字符的口令' \
  --entrypoint /usr/local/bin/openatlas openatlas passwd --data-dir /data
```

口令至少 12 个字符，以 Argon2id 哈希写入数据卷 `/data/auth.json`（权限 0600）。忘记口令时可重新执行上述命令覆盖 `auth.json`，已有会话将失效。

### 4. 启动与检查

```bash
docker compose -f deploy/docker-compose.yml --env-file deploy/.env up -d
docker compose -f deploy/docker-compose.yml --env-file deploy/.env ps
docker compose -f deploy/docker-compose.yml --env-file deploy/.env logs -f openatlas
curl -fsS http://127.0.0.1/api/health || curl -kfsS https://localhost/api/health
```

浏览器访问 `https://<OPENATLAS_DOMAIN>`，使用用户名 `admin` 与设置的口令登录。

> 端口边界：`openatlas` 仅监听 Compose 内部网络 `openatlas:8080`，不映射宿主端口；只有 `caddy` 发布 80/443。不要为 `openatlas` 添加 `ports:` 直接暴露公网，也不要绕过 Caddy 以明文 HTTP 访问。Compose 已设置 `OPENATLAS_TRUST_PROXY=1`、`OPENATLAS_COOKIE_SECURE=true`、`cap_drop: ALL`、`no-new-privileges`、`mem_limit: 1g`、`pids_limit: 128`，并以非 root 用户运行。

### 5. 日常维护

```bash
# 查看状态与日志
docker compose -f deploy/docker-compose.yml --env-file deploy/.env ps
docker compose -f deploy/docker-compose.yml --env-file deploy/.env logs --tail=100 openatlas

# 离线维护（建议先停止应用容器）
docker compose -f deploy/docker-compose.yml --env-file deploy/.env stop openatlas
docker compose -f deploy/docker-compose.yml --env-file deploy/.env run --rm \
  --entrypoint /usr/local/bin/openatlas openatlas \
  maint --data-dir /data --prune-sync --trim --vacuum --backup --backup-keep 3 --fts-rebuild --integrity --optimize
docker compose -f deploy/docker-compose.yml --env-file deploy/.env start openatlas

# 查看备份
docker compose -f deploy/docker-compose.yml --env-file deploy/.env exec openatlas ls -lh /data/backups
```

每次同步结束后，OpenAtlas 会自动执行同步记录清理、仓库数量与数据库软上限裁剪、总预算检查、一致性备份及 `PRAGMA optimize`。当数据占用超过预算且无法回收时进入 `storage_blocked` 状态，同步与收藏写入返回 507，恢复空间后自动解除。

### 6. 备份与恢复

- 自动备份位于 `/data/backups/openatlas-YYYYMMDD-HHMMSS.mmm.db`，由 `VACUUM INTO` 生成，最多保留 3 份。
- 手动生成并导出备份：

```bash
docker compose -f deploy/docker-compose.yml --env-file deploy/.env stop openatlas
docker compose -f deploy/docker-compose.yml --env-file deploy/.env run --rm \
  --entrypoint /usr/local/bin/openatlas openatlas \
  maint --data-dir /data --backup --backup-keep 3 --integrity
CID=$(docker compose -f deploy/docker-compose.yml --env-file deploy/.env ps -aq openatlas)
docker cp "$CID":/data/backups ./openatlas-backups
```

- 恢复数据库：

```bash
docker compose -f deploy/docker-compose.yml --env-file deploy/.env stop openatlas
CID=$(docker compose -f deploy/docker-compose.yml --env-file deploy/.env ps -aq openatlas)
docker cp ./openatlas-backups/<backup>.db "$CID":/data/openatlas.db
# 建议删除容器内旧的 openatlas.db-wal 与 openatlas.db-shm
docker compose -f deploy/docker-compose.yml --env-file deploy/.env start openatlas
```

恢复前请保留当前数据库副本；`auth.json` 独立于数据库，恢复数据库不会重置管理员口令。

### 7. 升级

```bash
docker compose -f deploy/docker-compose.yml --env-file deploy/.env stop openatlas
# 替换 deploy/ 文件与镜像版本（或拉取新源码 / 新发布包）
docker compose -f deploy/docker-compose.yml --env-file deploy/.env build
docker compose -f deploy/docker-compose.yml --env-file deploy/.env up -d
```

数据卷 `openatlas_data` 会保留，数据库 schema 会在启动时自动迁移。升级前建议先执行一次备份。

### 8. 卸载

```bash
docker compose -f deploy/docker-compose.yml --env-file deploy/.env down       # 保留数据卷
docker compose -f deploy/docker-compose.yml --env-file deploy/.env down -v    # 同时删除数据卷（不可恢复）
docker rmi openatlas:1.1.0 caddy:2-alpine                                     # 可选
```

## 二、裸机 Linux 部署

适用于使用 systemd 与 Nginx/Caddy 的 Linux amd64 主机。

1. 将 `openatlas` 二进制放置于 `/opt/openatlas/openatlas` 并设置可执行权限：

```bash
sudo install -D -m 755 ./openatlas /opt/openatlas/openatlas
```

2. 运行初始化脚本：

```bash
sudo bash ./deploy/setup.sh /opt/openatlas/openatlas /var/lib/openatlas atlas.example.com
```

脚本会创建 `openatlas` 系统用户与数据目录、初始化管理员口令（如尚未配置）、生成 `/etc/systemd/system/openatlas.service` 并启用服务。服务默认配置：

- `OPENATLAS_LISTEN` / `--listen 127.0.0.1:8080`（仅回环监听）
- `OPENATLAS_ALLOWED_HOSTS=<域名>`
- `OPENATLAS_TRUST_PROXY=1`
- `OPENATLAS_TRUSTED_PROXY_CIDRS=127.0.0.1/32,::1/128`
- `OPENATLAS_COOKIE_SECURE=true`
- `OPENATLAS_TOTAL_BUDGET_MB=1024`、`OPENATLAS_DB_SOFT_LIMIT_MB=700`

3. 配置 Nginx 反向代理（示例）：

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

或使用 Caddy：

```caddyfile
atlas.example.com {
    encode zstd gzip
    reverse_proxy 127.0.0.1:8080
}
```

4. 启动服务并确认仅监听回环地址：

```bash
sudo systemctl daemon-reload
sudo systemctl enable --now openatlas
sudo systemctl status openatlas
ss -ltnp | grep 8080   # 应仅显示 127.0.0.1:8080
```

5. 日志：`journalctl -u openatlas -f` 与 `/var/lib/openatlas/logs/openatlas.log*`（5 MB × 3 轮转）。journald 与 Nginx/Caddy 日志不计入应用数据预算，请按主机容量配置轮转。
6. 可选环境变量文件：`/etc/openatlas/openatlas.env`（权限 0600），例如设置 `GITHUB_TOKEN`、`OPENATLAS_REFRESH_HOURS`，并在 systemd 单元中启用 `EnvironmentFile`。
7. 升级与回滚：停止服务，替换二进制后重启；schema 自动迁移。回滚时恢复旧二进制及升级前的数据库备份。

卸载：

```bash
sudo systemctl disable --now openatlas
sudo rm -f /etc/systemd/system/openatlas.service
sudo systemctl daemon-reload
sudo rm -rf /opt/openatlas /var/lib/openatlas /etc/openatlas
sudo userdel openatlas
```

## 三、安全说明

- 服务器模式必须部署在 HTTPS 反向代理之后；`OPENATLAS_COOKIE_SECURE=true` 默认开启，纯 HTTP 登录无法保持会话。
- `OPENATLAS_TRUST_PROXY=1` 只应在可信代理之后启用，并通过 `OPENATLAS_TRUSTED_PROXY_CIDRS` 限制可注入代理头的源地址。
- `auth.json` 仅保存管理员用户名与 Argon2id 哈希，建议单独安全备份；数据库备份不包含 `auth.json`。
- 应用容器以非 root 用户运行，移除全部 Linux capabilities，并限制内存与进程数；数据目录使用单实例锁，避免服务与离线维护并发写入。
- 更多安全设计见 [docs/security-model.md](../docs/security-model.md)。