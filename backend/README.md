# Axivow Backend

此目录承载企业自托管 Control Plane 的 Go 实现。Backend 与端点 Agent 独立运行和发布；目标部署为 Docker Engine + Docker Compose v2，服务和镜像见[部署架构](../docs/architecture/deployment.md)。Skill 完整内容也存储在 PostgreSQL 的独立内容版本表中，不部署对象存储。

Backend 治理通用 AI Agent 资产与运行时数据。首批客户端接入 Claude Code，后续可扩展 Hermes、OpenClaw 等；服务端领域模型和共享协议不得要求 Claude 专属 Hooks/Mods 字段存在。见 [`CLAUDE.md`](CLAUDE.md)。

- `cmd/axivow-backend/`：管理 REST API、Agent gRPC 服务及依赖装配。
- `cmd/axivow-worker/`：Skill/组件评估、独立沙箱任务编排及其他异步任务执行入口。
- `cmd/axivow-gateway/`：规划中的可选独立模型流量入口，尚未创建。
- `internal/`：身份、资产、策略、Assessment、Runtime、Gateway、审计、存储和配置等 Backend 私有领域实现。
- `CLAUDE.md`：Backend 专属开发、安全和数据约定。

浏览器使用 OpenAPI 定义的 REST/JSON API；Agent 使用版本化 Protobuf/gRPC 通道。数据库、身份授权、策略决定和敏感数据访问均由 Backend 最终校验。整体技术栈见 [Backend 与 Agent 技术栈](../docs/architecture/backend-stack.md)。

当前可运行的 HTTP 脚手架只提供 `GET /healthz` 和 `GET /api/v1/health`，响应标记为 `scaffold`；它没有连接数据库或启动 Agent gRPC。运行 Backend API 时通过 `--config configs/backend.yaml` 加载严格校验的 YAML 配置，禁止环境变量注入。Worker 入口用于验证独立生命周期，尚未执行任务。Compose 文件、镜像 Dockerfile、Migrator、Gateway 进程和沙箱 Runner 都未实现，不能按此 README 直接部署。
