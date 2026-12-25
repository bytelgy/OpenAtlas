# Changelog

All notable changes to OpenAtlas are documented in this file.

## [1.0.0-rc2] — 2026-12-25

RC2 定向修订候选版，对应《OpenAtlas 1.0.0-rc1 独立验收报告》OA-01～OA-08。**仍为 Release Candidate，不是 GA，未公开发布**。原始 RC1 四包保持只读归档未改动。

### Fixed / Added (OA-01～OA-08)

- **OA-01 1 GiB 总预算闭环**：新增 `internal/database/maintenance.go`，以应用数据目录总占用（DB+WAL/SHM+备份+日志+其他文件）对照 `OPENATLAS_TOTAL_BUDGET_MB`（默认 1024）和数据库软上限 `OPENATLAS_DB_SOFT_LIMIT_MB`（默认 700）；仓库硬上限 25,000（收藏受保护）。无法回收空间时维护返回 `blocked`，写入保护阻止同步、收藏写入/取消、备份；自动备份最多 3 份但非无条件，空间不足时保留可用旧备份并跳过新备份；维护状态通过 API/UI 可见；Docker json-file 日志限制 10 MB × 3/容器。新增故障注入/预算/保护回归测试。
- **OA-02 Docker 自包含 Server 包**：新增 `deploy/Dockerfile.runtime`（复制预编译 Linux 二进制到 `alpine:3.21`，非 root uid 10001，利用基础镜像自带 ca-certificates-bundle 与 BusyBox wget，无需构建时 apk）；打包时复制为 Server ZIP 的 `deploy/Dockerfile`；Server 包不再需要 go.mod/源码/web/dist 即可 `docker compose build/up`。Source 包保留多阶段源码 Dockerfile。
- **OA-03 裸机 HTTPS/信任代理边界**：`setup.sh` 与 `openatlas.service` 默认设置 `OPENATLAS_TRUST_PROXY=1` 与 `OPENATLAS_TRUSTED_PROXY_CIDRS=127.0.0.1/32,::1/128`、`OPENATLAS_COOKIE_SECURE=true`；支持 `OPENATLAS_TRUSTED_PROXY_CIDRS` 限制可注入代理头的源地址；应用保持仅监听 `127.0.0.1:8080`；Compose 仅 Caddy 发布 80/443，应用端口不映射宿主。
- **OA-04 同步/复核生命周期**：新增 `internal/database/sync.go` 与 collector 复核逻辑；80 条查询（20 个领域）单查询失败不饿死后续查询；读取 `IncompleteResults`；限速等待遵循 `Retry-After`/`X-RateLimit-Reset` 并考虑剩余额度；同步后记录 `queries_done/queries_failed/queries_incomplete/review_checked/review_invalidated/review_deferred` 与 `next_retry_at`；成功/部分成功/失败明确区分；有界轮转复核收藏与陈旧记录，网络错误不删除；确认 404/无效才移除非收藏或标记收藏失效；`maintenance_json` 持久化维护/预算状态。
- **OA-05 全领域覆盖**：新增 `internal/github/domains.go`（20 个 domain、80 条版本化查询，版本 `2026-12-25.1`），覆盖机器人/ROS、嵌入式/电子、工业自动化/控制、操作系统/内核、网络、游戏、CAD/CAE/EDA、地理/GIS、医疗健康信息、金融科技、机器视觉/图像处理等；分类扩展为 19 类（含其他）；种子刷新为 5,603 条（无 Fork，288 archived，许可证未知项显式保留）。
- **OA-06 目录口径/显示/搜索**：默认列表同时排除归档与 Fork；未知/Other 许可证在卡片与筛选中显式展示；更新时间明确区分采集/复核时间；搜索索引包含中文分类与资源类型显示标签及常见中文同义词；URL 校验要求与仓库 `full_name` 精确匹配；字段长度/规范化与文档同步；同步状态区分最近尝试、最近成功与种子快照时间。
- **OA-07 安全边界**：本地登录改为短时一次性 token（重放 401），`runtime.json` 含 `control_token` 仅用于本机 `POST /api/app/reopen` 刷新一次性登录链接（无/错 control 返回 403，日志不记录）；Windows 数据目录/`runtime.json`/数据库/日志 ACL 显式收紧；服务器 Argon2id 增加全局并发门限、会话数量上限、限速表上限；新增跨进程数据目录单实例锁（`.openatlas.lock`），防止 server/maint 并发写者；全部安全回归串新增至 190 项。
- **OA-08 目标环境验收与文档**：Windows E2E、HTTP 安全、真实种子性能、25k 合成性能、真实桌面（默认无参数启动、浏览器加载、ACL、重复启动、托盘 open/quit、网页退出、强杀恢复、离线完整性检查）、RC1→RC2 升级、备份恢复、1 MiB 预算注入、真实匿名 GitHub 同步（RC2 旧快照 80/80 success；最终 5,603 快照 run=1 79/80 partial，记录 `next_retry_at`；最终 Windows 程序 Playwright Chromium 真实 UI 点击同步（无 mock）80/80 success、835.1 s、requests 87、seen/upserted 7300、new 0、维护 ok、备份 25.35 MB、无阻塞）、Ubuntu 22.04 systemd+nginx TLS、Docker Compose+Caddy 内部 TLS、Source/Server Docker 构建（Source 在 guest 完成镜像构建并运行 health/login/meta 探针）均完成或按实际结果记录；测试脚本阈值统一并明确失败项；新增/更新 RC2 文档与审阅证据。

### Verification summary (1.0.0-rc2)

| Check | Result |
|---|---|
| `go vet` + `go test ./... -count=1` | 全通过（app/classifier/collector/database/fileperm/github/logging/server） |
| Playwright E2E（最终 Windows GUI 二进制） | 81/81 PASS，首屏交互 416.8 ms（测试脚本改为每次随机临时口令后复跑仍 81/81） |
| HTTP 安全回归 | 190/190 PASS（随机临时口令复跑仍 190/190） |
| 真实种子（5,603 条）性能 | 全部严格阈值 PASS；4 并发 P95 101.59 ms / 0 错误 / QPS 81.1 |
| 25k 合成性能 | 单请求/启动/RSS/短词阈值通过；4 并发 P95 多次复测 358.8–523.9 ms（自设阈值 400 ms，2/4 通过，所有运行 0 错误），如实披露 |
| 真实匿名 GitHub 同步（VM Linux 裸机） | 旧 3,214 快照 run=1 status=success，80/80 查询，failed=0，new=2475，seen/upserted=7300，自动维护 backup=true；最终 5,603 快照 run=1 status=partial，79/80 查询，1 查询（electron）匿名限流重试 3 次耗尽，next_retry_at 已记录，seen/upserted=7200，new=0，维护/备份 ok |
| 真实 UI 点击同步（最终 Windows exe，无 mock） | status=success，80/80 查询，failed=0，incomplete=0，requests=87，seen/upserted=7300，new=0，elapsed 835.1 s（期间 qgis 匿名限流等待 46 s+60 s 后重试成功），维护 ok/blocked=false，备份 25,346,048 bytes，total_bytes_after=52,466,186；正常 shutdown 202 |
| Linux 实机部署（Ubuntu 22.04 QEMU guest） | systemd PID1 + setup.sh + nginx TLS：登录/收藏/退出/Host 拒绝/仅回环监听/重启收藏保留 PASS；Docker Compose + Caddy 内部 TLS：自包含构建/健康检查/非 root/不发布应用端口/数据卷重启与重建持久 PASS；Source ZIP 源码 Docker 构建成功并运行 health/login/meta 探针 PASS（测试网关 CA 限制见审阅包） |
| Windows 真实桌面 | 默认无参数启动+浏览器加载、ACL、重复启动、托盘 open/quit（Win32 systray 消息投递，非物理鼠标点击）、网页退出、强杀恢复、离线 integrity=ok |
| 备份恢复 / 1 MiB 预算注入 / RC1→RC2 升级 | PASS（恢复后收藏保留；超预算 blocked 且 507 拦截写入；旧 RC1 数据收藏保留、总库数 3214 不重导入） |
| 待验证 / PARTIAL | 公网 ACME 自动签发（无公网域名）；Docker 容器内真实 GitHub 同步（QEMU 环境 TLS 拦截，仅裸机验证真实同步）；25k 4 并发 P95 噪声边界；Windows 托盘未物理点击 |
| BLOCKED / 未做 | 代码签名、ARM64/macOS、公开发布、GA 宣布 |

## [1.0.0-rc1] — 2026-12-24

First release-candidate baseline (M0–M4 complete, M5–M6 evidence in `OpenAtlas_Final_Review.zip`).

### Added

- **Core product**
  - Self-hosted GitHub open-source project atlas: discovery, 11 fixed categories
    (`ai, devtools, web, infra, data, security, mobile, automation, media, science, other`),
    resource types (`mcp, skill, agent, plugin, prompt, project`), keyword weighted classifier.
  - Search with SQLite FTS5 trigram index (≥3-rune words), automatic `LIKE` fallback for
    short words (e.g. 2-character Chinese terms), multi-word AND query semantics.
  - Filters: category, resource type, language, minimum stars, recently pushed, archived
    (exclude/include/only), favorites; sorting by relevance/stars/pushed/name; pagination.
  - Favorite toggle persisted across syncs; one-click GitHub jump; brief descriptions;
    SQLite database with WAL, automatic migrations, 700 MB soft limit, 25k repository cap.
  - Built-in catalog seed (embedded gzip snapshot from GitHub Search API) loaded only on
    an empty database for a useful first-run experience.
- **Two deployment modes sharing one codebase, UI and API**
  - Windows local mode: double-click executable, single instance, exclusive loopback
    listener (`SO_EXCLUSIVEADDRUSE`), one-time launch token exchanged for session cookie,
    auto browser open, tray icon (open/quit), safe shutdown, 12h auto refresh scheduler.
  - Linux server mode: `openatlas serve`, Argon2id admin password (`auth.json`), session
    cookie + CSRF token, login rate limit (5 failures / 5 min → 5 min lockout), Host
    allowlist, reverse-proxy-aware HTTPS origin checks, HSTS + CSP security headers.
- **Automated sync & maintenance**
  - 44 built-in GitHub Search queries; rate-limit aware retries (anonymous 10/min,
    token 30/min); sync run history (last 50); automatic prune of lowest-star non-favorites
    above caps; soft-limit trim + VACUUM; daily rotation backup (last 3, `VACUUM INTO`);
    size-rotated logs (5 MB × 3 files).
- **Operations**
  - CLI: `local` (default), `serve`, `passwd`, `maint`, `version`.
  - Docker Compose deployment (app internal only + Caddy HTTPS reverse proxy), bare-metal
    systemd unit, setup script, `.env.example`.
- **Documentation**
  - Requirements, architecture, API contract, ADRs, threat model, test standard, development
    plan, deployment/operation manual, README, third-party notices, changelog.

### Fixed / Optimized (M5)

- **Fast first-run seed import**: added batched multi-row `INSERT OR IGNORE`
  (`Store.InsertReposBatch`, 30 rows per statement inside one transaction, FTS triggers
  preserved) for `BootstrapSeed`; first-run seed initialization dropped from ~14.4 s to
  ~1.9 s batch time, and real GUI cold start from 14.36 s to **1.45 s**.
- **Classifier hot path**: cached compiled keyword regexes (`sync.Map`) with cheap
  substring pre-filtering; classifying 3,214 repositories dropped from 13.5 s to 0.37 s.
  Added `TestInsertReposBatch` (batch insert, duplicate IDs, invalid rows, idempotent
  rerun, favorite preservation, FTS hits).
- **Frontend dev dependency audit**: upgraded `vue-tsc` 2.2.12 → 3.4.4; `npm audit`
  reports 0 vulnerabilities for production and all dependencies (previously 3 moderate
  dev-only findings via `@vue/language-core`/`minimatch`); rebuilt frontend unchanged
  hashes.
- **Automated verification suites added**: `tests/e2e/run_e2e.py` (Playwright, local +
  server), `tests/e2e/smoke_noargs.py`, `tests/perf/bench_api.py` (25k synthetic dataset),
  `tests/security/check_security.py`, `scripts/perfseed`.
- **Docs**: added test report (10), performance report (11), security review (12), final
  acceptance report (13), known issues & roadmap (14).

### Verification summary (1.0.0-rc1)

| Check | Result |
|---|---|
| `go vet ./...` | pass |
| `go test ./... -count=1` | 87 tests / 7 packages, all pass; core package coverage 73.5–94.2%, module 68.2% |
| Playwright E2E (final Windows GUI binary) | 79/79 (local 52, server 27), 0 console/page errors |
| No-subcommand startup smoke | 8/8, first-run startup 1454.6 ms |
| HTTP security checks | 184/184 |
| 25k performance benchmark | all thresholds pass; RSS 40.2 MB, DB 39.2 MiB, hot startup 62.8 ms |
| `govulncheck ./...` | No vulnerabilities found |
| `npm audit` (prod / all) | 0 / 0 |
| `docker compose config` | pass (static); Docker daemon unavailable → runtime **待验证** |

Docker image build / Compose runtime on a real Linux host, bare-metal systemd on Linux,
public TLS through Caddy and physical Windows double-click UX items (auto browser open,
tray menu) cannot be fully verified in the current environment and are explicitly marked
**待验证 (pending verification)** in `docs/13` and `docs/14`.