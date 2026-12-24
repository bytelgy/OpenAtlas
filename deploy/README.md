# OpenAtlas 服务器部署指南

本目录提供 Linux 服务器部署所需的全部文件：

| 文件 | 用途 |
|---|---|
| `Dockerfile` | 多阶段构建：Go 1.26 编译静态二进制（`CGO_ENABLED=0`）→ Alpine 非 root 运行 |
| `docker-compose.yml` | `openatlas`（仅内部网络、不映射宿主端口）+ `caddy`（80/443 TLS 反代）+ 数据卷 |
| `Caddyfile` | Caddy 反向代理配置（自动 HTTPS，转发 `X-Forwarded-Proto` / `X-Forwarded-For`） |
| `.env.example` | 环境变量模板（域名、Host 白名单、GitHub Token、刷新间隔、时区） |
| `setup.sh` | 裸机 Linux 可选引导脚本（创建用户/数据目录/admin 口令/systemd 单元） |
| `openatlas.service` | systemd 单元示例 |

> 目标环境要求：Docker Engine 24+、Docker Compose v2；一个解析到服务器的域名（自动 HTTPS）或仅本机评估用 `localhost`（Caddy 内部自签证书）；必要时放行 80/443 与 443/udp。中国大陆服务器请确保能访问 `github.com` / `api.github.com` 与基础镜像源，或为 Docker 配置镜像加速。

## 一、Docker Compose 部署（推荐）

以下命令均在**项目根目录**（包含 `go.mod`、`deploy/` 的目录）执行。

### 1. 准备配置

```bash
cp deploy/.env.example deploy/.env
# 编辑 deploy/.env：
#   OPENATLAS_DOMAIN=atlas.example.com
#   OPENATLAS_ALLOWED_HOSTS=atlas.example.com
#   GITHUB_TOKEN=            # 可选；不填则匿名限速 10 次/分钟
#   OPENATLAS_REFRESH_HOURS=12
```

`OPENATLAS_DOMAIN` 必须与 `OPENATLAS_ALLOWED_HOSTS` 一致；Host 白名单支持 `*.example.com` 通配子域。直接 IP 访问时把两者设为该 IP（loopback 与 IP 字面量在服务器模式始终允许，但域名访问必须命中白名单，否则返回 `403 forbidden_host`）。

### 2. 构建镜像

```bash
docker compose -f deploy/docker-compose.yml --env-file deploy/.env build
```

镜像构建使用 `golang:1.26-alpine` 构建阶段与 `alpine:3.21` 运行阶段；`web/dist` 已提前构建并由 Go `embed` 打入二进制，因此镜像内无需 Node.js。

### 3. 初始化管理员口令（生成 `auth.json`）

```bash
docker compose -f deploy/docker-compose.yml --env-file deploy/.env run --rm \
  --entrypoint /usr/local/bin/openatlas openatlas passwd --data-dir /data
```

- 交互输入两次口令（至少 12 个字符，输入不回显），以 Argon2id（64 MiB, t=3, p=2）写入数据卷 `/data/auth.json`（容器内权限 0600）。
- 也支持非交互：`... run --rm -e OPENATLAS_PASSWORD='...' --entrypoint /usr/local/bin/openatlas openatlas passwd --data-dir /data`（不会写入 `.env`；注意 shell 历史泄露风险，建议交互输入）。
- 忘记口令：重新执行本步骤会覆盖 `/data/auth.json`（已有会话需重新登录）。

### 4. 启动

```bash
docker compose -f deploy/docker-compose.yml --env-file deploy/.env up -d
docker compose -f deploy/docker-compose.yml --env-file deploy/.env ps
docker compose -f deploy/docker-compose.yml --env-file deploy/.env logs -f openatlas
```

验证：

```bash
curl -fsS http://127.0.0.1/api/health            # 若 80 仅跳转 HTTPS，可直接访问 https://<域名>/api/health
docker compose -f deploy/docker-compose.yml --env-file deploy/.env exec openatlas \
  wget -qO- http://127.0.0.1:8080/api/health
```

浏览器打开 `https://<OPENATLAS_DOMAIN>`，用 `admin` 和刚才设置的口令登录。

> 架构与端口：`openatlas` 服务只在 compose 内部网络 `web` 暴露 8080，**不映射宿主端口**；只有 `caddy` 映射 80/443。`OPENATLAS_TRUST_PROXY=1` 且 `OPENATLAS_COOKIE_SECURE=true` 已在 compose 中固定；不要将 `openatlas` 容器直接暴露公网或绕过 Caddy 以 HTTP 访问（Cookie 将不会被浏览器发送）。

### 5. 日常运维

```bash
# 查看状态
docker compose -f deploy/docker-compose.yml --env-file deploy/.env ps
docker compose -f deploy/docker-compose.yml --env-file deploy/.env logs --tail=100 openatlas

# 手动立即同步（需登录后的 Cookie 与 CSRF；在页面点击「同步」更简单）
# 离线维护：裁剪同步记录/仓库、VACUUM、备份、FTS 校验与优化
docker compose -f deploy/docker-compose.yml --env-file deploy/.env exec openatlas \
  openatlas maint --data-dir /data --prune-sync --trim --vacuum --backup --backup-keep 3 --fts-rebuild --integrity --optimize

# 查看数据卷内的备份
docker compose -f deploy/docker-compose.yml --env-file deploy/.env exec openatlas ls -lh /data/backups

# 升级：替换源码/镜像后重建（数据卷保留）
git pull   # 或在发布目录替换文件
docker compose -f deploy/docker-compose.yml --env-file deploy/.env build
docker compose -f deploy/docker-compose.yml --env-file deploy/.env up -d
```

自动维护：每次同步结束后自动执行 `sync_runs` 裁剪（保留 50 条）、25,000 仓上限裁剪、700 MB 软上限裁剪+VACUUM、`VACUUM INTO` 备份（保留 3 份）、`PRAGMA optimize`；计划任务默认启动 5 秒后及每分钟检查，无成功同步记录时立即同步，成功记录按 `OPENATLAS_REFRESH_HOURS`（默认 12h），失败/部分成功按 `next_retry_at`（默认 30 分钟）重试。日志按 5 MB × 3 份轮转。

### 6. 备份与恢复

- 自动备份位置：数据卷 `/data/backups/openatlas-YYYYMMDD-HHMMSS.mmm.db`（`VACUUM INTO` 生成的一致性快照，最近 3 份）。备份前请确认未在同步中或使用离线 `maint --backup`。
- 手动导出备份到宿主机：

```bash
docker compose -f deploy/docker-compose.yml --env-file deploy/.env exec openatlas \
  openatlas maint --data-dir /data --backup --backup-keep 3 --integrity
CID=$(docker compose -f deploy/docker-compose.yml --env-file deploy/.env ps -q openatlas)
docker cp "$CID":/data/backups ./openatlas-backups
```

- 恢复：

```bash
docker compose -f deploy/docker-compose.yml --env-file deploy/.env stop openatlas
CID=$(docker compose -f deploy/docker-compose.yml --env-file deploy/.env ps -aq openatlas)
docker cp ./openatlas-backups/<backup>.db "$CID":/data/openatlas.db
docker compose -f deploy/docker-compose.yml --env-file deploy/.env start openatlas
```

恢复前建议先保留当前 `/data/openatlas.db` 的副本；`auth.json` 独立于数据库，恢复数据库不会重置口令。

### 7. 卸载

```bash
# 停止并删除容器与网络，保留数据卷
docker compose -f deploy/docker-compose.yml --env-file deploy/.env down
# 同时删除数据卷（不可恢复：数据库、收藏、备份、日志、auth.json 全部清除）
docker compose -f deploy/docker-compose.yml --env-file deploy/.env down -v
# 删除本地镜像（可选）
docker rmi openatlas:1.0.0-rc1 caddy:2-alpine
```

## 二、裸机 Linux 部署（二进制 + systemd + Caddy）

适用于不便使用 Docker 的服务器。需要：Linux amd64、systemd、Caddy 或 Nginx 提供 HTTPS 终止。

1. 将发布包 `OpenAtlas_V1.0_Server.zip` 中的 `openatlas`（或自编译的 `openatlas-linux-amd64`）放到 `/opt/openatlas/openatlas`，赋予可执行权限。
2. 创建系统用户与数据目录：
   ```bash
   sudo useradd --system --home-dir /var/lib/openatlas --shell /usr/sbin/nologin openatlas
   sudo install -d -o openatlas -g openatlas -m 750 /var/lib/openatlas
   ```
3. 设置管理员口令：
   ```bash
   sudo -u openatlas /opt/openatlas/openatlas passwd --data-dir /var/lib/openatlas
   ```
4. 安装 systemd 单元：复制 `deploy/openatlas.service` 到 `/etc/systemd/system/openatlas.service`，修改 `ExecStart`、`OPENATLAS_ALLOWED_HOSTS`（改为你的域名），然后：
   ```bash
   sudo systemctl daemon-reload
   sudo systemctl enable --now openatlas
   sudo systemctl status openatlas
   ```
   也可以直接使用 `sudo ./deploy/setup.sh /opt/openatlas/openatlas /var/lib/openatlas your.domain.com` 自动完成用户、数据目录、口令、单元与启动（需要 root，交互输入口令）。
5. 配置 Caddy（示例 `/etc/caddy/Caddyfile`）：
   ```caddyfile
   atlas.example.com {
       encode zstd gzip
       reverse_proxy 127.0.0.1:8080 {
           header_up X-Forwarded-Proto {scheme}
           header_up X-Forwarded-For {remote_host}
       }
   }
   ```
   Caddy 会自动申请证书并设置 `X-Forwarded-Proto`；**不要**把 8080 直接暴露在公网。若通过 Nginx 反代，请传递 `X-Forwarded-Proto https` 与 `Host`，并在服务环境变量中设置 `OPENATLAS_TRUST_PROXY=1`（`openatlas.service` 中未默认开启，需按反代情况添加）。若使用 Nginx，可显式设置：
   ```nginx
   location / {
       proxy_pass http://127.0.0.1:8080;
       proxy_set_header Host $host;
       proxy_set_header X-Forwarded-Proto $scheme;
       proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
   }
   ```
6. 日志：`journalctl -u openatlas -f` 与 `/var/lib/openatlas/logs/openatlas.log*`（应用日志另写文件并轮转）。
7. 可选环境变量文件：`/etc/openatlas/openatlas.env`（root 所有，权限 600），例如 `GITHUB_TOKEN=ghp_...`、`OPENATLAS_REFRESH_HOURS=12`；在单元中取消 `EnvironmentFile` 注释。
8. 升级：停止服务 → 替换二进制 → 启动；数据库迁移在启动时自动完成并先写迁移前备份。卸载：`systemctl disable --now openatlas && rm /etc/systemd/system/openatlas.service && rm -rf /opt/openatlas /var/lib/openatlas /etc/openatlas`（不可恢复数据）。

## 三、安全注意事项

- 服务器模式只在 HTTPS 之后使用；`OPENATLAS_COOKIE_SECURE` 默认 `true`，若仅用 HTTP 调试登录会失败，这是预期行为。
- 不要设置 `OPENATLAS_TRUST_PROXY=1` 却不经过可信反代（客户端可伪造 `X-Forwarded-For` / `X-Forwarded-Proto`）。
- `OPENATLAS_ALLOWED_HOSTS` 仅用于 Host 白名单校验，不会自动包含 IP 或 localhost；直接用 IP 访问时 IP 字面量始终被允许，但 `Host: 域名` 必须命中白名单，否则 `403 forbidden_host`。
- 镜像以非 root（uid 10001）运行，`cap_drop: ALL`、`no-new-privileges`；Compose 限制内存 1 GB。若数据量很大需要 VACUUM/备份，建议预留临时磁盘空间（约与数据库等大）。
- 备份文件包含所有收藏与数据（不含 `auth.json`，`auth.json` 请另行安全备份，重置口令即可重新生成）。
- 部署验证状态：Docker daemon 在构建环境中不可用，镜像构建与 Compose 实机运行标记为**待验证**；所有 Compose/Caddy/Dockerfile 文件已静态审查，实际部署前请先在测试机执行上文字步骤。裸机二进制与 `--listen` 参数逻辑已由单元/集成测试与交叉编译覆盖，真实 Linux 主机运行同样请在目标环境复核（见最终验收报告）。