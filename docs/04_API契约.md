# OpenAtlas HTTP API 契约

版本：v1（1.0.0-rc3）  
所有响应均为 `application/json; charset=utf-8`（静态资源除外）。错误体统一：

```json
{"error":{"code":"invalid_request","message":"page_size must be between 1 and 100"}}
```

## 1. 通用约定

- 认证：除 `GET /api/health`、`POST /api/auth/login`、`GET /auth/local`、`POST /api/auth/local` 与静态资源外，全部 API 需要有效会话 Cookie `oa_session`。
- CSRF：除登录、本地 token 交换、`POST /api/app/reopen` 以外的 `POST/PUT/PATCH/DELETE` 请求必须带 `X-CSRF-Token` 头，值来自登录响应或 `GET /api/auth/session`。
- 时间：全部为 UTC RFC3339 字符串。
- 分页参数：`page` 默认 1，最小 1；`page_size` 默认 24，范围 1–100。
- 不设置宽松 CORS；只接受同源请求（经可信反代时由 `X-Forwarded-*` 还原来源，见 `OPENATLAS_TRUST_PROXY` / `OPENATLAS_TRUSTED_PROXY_CIDRS`）。
- Host 必须在 `OPENATLAS_ALLOWED_HOSTS` 白名单内，否则 `403 forbidden_host`。
- 请求体上限 64 KiB；未知 JSON 字段拒绝。

## 2. 健康检查（公开）

`GET /api/health` → `200`

```json
{"status":"ok","service":"openatlas","version":"1.0.0-rc3","time":"2026-12-25T15:00:00Z"}
```

不返回数据库、路径、认证等敏感信息。

## 3. 认证与会话

### 3.1 本地启动交换

`GET /auth/local?token=<launch_token>`（仅本地模式）

- 成功：创建本地会话，设置 `oa_session` Cookie，`302` 跳转 `/`。
- 启动/控制令牌为**一次性**：重放同一 token 返回 `401`；缺失/错误同样 `401`，不泄露其他信息。
- 服务器模式：该路径与 `POST /api/auth/local` 返回 `404`。
- 本地 UI 在入口读取 `?launch=` 后可调用 `POST /api/auth/local` 完成交换；无论路径如何，令牌成功消费后立即失效。
- 日志不记录完整登录 URL、token 或控制令牌。

### 3.2 本地实例重开（仅本地模式）

`POST /api/app/reopen`（不需要 Cookie/CSRF，但需要 `X-OpenAtlas-Control` 头匹配 `runtime.json` 中的 `control_token`）

- 成功 `200`：

```json
{"login_url":"/auth/local?token=<一次性短时令牌>","expires_in_seconds":600}
```

- 控制令牌缺失/错误：`403 {"error":{"code":"forbidden",...}}`。
- 服务器模式：`404`。
- `login_url` 只能消费一次；日志不记录该 URL/token。

### 3.3 登录（服务器模式）

`POST /api/auth/login`（仅服务器模式）

请求：`{"username":"admin","password":"..."}`  
成功 `200`：

```json
{"user":"admin","role":"admin","mode":"server","csrf_token":"<hex>","expires_at":"2026-12-25T15:00:00Z"}
```

- 失败：`401 {"error":{"code":"invalid_credentials","message":"用户名或密码错误"}}`。
- 限速：同一 IP 连续失败 5 次后 `429`，带 `Retry-After`（秒）。全局 Argon2 并发门限超出时返回 `429`/`503` 并带 `Retry-After`。
- 本地模式调用返回 `404`。

### 3.4 会话信息

`GET /api/auth/session`（需要认证）

```json
{"authenticated":true,"user":"local","role":"owner","mode":"local","csrf_token":"<hex>","version":"1.0.0-rc3","expires_at":"..."}
```

未认证返回 `401`。前端启动时调用此接口判断显示主界面还是登录页。

### 3.5 登出

`POST /api/auth/logout`（需要认证 + CSRF）→ `204`，销毁会话并清除 Cookie。

## 4. 项目查询

### 4.1 列表/搜索

`GET /api/repos`

| 参数 | 类型 | 默认 | 说明 |
|---|---|---|---|
| `q` | string | 空 | 搜索关键词，最多 200 字符，拆词最多 8 个、每个截断/拒绝 >64 字符 |
| `category` | string | 空 | 分类编码，白名单（19 类） |
| `resource_type` | string | 空 | 资源类型编码，白名单 |
| `language` | string | 空 | 语言名（区分大小写按存储值精确匹配） |
| `license` | string | 空 | 许可证精确值；`unknown` 匹配 GitHub 未识别/为空，`other` 匹配 GitHub 标为 Other，其他为 SPDX/原始值 |
| `min_stars` | int | 0 | ≥0，最大 10,000,000 |
| `updated_days` | int | 0 | 0=不限；1/7/30/90/365，按 `github_pushed_at` |
| `archived` | string | `exclude` | `exclude` / `include` / `only` |
| `fork` | string | `exclude` | `exclude` / `include` / `only`；默认排除 Fork |
| `favorite` | bool | false | `1`/`true` 仅收藏 |
| `sort` | string | `relevance` | `relevance` / `stars` / `pushed` / `name` |
| `page` | int | 1 | ≥1 |
| `page_size` | int | 24 | 1–100 |

响应 `200`：

```json
{
  "items": [
    {
      "id": 123,
      "full_name": "owner/repo",
      "owner": "owner",
      "name": "repo",
      "description": "简介",
      "html_url": "https://github.com/owner/repo",
      "language": "Go",
      "topics": ["ai","mcp"],
      "category": "ai",
      "category_label": "AI 与智能体",
      "resource_type": "mcp",
      "resource_type_label": "MCP 服务",
      "stars": 12345,
      "forks": 678,
      "open_issues": 12,
      "license": "MIT",
      "archived": false,
      "is_favorite": true,
      "invalidated_at": "",
      "github_created_at": "2024-01-01T00:00:00Z",
      "github_updated_at": "2026-12-20T00:00:00Z",
      "github_pushed_at": "2026-12-19T00:00:00Z",
      "fetched_at": "2026-12-24T15:00:00Z"
    }
  ],
  "total": 1432,
  "page": 1,
  "page_size": 24,
  "total_pages": 60,
  "query": {"q":"mcp","category":"","resource_type":"","language":"","license":"","min_stars":0,"updated_days":0,"archived":"exclude","fork":"exclude","favorite":false,"sort":"relevance"}
}
```

错误：非法参数 `400`（`invalid_request`）。中文短词（<3 字符）自动回退 LIKE 扫描；长词与中文标签走 FTS5 trigram。

### 4.2 单个项目

`GET /api/repos/{id}` → `200` 返回单个项目对象；不存在 `404 {"error":{"code":"not_found",...}}`。

### 4.3 收藏/取消收藏

`PUT /api/repos/{id}/favorite`（CSRF）

请求：`{"favorite":true}`  
响应 `200`：`{"id":123,"is_favorite":true,"favorite_at":"..."}`。不存在 `404`。  
当 `storage.blocked=true` 时返回 `507 {"error":{"code":"storage_blocked",...}}`，不静默删除收藏。

## 5. 元数据与筛选项

`GET /api/meta`（需要认证）

```json
{
  "version":"1.0.0-rc3",
  "mode":"local",
  "total_repos": 5603,
  "favorite_count": 5,
  "seed_generated_at":"2026-12-25T13:57:27Z",
  "categories": [{"value":"ai","label":"AI 与智能体","count":959}],
  "resource_types": [{"value":"project","label":"公开项目","count":1029}],
  "languages": [{"value":"Python","label":"Python","count":700}],
  "licenses": [{"value":"unknown","label":"许可未知（GitHub 未识别）","count":439}],
  "last_sync": {
    "id": 12, "status":"success", "trigger":"manual",
    "started_at":"...", "finished_at":"...",
    "queries_done": 80, "queries_total": 80,
    "queries_failed": 0, "queries_incomplete": 0,
    "requests": 98, "repos_seen": 7300, "repos_upserted": 7300, "repos_new": 0,
    "review_checked": 0, "review_invalidated": 0, "review_deferred": 0,
    "next_retry_at":"", "error_message":""
  },
  "last_success": {"id":12,"finished_at":"..."},
  "storage": {
    "total_bytes": 40116019,
    "budget_bytes": 1073741824,
    "db_bytes": 40115120,
    "db_main_bytes": 19853312,
    "backups_bytes": 0,
    "logs_bytes": 697,
    "other_bytes": 202,
    "db_soft_limit_bytes": 734003200,
    "max_repos": 25000,
    "blocked": false
  },
  "sync_running": false,
  "maintenance_running": false,
  "features": {"local_shutdown": true, "can_sync": true},
  "server_time": "2026-12-25T15:00:00Z"
}
```

- `storage.total_bytes` 覆盖数据目录内 DB + WAL/SHM + 备份 + 日志 + 其他普通文件；预算默认 1 GiB。
- `storage.blocked=true` 时 `storage.block_reason` 给出原因，`features.can_sync=false`，同步/收藏写入被 `507 storage_blocked` 拒绝。
- 种子生成时间 `seed_generated_at` 与最后尝试 `last_sync`、最后成功 `last_success` 分开暴露。

## 6. 同步、维护与退出

### 6.1 触发同步

`POST /api/sync`（CSRF，空 body）

- 已启动：`202 {"started":true,"run_id":13,"message":"同步任务已启动"}`（后台异步执行）。
- 已有同步任务运行：`409 {"error":{"code":"sync_in_progress","message":"已有同步任务正在运行"}}`。
- 存储预算写入保护：`507 {"error":{"code":"storage_blocked",...}}`。
- 服务器无网络/上游错误由后台运行记录，不在本响应返回。

### 6.2 同步状态

`GET /api/sync/status`（需要认证）

```json
{
  "running": true,
  "maintenance_running": false,
  "run": {
    "id": 13, "status":"running", "trigger":"manual",
    "started_at":"...", "finished_at":"",
    "queries_total":80, "queries_done":5, "queries_failed":0, "queries_incomplete":0,
    "requests":5, "repos_seen":500, "repos_upserted":500, "repos_new":12,
    "review_checked":0, "review_invalidated":0, "review_deferred":0,
    "next_retry_at":"", "error_message":""
  },
  "last_success": {"id":12,"finished_at":"..."}
}
```

无运行记录时 `run` 为 `null`。`status` 为 `success` / `partial` / `failed` / `running`；`partial`（例如匿名限流导致部分查询失败）记录 `queries_failed`、`next_retry_at` 与 `maintenance_json`。历史最多保留 50 条。

### 6.3 手动维护

`POST /api/maintenance`（CSRF，空 body，同步/维护互斥）

返回维护报告 JSON：`status`（ok/blocked/error）、`blocked`、`block_reason`、`repos_trimmed/repos_remaining`、`favorites`、`soft_limit_removed`、`vacuumed`、`backup_file`、`backup_skipped`、`backups_removed`、`total_bytes_before/after`、`budget_bytes`、`db_soft_limit_bytes`、`fts_stale`、`notes`。  
已有同步/维护运行返回 `409`；预算仍无法满足时报告 `status=blocked` 且 `blocked=true`（HTTP 200 报告结果）。离线 CLI 对同一工作提供 `openatlas maint --data-dir <DIR> ...`；运行中受单实例锁保护。

### 6.4 本地应用退出

`POST /api/app/shutdown`（CSRF，仅本地模式；服务器模式返回 `403 code=forbidden`）

- 响应 `202 {"shutting_down":true}`。
- 响应发出后约 200 ms 触发优雅退出；前端显示“已退出，可关闭页面”。

## 7. 静态资源与 SPA

- `/`、`/index.html`：返回构建后的 `index.html`，`Cache-Control: no-cache`。
- `/assets/*`：带内容 hash 的 JS/CSS，`Cache-Control: public, max-age=31536000, immutable`。
- 其他非 `/api/`、非 `/auth/` 的 GET 路径：SPA fallback 到 `index.html`。
- `/api/*` 未匹配：JSON `404`；方法不匹配：`405`。

## 8. 安全响应头（所有 HTML/API 响应）

- `Content-Security-Policy: default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self'; connect-src 'self'; frame-ancestors 'none'; base-uri 'self'; form-action 'self'`
- `Strict-Transport-Security: max-age=31536000`（HTTPS/可信反代场景）
- `X-Content-Type-Options: nosniff`
- `X-Frame-Options: DENY`
- `Referrer-Policy: no-referrer`
- `Permissions-Policy: camera=(), microphone=(), geolocation=()`
- `Cache-Control` 对 API：`no-store`。

## 9. 错误码一览

| HTTP | code | 说明 |
|---:|---|---|
| 400 | `invalid_request` | 参数/JSON 非法 |
| 401 | `unauthenticated` / `invalid_credentials` | 未登录/凭据错误/启动令牌失效或重放 |
| 403 | `csrf_failed` / `forbidden_origin` / `forbidden_host` / `forbidden` | 安全校验失败、控制令牌错误或模式禁止 |
| 404 | `not_found` | 资源不存在/路径不存在 |
| 405 | `method_not_allowed` | 方法不允许 |
| 409 | `sync_in_progress` | 同步/维护互斥 |
| 413 | `payload_too_large` | 请求体过大 |
| 429 | `too_many_requests` | 登录失败限速/Argon2 并发门限 |
| 500 | `internal_error` | 内部错误（不返回堆栈/路径） |
| 503 | `service_unavailable` | 数据库繁忙/不可用/并发门限 |
| 507 | `storage_blocked` | 数据目录超出总预算，写入保护激活 |