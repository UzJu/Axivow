# Axivow

Axivow is a unified AI security platform designed to protect agents, skills, MCP integrations, and prompts. It combines security assessment, access control, threat detection, and an AI security gateway to help teams identify unsafe components, prevent prompt injection and data leakage, and govern AI interactions from development through deployment.

## 项目结构

仓库采用 Agent、Backend 与前端分区的 Monorepo 布局：端点 Go 探针位于 `agent/`，自托管 Go Control Plane 和 Worker 位于 `backend/`，企业 Web 控制台位于 `frontend/`。Agent 与 Backend 独立构建和部署，通过 `api/proto/`、`api/openapi/` 等版本化契约通信。技术栈见 [Backend 与 Agent 技术栈](docs/architecture/backend-stack.md) 和 [前端技术栈](docs/architecture/frontend-stack.md)；边界与开发约定见 [CLAUDE.md](CLAUDE.md)。

## 当前基础脚手架

当前已有 Agent、Backend API/Worker 和 Frontend Console 的最小入口，可用于验证本地构建和目录边界。Claude Code adapter、资产发现、运行时 Hooks/Mods、Agent gRPC、业务 API、数据库、队列和前端业务页面仍未实现；健康检查的 `scaffold` 状态不代表服务已具备业务就绪能力。

- 构建 Go 入口：`make build-agent build-backend build-worker`
- Control Plane 一键容器部署：`bash scripts/deploy-local.sh`（加 `--with-agent` 同时打包 Agent 制品）
- Agent YAML 配置启动：`go run ./agent/cmd/axivow-agent --config configs/agent.yaml`
- Backend YAML 配置启动：`go run ./backend/cmd/axivow-backend --config configs/backend.yaml`
- 前端开发：Node.js 26 LTS、pnpm 12.16.0，在 `frontend/` 执行 `pnpm install` 后运行 `pnpm dev`；锁文件提交后使用 `pnpm install --frozen-lockfile`
- 前端构建：在 `frontend/` 执行 `pnpm build`
- 各模块的实现边界和验证要求见根目录及 `agent/`、`backend/`、`frontend/` 下的 `CLAUDE.md`。

Control Plane 的目标容器拓扑、镜像基线、网络边界、Secret、升级与备份流程见[自托管容器部署架构](docs/architecture/deployment.md)。`deployments/docker/` 提供可运行的 Compose 编排，本地一键启动（自动生成缺失 secret）执行 `bash scripts/deploy-local.sh`，细节见 [deployments/docker/README.md](deployments/docker/README.md)。

首阶段目标、实施顺序和具体功能实现见[范围设计](docs/product/phase-1-development-design.md)、[首阶段开发计划](docs/superpowers/plans/2026-10-31-axivow-phase-1-implementation-plan.md)和[首阶段功能实现细节](docs/architecture/phase-1-implementation-details.md)。首阶段包含 Endpoint Agent 闭环；AI Security Gateway 与其他 Agent 产品 adapter 按后续阶段推进。
