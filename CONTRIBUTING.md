# 参与贡献

感谢你对 OpenAtlas 的关注。欢迎通过 Issue 和 Pull Request 参与改进。

## 提交 Issue

- 使用清晰、简洁的标题描述问题或建议。
- 报告缺陷时，请说明操作系统、OpenAtlas 版本、复现步骤、预期行为与实际行为；如涉及界面问题，可附上截图。
- 请勿在 Issue 中粘贴 GitHub Token、管理员口令、Cookie、数据库备份或包含个人路径的日志。

## 开发环境

- Go 1.26.x
- Node.js 22+ 与 npm（仅前端开发与构建需要）

```bash
# 运行后端测试
go test ./... -count=1

# 构建前端
cd web && npm ci && npm run build && cd ..

# 本机构建
CGO_ENABLED=0 go build -trimpath -buildvcs=false -ldflags="-s -w" -o openatlas ./cmd/openatlas
```

## 提交 Pull Request

1. 从 `main` 分支创建功能分支。
2. 保持改动聚焦，避免在同一个 PR 中混入无关重构。
3. 新增或修复功能时，请补充相应测试；提交前确保 `go test ./... -count=1` 通过。
4. 如修改前端源码，请同时提交重新生成的 `web/dist` 产物。
5. 如修改用户可见行为、配置项或 API，请同步更新 `README.md`、`docs/` 或 `CHANGELOG.md`。
6. 提交信息建议使用清晰的英文或中文摘要，例如 `fix: handle empty search query` 或 `docs: update deployment guide`。

## 代码约定

- 后端遵循 `gofmt` 格式，保持现有包结构与错误处理风格。
- 前端使用 Vue 3 + TypeScript，不引入外部 CDN 资源，不渲染未经验证的远程 HTML。
- 项目保持轻量：不引入外部数据库、消息队列、运行时 AI 服务或多用户体系。
- 不在代码、测试或文档中提交真实 Token、密码、Cookie、个人路径或本地运行数据。

## 许可证

提交 Pull Request 即表示你同意以 [MIT License](LICENSE) 授权贡献内容。