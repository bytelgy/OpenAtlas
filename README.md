# OpenAtlas

OpenAtlas 是一款免费、开源、面向个人自部署的 GitHub 开源项目发现与目录管理工具。项目使用 **Go + SQLite + Vue** 构建，提供 Windows 桌面与 Linux 服务器两种运行模式，单二进制即可运行，不依赖外部数据库、Redis、消息队列或云端 AI 服务。

> 当前版本：`1.0.0`（2026-12-27）
>
> 项目主页：<https://github.com/bytelgy/OpenAtlas>  
> 发布与下载：<https://github.com/bytelgy/OpenAtlas/releases/tag/v1.0.0>

## 功能特性

- **项目发现与浏览**：内置 5,603 个 GitHub 开源项目的分类快照，覆盖 AI 生态（MCP、Skill、Agent、Plugin、Prompt 等）及 20 个技术领域，首次启动即可离线使用。
- **分类与资源类型**：19 个固定分类与 6 种资源类型，完全基于确定性规则，不调用 AI 模型或付费 API。
- **搜索与筛选**：支持关键词、分类、资源类型、编程语言、Stars、更新时间、归档状态、Fork 状态、许可证与收藏筛选；中文短词使用 LIKE 回退，长词使用 SQLite FTS5 trigram 索引。
- **收藏与跳转**：收藏保存在本地 SQLite 数据库，同步、清理和维护不会删除收藏；项目链接严格限定为 `https://github.com/<owner>/<repo>`。
- **数据同步与复核**：内置 80 条 GitHub Search 查询（20 个领域），支持手动同步与可配置的定时刷新（默认 12 小时）；支持 GitHub API 限速等待与重试、失败后延迟重试，并对已收录记录进行有界轮转复核。
- **资源预算保护**：默认应用数据总预算 1 GiB、数据库软上限 700 MiB、最多 25,000 条项目记录；预算无法回收时进入写入保护，不静默删除收藏。
- **双模式运行**：
  - **Windows 本地模式**：双击 `OpenAtlas.exe` 使用，仅监听 `127.0.0.1`，支持系统托盘与一次性本机登录令牌。
  - **Linux 服务器模式**：提供 Docker Compose + Caddy 部署模板与裸机 systemd + Nginx/Caddy 部署方案，使用 Argon2id 管理员登录、CSRF 防护、安全响应头与会话管理。
- **不做什么**：不安装、不执行、不测试所收录的第三方项目，不托管代码，也不在运行时依赖 AI 服务或付费接口。

## 技术栈

| 模块 | 技术 |
|---|---|
| 后端 | Go 1.26，标准库 `net/http` |
| 数据库与搜索 | SQLite（`modernc.org/sqlite`，纯 Go 无 cgo）+ FTS5 trigram |
| 前端 | Vue 3 + TypeScript + Vite，构建产物嵌入二进制 |
| Windows 托盘 | `github.com/getlantern/systray` |
| 服务器反向代理 | Caddy 2（Docker Compose 模板）或 Nginx |
| 认证 | Argon2id（服务器模式）+ 一次性本地令牌 + 会话 Cookie + CSRF Token |

## 快速开始

### Windows 本地模式

1. 从 [Releases](https://github.com/bytelgy/OpenAtlas/releases/tag/v1.0.0) 下载 `OpenAtlas_1.0.0_Windows.zip` 并解压到普通文件夹。
2. 双击 `OpenAtlas.exe`，程序会初始化本地数据并自动打开默认浏览器。
3. 在页面右上角点击「退出 OpenAtlas」，或右键系统托盘图标选择退出。
4. 数据保存在 `%LOCALAPPDATA%\OpenAtlas\`（可通过 `OPENATLAS_DATA_DIR` 覆盖）。

可选命令行参数：

```text
OpenAtlas.exe [local] [--data-dir DIR] [--port -1] [--no-browser] [--no-tray]
              [--no-scheduler] [--refresh-hours N] [--web-dir DIR]
```

### Docker Compose 部署（Linux 服务器）

从 Release 的 `OpenAtlas_1.0.0_Server.zip` 解压后，在包根目录执行：

```bash
cp deploy/.env.example deploy/.env
# 编辑 deploy/.env：设置 OPENATLAS_DOMAIN、OPENATLAS_ALLOWED_HOSTS，可选 GITHUB_TOKEN

docker compose -f deploy/docker-compose.yml --env-file deploy/.env build

docker compose -f deploy/docker-compose.yml --env-file deploy/.env run --rm \
  --entrypoint /usr/local/bin/openatlas openatlas passwd --data-dir /data

docker compose -f deploy/docker-compose.yml --env-file deploy/.env up -d
```

浏览器访问 `https://<OPENATLAS_DOMAIN>`，使用用户名 `admin` 与设置的管理员口令登录。详细配置、备份恢复与升级步骤见 [deploy/README.md](deploy/README.md)。

### 裸机 Linux 部署

使用 `deploy/setup.sh` 可自动创建系统用户、数据目录、systemd 服务及管理员口令，并按安全默认值仅监听 `127.0.0.1:8080`，由前置 Nginx 或 Caddy 终止 TLS。手工部署可使用 `deploy/openatlas.service` 作为 systemd 单元模板。完整说明见 [deploy/README.md](deploy/README.md)。

## 配置

| 环境变量 | 默认值 | 说明 |
|---|---|---|
| `OPENATLAS_DATA_DIR` | Windows：`%LOCALAPPDATA%\OpenAtlas`；服务器：`./data` | 数据目录（数据库、备份、日志、`auth.json` 等） |
| `OPENATLAS_LISTEN` | `127.0.0.1:8080` | 服务器模式监听地址 |
| `OPENATLAS_ALLOWED_HOSTS` | 空 | Host 白名单，逗号分隔，支持 `*.example.com` 通配 |
| `OPENATLAS_TRUST_PROXY` | 关闭 | 位于可信反向代理之后时启用，信任 `X-Forwarded-Proto` 等代理头 |
| `OPENATLAS_TRUSTED_PROXY_CIDRS` | 空 | 允许注入代理头的源 IP/CIDR 列表 |
| `OPENATLAS_COOKIE_SECURE` | 开启 | 服务器模式 Cookie `Secure` 属性；仅本机无 TLS 调试时关闭 |
| `OPENATLAS_REFRESH_HOURS` | `12` | 自动刷新间隔（1–168 小时） |
| `OPENATLAS_TOTAL_BUDGET_MB` | `1024` | 应用数据总预算（MiB） |
| `OPENATLAS_DB_SOFT_LIMIT_MB` | `700` | 数据库软上限（MiB） |
| `GITHUB_TOKEN` / `GH_TOKEN` | 空 | 可选 GitHub Token，用于提高 API 速率限制；不会写入数据库或日志 |

## 数据、备份与维护

- Windows 数据目录默认位于 `%LOCALAPPDATA%\OpenAtlas\`，包含 `openatlas.db`、`backups/`、`logs/`、`runtime.json` 等。
- 服务器模式在同步结束后自动执行同步记录清理、上限裁剪、预算检查、一致性备份与数据库优化；备份最多保留 3 份，预算不足时自动减少。
- 离线维护命令：

```bash
openatlas maint --data-dir <DIR> --prune-sync --trim --vacuum --backup --integrity --optimize
```

完整的安装、使用、维护、备份恢复、升级与卸载说明见 [docs/usage.md](docs/usage.md)。

## 从源码构建

前置依赖：Go 1.26.x、Node.js 22+（仅构建前端时需要）。

```bash
# 构建前端（产物输出到 web/dist，由 Go embed 嵌入二进制）
cd web && npm ci && npm run build && cd ..

# 运行测试
go test ./... -count=1

# 本机或 Linux 服务器二进制
CGO_ENABLED=0 go build -trimpath -buildvcs=false -ldflags="-s -w" -o openatlas ./cmd/openatlas

# Windows GUI 二进制
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -buildvcs=false \
  -ldflags="-s -w -H=windowsgui" -o OpenAtlas.exe ./cmd/openatlas

# Linux amd64 二进制
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -buildvcs=false \
  -ldflags="-s -w" -o openatlas-linux ./cmd/openatlas
```

### 重新生成内置项目快照（可选）

```bash
# 需要可访问 api.github.com；匿名访问受 GitHub Search API 速率限制
go run ./scripts/seedgen --out ./internal/app/seed/catalog.json.gz
```

## 测试

仓库包含以下测试与验证脚本：

```bash
go test ./... -count=1

# 端到端测试（需先准备前端构建产物及可执行文件）
python tests/e2e/run_e2e.py --help

# 安全基线检查
python tests/security/check_security.py --help

# API 性能测试
python tests/perf/bench_api.py --help
```

## 项目结构

```text
openatlas/
├── cmd/openatlas/          # 命令行入口：local / serve / passwd / maint / version
├── internal/
│   ├── app/                # 应用装配、生命周期、种子导入与调度器
│   ├── classifier/         # 19 个分类与 6 种资源类型的规则分类器
│   ├── collector/          # GitHub 同步、限速重试、轮转复核与维护任务
│   ├── database/           # SQLite schema、迁移、FTS、查询、备份与预算控制
│   ├── fileperm/           # 文件权限与 Windows ACL 设置
│   ├── github/             # GitHub Search API 客户端与领域查询定义
│   ├── logging/            # 日志轮转
│   ├── model/              # 数据模型与 URL 校验
│   ├── server/             # HTTP 路由、认证、会话、安全中间件与静态资源
│   └── tray/               # Windows 系统托盘
├── web/                    # Vue 3 前端源码与构建产物
├── deploy/                 # Docker、Caddy、systemd 与部署脚本
├── docs/                   # 使用、架构、API 与安全文档
├── scripts/                # 种子生成与性能测试数据工具
├── tests/                  # E2E、安全与性能测试脚本
├── CHANGELOG.md
├── CONTRIBUTING.md
├── SECURITY.md
├── THIRD_PARTY_NOTICES.md
└── LICENSE
```

## 文档

| 文档 | 说明 |
|---|---|
| [docs/usage.md](docs/usage.md) | 安装、使用、配置、维护、备份恢复与卸载 |
| [docs/architecture.md](docs/architecture.md) | 系统架构与数据模型 |
| [docs/api.md](docs/api.md) | HTTP API 说明 |
| [docs/security-model.md](docs/security-model.md) | 威胁模型与安全设计 |
| [deploy/README.md](deploy/README.md) | Linux 服务器部署指南 |

## 参与贡献

欢迎提交 Issue 与 Pull Request。参与开发前请阅读 [CONTRIBUTING.md](CONTRIBUTING.md)。

## 安全

如发现安全问题，请按照 [SECURITY.md](SECURITY.md) 中的方式私下报告，不要直接公开漏洞细节。

## 许可证

OpenAtlas 使用 [MIT License](LICENSE) 开源。第三方组件声明见 [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md)。