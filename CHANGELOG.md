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

### Verification status (see `OpenAtlas_Final_Review.zip` for raw evidence)

- Go unit/integration tests, frontend type-check/build, Playwright E2E, performance and
  security checks recorded in milestone reports.
- Docker image build / Compose runtime on a real Linux host and physical Windows
  double-click UX items that cannot be fully automated are explicitly marked
  **待验证 (pending verification)** in the final review package.