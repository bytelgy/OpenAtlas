# OpenAtlas

**免费、开源、面向个人的自部署开源项目发现工具** —— 以 GitHub 为主要资源来源，覆盖全领域开源项目及 AI 生态资源（MCP、Skill、Agent、Plugin、Prompt 等）。

> 当前版本：`1.0.0-rc1`（Release Candidate）。最终验证范围与待验证项见 `OpenAtlas_Final_Review.zip` / `docs/`。

## 核心特性

- **发现与浏览**：卡片式项目列表，展示简介、Topics、Stars、Forks、语言、许可证、最近更新时间、归档/Fork 标记。
- **分类与资源类型**：11 个固定分类 + 6 种资源类型自动分类，无需 AI 模型或任何付费 API。
- **搜索与筛选**：关键词搜索（中文短词自动 LIKE 回退，长词走 SQLite FTS5 trigram 索引）、分类、资源类型、语言、Stars、更新时间、归档状态、收藏、排序与分页。
- **收藏与跳转**：收藏保存在本地数据库，同步更新不会丢失；一键跳转 GitHub 仓库页面。
- **自动更新**：内置 44 条 GitHub Search 查询，支持手动同步与 12 小时自动刷新（可配置 1–168 小时），GitHub 限速自动等待重试。
- **资源自限**：数据库 700 MB 软上限、最多 25,000 个项目、最近 50 条同步记录、3 份轮转备份、5 MB × 3 日志轮转。
- **两种模式，同一份代码/界面/核心逻辑**：
  - **Windows 本地模式**：双击 `OpenAtlas.exe` 即用，无需安装开发环境；仅监听 `127.0.0.1`，自动打开浏览器，托盘图标支持安全退出。
  - **Linux 服务器模式**：独立运行，支持 Docker Compose + Caddy HTTPS 反代或裸机 systemd；Argon2id 登录、CSRF、登录限速、Host 白名单。
- **不做什么**：不安装、不执行、不测试收录的第三方项目，不托管代码，不依赖 AI 模型/付费服务运行。

## 快速开始

### 方式一：Windows 本地模式（普通用户）

1. 解压 `OpenAtlas_V1.0_Windows.zip` 到任意目录（建议非系统盘普通文件夹）。
2. 双击 `OpenAtlas.exe`，程序自动打开浏览器进入 OpenAtlas 页面。
3. 系统托盘出现 OpenAtlas 图标：右键菜单可「打开 OpenAtlas」或「退出 OpenAtlas」；也可在页面右上角点击退出按钮安全退出。
4. 数据保存在 `%LOCALAPPDATA%\OpenAtlas\`（可用环境变量 `OPENATLAS_DATA_DIR` 覆盖）；卸载时删除该目录即可（先退出程序）。

可选命令行参数（高级用户）：

```text
OpenAtlas.exe [local] [--data-dir DIR] [--port 38124] [--no-browser] [--no-tray]
              [--no-scheduler] [--refresh-hours N]
```

### 方式二：Linux 服务器模式（Docker Compose + Caddy，推荐）

```bash
# 在项目根目录（含 deploy/ 的目录）
cp deploy/.env.example deploy/.env    # 编辑 OPENATLAS_DOMAIN / OPENATLAS_ALLOWED_HOSTS / GITHUB_TOKEN
docker compose -f deploy/docker-compose.yml --env-file deploy/.env build
# 初始化管理员口令（至少 12 字符，写入数据卷 /data/auth.json）
docker compose -f deploy/docker-compose.yml --env-file deploy/.env run --rm \
  --entrypoint /usr/local/bin/openatlas openatlas passwd --data-dir /data
docker compose -f deploy/docker-compose.yml --env-file deploy/.env up -d
```

浏览器访问 `https://<OPENATLAS_DOMAIN>`，用户名 `admin` 与设置的口令登录。详见 [deploy/README.md](deploy/README.md)。

> 只有 Caddy 发布 80/443；OpenAtlas 应用容器不映射宿主端口，只监听内部网络 `openatlas:8080`。

### 方式三：裸机 Linux 二进制

参见 [deploy/README.md](deploy/README.md) 与 [docs/09_安装使用维护与卸载.md](docs/09_安装使用维护与卸载.md)，使用 `openatlas passwd` 生成 `auth.json`，`openatlas serve --data-dir ... --listen 127.0.0.1:8080` 启动，前置 Caddy/Nginx 提供 HTTPS。

## 技术栈

| 层 | 选型 | 说明 |
|---|---|---|
| 后端 | Go 1.26（标准库 `net/http`） | 单二进制、跨平台、低内存 |
| 数据库/搜索 | modernc.org/sqlite v1.64.0（SQLite 3.54.1，纯 Go 无 cgo）+ FTS5 trigram | 单文件、WAL、免运维 |
| 前端 | Vue 3.5 + TypeScript 5.7 + Vite 6（产物嵌入二进制） | 无外部 CDN、CSP `script-src 'self'` |
| Windows 托盘 | github.com/getlantern/systray v1.2.2 | 仅 Windows 构建引用 |
| 服务器反代 | Caddy 2（Compose 中提供） | 自动 HTTPS |
| 认证 | Argon2id（64 MiB, t=3, p=2）+ 会话 Cookie + CSRF Token | 仅服务器模式 |

## 目录结构

```text
openatlas/
├── cmd/openatlas/          # CLI 入口：local(默认)/serve/passwd/maint/version
├── internal/
│   ├── app/                # 应用壳：RunLocal/RunServer/RunMaintenance、种子导入、平台适配
│   ├── classifier/         # 分类与资源类型规则（确定性、无 AI）
│   ├── collector/          # GitHub 同步、限速重试、维护作业
│   ├── database/           # SQLite schema/迁移、FTS、CRUD、清理、备份、VACUUM
│   ├── github/             # GitHub Search API 客户端与 44 条查询
│   ├── logging/            # 轮转日志 writer
│   ├── model/              # 数据模型与 URL 校验
│   ├── server/             # HTTP 路由、认证、会话、限速、安全头、静态资源
│   └── tray/               # Windows 托盘（非 Windows 为 stub）
├── web/                    # Vue 3 前端源码 + 构建产物 dist（embed）
├── deploy/                 # Dockerfile、docker-compose.yml、Caddyfile、systemd、setup.sh
├── docs/                   # 需求、架构、API 契约、ADR、威胁模型、测试/开发计划、运维手册
├── scripts/seedgen/        # 种子目录生成工具（抓取 GitHub Search 构建 catalog.json.gz）
├── tests/                  # E2E 与性能/安全验证脚本及证据
├── go.mod / go.sum
├── LICENSE / THIRD_PARTY_NOTICES.md / CHANGELOG.md
```

## 开发与构建

前置：Go 1.26+、Node.js 22+（仅构建前端时需要）。

```bash
# 1. 构建前端（产物进入 web/dist，被 Go embed 嵌入）
cd web
npm ci
npm run build
cd ..

# 2. 运行测试
go test ./... -count=1

# 3. 构建本机二进制
go build -trimpath -ldflags="-s -w" -o openatlas ./cmd/openatlas

# 4. Windows GUI 子系统二进制（双击不弹控制台）
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -H=windowsgui" -o OpenAtlas.exe ./cmd/openatlas

# 5. Linux 服务器二进制（纯 Go、无 cgo）
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o openatlas-linux-amd64 ./cmd/openatlas
```

国内网络可设置 `GOPROXY=https://goproxy.cn,direct` 与 npm registry `https://registry.npmmirror.com`。

### 重新生成内置种子目录（可选）

```bash
go run ./scripts/seedgen --out ./internal/app/seed/catalog.json.gz
# 设置 GITHUB_TOKEN 可显著加快抓取；匿名模式受 10 次/分钟限制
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
| `OPENATLAS_DATA_DIR` | Windows：`%LOCALAPPDATA%\OpenAtlas`；服务器：`./data` | 数据目录（DB、备份、日志） |
| `OPENATLAS_LISTEN` | `127.0.0.1:8080` | 服务器监听地址（`serve`） |
| `OPENATLAS_ALLOWED_HOSTS` | 空 | 服务器模式 Host 白名单，逗号分隔，支持 `*.example.com`；loopback 与 IP 字面量始终允许 |
| `OPENATLAS_TRUST_PROXY` | 关闭 | 设为 `1`/`true` 时信任反向代理的 `X-Forwarded-Proto`/`X-Forwarded-For`（必须部署在可信反代之后） |
| `OPENATLAS_COOKIE_SECURE` | 开启 | 服务器模式 Cookie `Secure` 属性；仅本机无 TLS 调试时才设为 `false` |
| `OPENATLAS_REFRESH_HOURS` | `12` | 自动刷新间隔（1–168 小时） |
| `GITHUB_TOKEN` / `GH_TOKEN` | 空 | 可选 GitHub Token，提高 API 限额（匿名 10 次/分钟 → Token 30 次/分钟） |

## 数据、备份与卸载

- Windows 本地数据目录：`%LOCALAPPDATA%\OpenAtlas\`；结构：`openatlas.db`、`backups/`、`logs/openatlas.log*`、`runtime.json`（退出自动删除）。
- 服务器数据卷：Docker 命名卷 `openatlas_data`（容器内 `/data`）；裸机默认 `/var/lib/openatlas`。
- 状态库包含：`repos`、`repos_fts`（FTS5 trigram）、`sync_runs`、`schema_migrations`。
- 维护命令：`openatlas maint --data-dir <DIR> --prune-sync --trim --vacuum --backup --integrity --optimize`；同步结束后也会自动执行裁剪/软上限/VACUUM/备份/优化。
- 完整安装、使用、备份恢复、升级与卸载说明见 [docs/09_安装使用维护与卸载.md](docs/09_安装使用维护与卸载.md)。

## 安全设计要点

- 本地模式：仅绑定 `127.0.0.1`（`SO_EXCLUSIVEADDRUSE` 独占端口，端口占用时回退随机回环端口）；每次启动生成随机一次性启动令牌，经 `/auth/local?token=...` 换取 `HttpOnly; SameSite=Strict` 会话 Cookie；Host 仅允许 `127.0.0.1` / `localhost`；不提供远程 API 退出能力（仅本地 `/api/app/shutdown`）。
- 服务器模式：`/auth/local` 与 `/api/auth/local` 返回 404；Argon2id 口令哈希；登录失败 5 次/5 分钟/IP 锁定 5 分钟；不安全方法要求同源 + `X-CSRF-Token`；CSP、HSTS、`X-Content-Type-Options`、`X-Frame-Options: DENY`、Referrer-Policy 等安全头；请求体 64 KiB 上限；未知字段拒绝；不记录查询串/令牌/口令/IP。
- 外链仅允许 `https://github.com/<owner>/<repo>`，前端不渲染远程 HTML/Markdown，不执行第三方项目代码。
- 详见 [docs/06_威胁模型与安全设计.md](docs/06_威胁模型与安全设计.md) 与最终安全审查报告。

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
| `deploy/README.md` | 服务器部署指南（Docker Compose / 裸机） |

## 许可证

OpenAtlas 以 [MIT License](LICENSE) 开源。第三方组件声明见 [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md)。