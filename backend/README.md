# Axivow Backend

此目录承载企业自托管 Control Plane 的 Go 实现。Backend 与端点 Agent 独立运行和发布；部署使用 Docker Engine + Docker Compose v2，资产位于 [`deployments/docker/`](../deployments/docker/)（`Dockerfile.backend`、`compose.yaml`、`compose.gateway.yaml`、`Dockerfile.frontend`），详见[部署架构](../docs/architecture/deployment.md)。Skill 完整内容存储在 PostgreSQL 的独立内容版本表中，不部署对象存储。

Backend 治理通用 AI Agent 资产与运行时数据。首批客户端接入 Claude Code，后续可扩展 Hermes、OpenClaw 等；服务端领域模型和共享协议不得要求 Claude 专属 Hooks/Mods 字段存在。见 [`CLAUDE.md`](CLAUDE.md)。

- `cmd/axivow-backend/`：管理 REST API、Agent gRPC 服务及依赖装配；启动时执行 goose 迁移。
- `cmd/axivow-worker/`：异步任务入口，消费评估、沙箱编排、保留清理、动作过期、灰度自动推进、审计与会话记忆等任务；与 API 共用 `backend.yaml`。
- `cmd/axivow-skill-sandbox/`：单机 Skill 沙箱 Runner，通过 Unix Socket 接收评估任务，为每次评估创建一个临时 Docker 容器。
- `cmd/axivow-gateway/`：可选 AI Security Gateway 数据面入口；控制面挂在管理 API 的 `/api/v1/gateway/`。
- `cmd/axivow-sandbox-manager/`：Sandbox 生命周期、调度与心跳对账，持有 `sandbox` schema 写权限。
- `cmd/axivow-sandbox-worker/`：部署在专用 Linux 节点的执行器，默认创建普通 Docker 容器（runc），可选 Kata 微虚拟机。
- `cmd/axivow-egress-gateway/`：默认拒绝的出站代理；按域名/端口白名单放行并阻止私网、链路本地与云元数据地址。
- 各 Phase 的代码完成度、测试结果与未验证项见 `docs/architecture/sandbox-runtime-phase-{1,2,3}-status.md`。
- `internal/`：身份、资产、评估、运行时、策略、Gateway、审计、存储、模型 Provider 和配置等领域实现。
- `migrations/`：goose SQL 迁移。
- `CLAUDE.md`：Backend 专属开发、安全和数据约定。

浏览器使用 `api/openapi/axivow.yaml` 定义的管理 REST/JSON API；Agent 使用版本化 Protobuf/gRPC 通道，协议源在 `api/proto/axivow/agent/v1/`，生成代码在 `api/gen/agent/v1/`（不得手工编辑）。数据库、身份授权、策略决定和敏感数据访问均由 Backend 最终校验。技术栈选型历史与当前实现对照见 [Backend 与 Agent 技术栈](../docs/architecture/backend-stack.md)；当前实现约定见 [`CLAUDE.md`](CLAUDE.md)。

## 当前状态

- REST API 与 Agent gRPC 服务均已实现并由 `cmd/axivow-backend` 启动；gRPC 承载心跳、事件流与 ACK、资产快照、策略分发、控制命令/Kill Switch、远程升级和同步研判。空库启动时幂等 bootstrap 单组织、内置角色与管理员 `admin/123456`（首次登录强制改密）。
- PostgreSQL 持久化使用 pgx + 手写参数化查询；Schema 由 `migrations/` 的 goose 迁移在 API/Worker 启动时应用，没有独立 Migrator 服务。
- 异步任务由 `cmd/axivow-worker` 消费，队列基于 PostgreSQL 租约（`FOR UPDATE SKIP LOCKED`），未引入 River 等外部队列。Worker 任务覆盖快速阶段评估、沙箱编排、评估 Sweeper 与回填、保留期清理、控制动作过期、灰度自动推进与 offer 补物化、审计导出/保留、运行时研判和会话记忆摘要。
- 已实现身份/RBAC、端点与设备组、资产/AI BOM、Skill 内容上传与静态/AI/沙箱评估、Session/Trace、策略签名与分发、Kill Switch、审计，以及 Gateway P0–P3。
- Gateway 的保留期默认值、trace 分区维护、服务令牌拆分与审计写入路径见 [Gateway Runbook](../docs/operations/gateway-runbook.md)。
- `deployments/docker/compose.yaml` 编排 postgres、api、worker、web；可启用 [单机 Skill 沙箱](../deployments/docker/README.md#单机-skill-沙箱)和 AI Security Gateway。通用 Sandbox 的专用节点部署见 [Sandbox Runtime 运维手册](../docs/operations/sandbox-runtime.md)。

## 快速开始

从仓库根目录执行（需要本地 PostgreSQL 与 `configs/secrets/` 下的 Secret 文件）：

```sh
go run ./backend/cmd/axivow-backend --config configs/backend.yaml
go run ./backend/cmd/axivow-worker --config configs/backend.yaml
go test ./backend/internal/...
```

可选 AI Security Gateway 使用 Compose 叠加启动（在仓库根目录执行）：

```sh
docker compose -p axivow -f deployments/docker/compose.yaml -f deployments/docker/compose.gateway.yaml --profile gateway up -d gateway
```

`configs/gateway.yaml` 是独立/生产部署示例，要求在 `/etc/axivow` 下预置 TLS 证书、`bundle.pub` 与 secret 文件后才可运行；仓库示例环境不具备这些文件。Compose 使用 `deployments/docker/gateway.yaml`（`controlPlane.baseURL` 指向 `http://api:8080`），启动前置条件见 [`deployments/docker/README.md`](../deployments/docker/README.md)。

配置只经 `--config` 指定的严格校验 YAML 加载，禁止环境变量注入。测试数据库需 `axivow_test`、`axivow_test_app`、`axivow_test_http`、`axivow_test_agentgrpc`。
