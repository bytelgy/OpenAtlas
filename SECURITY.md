# 安全策略

## 支持的版本

| 版本 | 是否接收安全更新 |
|---|---|
| 1.1.x | 是 |
| 1.0.x | 是（仅安全修复） |
| < 1.0.0（预发布版本） | 否 |

## 报告安全漏洞

请**不要**通过公开 Issue 报告安全漏洞。请使用 GitHub 的私密漏洞报告功能：

<https://github.com/bytelgy/OpenAtlas/security/advisories/new>

报告中请尽量包含：

- 受影响的版本与运行模式（Windows 本地模式 / Linux 服务器模式）
- 漏洞描述、影响范围与复现步骤
- 建议的修复方向（如有）

请在修复发布前避免公开披露漏洞细节。

## 安全设计要点

- 本地模式仅监听 `127.0.0.1`，使用一次性启动令牌与会话 Cookie，并校验 Host 与 Origin。
- 服务器模式使用 Argon2id 管理员口令哈希、登录速率限制、CSRF Token、安全响应头与 Host 白名单。
- 服务器模式要求部署在 HTTPS 反向代理之后，应用容器不直接暴露公网端口。
- 项目不会执行所收录第三方项目的代码，也不会在日志中记录令牌、密码或 Cookie。

更多设计说明见 [docs/security-model.md](docs/security-model.md)。