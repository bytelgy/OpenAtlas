# 威胁模型与安全设计

版本：1.0.0  
范围：本地 Windows 桌面模式与 Linux 服务器模式

## 1. 资产与信任边界

**保护资产**：本地/服务器数据库、收藏记录、管理员密码哈希、会话与 CSRF 令牌、launch token、可选的 GitHub Token、服务器数据卷、日志。

**不可信输入**：GitHub 返回的仓库名称、简介、主题、语言、许可证等元数据；浏览器请求参数/Cookie；外部网页对本机端口的跨站请求；HTTP 请求头（Host/Origin/Forwarded）；上传体（本项目不接收文件）。

**信任边界**：

- 本地：仅同一台机器上的浏览器/本地进程；loopback 端口仍可能被恶意网页通过浏览器访问（CSRF/DNS rebinding），因此不把 loopback 当作天然安全。
- 服务器：公网不可信；仅 Caddy 终止 TLS 后转发内部 HTTP；应用容器不直接暴露公网。

## 2. 威胁与缓解（本地模式）

| 威胁 | 缓解 | 验证 |
|---|---|---|
| 外部服务占用端口后启动器误报 READY | 单进程自行 `net.Listen`，不使用外部 `/health` 判断身份；Windows `SO_EXCLUSIVEADDRUSE`；失败直接报错/换端口 | 单测 + 进程测试：外部 200 占用时不会被当作本服务 |
| 两个本地实例双绑定同一端口 | 独占绑定 + 单实例 Mutex/锁文件 | 测试双开实例第二个退出并打开已有 URL |
| 恶意网页读取/修改本机 API | 会话 Cookie `HttpOnly`+`SameSite=Strict`；启动 token 换会话；修改请求强制 `X-CSRF-Token`；严格 Host 白名单；Origin 校验；无 CORS | API 测试：无 Cookie 401、无 CSRF 403、跨 Origin 403、伪造 Host 403 |
| DNS rebinding | Host 只允许 `127.0.0.1:<port>`/`localhost:<port>`；不信任 `X-Forwarded-Host`（本地模式） | 伪造 Host 请求测试 |
| 外部链接/脚本注入（XSS） | Vue 文本插值，无 `v-html`/`innerHTML`；后端校验 `html_url` 为 `https://github.com/...`；前端仅打开该字段；CSP `script-src 'self'`、`frame-ancestors none`、`base-uri self` | E2E 注入用例：简介含 `<img onerror>` / `javascript:` 链接不执行 |
| 点击劫持/嗅探 | `X-Frame-Options: DENY`、CSP frame-ancestors、`nosniff`、`Referrer-Policy: no-referrer` | 响应头测试 |
| launch token 泄漏到日志/历史 | 不记录 query string；`runtime.json` 0600；前端收到 token 后立即由后端换 Cookie 并 302 清除 URL | 日志审查、E2E 检查最终 URL |
| 本地残留进程 | 单进程，无子后端；托盘、Web 退出、系统关闭消息、信号均触发优雅关闭 | 生命周期测试，退出后端口关闭 |
| 日志/数据库无限增长 | 轮转 5 MB×3、sync_runs 保留 50、备份 3、max_repos/软容量、清理 + VACUUM | 维护测试 |

## 3. 威胁与缓解（服务器模式）

| 威胁 | 缓解 | 验证 |
|---|---|---|
| 未授权公网访问 | 无 `auth.json` 拒绝启动；所有 `/api/*`（除 health/login）需会话；Compose 不映射 app 端口，只暴露 Caddy 80/443 | 测试：未登录 API 401；配置检查 |
| 明文传输/Cookie 窃取 | 生产 Compose 由 Caddy 提供 HTTPS；`Secure`+`HttpOnly`+`SameSite=Strict` Cookie；HSTS 由 Caddy 设置；不在应用内暴露明文到公网 | 响应头/配置审查；无 TLS 环境测试标记范围 |
| 密码暴力破解 | Argon2id（m=64MiB,t=3,p=2，16 字节盐）；登录失败每 IP 5 次/5 分钟限速；响应时间恒定比较；错误信息不区分用户/密码 | 单测 + API 测试 429 |
| 会话固定/劫持 | 登录后生成新随机 32 字节 session ID；HttpOnly/SameSite/Secure；24h 过期；登出销毁；不写 URL | API 测试 |
| CSRF | SameSite=Strict + 每会话随机 CSRF token + 修改请求头校验 + Origin 校验 | API 测试 |
| Host 头/代理头攻击 | `OPENATLAS_ALLOWED_HOSTS` 配置（Compose 里设为域名）；Origin 校验；仅信任 Caddy 网络转发，不开放直连 | 伪造 Host 测试 |
| 密钥/Token 泄漏 | `auth.json` 0600、数据卷最小权限；`GITHUB_TOKEN` 只从环境读取，不入库/日志/前端；日志脱敏 | 日志扫描、代码审查 |
| 依赖供应链/许可证 | 锁定 `go.sum`/`package-lock.json`；最小依赖；MIT/BSD 许可审查 | `go list -m all`、`npm audit`、NOTICE |
| 容器逃逸/越权 | 应用容器非 root 用户、只读根文件系统可选、仅持久化 `/data`；不挂载 docker.sock | Dockerfile/Compose 审查 |
| 拒绝服务 | 请求体 64 KiB、分页上限 100、搜索词限长、同步互斥、HTTP 超时、登录限速 | API/性能测试 |

## 4. 安全默认值

- 本地模式永不监听 `0.0.0.0`/`::`。
- 服务器模式无默认密码；setup 脚本生成本地强密码哈希，不把明文写入 `.env`。
- 数据库/日志不存 Cookie、密码、Token、launch token；日志仅请求方法/路径（不含 query）、状态码、耗时。
- 不提供跨域头；不使用 `unsafe-inline` 脚本；前端不加载任何第三方 URL 资源。
- 数据清理只作用于非收藏记录；不在日志或 UI 输出本地绝对敏感路径（浏览器不接收服务器路径）。

## 5. 已知残余风险与边界

1. 本地 `runtime.json` 含当前实例 URL/launch token（0600，仅当前用户可读）；同账号恶意进程可直接读取，属于本机账号信任范围。
2. 服务器应用为单实例内存会话：重启后需重新登录；无多因素认证（单部署者个人工具可接受，文档说明）。
3. 服务器终止 TLS 依赖 Caddy；若部署者绕过 Compose 直接把 `serve` 暴露到公网，需要自行确保 TLS；README/部署文档明确警告。
4. HTTPS 证书由 Caddy 或 Nginx 等反向代理负责签发与续期；部署时需确保域名解析与证书配置正确。
5. 本项目未提供商业代码签名证书，Windows SmartScreen 可能对未签名的可执行文件显示“未知发布者”提示。