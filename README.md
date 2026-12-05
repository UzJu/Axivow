# Axivow

Axivow is a unified AI security platform designed to protect agents, skills, MCP integrations, and prompts. It combines security assessment, access control, threat detection, and an AI security gateway to help teams identify unsafe components, prevent prompt injection and data leakage, and govern AI interactions from development through deployment.

## 项目结构

仓库采用 Agent、Backend 与前端分区的 Monorepo 布局：端点 Go 探针位于 `agent/`，自托管 Go Control Plane 和 Worker 位于 `backend/`，企业 Web 控制台位于 `frontend/`。Agent 与 Backend 独立构建和部署，通过 `api/proto/`、`api/openapi/` 等版本化契约通信。Go 技术栈与模块边界见 [backend/CLAUDE.md](backend/CLAUDE.md)、[agent/CLAUDE.md](agent/CLAUDE.md)，前端技术栈见 [frontend/CLAUDE.md](frontend/CLAUDE.md)；[Backend 与 Agent 技术栈](docs/architecture/backend-stack.md) 和 [前端技术栈](docs/architecture/frontend-stack.md) 属早期选型记录，不代表当前实现。全仓边界与开发约定见 [CLAUDE.md](CLAUDE.md)。

## 当前状态

- Go 基线为 Go 1.26.0，`go.mod` 以 `toolchain go1.26.10` 锁定工具链。Agent 已实现通用 adapter 注册及 claudecode、codex、cursor、kilocode、openclaw、qoder、workbuddy、hermes、deepseekharness 等 adapter，以及发现、事件上报、策略执行、升级/卸载和 OS 探针主链路；实机验证项以 `agent/CLAUDE.md` 为准。
- Backend 已提供认证、用户/RBAC、端点、部门、资产、Skill 评估、策略、运行时、审计和 Gateway 等 `/api/v1` 业务路由，以及 Agent gRPC 服务、PostgreSQL 存储、异步 jobs 和 goose 数据库迁移；AI Gateway（`backend/internal/gateway`、`backend/cmd/axivow-gateway`）已实现 P0–P3。能力细节以 `backend/CLAUDE.md` 和代码为准。
- Frontend 为 Ant Design Pro 6（Umi Max + antd 6 + ProComponents 3），使用 npm 与已提交的 `package-lock.json`，Node.js ≥ 22；页面位于 `frontend/src/pages`，已接真实 Backend API，开发态 `/api/` 经 `frontend/config/proxy.ts` 代理到 `http://localhost:8080`。浏览器 E2E（`frontend/e2e/`）暂无实际用例，Go 级端到端与集成测试见 `test/e2e/`、`test/integration/`。
- 部署：`deployments/docker/` 提供 Docker Compose，含 web/api/worker/postgres，Gateway 为可选 `compose.gateway.yaml`；端点 Agent 为原生安装包，不可信评测使用独立 gVisor runner（不在 Compose 内）。

## 快速开始

本地固定端口为 Backend HTTP `8080`、Agent gRPC `9444`、控制台 `8000`；`make deploy-local` 启动的 Compose 使用 web `8081`、api gRPC `9443`。

```sh
make frontend-install        # 首次安装前端依赖（npm ci）
make build                   # 构建 Agent、Backend、Worker 和前端
make build-agent build-backend build-worker   # 只构建 Go 入口

cd frontend && npm run dev   # 开发服务器 http://localhost:8000；npm start 启用 Pro mock

go run ./agent/cmd/axivow-agent --config configs/agent.yaml
go run ./backend/cmd/axivow-backend --config configs/backend.yaml

bash scripts/deploy-local.sh            # 或 make deploy-local；加 --with-agent 同时打包 Agent 制品
bash scripts/deploy-local.sh --down
```

各模块的实现边界和验证要求见根目录及 `agent/`、`backend/`、`frontend/` 下的 `CLAUDE.md`。

Control Plane 的目标容器拓扑、镜像基线、网络边界、Secret、升级与备份流程见[自托管容器部署架构](docs/architecture/deployment.md)。`deployments/docker/` 提供可运行的 Compose 编排，本地一键启动（自动生成缺失 secret）执行 `bash scripts/deploy-local.sh`，细节见 [deployments/docker/README.md](deployments/docker/README.md)。

首阶段目标与实施记录见[范围设计](docs/product/phase-1-development-design.md)、[首阶段开发计划](docs/superpowers/plans/2026-10-31-axivow-phase-1-implementation-plan.md)和[首阶段功能实现细节](docs/architecture/phase-1-implementation-details.md)；当前实际能力以代码和各模块 README 的当前状态段为准。
