# 贡献指南（Contributing）

感谢参与 Axivow。提交贡献前请阅读本指南与各级 `CLAUDE.md` 中的模块约定。

## 环境要求

- Go **1.26.11**（由 `go.mod` 的 `toolchain` 锁定，`make` 目标通过 `GOTOOLCHAIN` 固定）；
- Node.js **≥ 22** 与 npm（前端使用已提交的 `package-lock.json`）；
- Docker Engine + Compose v2（仅部署与镜像相关改动需要）。

## 本地开发

```bash
# Go 构建
make build-agent
make build-backend
make build-worker

# 前端
make frontend-install
cd frontend && npm run dev

# 本地部署（Docker Compose）
make deploy-local
```

## 测试与检查

提交前至少运行：

```bash
go test ./...
go vet ./...
cd frontend && npm run lint && npx antd lint ./src && npm run test
```

涉及 Agent 安装、Hook、端点行为的验证必须在专用测试虚拟机执行，不要在开发机安装系统级 Agent。

## 提交规范

- 使用 [Conventional Commits](https://www.conventionalcommits.org/)（如 `fix(agent): ...`、`feat(backend): ...`）；
- 一个提交聚焦一件事，避免无关格式化与重构；
- 不提交构建产物、`node_modules`、本地 secret 或 `*.local.md`；
- 新增第三方代码、字体、图标或图片必须同步更新 `THIRD_PARTY_NOTICES.md`。

## 代码边界

- `agent/`、`backend/`、`api/`、`frontend/` 是独立模块边界，跨模块变更先确认版本化契约；
- 不得从 Agent 导入 `backend/internal/`，也不得反向导入；
- 配置一律使用 YAML 文件，不新增环境变量读取。

## 许可证

本项目以 [MIT](LICENSE) 发布（例外见 [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md)）。提交贡献即表示你同意以 **inbound = outbound** 方式按同一许可证授权你的贡献，并确认你有权提交该代码。

## 安全漏洞

不要通过公开 issue 报告安全漏洞，请按 [SECURITY.md](.github/SECURITY.md) 的私密流程报告。
