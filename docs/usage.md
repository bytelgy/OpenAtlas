# OpenAtlas 使用与维护指南

适用版本：`1.0.0`。本文面向用户与运维人员；开发构建说明见仓库 [README.md](../README.md)。

## 1. 产品概述

OpenAtlas 是免费、开源、面向个人的自部署软件，用于发现、分类、搜索、筛选、收藏 GitHub 上的开源项目及 AI 生态资源（MCP 服务、Skill 技能、Agent 智能体、插件、Prompt 提示词等），并一键跳转 GitHub。OpenAtlas **不安装、不执行、不实际测试**收录的第三方项目，不托管代码。

- Windows 本地模式：双击即用，仅监听 `127.0.0.1`，仅允许本机访问。
- Linux 服务器模式：独立持续运行，经 HTTPS 反向代理提供安全的远程访问。
- 两种模式共享同一程序、界面与核心业务逻辑；运行时不依赖 AI 模型、AI API 或任何付费服务。
- 运行数据保存在本地 SQLite 与本地文件中；仅在同步时访问公开 GitHub Search API。
- 内置目录是 GitHub 公开仓库的启发式分类快照；**公开仓库不等同于已核实的开源许可证**，许可证字段按 GitHub 识别结果显示「已识别许可证 / Other / 未知」。

## 2. 运行环境

| 项目 | 要求 |
|---|---|
| Windows 本地模式 | Windows 10/11 x64（GUI 子系统 exe，无需安装 Go/Node/Python） |
| 服务器模式 | Linux amd64（静态、无 cgo）或 Docker Engine 24+ / Compose v2 的 Linux 主机 |
| 浏览器 | 近两年 Edge、Chrome、Firefox、Safari |
| 磁盘 | 默认应用数据总预算 1,024 MiB（含 DB/WAL/SHM、备份、日志、其他数据文件），数据库软上限 700 MiB；Docker 容器日志与裸机 journald/反代日志另计（见 §6.2） |
| 网络 | 同步需访问 `api.github.com:443`；服务器需域名解析与 80/443（自动 HTTPS）或自备证书 |

## 3. Windows 本地模式

### 3.1 安装与首次启动

1. 解压 `OpenAtlas_1.0.0_Windows.zip` 到普通文件夹（例如 `D:\OpenAtlas\`）。
2. 双击 `OpenAtlas.exe`：
   - 首次启动在 `%LOCALAPPDATA%\OpenAtlas\` 创建数据目录、初始化数据库并导入内置种子（离线快照，约 5,603 个项目：80 条查询、20 个领域，无 Fork）。
   - 仅监听 `127.0.0.1` 回环端口（默认 `38124`，被占用时回退其他回环端口），不暴露局域网/公网。
   - 自动生成一次性登录令牌并打开默认浏览器访问 `http://127.0.0.1:<端口>/auth/local?token=...`；令牌短时有效且仅可交换一次，换取 `HttpOnly; SameSite=Strict` 会话 Cookie 后跳转首页。
   - 数据目录/日志/数据库/`runtime.json` 权限与 Windows ACL 显式收紧（SYSTEM、Administrators、当前用户；无 Everyone/Users 宽权限）。
   - 系统托盘出现 OpenAtlas 图标。
3. 再次双击 `OpenAtlas.exe` 不启动第二份服务：通过本机 `POST /api/app/reopen`（需 `runtime.json` 中的 `control_token`）生成新的一次性登录链接在浏览器重新打开现有实例，随后第二进程退出，原 PID 不变。
4. 若浏览器未打开：右键托盘选择「打开 OpenAtlas」。

### 3.2 退出

- 页面右上角「退出 OpenAtlas」→ 确认 → 安全退出，删除 `runtime.json`、释放端口、托盘图标消失。
- 或右键托盘「退出 OpenAtlas」。
- 退出时等待正在进行的同步/请求收尾（最多数秒）；同步会被取消并记录为 partial，不会误报完整成功。
- 异常强杀/断电后下次启动自动恢复：检测残留 `runtime.json`/WAL、将未完成同步标记失败并按计划重试、保留收藏；离线可执行 `openatlas maint --data-dir <DIR> --integrity` 校验。

### 3.3 数据位置与参数

默认数据目录：`%LOCALAPPDATA%\OpenAtlas\`：

| 路径 | 说明 |
|---|---|
| `openatlas.db`（+ `-wal`/`-shm`） | SQLite 数据库、收藏、同步记录、FTS 索引；运行期 WAL/SHM 属正常 |
| `backups/` | 一致性备份 `openatlas-YYYYMMDD-HHMMSS.mmm.db`（最多保留 3 份；预算不足时可能少于 3 份，但保留至少一份可用旧备份） |
| `logs/openatlas.log`（`.1`、`.2`） | 运行日志（5 MB × 3 轮转，不含 Cookie/令牌/口令/IP） |
| `runtime.json` | 运行期地址与 `control_token`（权限 0600/ACL 收紧，退出自动删除，切勿分享） |
| `.openatlas.lock` | 单实例数据目录锁（避免并发写者） |

高级命令行参数：

```text
OpenAtlas.exe [local] [--data-dir DIR] [--port -1] [--no-browser] [--no-tray]
              [--no-scheduler] [--refresh-hours N] [--web-dir DIR]
```

- `--port -1` 使用系统临时回环端口（调试用）；`--no-browser`/`--no-tray` 用于无桌面环境；`--no-scheduler` 关闭自动定时同步。
- 环境变量：`OPENATLAS_DATA_DIR` 可覆盖数据目录；`OPENATLAS_REFRESH_HOURS`、`OPENATLAS_TOTAL_BUDGET_MB`、`OPENATLAS_DB_SOFT_LIMIT_MB`、`GITHUB_TOKEN`/`GH_TOKEN` 同服务器模式。

## 4. Linux 服务器模式

完整步骤（Docker Compose 与裸机 systemd）见 [deploy/README.md](../deploy/README.md)。要点：

1. 服务器模式必须先有 `auth.json`（`openatlas passwd --data-dir <DIR>` 生成；支持交互输入或 `OPENATLAS_PASSWORD` 环境变量非交互批量初始化）。否则启动报错。
2. **Docker Compose + Caddy（推荐）**：Server 发布包自包含，根目录含预编译 `openatlas`，`deploy/Dockerfile` 为 `Dockerfile.runtime` 的副本（Alpine 运行时镜像，COPY 已构建二进制，无需源码/Go/Node、无需构建时联网 apk）。应用容器只暴露内部网络 `openatlas:8080`，不映射宿主端口；仅 Caddy 发布 80/443。
3. **裸机**：`setup.sh` 安装 systemd 服务，默认 `--listen 127.0.0.1:8080`（默认开启定时同步）、`OPENATLAS_TRUST_PROXY=1`、`OPENATLAS_TRUSTED_PROXY_CIDRS=127.0.0.1/32,::1/128`、`OPENATLAS_COOKIE_SECURE=true`、`OPENATLAS_ALLOWED_HOSTS=<域名>`。前置 Nginx/Caddy 终止 TLS 并传递 `Host`/`X-Forwarded-Proto`；不要将 8080 直接暴露公网。
4. 首次访问 `https://<域名>` → 登录页 → 用户名 `admin` + 口令（至少 12 字符）。
5. 登录保护：连续失败 5 次/5 分钟（同 IP）锁定 5 分钟（429 + `Retry-After`）；同时存在全局 Argon2 并发门限（超出并发返回 429/503 并 `Retry-After`）与内存会话/限速表上限，避免并行登录耗尽 CPU/内存。
6. 服务器模式下 `/auth/local`、`/api/auth/local` 返回 404，`/api/app/shutdown` 返回 403；进程由 systemd/Docker 管理，页面右上角「退出登录」仅结束当前会话。
7. 单实例锁：服务器进程与 `maint` 共享同一数据目录锁，避免同时打开两个写者；第二个服务器启动会失败并明确提示。

### 4.1 服务器环境变量

| 变量 | 默认 | 说明 |
|---|---|---|
| `OPENATLAS_DATA_DIR` | `./data`（容器内 `/data`） | 数据目录（DB、备份、日志、`auth.json`） |
| `OPENATLAS_LISTEN` | `127.0.0.1:8080`（Compose 设为 `0.0.0.0:8080`，仅容器内部网络可达） | `serve` 监听地址 |
| `OPENATLAS_ALLOWED_HOSTS` | 空 | Host 白名单，逗号分隔，支持 `*.example.com`；`localhost`、`127.0.0.1`、`::1` 与 IP 字面量始终允许；空名单时非 loopback 域名拒绝（403 `forbidden_host`） |
| `OPENATLAS_TRUST_PROXY` | `false` | 仅当直连对端可信时启用；启用后采用代理提供的 `X-Forwarded-Proto`（同源判断）、`X-Forwarded-For` 最右可信跳、`X-Real-IP` |
| `OPENATLAS_TRUSTED_PROXY_CIDRS` | 空（信任所有直连对端，需配合限制监听/防火墙） | 允许注入代理头的源 CIDR 列表（逗号分隔）；`setup.sh` 默认 `127.0.0.1/32,::1/128`，从其它地址直连时忽略代理头 |
| `OPENATLAS_COOKIE_SECURE` | `true` | Cookie `Secure`；仅本机无 TLS 调试时设 `false`/`0` |
| `OPENATLAS_REFRESH_HOURS` | `12` | 自动刷新间隔（1–168，越界回退默认） |
| `OPENATLAS_TOTAL_BUDGET_MB` | `1024` | 应用数据总预算（MiB，范围 64–65536）；DB+WAL/SHM+备份+日志+其他数据目录文件 |
| `OPENATLAS_DB_SOFT_LIMIT_MB` | `700` | 数据库软上限（MiB），≤ 总预算；超限先裁剪非收藏 + VACUUM，再按总预算处理 |
| `GITHUB_TOKEN` / `GH_TOKEN` | 空 | 可选 GitHub Token（匿名搜索 10 次/分钟、核心 60 次/小时 → Token 30 次/分钟、5000 次/小时）；不写入数据库/日志 |

### 4.2 服务器目录与文件

| 路径 | 权限 | 说明 |
|---|---|---|
| `openatlas.db`（+ `-wal`/`-shm`） | 0600 级别 | SQLite 数据库 |
| `backups/` | 目录 0700/0750 | 一致性备份（最多 3 份；总预算不足时可能更少） |
| `logs/openatlas.log*` | 目录 0700 / 文件 0600 | 5 MB × 3 轮转；Docker/journald 另计 |
| `auth.json` | 0600 | 管理员用户名与 Argon2id 哈希；不含明文，请单独备份 |
| `.openatlas.lock` | 0600 | 数据目录单实例锁 |
| `runtime.json` | — | 仅本地模式（`serve` 不创建） |

## 5. 界面使用说明

1. **首页顶栏**：显示版本、模式、存储占用/预算/blocked 提示；本地模式有「退出 OpenAtlas」，服务器模式显示用户名与「退出登录」。
2. **同步状态**：明确区分最后尝试（可能 failed/partial）、最后成功、种子快照时间；同步按钮显示进度（已完成/总查询、入库数）；被预算写入保护时同步被禁用并说明原因。
3. **搜索**：防抖约 350 ms / Enter 立即搜索；中文/英文；最多 8 词、总长 ≤200 字符；≥3 字符走 FTS5 trigram，含短词回退转义 `LIKE`；中文分类/资源类型显示标签与常见中文同义词已进入索引。
4. **筛选**：分类（19 类）、资源类型（6 种）、许可证（含「未知」/「Other」）、语言、最低 Stars、最近更新时间（1/7/30/90/365 天）、归档状态（默认排除归档）、Fork（默认排除 Fork）、排序、仅看收藏。
5. **卡片**：`owner/name`、分类/类型/归档/Fork 徽章、简介（最多 3 行）、Topics、Stars/Forks、语言、许可证（未识别显示「许可证未知」而非空白）、最近更新时间/采集或复核时间、收藏、「GitHub」精确外链。
6. **收藏**：乐观更新；同步/复核/裁剪/预算维护均不静默删收藏；预算 blocked 时收藏修改被拒绝（507）并提示。
7. **分页/URL 状态**：默认每页 24（最大 100），筛选同步到 URL；重置筛选；空态/错误重试；弹窗 ESC 与焦点管理；`prefers-reduced-motion`。

## 6. 数据更新、清理与维护

### 6.1 自动同步与复核

- 内置 **80 条 GitHub Search 查询、20 个领域**（版本 `2026-12-25.1`，定义在 `internal/github/domains.go`）：覆盖 AI/Agent/MCP/Skill/Prompt/LLM、开发工具、Web、移动、数据、基础设施/云、安全、自动化、媒体、科学、机器学习、机器人/ROS、嵌入式/电子、操作系统、网络、游戏、CAD/CAE/EDA、地理/GIS、医疗健康、金融科技、工业控制等；每条 Stars 排序前 100，短查询失败继续后续查询，不永久饿死领域。
- 匿名模式按 10 次/分钟节流；遇 `403/429` 遵守 `Retry-After` / `X-RateLimit-Reset` 与剩余额度，最多重试；超长等待将本轮标记为 partial 并给出 `next_retry_at`。设置 Token 后 30 次/分钟。识别 `incomplete_results` 并记录 `queries_incomplete`。
- 同步结束后进入**有界轮转复核**：对收藏与久未复核记录做轻量仓库 ID 复核，网络错误不当作删除；仅确认 404/无效时移除非收藏或标记收藏失效（`invalidated_at`），结果计入 `review_checked/review_invalidated/review_deferred`。
- 同步结果记录 `status`（success/partial/failed）、查询计数、`seen/upserted/new`、`next_retry_at`、复核计数与 `maintenance_json`；历史最多保留 50 条。
- 定时器启动约 5 秒后首次检查，之后每分钟检查：无成功记录则同步；最近 success 满刷新间隔（默认 12h）同步；partial/failed 到 `next_retry_at`（默认 30 分钟）重试；异常中断遗留的 running 启动时标记失败并安排重试。手动与定时同步互斥。

### 6.2 1 GiB 总预算、峰值与写入保护

- 默认 `OPENATLAS_TOTAL_BUDGET_MB=1024`、`OPENATLAS_DB_SOFT_LIMIT_MB=700`、仓库上限 25,000。
- **总预算口径**：应用数据目录内 `openatlas.db`、`-wal`、`-shm`、`backups/`、`logs/` 及其他普通文件之和（不含 `auth.json`、`runtime.json` 等极小控制文件及系统外部日志）。
- 每次同步维护/手动维护按顺序：清理同步记录 → 25k 上限（仅删非收藏，按 Stars/推送时间升序）→ DB 软上限（循环裁剪非收藏 + VACUUM）→ 总预算检查（裁剪非收藏、VACUUM、轮转备份）→ 备份（`VACUUM INTO`，最多 3 份；空间不足时先删除多余旧备份，仍不足则跳过新备份并保留至少一份可用旧备份）→ FTS stale 检查与 `PRAGMA optimize`。
- **操作峰值**：备份与 VACUUM 需要临时空间（约与数据库等大）；维护会预留/核算备份目标空间，不以超出总预算的方式盲目复制；若无法在预算内完成，结果 `blocked=true`，不伪报成功。
- **写入保护**：维护确认无法释放空间（例如全部为收藏/不可回收最小集仍超限）时，设置持久化 `storage_blocked` 状态并返回 `status=blocked`；此时 `/api/sync` 与收藏写操作返回 507 `storage_blocked`，自动同步暂停，UI/日志/`/api/meta` 可见，后续维护在空间恢复到预算内后自动解除。
- 收藏永不静默删除；若新增收藏会突破预算/最小保护边界，将被拒绝并提示，而非删除既有收藏。
- **外部容量边界**：Docker 应用与 Caddy 容器 json-file 日志限制 10 MB × 3/容器（共最多约 60 MB，由 Docker 管理，不计入应用 1 GiB 预算）；裸机 systemd journald、Nginx/Caddy 访问日志、Docker 镜像层与卷快照由运维按主机配额另行限制；Caddy 证书缓存位于 `caddy_data` 卷，占用很小但同样不在应用预算内。
- 应用日志：5 MB × 3 轮转（最多 15 MB）。

### 6.3 离线维护命令

```text
openatlas maint --data-dir <DIR> [--prune-sync] [--trim] [--max-repos 25000]
                [--vacuum] [--backup] [--backup-keep 3] [--fts-rebuild]
                [--integrity] [--optimize]
```

输出 JSON 摘要：`status`（ok/blocked/error）、`blocked`、`repos_trimmed/repos_remaining`、`favorites`、`soft_limit_removed`、`vacuumed`、`backup_file`、`backups_removed`、`total_bytes_before/after`、`budget_bytes`、`db_soft_limit_bytes`、`fts_stale`、`integrity`（仅 `--integrity` 时执行并返回 `ok`）。离线维护会独占数据目录锁；建议停机执行 `--vacuum/--backup`，服务运行中执行会与在线进程互斥或被拒绝，避免重复写者。

## 7. 备份、恢复、升级

### 7.1 备份

- 自动：同步结束维护阶段在预算允许时用 `VACUUM INTO` 生成一致性备份，最多 3 份；预算紧张时减少份数/跳过，不会为了凑 3 份超出预算。
- 手动（推荐停机）：`openatlas maint --data-dir <DIR> --backup --backup-keep 3 --integrity`
- 建议另行安全备份 `auth.json`（服务器模式）；备份文件不含 `auth.json`。

### 7.2 恢复

1. 停止 OpenAtlas（托盘/`systemctl stop`/`docker compose stop openatlas`）。
2. 将当前 `openatlas.db` 改名留底；把有效备份复制为 `openatlas.db`，删除旧 `openatlas.db-wal`/`openatlas.db-shm`。
3. 启动并核对收藏、版本与离线 `maint --integrity`；口令仍由原 `auth.json` 管理。
4. 恢复后启动 OpenAtlas，核对收藏与数据计数，并可执行离线 `maint --integrity` 校验数据库完整性；Docker 部署时同样需先停止应用容器再替换数据库文件。

### 7.3 升级与回滚

- Windows：退出旧版 → 用新版 `OpenAtlas.exe` 覆盖 → 启动。数据库 schema 与索引在启动时自动迁移，保留原收藏与数据；升级前建议备份数据目录。
- Docker Compose：停止服务 → 替换部署文件并重新构建镜像 → `up -d`。命名卷 `openatlas_data` 会保留，数据库 schema 自动迁移；升级前建议执行一次备份。
- 裸机：`systemctl stop openatlas` → 替换 `/opt/openatlas/openatlas` → `systemctl start openatlas`。
- 回滚：停止服务，恢复升级前的数据库备份以及旧版本二进制或镜像。

## 8. 安全说明

- 本地：仅 `127.0.0.1`；Host 仅 `127.0.0.1`/`localhost`；`runtime.json` 与数据文件 ACL 收紧；`POST /api/app/reopen` 需 `X-OpenAtlas-Control` 匹配 `control_token`（无/错 403），返回短时一次性 `login_url`；重放返回 401；日志不含 control token/登录 URL。
- 服务器：Cookie `Secure`+`HttpOnly`+`SameSite=Strict`；Argon2id 64 MiB + 全局并发门限；登录限速 + 会话上限；请求体 64 KiB；未知字段拒绝；CSP 仅同源脚本；HSTS 1 年；`X-Frame-Options: DENY`；`Referrer-Policy`；不可信 Host 返回 403；数据目录单实例锁。
- 反代信任边界：仅当直连源在 `OPENATLAS_TRUSTED_PROXY_CIDRS`（未配置则需确保应用只被可信网络访问）时采信代理头；`setup.sh` 默认只信任 loopback，Compose 应用端口不发布、仅内部 compose 网络，Caddy 独占宿主 80/443。
- 外链仅接受精确匹配仓库 `full_name` 的 `https://github.com/<owner>/<repo>`；Vue 文本插值，无 `v-html`、无内联脚本；不执行第三方代码。
- 日志不记录查询串、Cookie、CSRF、令牌、口令或客户端 IP。
- 详见 [security.md](security-model.md)。

## 9. 卸载

### 9.1 Windows 本地模式

1. 托盘/页面退出，确认任务管理器无 `OpenAtlas.exe`。
2. 删除解压目录 `OpenAtlas.exe` 与说明文件。
3. 彻底删除数据（收藏、设置、日志、备份）：删除 `%LOCALAPPDATA%\OpenAtlas\`（或自定义 `OPENATLAS_DATA_DIR`）整个目录；不可恢复。
4. 不写注册表、不安装服务/开机启动项。

### 9.2 Linux Docker Compose

```bash
docker compose -f deploy/docker-compose.yml --env-file deploy/.env down       # 保留数据卷
docker compose -f deploy/docker-compose.yml --env-file deploy/.env down -v    # 同时删卷（不可恢复）
docker rmi openatlas:1.0.0 caddy:2-alpine                                 # 可选
```

### 9.3 裸机 Linux

```bash
sudo systemctl disable --now openatlas
sudo rm -f /etc/systemd/system/openatlas.service
sudo systemctl daemon-reload
sudo rm -rf /opt/openatlas /var/lib/openatlas /etc/openatlas
sudo userdel openatlas
```

## 10. 常见问题排查

| 现象 | 处理 |
|---|---|
| 双击后浏览器未打开 | 托盘右键「打开 OpenAtlas」；或查看 `%LOCALAPPDATA%\OpenAtlas\logs\openatlas.log` |
| 端口被占用 | 自动回退随机回环端口；固定端口用 `--port N` |
| Windows 未知发布者 | 项目未购买商业代码签名证书，SmartScreen 出现“未知发布者”提示属预期；核对 Release 附件 SHA-256 后可选择运行 |
| 同步慢/部分失败 | 匿名限速 10 次/分钟；查看同步状态 `error_message`、`next_retry_at`；可设 `GITHUB_TOKEN` |
| 搜索不到 1–2 字词 | 短词走 LIKE 回退是预期；可用分类/描述长词提高命中 |
| 服务器登录 429 | IP 失败锁定或全局 Argon2 并发门限；按 `Retry-After` 稍后重试，勿并发轰炸 |
| 正确口令仍 401/会话丢 | 用 HTTP 访问了 Secure Cookie 站点；走 HTTPS/反代，或仅调试设 `OPENATLAS_COOKIE_SECURE=false` |
| `403 forbidden_host` | 将实际访问域名加入 `OPENATLAS_ALLOWED_HOSTS` 并重启 |
| `403 forbidden_origin` | 反代未传 `X-Forwarded-Proto`/`Host`，或未设置 `TRUST_PROXY=1`/可信代理 CIDR 不匹配 |
| 同步/收藏返回 507 `storage_blocked` | 数据目录超出 1 GiB 总预算且无法自动回收；执行离线维护/清理旧备份或增大预算，恢复后自动解除 |
| 维护返回 `blocked` | 同上看 `total_bytes_before/after`、`soft_limit_removed`、`backups_removed` 与日志；不会伪报 ok |
| 启动提示已有实例/锁 | 数据目录只允许一个写者；先停止运行中的 OpenAtlas 或 `maint` |
| 忘记管理员口令 | 在数据目录运行 `openatlas passwd --data-dir <DIR>` 覆盖 `auth.json` 并重启；旧会话失效 |
| 数据库损坏 | 停止服务，用 `backups/` 有效备份替换 `openatlas.db`（删旧 `-wal`/`-shm`）后启动并 `maint --integrity` |

## 11. 已知边界

- 当前仅提供 Windows amd64 与 Linux amd64 构建，不提供 ARM64 或 macOS 构建。
- Windows 可执行文件未使用商业代码签名证书，SmartScreen 可能显示“未知发布者”。
- 服务器模式为单管理员单实例部署，适用于个人自部署场景。
- Docker 容器日志、裸机 journald 与反向代理日志不计入应用数据总预算，需由运维按主机容量单独配置。
- 运行时不调用 AI 模型或付费 API；项目的分类、同步与复核能力完全依赖本地规则与 GitHub 公开 API。
