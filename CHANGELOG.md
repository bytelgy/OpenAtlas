# Changelog

All notable changes to OpenAtlas are documented in this file.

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