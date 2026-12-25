# Third-Party Notices / 第三方依赖声明

OpenAtlas 1.0.0-rc2 is licensed under the MIT License (see `LICENSE`).
It is built with the following open-source components. Only permissively licensed
components (MIT / BSD-2 / BSD-3 / Apache-2.0) are used; no copyleft dependencies
are linked into the product binaries.

完整依赖版本锁定见 `go.mod` / `go.sum`（Go）与 `web/package-lock.json`（前端）。
以下列出直接依赖及实际参与构建的主要传递依赖。

## Go runtime dependencies

| Module | Version | License | Used for |
|---|---|---|---|
| github.com/getlantern/systray | v1.2.2 | Apache-2.0 | Windows 系统托盘图标与菜单（仅 Windows 构建） |
| golang.org/x/crypto | v0.62.0 | BSD-3-Clause | Argon2id 口令哈希（服务器模式登录） |
| golang.org/x/sys | v0.51.0 | BSD-3-Clause | Windows API（SO_EXCLUSIVEADDRUSE、Mutex、MessageBox） |
| golang.org/x/term | v0.49.0 | BSD-3-Clause | 交互式口令输入（passwd 命令） |
| modernc.org/sqlite | v1.64.0 | BSD-3-Clause | 纯 Go SQLite 驱动（SQLite 3.54.1，含 FTS5 trigram） |

### Go transitive dependencies (build inputs)

| Module | Version | License |
|---|---|---|
| github.com/dustin/go-humanize | v1.1.0 | MIT |
| github.com/getlantern/context | v0.0.0-20190109183933-c447772a6520 | Apache-2.0 |
| github.com/getlantern/errors | v0.0.0-20190325191628-abdb3e3e36f7 | Apache-2.0 |
| github.com/getlantern/golog | v0.0.0-20190830074920-4ef2e798c2d7 | Apache-2.0 |
| github.com/getlantern/hex | v0.0.0-20190417191902-c6586a6fe0b7 | BSD-3-Clause |
| github.com/getlantern/hidden | v0.0.0-20190325191715-f02dbb02be55 | Apache-2.0 |
| github.com/getlantern/ops | v0.0.0-20190325191751-d70cb0d6f85f | Apache-2.0 |
| github.com/go-stack/stack | v1.8.0 | MIT |
| github.com/google/uuid | v1.6.0 | BSD-3-Clause |
| github.com/mattn/go-isatty | v0.0.24 | MIT |
| github.com/ncruces/go-strftime | v1.1.0 | MIT |
| github.com/oxtoacart/bpool | v0.0.0-20190530202638-03653db5a59c | Apache-2.0 |
| github.com/remyoudompheng/bigfft | v0.0.0-20230129092748-24d4a6f8daec | BSD-3-Clause |
| modernc.org/libc | v1.80.1 | BSD-3-Clause |
| modernc.org/mathutil | v1.7.1 | BSD-3-Clause |
| modernc.org/memory | v1.12.1 | BSD-3-Clause |

Go 标准库 (Go 1.26) is distributed under the BSD-3-Clause license.

## Frontend dependencies

| Package | Version | License | Shipped in product? |
|---|---|---|---|
| vue | 3.5.48 | MIT | Yes — runtime compiled into `web/dist` JS bundle |
| vite | 6.4.6 | MIT | Build tool only |
| @vitejs/plugin-vue | 5.2.4 | MIT | Build tool only |
| typescript | 5.7.3 | Apache-2.0 | Build/type-check tool only |
| vue-tsc | 3.4.4 | MIT | Build/type-check tool only |
| esbuild | 0.25.12 | MIT | Build tool only (bundled by Vite) |
| rollup | 4.71.1 | MIT | Build tool only (bundled by Vite) |
| postcss | 8.5.35 | MIT | Build tool only (bundled by Vite) |

其余前端间接开发依赖及许可证字段见 `web/package-lock.json`；它们不随 Windows / Server
运行包分发。

## Server infrastructure (separate containers / services, not bundled in OpenAtlas binaries)

| Component | Version (compose default) | License |
|---|---|---|
| Caddy | 2-alpine | Apache-2.0 |
| Alpine Linux (base image) | 3.21 | MIT / GPL-2.0 / BSD and others (base image) |
| golang Docker image (build stage) | 1.26-alpine | BSD-3-Clause (Go) |

## License texts

Full license texts are available at the upstream repositories listed in `go.mod`
and `web/package-lock.json`. If you redistribute OpenAtlas binaries, keep this file
and `LICENSE` together with the distribution.
