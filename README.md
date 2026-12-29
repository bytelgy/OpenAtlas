# OpenAtlas

[English](README.md) · [简体中文](README.zh-CN.md)

[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)
[![Latest release](https://img.shields.io/github/v/release/bytelgy/OpenAtlas?display_name=tag&label=release)](https://github.com/bytelgy/OpenAtlas/releases/latest)
[![Go 1.26](https://img.shields.io/badge/Go-1.26-00ADD8?logo=go&logoColor=white)](https://go.dev/)
[![Vue 3](https://img.shields.io/badge/Vue-3-42b883?logo=vue.js&logoColor=white)](https://vuejs.org/)
[![SQLite](https://img.shields.io/badge/SQLite-embedded-003B57?logo=sqlite&logoColor=white)](https://www.sqlite.org/)
[![Platform](https://img.shields.io/badge/platform-Windows%20%7C%20Linux-4c1d95)](#quick-start)

**A self-hosted, local-first GitHub project discovery and catalog manager for individuals. It ships with an offline snapshot of 5,603 projects across 19 technical categories and AI ecosystem resources (MCP, Skills, Agents, Plugins, Prompts, and more), built with Go + SQLite + Vue as a single binary — your catalog stays in your hands.**

> Current version: `1.1.0` (2026-12-28) · [Download the latest release](https://github.com/bytelgy/OpenAtlas/releases/latest)

![OpenAtlas home page](docs/assets/screenshot-home-en.png)

## Why OpenAtlas

GitHub search is great for finding one specific repository, but it is not designed for maintaining a personal catalog of projects: filters reset every time, cross-category comparison is awkward, and AI ecosystem resources are scattered across many keywords. OpenAtlas does not replace GitHub — it adds a **browsable, combinable, offline-capable personal catalog layer** on top of it:

- **Purpose-built for AI ecosystem resources**: in addition to 19 technical categories, OpenAtlas models 6 resource types such as MCP servers, Agents, Claude Skills, Plugins, and Prompts. Classification is deterministic and never calls AI or paid APIs.
- **Local-first, data stays yours**: the Windows build runs with a double-click and stores data and favorites in `%LOCALAPPDATA%\OpenAtlas\`. On Linux servers it can be self-hosted with Docker Compose or systemd.
- **Useful out of the box, searchable offline**: a bundled snapshot of 5,603 GitHub projects (80 queries, 20 domains) is imported into SQLite on first launch, so search, filtering, and favorites work without a network connection.
- **Built for long-term maintenance**: syncs from the public GitHub Search API on a configurable interval (12 hours by default), with rate-limit backoff, bounded review rotation, and a 1 GiB application data budget. Sync, pruning, and cleanup never delete favorites.
- **Clear boundaries**: OpenAtlas does not install, execute, or test the projects it lists, does not host code, and does not require an external database, Redis, message queue, or AI model at runtime.

### Search and filtering

![Search and resource-type filters](docs/assets/screenshot-search-filter-en.png)

Search by keyword and filter by category, resource type, programming language, Stars, update time, license, fork status, archive status, sorting, and favorites only. Filters are synchronized to the URL, so filtered views can be shared or bookmarked.

## Features

- **Bilingual interface**: the UI automatically follows the browser language (Simplified Chinese or English) and can be switched manually from the top bar; the preference is saved in the browser.
- **Project discovery and browsing**: bundled catalog snapshot of 5,603 GitHub projects covering the AI ecosystem (MCP, Skills, Agents, Plugins, Prompts, and more) and 20 technical domains, ready offline on first launch.
- **Categories and resource types**: 19 fixed categories and 6 resource types, produced by deterministic rules with no AI models or paid APIs.
- **Search and filters**: keyword, category, resource type, language, Stars, update time, archive status, fork status, license, and favorites filters; short CJK queries fall back to `LIKE`, while longer queries use the SQLite FTS5 trigram index.
- **Favorites and outbound links**: favorites are stored in a local SQLite database and are never removed by sync, cleanup, or maintenance. Project links are strictly limited to `https://github.com/<owner>/<repo>`.
- **Catalog sync and review**: 80 GitHub Search queries covering 20 domains, manual sync, and configurable scheduled refresh (12 hours by default); handles GitHub API rate limits with retry/backoff, delays retries after failures, and performs bounded rotation review of existing records.
- **Storage budget protection**: defaults to a 1 GiB total application data budget, a 700 MiB database soft limit, and a maximum of 25,000 project records. If space cannot be reclaimed, writes are blocked instead of silently deleting favorites.
- **Two deployment modes**:
  - **Windows local mode**: double-click `OpenAtlas.exe`; listens on `127.0.0.1` only, with a system tray icon and a one-time local login token.
  - **Linux server mode**: Docker Compose + Caddy template and bare-metal systemd + Nginx/Caddy deployment, with Argon2id admin login, CSRF protection, security headers, and session management.
- **What it does not do**: it does not install, execute, or test listed projects, does not host source code, and does not depend on AI services or paid APIs at runtime.

## Tech stack

| Component | Technology |
|---|---|
| Backend | Go 1.26, standard library `net/http` |
| Database and search | SQLite (`modernc.org/sqlite`, pure Go, no cgo) + FTS5 trigram |
| Frontend | Vue 3 + TypeScript + Vite; build output embedded in the binary |
| Windows tray | `github.com/getlantern/systray` |
| Server reverse proxy | Caddy 2 (Docker Compose template) or Nginx |
| Authentication | Argon2id (server mode) + one-time local token + session cookie + CSRF token |

## Quick start

### Windows (local mode)

1. Download `OpenAtlas_1.1.0_Windows.zip` from [Releases](https://github.com/bytelgy/OpenAtlas/releases/latest) and extract it to a regular folder.
2. Double-click `OpenAtlas.exe`. It initializes local data and opens your default browser automatically.
3. Click "Exit app" in the top-right corner of the page, or right-click the system tray icon and choose exit.
4. Data is stored in `%LOCALAPPDATA%\OpenAtlas\` and can be overridden with `OPENATLAS_DATA_DIR`.

Optional command-line arguments:

```text
OpenAtlas.exe [local] [--data-dir DIR] [--port -1] [--no-browser] [--no-tray]
              [--no-scheduler] [--refresh-hours N] [--web-dir DIR]
```

### Docker Compose (Linux server)

Extract `OpenAtlas_1.1.0_Server.zip` from the release and run these commands from the package root:

```bash
cp deploy/.env.example deploy/.env
# Edit deploy/.env: set OPENATLAS_DOMAIN and OPENATLAS_ALLOWED_HOSTS; GITHUB_TOKEN is optional

docker compose -f deploy/docker-compose.yml --env-file deploy/.env build

docker compose -f deploy/docker-compose.yml --env-file deploy/.env run --rm \
  --entrypoint /usr/local/bin/openatlas openatlas passwd --data-dir /data

docker compose -f deploy/docker-compose.yml --env-file deploy/.env up -d
```

Open `https://<OPENATLAS_DOMAIN>` and sign in as `admin` with the password you set. See [deploy/README.md](deploy/README.md) for configuration, backup/restore, and upgrade details (the deployment guide is written in Chinese; the configuration variables and commands are language-neutral).

### Bare-metal Linux

`deploy/setup.sh` creates the system user, data directory, systemd service, and admin password, then listens only on `127.0.0.1:8080` by default so Nginx or Caddy in front can terminate TLS. For manual setups, `deploy/openatlas.service` is the systemd unit template. See [deploy/README.md](deploy/README.md) for the full guide.

## Configuration

| Environment variable | Default | Description |
|---|---|---|
| `OPENATLAS_DATA_DIR` | Windows: `%LOCALAPPDATA%\OpenAtlas`; server: `./data` | Data directory (database, backups, logs, `auth.json`, etc.) |
| `OPENATLAS_LISTEN` | `127.0.0.1:8080` | Server listen address |
| `OPENATLAS_ALLOWED_HOSTS` | empty | Comma-separated Host allowlist; supports `*.example.com` wildcards |
| `OPENATLAS_TRUST_PROXY` | off | Enable behind a trusted reverse proxy to trust `X-Forwarded-Proto` and related headers |
| `OPENATLAS_TRUSTED_PROXY_CIDRS` | empty | Source IP/CIDR allowlist permitted to supply proxy headers |
| `OPENATLAS_COOKIE_SECURE` | on | `Secure` attribute for server-mode cookies; disable only for local no-TLS debugging |
| `OPENATLAS_REFRESH_HOURS` | `12` | Automatic refresh interval (1–168 hours) |
| `OPENATLAS_TOTAL_BUDGET_MB` | `1024` | Total application data budget (MiB) |
| `OPENATLAS_DB_SOFT_LIMIT_MB` | `700` | Database soft limit (MiB) |
| `GITHUB_TOKEN` / `GH_TOKEN` | empty | Optional GitHub token to raise API rate limits; never written to the database or logs |

## Data, backup, and maintenance

- On Windows, the default data directory is `%LOCALAPPDATA%\OpenAtlas\`, containing `openatlas.db`, `backups/`, `logs/`, `runtime.json`, and related files.
- In server mode, the end of each sync runs sync-history cleanup, record-cap trimming, budget checks, a consistent backup, and database optimization. Up to 3 backups are kept, and fewer are retained when the budget is tight.
- Offline maintenance command:

```bash
openatlas maint --data-dir <DIR> --prune-sync --trim --vacuum --backup --integrity --optimize
```

See [docs/usage.md](docs/usage.md) for full installation, usage, maintenance, backup/restore, upgrade, and uninstall instructions (in Chinese).

## Build from source

Prerequisites: Go 1.26.x and Node.js 22+ (Node.js is only needed to rebuild the frontend).

```bash
# Build the frontend (outputs to web/dist, embedded into the Go binary)
cd web && npm ci && npm run build && cd ..

# Run tests
go test ./... -count=1

# Local or Linux server binary
CGO_ENABLED=0 go build -trimpath -buildvcs=false -ldflags="-s -w" -o openatlas ./cmd/openatlas

# Windows GUI binary
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -buildvcs=false \
  -ldflags="-s -w -H=windowsgui" -o OpenAtlas.exe ./cmd/openatlas

# Linux amd64 binary
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -buildvcs=false \
  -ldflags="-s -w" -o openatlas-linux ./cmd/openatlas
```

### Regenerate the bundled catalog snapshot (optional)

```bash
# Requires access to api.github.com; anonymous access is subject to GitHub Search API rate limits
go run ./scripts/seedgen --out ./internal/app/seed/catalog.json.gz
```

## Testing

```bash
go test ./... -count=1

# End-to-end browser tests (requires the frontend build output and a compiled executable)
python tests/e2e/run_e2e.py --help

# Security baseline checks
python tests/security/check_security.py --help

# API performance benchmark
python tests/perf/bench_api.py --help
```

## Project layout

```text
openatlas/
├── cmd/openatlas/          # CLI entry points: local / serve / passwd / maint / version
├── internal/
│   ├── app/                # Application wiring, lifecycle, seed import, scheduler
│   ├── classifier/         # Deterministic rules for 19 categories and 6 resource types
│   ├── collector/          # GitHub sync, rate-limit retries, rotation review, maintenance
│   ├── database/           # SQLite schema, migrations, FTS, queries, backups, budget control
│   ├── fileperm/           # File permissions and Windows ACL handling
│   ├── github/             # GitHub Search API client and domain query definitions
│   ├── logging/            # Log rotation
│   ├── model/              # Data models and URL validation
│   ├── server/             # HTTP routes, auth, sessions, security middleware, static assets
│   └── tray/               # Windows system tray
├── web/                    # Vue 3 frontend source and build output
├── deploy/                 # Docker, Caddy, systemd, and deployment scripts
├── docs/                   # Usage, architecture, API, security docs, and screenshots
├── scripts/                # Seed generation and benchmark data tools
├── tests/                  # E2E, security, and performance test scripts
├── README.md               # English README
├── README.zh-CN.md         # Chinese README
├── CHANGELOG.md
├── CONTRIBUTING.md
├── SECURITY.md
├── THIRD_PARTY_NOTICES.md
└── LICENSE
```

## Documentation

| Document | Description |
|---|---|
| [README.zh-CN.md](README.zh-CN.md) | Chinese README |
| [docs/usage.md](docs/usage.md) | Installation, usage, configuration, maintenance, backup/restore, uninstall (Chinese) |
| [docs/architecture.md](docs/architecture.md) | Architecture and data model (Chinese) |
| [docs/api.md](docs/api.md) | HTTP API reference (Chinese) |
| [docs/security-model.md](docs/security-model.md) | Threat model and security design (Chinese) |
| [deploy/README.md](deploy/README.md) | Linux server deployment guide (Chinese) |

## Contributing

Issues and pull requests are welcome. Please read [CONTRIBUTING.md](CONTRIBUTING.md) before contributing. If OpenAtlas is useful to you, a Star helps more people find it.

## Security

If you find a security issue, please report it privately as described in [SECURITY.md](SECURITY.md) instead of opening a public issue with exploit details.

## License

OpenAtlas is released under the [MIT License](LICENSE). See [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md) for third-party component notices.