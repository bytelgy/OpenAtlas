# OpenAtlas 架构设计

版本：1.1.0

## 1. 总体架构

```
                 ┌──────────────────────── 单一 Go 二进制 ────────────────────────┐
 浏览器 ──HTTP(S)─▶│ net/http 路由 + 安全中间件 + 认证/会话/CSRF                 │
                 │        ├── 静态资源（embed web/dist，Vue 3 生产构建）          │
                 │        ├── /api/repos /api/meta /api/sync /api/auth ...       │
                 │        ├── GitHub Search 采集器（节流/退避/清洗/分类）         │
                 │        ├── 调度器（刷新、清理、备份、日志轮转、FTS 校验）      │
                 │        ├── 本地模式：launch token、托盘、浏览器打开、单实例   │
                 │        └── 服务器模式：Argon2id 登录、Cookie、CSRF、优雅退出   │
                 └───────────────────────────┬───────────────────────────────────┘
                                             │ database/sql（单连接写者，WAL）
                                    SQLite 3.54（repos + FTS5 trigram + 收藏）
```

- **本地与服务器共享**：`internal/server` HTTP API、`internal/database` 存储、`internal/github` 采集/分类、`web/dist` 前端与全部业务逻辑。
- **模式差异仅在外壳**：本地由 `local` 包管理单实例/令牌/托盘/浏览器；服务器由 `serve` 命令加载 `auth.json` 并要求登录。
- **无外部服务依赖**：不需要 Redis、消息队列、Node 运行时、Python、AI API 或付费服务。

## 2. 目录结构

```
openatlas/
├── cmd/openatlas/                 # 命令行入口：local / serve / passwd / maint / version
├── internal/
│   ├── app/                       # 配置、应用装配、生命周期、种子导入与调度器
│   ├── classifier/                # 分类与资源类型规则
│   ├── collector/                 # GitHub 同步、限速重试、轮转复核与维护任务
│   ├── database/                  # SQLite 迁移、查询、FTS、清理、备份与预算
│   ├── fileperm/                  # 文件权限与 Windows ACL
│   ├── github/                    # Search API 客户端与领域查询
│   ├── logging/                   # 轮转日志
│   ├── model/                     # 数据模型与 URL 校验
│   ├── server/                    # 路由、认证、CSRF、中间件与静态资源
│   └── tray/                      # Windows 托盘（其他平台为 stub）
├── web/                           # Vue 3 + TypeScript + Vite 前端
├── deploy/                        # Docker、Caddy、systemd 与部署脚本
├── docs/                          # 使用、架构、API 与安全文档
├── scripts/                       # 种子生成与性能测试数据工具
└── tests/                         # E2E、安全与性能测试脚本
```

## 3. 进程与生命周期

### 3.1 本地模式（默认命令 `openatlas`）

1. 解析参数，确定数据目录（默认 `%LOCALAPPDATA%\OpenAtlas`），初始化轮转日志。
2. 获取单实例锁（Windows Named Mutex `Local\OpenAtlasLocalInstance`）；若已存在，读取 `<data>/runtime.json` 中上次 URL（若进程仍存活且端口可连）并用浏览器打开，然后退出 0。
3. 打开/迁移 SQLite，初始化种子与调度器。
4. 选择端口：优先 `18180`；使用独占 socket 绑定 `127.0.0.1`，若被占用（包括外部服务占用）则尝试后续端口/系统分配的空闲端口，不依赖外部 `/health` 状态。Windows 绑定前设置 `SO_EXCLUSIVEADDRUSE`。
5. 生成 32 字节随机 launch token、初始化会话存储；启动 HTTP 服务。
6. 写入 `runtime.json`（端口、pid、local_url，权限 0600），创建托盘图标（Windows GUI 构建）；非 Windows 或 `--no-tray` 时等待信号。
7. 若未 `--no-browser`，用系统默认浏览器打开 `http://127.0.0.1:<port>/?launch=<token>`；`/?launch=` 由前端或后端交换为会话 Cookie。
8. 退出触发（托盘/Web `/api/app/shutdown`/系统信号/关机消息）→ 取消 context → 停止调度器 → `http.Server.Shutdown`（5 s）→ 关闭 SQLite（WAL checkpoint）→ 清理 runtime 文件/托盘/实例锁 → 退出 0。

优点：单进程，无子后端、无孤儿进程、无退出码歧义；端口与身份由同一进程掌握。

### 3.2 服务器模式（`openatlas serve`）

1. 读取 `--data-dir`（默认 `/data`）、`--listen`（默认 `0.0.0.0:8080`）及环境变量。
2. 必须有 `<data>/auth.json`（用户名 + Argon2id PHC 哈希，0600）；缺失则报错退出。
3. 打开/迁移 DB、启动调度器、启动 HTTP 服务；不启用托盘，不自动开浏览器，不启用本地 launch token。
4. 接收 SIGINT/SIGTERM 优雅退出。
5. 部署拓扑：`Caddy :80/:443` → 内部网络 `openatlas:8080`；app 容器不映射宿主端口；`/data` 持久卷。

## 4. 数据库设计（SQLite）

### 4.1 连接策略

- `modernc.org/sqlite`（纯 Go，无 cgo）。
- `SetMaxOpenConns(1)`、`SetMaxIdleConns(1)`：单写入者，避免 SQLITE_BUSY 与多写竞争；HTTP 请求串行通过连接池，查询为亚毫秒—几十毫秒级，个人部署足够。
- 连接初始化：`journal_mode=WAL`、`synchronous=NORMAL`、`foreign_keys=ON`、`busy_timeout=5000`、`wal_autocheckpoint=1000`。
- 所有写操作使用短事务；采集按查询分批 upsert。

### 4.2 表结构（schema version 3）

- `schema_migrations(version INTEGER PRIMARY KEY, applied_at TEXT)`；当前 `CurrentSchemaVersion = 3`，启动时按版本顺序自动迁移（v1 基础表 → v2 轮转复核/同步统计字段 → v3 性能索引与统计信息）。
- `repos`：GitHub ID 主键、`full_name UNIQUE`、owner/name/description/html_url/language/topics(JSON)/topics_text/category/resource_type/stars/forks/open_issues/license/archived/is_fork/三个 GitHub 时间/fetched_at/is_favorite/favorite_at/search_text，以及 v2 新增的 `last_reviewed_at`、`invalidated_at`。
- 基础索引：`stars DESC`、`github_pushed_at DESC`、`category`、`resource_type`、`language`、`archived`、`is_favorite, favorite_at`，以及 v2 的 `license`、`is_fork`、`is_favorite, last_reviewed_at`、`invalidated_at`。
- **v3 默认列表部分覆盖索引**（均带 `WHERE archived=0 AND is_fork=0`，在单事务中创建后执行 `ANALYZE repos` 刷新 `sqlite_stat1`）：
  - `idx_repos_default_stars(stars DESC, id ASC)`
  - `idx_repos_default_category_stars(category, stars DESC, id ASC)`
  - `idx_repos_default_fav_stars(is_favorite, stars DESC, id ASC)`
  - `idx_repos_default_pushed(COALESCE(NULLIF(github_pushed_at,''), github_updated_at) DESC, stars DESC, id ASC)`
  - `idx_repos_default_search_rank(search_text, full_name, topics_json, stars, id)`
- `repos_fts`：FTS5 外部内容表 `content='repos'`，列为 `name, full_name, description, topics_text, category, resource_type`，`tokenize='trigram'`。
- 三个同步触发器 `repos_ai` / `repos_ad` / `repos_au`（UPDATE OF 文本列）；任何采集更新/清理删除自动同步 FTS。
- `sync_runs`：运行状态、触发源、查询进度/失败/不完整数、请求数、入库/新增数、轮转复核计数、维护 JSON、`next_retry_at`、错误、起止时间。
- 维护（`Optimize` / 种子导入）执行 `ANALYZE`，保证查询规划器使用 v3 索引。

### 4.3 搜索执行策略

- 输入先拆词、trim、限长；构造参数化 SQL，不拼接用户输入到 SQL 字符串（FTS 短语仅做双引号转义后作为参数）。
- 全词长度 ≥3：`INNER JOIN repos_fts ON repos_fts.rowid = repos.id`，`repos_fts MATCH ?`，相关度用 `bm25(repos_fts)` 排序。
- 含短词（<3 runes）：对 `search_text` 做 `LIKE ? ESCAPE '\'`（每词一个条件 AND，统一小写），排序按名称精确/前缀/Star 回退；默认列表（未筛选、排除归档与 Fork）走 `INDEXED BY idx_repos_default_search_rank` 覆盖索引窗口取 ID（`COUNT(*) OVER()` 同时得到精确总数）再按主键回取行，避免深分页全表扫描 + 临时排序。
- 其他筛选/分页条件独立参数化；排序字段只允许白名单映射，绝不拼接用户值。
- `Count` 与 `List` 共用 WHERE 构造器；统一 `LIMIT/OFFSET`；深分页/越界页仍返回精确 `total` 与空列表。

### 4.4 FTS 一致性与维护

- 每次清理/采集结束后运行轻量检查：FTS 行数 == `repos` 行数、无孤儿 rowid、`INSERT INTO repos_fts(repos_fts) VALUES('integrity-check')` 不报错。
- 不一致时记录日志并执行 `INSERT INTO repos_fts(repos_fts) VALUES('rebuild')`，随后复检；测试用例覆盖删除/更新后 stale=0。

## 5. 采集、分类与调度

### 5.1 查询集与节流

- `internal/github/queries.go` 定义约 24 条 Search 查询（全领域热门 + 各主要领域 topic + AI Skill/Agent/MCP/插件关键词）。
- `Client.SearchRepositories(ctx, query, perPage=100, page=1)`；请求头带 `Accept: application/vnd.github+json`、`X-GitHub-Api-Version: 2022-11-28`、`User-Agent: OpenAtlas/<version>`；可选 `Authorization: Bearer <token>`。
- 请求前按限额等待：匿名最小间隔 6.5 s；带 Token 2.2 s；并解析 `X-RateLimit-Remaining/Reset` 与 `Retry-After`，遇 403/429 时等待后重试一次；上下文取消即停止。
- 解析时校验 `full_name`、构造 `html_url`、清洗 description/topics，过滤 fork，跳过非法记录。每页完成即 upsert 并更新 `sync_runs` 进度。
- 单次同步互斥；手动触发与定时任务互斥；网络失败记录 `failed/partial`，保留已有数据，调度器按 30 分钟重试。

### 5.2 分类

- 纯规则函数（无网络/AI），见需求规格 §5；规则表、权重和边界用例在 `internal/github/classify_test.go` 覆盖。
- 采集 upsert 时保留已有 `is_favorite`、`favorite_at`。

### 5.3 调度器

- 启动：初始化数据库；若为空导入种子（`internal/github/seed_repos.json`，真实抓取快照）。
- 启动后首次同步：已有种子时延迟约 10 秒（可配置），空库立即；随后按 `refresh_interval`（默认 12h）执行。
- 每次同步成功/部分成功后：执行清理（仓库上限、同步记录、FTS 校验）、容量检查（DB 字节 vs 软上限；超限裁剪 + VACUUM）、每日自动备份（保留 3 份）。
- 调度器 goroutine 受根 context 控制，退出时等待当前任务取消并结束（采集 HTTP 请求和 sleep 均可取消）。

## 6. HTTP 层与安全设计

详见 `06_威胁模型与安全设计.md` 与 `04_API契约.md`。

- `net/http.ServeMux` + Go 1.22 方法/路径模式（`GET /api/repos`、`PUT /api/repos/{id}/favorite` 等）。
- 中间件顺序：请求日志（脱敏）→ panic 恢复 JSON → 安全响应头 → Host/Origin 检查 → 认证（按路由）→ CSRF（修改请求）→ body 限长 → handler。
- 认证方式：
  - 本地：launch token → 内存会话（32 字节随机会话 ID）→ Cookie `oa_session`；
  - 服务器：用户名 + Argon2id 校验 → 同会话机制 + CSRF；登录失败限速（每 IP 5 次/5 分钟）。
- Cookie：`HttpOnly`、`SameSite=Strict`、`Path=/`；服务器模式 HTTPS 下 `Secure`；会话空闲/绝对过期（24h）。
- 静态资源：`embed.FS` 提供 `web/dist`；带 hash 的 assets 长缓存，`index.html` no-cache；SPA fallback 仅对非 `/api/`、非 `/auth/` 路径。
- 外链：后端校验并只输出 `https://github.com/...`。

## 7. 备份、容量与日志

- **备份**：`VACUUM INTO '<data>/backups/openatlas-YYYYMMDD-HHMMSS.db'`；迁移前与每日自动备份；保留最近 3 份；CLI `openatlas backup` 可导出到指定路径。
- **清理**：`max_repos` 超限时按 `is_favorite ASC, stars ASC, github_pushed_at ASC` 删除超额非收藏；收藏永不自动删除；删除只走 `DELETE` 语句以触发 FTS 同步。
- **软容量**：检查 `openatlas.db` + `-wal` 大小；超过 `db_soft_limit_mb` 时继续裁剪非收藏至 80% 上限并执行 `VACUUM`，记录前后字节数。
- **日志**：`logging.RotatingWriter`（5 MB × 3），结构化 key=value 文本；不写密码、Token、Cookie、launch token、请求 body；HTTP 访问日志仅方法/路径/状态/耗时/请求 ID。
- **优雅退出**：根 context 取消 → 调度器停止 → HTTP Shutdown → DB close；WAL 在关闭时 checkpoint。

## 8. 故障模式与恢复

| 故障 | 行为 |
|---|---|
| 首次启动无网络 | 使用内置种子正常提供服务；状态显示同步失败，按重试间隔重试 |
| GitHub 403/429 | 尊重重试时间/重置；退避等待一次；仍失败则本次部分失败，保留旧数据 |
| 查询超时/中断 | context 取消当前请求，记录失败，不写入半条记录（逐条 upsert 事务） |
| 进程崩溃/强杀 | WAL 保证已提交事务持久；重启打开 DB 并检查 FTS，必要时 rebuild |
| 数据库过大 | 清理非收藏低价值记录 + VACUUM + 自动备份；日志记录前后大小 |
| 迁移失败 | 迁移在事务内；失败回滚并保留旧版本，错误退出并提示备份路径 |
| 端口占用/外部服务 | 本地模式选择下一个空闲端口（独占绑定）；不会误把外部 200 当作本服务 |
| 重复启动 | 单实例锁存在 → 打开现有实例 URL 后退出，不创建第二个实例 |
| 磁盘写满 | SQLite 返回错误并记录；已有数据仍可读（只读失败返回结构化 500/503）；不崩溃退出 |

## 9. 部署拓扑

### 本地

`OpenAtlas.exe`（单文件，GUI 子系统 + 托盘）→ 用户默认浏览器访问 `http://127.0.0.1:<port>/`。数据在 `%LOCALAPPDATA%\OpenAtlas`。

### 服务器

```
Internet ──HTTPS 443──▶ Caddy (TLS/自动证书/安全头) ──HTTP 内部网络──▶ openatlas:8080
                                                                        └── /data 卷（SQLite+auth.json+backups+logs）
```

Compose 仅暴露 Caddy 的 80/443；openatlas 服务无 `ports` 映射到宿主；容器以非 root 用户运行；`/data` 权限仅该用户；健康检查走 `/api/health`。
