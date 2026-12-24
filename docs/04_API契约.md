# OpenAtlas HTTP API 契约

版本：v1（1.0-RC1）  
所有响应均为 `application/json; charset=utf-8`（静态资源除外）。错误体统一：

```json
{"error":{"code":"invalid_request","message":"page_size must be between 1 and 100"}}
```

## 1. 通用约定

- 认证：除 `GET /api/health`、`POST /api/auth/login`、`GET /auth/local` 与静态资源外，全部 API 需要有效会话 Cookie `oa_session`。
- CSRF：除登录、本地 token 交换以外的 `POST/PUT/PATCH/DELETE` 请求必须带 `X-CSRF-Token` 头，值来自会话信息接口（登录响应或 `GET /api/auth/session`）。
- 时间：全部为 UTC RFC3339 字符串。
- 分页参数：`page` 默认 1，最小 1；`page_size` 默认 24，范围 1–100。
- 不设置宽松 CORS；只接受同源请求。
- 请求体上限 64 KiB。

## 2. 健康检查（公开）

`GET /api/health` → `200`

```json
{"status":"ok","service":"openatlas","version":"1.0.0-rc1","time":"2026-12-24T15:00:00Z"}
```

不返回数据库、路径、认证等敏感信息。

## 3. 认证与会话

### 3.1 本地启动交换

`GET /auth/local?token=<launch_token>`（仅本地模式）

- 成功：创建本地会话，设置 `oa_session` Cookie，`302` 跳转 `/`。
- token 缺失/错误：`401` 纯文本或 JSON 错误；不泄露其他信息。
- 服务器模式：该路径返回 `404`。

本地 UI 也可在入口读取 `?launch=` 后调用 `POST /api/auth/local` 完成交换（实现两者等价，推荐直接由后端处理 `/auth/local`）。

### 3.2 登录（服务器模式）

`POST /api/auth/login`（仅服务器模式）

请求：`{"username":"admin","password":"..."}`  
成功 `200`：

```json
{"user":"admin","role":"admin","mode":"server","csrf_token":"<hex>","expires_at":"2026-12-25T15:00:00Z"}
```

- 失败：`401 {"error":{"code":"invalid_credentials","message":"用户名或密码错误"}}`。
- 限速：同一 IP 连续失败 5 次后 `429`，带 `Retry-After`（秒）。
- 本地模式调用返回 `404`。

### 3.3 会话信息

`GET /api/auth/session`（需要认证）

```json
{"authenticated":true,"user":"local","role":"owner","mode":"local","csrf_token":"<hex>","version":"1.0.0-rc1","expires_at":"..."}
```

未认证返回 `401`。前端启动时调用此接口判断显示主界面还是登录页。

### 3.4 登出

`POST /api/auth/logout`（需要认证 + CSRF）→ `204`，销毁会话并清除 Cookie。

## 4. 项目查询

### 4.1 列表/搜索

`GET /api/repos`

| 参数 | 类型 | 默认 | 说明 |
|---|---|---|---|
| `q` | string | 空 | 搜索关键词，最多 200 字符，拆词最多 8 个、每个截断/拒绝 >64 字符 |
| `category` | string | 空 | 分类编码，白名单 |
| `resource_type` | string | 空 | 资源类型编码，白名单 |
| `language` | string | 空 | 语言名（区分大小写按存储值精确匹配） |
| `min_stars` | int | 0 | ≥0，最大 10,000,000 |
| `updated_days` | int | 0 | 0=不限；1/7/30/90/365，按 `github_pushed_at` |
| `archived` | string | `exclude` | `exclude` / `include` / `only` |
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
  "query": {"q":"mcp","category":"","resource_type":"","language":"","min_stars":0,"updated_days":0,"archived":"exclude","favorite":false,"sort":"relevance"}
}
```

错误：非法参数 `400`（`invalid_request`）。

### 4.2 单个项目

`GET /api/repos/{id}` → `200` 返回单个项目对象；不存在 `404 {"error":{"code":"not_found",...}}`。

### 4.3 收藏/取消收藏

`PUT /api/repos/{id}/favorite`（CSRF）

请求：`{"favorite":true}`  
响应 `200`：`{"id":123,"is_favorite":true,"favorite_at":"..."}`。不存在 `404`。

## 5. 元数据与筛选项

`GET /api/meta`（需要认证）

```json
{
  "version":"1.0.0-rc1",
  "mode":"local",
  "total_repos": 1432,
  "favorite_count": 5,
  "db_bytes": 1234567,
  "db_soft_limit_bytes": 734003200,
  "max_repos": 25000,
  "categories": [{"value":"ai","label":"AI 与智能体","count":420}],
  "resource_types": [{"value":"project","label":"开源项目","count":1200}],
  "languages": [{"value":"Python","count":320}],
  "last_sync": {
    "id": 12, "status":"success", "trigger":"manual",
    "started_at":"...", "finished_at":"...",
    "queries_done": 24, "queries_total": 24,
    "repos_upserted": 1800, "repos_new": 12, "error_message":""
  },
  "sync_running": false,
  "features": {"local_shutdown": true, "can_sync": true},
  "server_time": "2026-12-24T15:00:00Z"
}
```

## 6. 同步与维护

### 6.1 触发同步

`POST /api/sync`（CSRF，空 body）

- 已启动：`202 {"started":true,"run_id":13,"message":"同步任务已启动"}`（后台异步执行）。
- 已有任务运行：`409 {"error":{"code":"sync_in_progress","message":"已有同步任务正在运行"}}`。
- 服务器无网络/上游错误由后台运行记录，不在本响应返回。

### 6.2 同步状态

`GET /api/sync/status`（需要认证）

```json
{
  "running": true,
  "run": {
    "id": 13, "status":"running", "trigger":"manual",
    "started_at":"...", "finished_at":"",
    "queries_total":24, "queries_done":5,
    "requests":5, "repos_seen":500, "repos_upserted":500, "repos_new":12,
    "error_message":""
  },
  "last_success": {"id":12,"finished_at":"..."}
}
```

无运行记录时 `run` 为 `null`。

### 6.3 本地应用退出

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
- `X-Content-Type-Options: nosniff`
- `X-Frame-Options: DENY`
- `Referrer-Policy: no-referrer`
- `Permissions-Policy: camera=(), microphone=(), geolocation=()`
- `Cache-Control` 对 API：`no-store`。

## 9. 错误码一览

| HTTP | code | 说明 |
|---:|---|---|
| 400 | `invalid_request` | 参数/JSON 非法 |
| 401 | `unauthenticated` / `invalid_credentials` | 未登录/凭据错误 |
| 403 | `csrf_failed` / `forbidden_origin` / `forbidden_host` / `forbidden` | 安全校验失败或模式禁止 |
| 404 | `not_found` | 资源不存在/路径不存在 |
| 405 | `method_not_allowed` | 方法不允许 |
| 409 | `sync_in_progress` | 同步互斥 |
| 413 | `payload_too_large` | 请求体过大 |
| 429 | `too_many_requests` | 登录失败限速 |
| 500 | `internal_error` | 内部错误（不返回堆栈/路径） |
| 503 | `service_unavailable` | 数据库繁忙/不可用 |