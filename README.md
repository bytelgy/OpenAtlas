# OpenAtlas

**免费、开源、面向个人的自部署开源项目发现工具** —— 以 GitHub 为主要资源来源，覆盖全领域开源项目及 AI 生态资源（MCP、Skill、Agent、Plugin、Prompt 等）。

> 当前版本：`1.0.0`（正式版 GA，2026-12-27 发布）。本版将 `1.0.0-rc3` 转为正式版：更新版本标识、重建前端与二进制并重跑核心回归；未改变 RC3 的架构、数据库 schema、依赖与功能范围。RC3 基线测试报告、性能优化、真实同步/轮转证据与遗留项见 `docs/10`–`docs/14`，1.0.0 发布说明与 GA 回归结果见 `docs/15`。
>
> GitHub 仓库：<https://github.com/bytelgy/OpenAtlas> · 正式版下载：<https://github.com/bytelgy/OpenAtlas/releases/tag/v1.0.0>

## 核心特性

- **发现与浏览**：卡片式项目列表，展示简介、Topics、Stars、Forks、语言、许可证（已识别/未知/Other 明确标注）、最近更新时间、归档/Fork 标记；只有合法 `https://github.com/<owner>/<repo>` 外链可点击跳转。
- **分类与资源类型**：19 个固定分类（覆盖 AI、开发工具、Web、基础设施、数据、安全、移动、自动化、媒体、科学、机器学习、机器人/ROS、嵌入式/电子、操作系统/网络、游戏、CAD/CAE/EDA、地理/GIS、医疗健康信息、金融科技、其他）+ 6 种资源类型自动分类，纯规则可复现，无 AI 模型或付费 API。
- **搜索与筛选**：关键词搜索（中文短词自动 LIKE 回退，长词走 SQLite FTS5 trigram 索引；索引包含中文分类/资源类型标签与常见同义词）、分类、资源类型、语言、Stars、更新时间、归档状态（默认排除归档且默认排除 Fork）、许可证（可筛选未知/其他）、收藏、排序与分页。
- **收藏与跳转**：收藏保存在本地数据库，同步/裁剪/维护不会删除收藏；一键跳转对应 GitHub 仓库。
- **全领域内置种子**：内置 5,603 个项目的离线种子快照（80 条 GitHub Search 查询，20 个领域，每域均有项目；无 Fork，许可证未知项显式标注），首次空库启动直接可用。
- **自动更新与复核**：内置 80 条 GitHub Search 查询（版本 `2026-12-25.1`）；支持手动同步与 12 小时自动刷新（可配置 1–168 小时），GitHub 限速等待重试、`IncompleteResults` 识别、单查询失败不饿死后续查询；同步后有界轮转复核收藏与陈旧记录，网络错误不删除数据，仅确认失效才移除非收藏或标记收藏失效。
- **1 GiB 总预算与写入保护**：默认应用数据总预算 1,024 MiB（数据库+WAL/SHM+备份+日志+其他数据文件），数据库软上限 700 MiB，最多 25,000 条仓库；无法回收空间时维护返回 `blocked`，暂停同步、收藏写入/移除与备份，UI/日志明确提示；收藏永不静默删除。
- **两种模式，同一份代码/界面/核心逻辑**：
  - **Windows 本地模式**：双击 `OpenAtlas.exe` 即用，无需安装开发环境；仅监听 `127.0.0.1`；一次性登录令牌 + 控制令牌 `reopen` 重开浏览器；系统托盘支持打开/退出；数据目录显式 ACL（SYSTEM/Administrators/当前用户）。
  - **Linux 服务器模式**：独立运行，Docker Compose + Caddy HTTPS 反代（Server ZIP 自带运行时 Dockerfile，可直接构建）或裸机 systemd + Nginx/Caddy；Argon2id 登录、Argon2 全局并发门限、登录限速、HTTP 会话上限、Host 白名单、可信代理边界、数据目录单实例锁。
- **不做什么**：不安装、不执行、不测试收录的第三方项目，不托管代码，运行时不依赖 AI 模型/API/付费服务。

## 快速开始

### 方式一：Windows 本地模式（普通用户）

1. 解压 `OpenAtlas_1.0.0_Windows.zip` 到普通文件夹（建议非系统盘）。
2. 双击 `OpenAtlas.exe`，程序自动打开浏览器进入 OpenAtlas 页面。
3. 系统托盘出现 OpenAtlas 图标：右键菜单可「打开 OpenAtlas」或「退出 OpenAtlas」；也可在页面右上角点击退出按钮安全退出。
4. 数据保存在 `%LOCALAPPDATA%\OpenAtlas\`（可用环境变量 `OPENATLAS_DATA_DIR` 覆盖）；卸载时退出后删除该目录即可。

可选命令行参数（高级用户/自动化）：

```text
OpenAtlas.exe [local] [--data-dir DIR] [--port -1] [--no-browser] [--no-tray]
              [--no-scheduler] [--refresh-hours N] [--web-dir DIR]
```

### 方式二：Linux 服务器模式（Docker Compose + Caddy，推荐）

**从 Server ZIP 解压目录（自包含，无需源码/Go/Node）直接执行**：

```bash
cp deploy/.env.example deploy/.env    # 编辑 OPENATLAS_DOMAIN / OPENATLAS_ALLOWED_HOSTS / GITHUB_TOKEN
docker compose -f deploy/docker-compose.yml --env-file deploy/.env build
# 初始化管理员口令（至少 12 字符，写入数据卷 /data/auth.json）
docker compose -f deploy/docker-compose.yml --env-file deploy/.env run --rm \
  -e OPENATLAS_PASSWORD='请替换为你的口令' \
  --entrypoint /usr/local/bin/openatlas openatlas passwd --data-dir /data
docker compose -f deploy/docker-compose.yml --env-file deploy/.env up -d
```

浏览器访问 `https://<OPENATLAS_DOMAIN>`，用户名 `admin` 与设置的口令登录。详见 [deploy/README.md](deploy/README.md)。

> 只有 Caddy 发布 80/443；OpenAtlas 应用容器不映射宿主端口，只监听内部网络 `openatlas:8080`。Server 包内 `deploy/Dockerfile` 为基于预编译二进制与 `alpine:3.21` 的运行时镜像（基础镜像自带 ca-certificates-bundle 与 wget，无需构建时联网 apk）；Source 包内 `deploy/Dockerfile` 为多阶段源码构建（Go 1.26 构建阶段需要网络拉取 Go 模块）。

### 方式三：裸机 Linux 二进制

使用 `deploy/setup.sh`（推荐）或手工复制 `openatlas`、`deploy/openatlas.service`；`setup.sh` 自动设置：
`OPENATLAS_LISTEN=127.0.0.1:8080`、`OPENATLAS_ALLOWED_HOSTS=<域名>`、`OPENATLAS_TRUST_PROXY=1`、`OPENATLAS_TRUSTED_PROXY_CIDRS=127.0.0.1/32,::1/128`、`OPENATLAS_COOKIE_SECURE=true`。前置 Caddy/Nginx 终止 TLS，禁止将应用端口直接暴露公网。详见 [deploy/README.md](deploy/README.md) 与 [docs/09_安装使用维护与卸载.md](docs/09_安装使用维护与卸载.md)。

## 技术栈

| 层 | 选型 | 说明 |
|---|---|---|
| 后端 | Go 1.26（标准库 `net/http`） | 单二进制、跨平台、低内存 |
| 数据库/搜索 | modernc.org/sqlite v1.64.0（SQLite 3.54.1，纯 Go 无 cgo）+ FTS5 trigram | 单文件、WAL、免运维、单连接串行写入 |
| 前端 | Vue 3.5 + TypeScript 5.7 + Vite 6（产物嵌入二进制） | 无外部 CDN、CSP `script-src 'self'` |
| Windows 托盘 | github.com/getlantern/systray v1.2.2 | 仅 Windows 构建引用 |
| 服务器反代 | Caddy 2（Compose 中提供）或 Nginx | TLS 终止，传递 `Host`/`X-Forwarded-Proto` |
| 认证 | Argon2id（64 MiB, t=3, p=2）+ 一次性本地令牌 + 会话 Cookie + CSRF Token | 服务器模式仅管理员单用户 |

## 目录结构

```text
openatlas/
├── cmd/openatlas/          # CLI 入口：local(默认)/serve/passwd/maint/version
├── internal/
│   ├── app/                # 应用壳：RunLocal/RunServer/RunMaintenance、种子导入、平台适配
│   ├── classifier/         # 19 分类与资源类型规则（确定性、无 AI）
│   ├── collector/          # GitHub 同步、限速重试、轮转复核、维护作业
│   ├── database/           # SQLite schema/迁移、FTS、CRUD、总预算/清理/备份/VACUUM、单实例锁
│   ├── fileperm/           # 数据目录/运行时文件权限与 Windows ACL
│   ├── github/             # GitHub Search API 客户端、20 领域 80 条查询（domains.go）
│   ├── logging/            # 轮转日志 writer
│   ├── model/              # 数据模型与 URL 校验
│   ├── server/             # HTTP 路由、认证、会话、Argon2 并发门限、限速、安全头、静态资源
│   └── tray/               # Windows 托盘（非 Windows 为 stub）
├── web/                    # Vue 3 前端源码 + 构建产物 dist（embed）
├── deploy/                 # Dockerfile(.runtime)、docker-compose.yml、Caddyfile、systemd、setup.sh
├── docs/                   # 需求、架构、API 契约、ADR、威胁模型、测试/运维手册
├── scripts/seedgen/        # 种子目录生成工具（抓取 GitHub Search 构建 catalog.json.gz）
├── tests/                  # E2E、安全、性能验证脚本及证据
├── go.mod / go.sum
├── LICENSE / THIRD_PARTY_NOTICES.md / CHANGELOG.md
```

## 开发与构建

前置：Go 1.26.x、Node.js 22+（仅构建前端时需要）。

```bash
# 1. 构建前端（产物进入 web/dist，被 Go embed 嵌入）
cd web && npm ci && npm run build && cd ..

# 2. 运行测试
go test ./... -count=1

# 3. 本机 / Windows GUI / Linux 服务器二进制
CGO_ENABLED=0 go build -trimpath -buildvcs=false -ldflags="-s -w" -o openatlas ./cmd/openatlas
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -buildvcs=false -ldflags="-s -w -H=windowsgui" -o OpenAtlas.exe ./cmd/openatlas
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -buildvcs=false -ldflags="-s -w" -o openatlas-linux ./cmd/openatlas
```

国内网络可设置 `GOPROXY=https://goproxy.cn,direct` 与 npm registry `https://registry.npmmirror.com`。

### 重新生成内置种子目录（可选）

```bash
# 需要能访问 api.github.com；默认 80 条查询、20 个领域，无 Token 时受 10 次/分钟搜索限额约束
go run ./scripts/seedgen --out ./internal/app/seed/catalog.json.gz
```

## CLI 子命令

| 命令 | 说明 |
|---|---|
| `openatlas` / `openatlas local` | 启动 Windows 本地模式（双击默认） |
| `openatlas serve` | 启动服务器模式（需已有 `auth.json`） |
| `openatlas passwd --data-dir DIR [--username admin]` | 设置/重置服务器管理员口令（交互输入或 `OPENATLAS_PASSWORD` 环境变量，至少 12 字符） |
| `openatlas maint --data-dir DIR [...]` | 离线维护：`--prune-sync --trim --max-repos N --vacuum --backup --backup-keep 3 --fts-rebuild --integrity --optimize` |
| `openatlas version` | 输出版本 |

## 环境变量

| 变量 | 默认 | 作用 |
|---|---|---|
| `OPENATLAS_DATA_DIR` | Windows：`%LOCALAPPDATA%\OpenAtlas`；服务器：`./data` | 数据目录（DB、备份、日志、auth.json、runtime.json） |
| `OPENATLAS_LISTEN` | `127.0.0.1:8080` | 服务器监听地址（`serve`） |
| `OPENATLAS_ALLOWED_HOSTS` | 空 | 服务器模式 Host 白名单，逗号分隔，支持 `*.example.com`；loopback 与 IP 字面量始终允许 |
| `OPENATLAS_TRUST_PROXY` | 关闭 | 设为 `1`/`true` 时信任反向代理的 `X-Forwarded-Proto`/`X-Forwarded-For`/`X-Real-IP`（必须部署在可信反代之后） |
| `OPENATLAS_TRUSTED_PROXY_CIDRS` | 空（信任所有直连对端） | 允许注入代理头的源 IP/CIDR 列表；`setup.sh` 默认 `127.0.0.1/32,::1/128`，Compose 中仅内部私有网络可达应用端口 |
| `OPENATLAS_COOKIE_SECURE` | 开启 | 服务器模式 Cookie `Secure` 属性；仅本机无 TLS 调试时才设为 `false` |
| `OPENATLAS_REFRESH_HOURS` | `12` | 自动刷新间隔（1–168 小时） |
| `OPENATLAS_TOTAL_BUDGET_MB` | `1024` | 应用数据总预算（MiB，含 DB/WAL/SHM/备份/日志/其他文件） |
| `OPENATLAS_DB_SOFT_LIMIT_MB` | `700` | 数据库软上限（MiB），不得大于总预算 |
| `GITHUB_TOKEN` / `GH_TOKEN` | 空 | 可选 GitHub Token，提高 API 限额（匿名 10 次/分钟 → Token 30 次/分钟）；不写入数据库/日志 |

## 数据、备份与卸载

- Windows 本地数据目录：`%LOCALAPPDATA%\OpenAtlas\`；结构：`openatlas.db`、`backups/`、`logs/openatlas.log*`、`runtime.json`（退出自动删除）、`auth.json`（仅服务器模式）。
- 服务器数据卷：Docker 命名卷 `openatlas_data`（容器内 `/data`）；裸机默认 `/var/lib/openatlas`。
- 存储预算：默认总预算 1 GiB，数据库软上限 700 MiB，仓库最多 25,000 条；自动备份最多 3 份但**不是无条件保留 3 份**（总预算不足时跳过新备份或清理旧备份，保留至少一份可用备份；无法释放空间时进入 `blocked` 写入保护）。Docker 容器日志由 json-file 限制为 10 MB × 3/容器；裸机 journald 与反代日志由系统另行配置，不包含在应用数据预算内，需按主机容量自行限制。
- 维护命令：`openatlas maint --data-dir <DIR> --prune-sync --trim --vacuum --backup --integrity --optimize`；同步结束后也会自动执行裁剪/软上限/总预算保护/备份/优化；服务运行时离线维护会等待/拒绝第二个数据目录写者（单实例锁）。
- 完整安装、使用、备份恢复、升级与卸载说明见 [docs/09_安装使用维护与卸载.md](docs/09_安装使用维护与卸载.md)。

## 安全设计要点

- 本地模式：仅绑定 `127.0.0.1`（Windows 使用 `SO_EXCLUSIVEADDRUSE`，端口占用时回退随机回环端口）；`runtime.json` 含 `control_token`（0600/ACL 收紧），用于本机 `POST /api/app/reopen` 获取短时**一次性**登录链接；`GET /auth/local?token=...` 第二次重放返回 401；Host 仅允许 `127.0.0.1` / `localhost`；`/api/app/shutdown` 仅本地模式可用。
- 服务器模式：`/auth/local` 与 `/api/auth/local` 返回 404，`/api/app/shutdown` 返回 403；Argon2id 口令哈希；全局 Argon2 并发门限（登录压力下拒绝/排队而非无限耗尽内存）+ 会话上限 + 登录失败 5 次/5 分钟/IP 锁定 + 限速表上限；不安全方法要求同源 + `X-CSRF-Token`；CSP、HSTS、`X-Content-Type-Options`、`X-Frame-Options: DENY`、Referrer-Policy 等安全头；请求体 64 KiB 上限；未知字段拒绝；不记录查询串/令牌/口令/IP。
- 单实例数据目录锁：本地/服务器进程维护 `.openatlas.lock`，服务器模式与 `maint` 不会产生第二个并发写者。
- 外链仅允许与仓库 `full_name` 精确对应的 `https://github.com/<owner>/<repo>`；前端不渲染远程 HTML/Markdown，不执行第三方项目代码。
- 详见 [docs/06_威胁模型与安全设计.md](docs/06_威胁模型与安全设计.md)、`docs/12` 安全审查报告与 `docs/15` 正式版发布说明。

## 验证状态（1.0.0 正式版）

- **PASS — 1.0.0 GA 构建与回归（2026-12-27）**：版本标识更新为 `1.0.0`，重建 `web/dist`、Windows `OpenAtlas.exe`（SHA-256 `62cf0d4ed106a4c1ad900b11aa57a1972b21f5c675ca983ba1a050f18ee6d269`）与 Linux `openatlas`（SHA-256 `be660a73ab996eddf230c9dd757dd7d5855dbbb1e054c5f7c67ac3282bf09f9f`）；`go vet`、`staticcheck`、`go test ./...` 通过；`govulncheck` 源码 + 两个二进制无漏洞；许可证审查 0 问题；E2E 81/81（首屏 517.0 ms）、HTTP 安全 190/190、无参数冒烟 9/9、RC1/RC2→1.0.0 升级/备份恢复/预算保护 4/4 全部通过。

- **PASS — 静态与供应链**：`go vet ./...`、`staticcheck ./...`（RC2 基线 6 条已修复，最终 0 条）、`go test ./... -count=1` 全通过；`govulncheck v1.11.0` 源码及 Windows/Linux 二进制均 `No vulnerabilities found`；许可证审查 21 个随包 Go 模块 + 99 个前端包无问题（测试专用 `golang-lru/v2` MPL-2.0 不随包）；`npm audit` 生产/全量均 0 漏洞。
- **PASS — 功能与目标环境**：最终 RC3 Windows 二进制 E2E 81/81（首屏 486.7 ms）、HTTP 安全 190/190、无参数双击冒烟 9/9；RC1→RC3、RC2→RC3、破坏后备份恢复、1 MiB 预算注入与恢复 4 场景全部通过（schema 自动迁移到 v3，收藏与计数保留，超预算 blocked/507 正常）。
- **PASS — 25k 性能与深分页**：schema v3 部分覆盖索引 + ANALYZE + 短词索引窗口快路径后，25,000 条数据四并发混合 5/5 次通过（P95 112.5–149.2 ms，QPS 63.9–71.5，0 错误；阈值 400 ms/QPS 15 未降低）；深分页 stars 第 900 页 P95 4.89 ms；短词 `q=ai` 深页 P95 56.6 ms；越界页正常返回空列表与精确 total。
- **PASS — 真实轮转复核与 Docker 真同步**：使用生产采集/数据库/GitHub 包真实调用 GitHub API 触发 rotate/defer 两轮，验证真实 403 限速等待重试、失效/404 删除、404 收藏 `invalidated_at` 保护、延迟重试 `next_retry_at` 与自动维护/备份；Ubuntu 22.04 QEMU guest 中 `openatlas:1.0.0-rc3` 容器内真实匿名 GitHub 同步 **80/80 success**（requests 87、seen/upserted 7300、new 2、约 659 s），同步期间搜索/浏览/收藏/退出重登全部可用，维护 ok 并生成备份；TLS 校验证书始终开启（仅只读挂载环境出网网关 CA，未关闭验证）。
- **PASS — 审阅包脱敏修复**：共享脱敏器支持任意层反斜杠转义，修复嵌套 JSON 字符串中 Windows 本地路径遗漏；回归自测通过，打包后独立校验再次扫描。
- **RC3 基线证据（1.0.0 沿用）**：以下验证在 1.0.0-rc3 上完成；1.0.0 仅变更版本标识并重建前端，未改动业务逻辑、schema、依赖与查询代码，故性能优化、真实轮转复核、Docker 真实同步与脱敏证据继续适用。
- **待验证（不按通过计）**：公网域名 ACME/Let's Encrypt 自动签发；正常网络主机（不注入测试环境网关 CA）上的 Docker 容器真实同步（本次容器测试环境为网关 TLS 拦截网络，证书验证保持开启）；Windows 真实桌面物理鼠标点击/托盘点击（自动化环境使用 Playwright headless 与 Win32 消息验证）；商业代码签名（未购买证书，SmartScreen 会提示未知发布者）；RC3/1.0.0 未重新执行 RC2 的 systemd+nginx/Caddy 反代端到端套件（沿用 RC2 历史证据，RC3 完成 Docker 容器真同步）。
- **公开状态**：2026-12-27 经用户明确授权，仓库已由私有改为公开，`1.0.0-rc3` 转正式版 `1.0.0` 并在 GitHub 发布正式版 Release。

## 文档索引

| 文档 | 内容 |
|---|---|
| `docs/01_M2_验证与选型实验报告.md` | M2 技术验证实验与选型依据 |
| `docs/02_需求规格.md` | 需求规格 |
| `docs/03_架构设计.md` | 系统架构 |
| `docs/04_API契约.md` | HTTP API 契约 |
| `docs/05_技术选型ADR.md` | 架构决策记录 |
| `docs/06_威胁模型与安全设计.md` | 威胁模型与安全设计 |
| `docs/07_测试标准与计划.md` | 测试标准与计划 |
| `docs/08_开发计划.md` | 里程碑与开发计划 |
| `docs/09_安装使用维护与卸载.md` | 安装、使用、维护、卸载说明 |
| `docs/10`–`docs/14` | RC3 功能/性能/安全/最终验收报告、已知问题与优化清单（历史基线证据） |
| `docs/15_1.0.0_正式版发布说明.md` | 1.0.0 GA 变更、GA 回归结果、遗留项与发布信息 |
| `deploy/README.md` | 服务器部署指南（Docker Compose / 裸机） |

## 许可证

OpenAtlas 以 [MIT License](LICENSE) 开源。第三方组件声明见 [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md)。