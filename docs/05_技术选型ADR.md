# 技术选型 ADR 对照（M3 定稿）

日期：2026-12-24  
状态：Accepted（经 M2 实验与 M1 审计依据）

## ADR-01 后端语言与 HTTP 框架

**决定：Go 1.26.12 + 标准库 `net/http`，不使用 Gin 等第三方 Web 框架。**

| 候选 | 证据/分析 | 结论 |
|---|---|---|
| Go + 标准库 | M1 烟雾测试 Go/Gin 吞吐显著高于 FastAPI、RSS 更低；Go 1.22+ `ServeMux` 已支持方法与路径参数；零框架依赖降低供应链与维护成本 | **采用** |
| Go + Gin | 路由/绑定便利，但本产品端点少于 15 个，中间件自写更透明，少一个依赖 | 不采用（无需框架） |
| Python + FastAPI | M1 实测同机 c10 RPS 约 221 vs Go 1546；RSS 更高；本地一键交付需自带 Python 运行时，打包复杂且 POC-04 已证明容易引入子进程/退出码问题 | 不采用 |
| Node 后端 | 需要 Node 运行时或额外打包；与 Go 单二进制目标不符 | 不采用 |

## ADR-02 数据库与搜索

**决定：SQLite（modernc.org/sqlite v1.64.0 / SQLite 3.54.1，WAL，单连接写者）+ FTS5 trigram，短词 LIKE 兜底。**

- 对比独立搜索服务（Meilisearch/Elasticsearch）：单部署者、1 GB 预算与低维护目标下过重；SQLite 零外部进程。
- M1 已确认 FTS 外部内容表必须配同步触发器；M2 探针验证 `modernc` 纯 Go 编译无 cgo，触发器删除后 stale=0，10k 数据 100 次 FTS count 查询 112.8 ms。
- `trigram` 最小 3 字符：短词（中文 2 字、英文 2 字母）走 `LIKE`，语义明确，避免历史“FTS 可替代任意子串”的错误。
- 不保存逐仓库历史快照，避免历史表无限增长；只保留最近 50 次同步审计与最近 3 份备份。

## ADR-03 前端框架与工程

**决定：Vue 3 + TypeScript + Vite 生产构建，静态资源 `go:embed` 进二进制；默认服务器端分页。**

- M1 已验证 Vue 3.5.13 官方构建供应链；POC 的问题是测时方法与全局构建+全量数据，不是框架本身。
- 不采用 CDN/全局运行时：生产构建有内容 hash、tree-shaking、类型检查，并可严格 CSP。
- 不做 React 全量对照：没有证据显示 React 能解决本项目主要风险（存储/采集/分页），避免无决策价值的重复研究；若 M5 发现性能/生态硬约束再评估。
- 不做 50k 全量 DOM：服务器端分页默认 24 条；若单页 100 条仍可控。

## ADR-04 本地 Windows 交付

**决定：单 EXE（Go GUI 子系统）+ 内置系统托盘 + 单实例 + 独占 loopback 端口 + 自动浏览器 + Web/托盘安全退出。**

| 候选 | 分析 | 结论 |
|---|---|---|
| Go 单进程单 EXE | 无子后端/无孤儿进程；前端嵌入；纯 Go SQLite；无需 Python/Node | **采用** |
| Python 后端 + PyInstaller | 打包体积/启动慢、需处理运行时与子进程；M1 已暴露启动器缺陷 | 不采用 |
| Tauri 壳 + sidecar | 引入 WebView2/Rust/前端构建链与 sidecar 生命周期，仍可能退化为双进程；维护成本高 | 不采用 |
| Go 启动器 + 独立后端（POC-04） | 已被证明存在健康误判/双绑定/孤儿/退出码 0 | 不采用 |

Windows 发布构建使用 `-H=windowsgui -s -w`；另保留控制台构建用于测试/诊断。代码签名与 SmartScreen 提示作为已知事项在文档说明（无签名证书不可伪造通过）。

## ADR-05 服务器部署

**决定：同一二进制 `openatlas serve` + Docker Compose + Caddy 反向代理；内置单用户 Argon2id 登录。**

- 不在应用内实现 ACME/TLS：由成熟 Caddy 终止 TLS，减少自写证书风险；应用只监听内部网络。
- 服务器模式不提供匿名访问；无 `auth.json` 拒绝启动；登录成功后用内存会话 + HttpOnly Cookie + CSRF。
- 不选裸 systemd 为默认：Compose 更易复现；文档提供非 Docker 运行方式（systemd 示例可选）。
- 当前主机 Docker daemon 不可用：若云主机可测则实测，否则交付包明确标注“目标环境实测待验证”。

## ADR-06 数据采集

**决定：GitHub Search API + 24 条查询 + 节流（匿名 6.5 s / Token 2.2 s）+ 内置真实种子 + 可选 GITHUB_TOKEN。**

- 不逐仓库调用 core API（匿名仅 60/h）；Search API 单页字段已足够展示与分类。
- 节流与 403/429/Reset/Retry-After 处理避免触发滥用限制。
- 种子数据只来自真实 GitHub 公开响应，不伪造统计；界面显示最后同步时间与状态。
- 分类为确定性规则，不调用 AI。

## ADR-07 许可与依赖

- 项目许可证：**MIT**。
- 主要第三方：Vue（MIT）、modernc.org/sqlite（BSD-3-Clause）、golang.org/x/crypto（BSD-3-Clause）、golang.org/x/sys（BSD-3-Clause）、Go 标准库（BSD-3-Clause）、Vite/TypeScript（MIT/Apache-2.0，构建期依赖不随运行时捆绑源码，但列入开发依赖声明）。
- 不使用 GPL/AGPL 运行时依赖；完整清单见 `THIRD_PARTY_NOTICES.md` 与 `go.sum`/`package-lock.json`。

## 决策影响回顾

本 ADR 直接回应 M1 审计的每一项主要缺陷：POC-01 配置/基准 → 无历史配置、真实测量；POC-02 FTS → 触发器+复检+短词兜底；POC-03 → 生产构建+分页+真实计时；POC-04 → 单进程架构与独占端口；HTML 原型 → 文本渲染+URL 白名单+CSP。