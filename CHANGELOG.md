# Changelog

All notable changes to OpenAtlas are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/zh-CN/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/lang/zh-CN/).

## [1.1.0] - 2026-12-28

中英双语界面版本。

### Added

- Web 界面完整支持简体中文与英文：首次打开时根据浏览器语言自动选择，可在顶栏或登录页手动切换，语言偏好保存在浏览器本地。
- 界面文案、分类、资源类型、许可证标签、相对时间、筛选选项、分页、空态、确认对话框、登录页与错误提示均已本地化。
- 英文界面截图与英文 README 同步更新，并补充语言切换的说明。

### Changed

- 版本号更新为 `1.1.0`，Windows 与 Linux 构建产物、部署模板及文档同步更新。
- 仓库默认 `README.md` 调整为英文，简体中文说明移至 `README.zh-CN.md`，方便海外访客直接了解项目。
- 服务端返回的未知错误在英文界面下回退为本地化提示，避免中英文混杂。

## [1.0.0] - 2026-12-27

首个正式版本。

### Added

- GitHub 开源项目发现与目录管理界面，支持 19 个固定分类、6 种资源类型、关键词搜索、多条件筛选、排序、分页与收藏。
- 内置 5,603 个项目的离线快照（80 条 GitHub Search 查询，覆盖 20 个技术领域），首次启动无需联网即可浏览。
- 可配置的自动同步与手动同步：支持匿名访问或 `GITHUB_TOKEN`，处理 API 限速与重试，记录同步状态，并对已收录记录进行有界轮转复核。
- Windows 本地桌面模式（系统托盘、单实例、一次性登录令牌、仅监听回环地址）与 Linux 服务器模式（Argon2id 登录、会话与 CSRF 防护、Host 白名单、反向代理信任边界）。
- Docker Compose + Caddy 与裸机 systemd + Nginx/Caddy 部署模板。
- 应用数据总预算（默认 1 GiB）、数据库软上限（默认 700 MiB）、最多 25,000 条项目记录与写入保护机制。
- 一致性备份、恢复、离线维护命令（`prune-sync`、`trim`、`vacuum`、`backup`、`integrity`、`optimize`）与升级时的自动 schema 迁移。
- 项目文档：使用与维护说明、架构设计、HTTP API 说明、安全设计、部署指南与贡献指南。

### Security

- 本地模式仅监听 `127.0.0.1`，使用一次性令牌与会话 Cookie，不暴露到局域网或公网。
- 服务器模式提供 Argon2id 密码哈希、登录限速、全局 Argon2 并发门限、安全响应头（CSP、HSTS、`X-Frame-Options` 等）、CSRF 校验和严格的外链白名单。
- 不执行所收录项目的代码，不加载外部 CDN 资源，不在日志中记录令牌、密码或敏感认证信息。

[1.1.0]: https://github.com/bytelgy/OpenAtlas/releases/tag/v1.1.0
[1.0.0]: https://github.com/bytelgy/OpenAtlas/releases/tag/v1.0.0