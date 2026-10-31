# Backend 开发约定

本目录只实现 Axivow 自托管 Control Plane 和异步 Worker。产品目标与通用安全约定继承根目录 `CLAUDE.md`；组件技术栈、通信和容器部署见 `docs/architecture/backend-stack.md` 与 [`docs/architecture/deployment.md`](../docs/architecture/deployment.md)。

## 配置与协作约束

- Backend/Worker 的运行时配置必须以 YAML 文件提供；API 默认开发文件为根目录 `configs/backend.yaml`，通过 `--config` 指定。Worker 当前没有可配置项；新增配置必须使用独立 YAML 文件并由 `--config` 指定。禁止 `os.Getenv`、`os.LookupEnv`、环境变量覆盖、dotenv、`${VAR}` 插值和 Docker `environment:` 配置注入。
- 配置解析使用维护中的 `go.yaml.in/yaml/v3`；启用未知字段拒绝，并校验必填值、范围及跨字段约束。配置缺失或无效时启动失败，不能静默退回环境变量或代码内默认业务值。
- 新增/修改配置项必须在同一任务中同步更新 YAML 类型/schema、示例、校验、启动命令和本文档；CLI 只提供配置文件路径或一次性操作，不逐个暴露业务配置 flag。
- YAML 只保存受控 Secret 文件/凭证存储引用，不写密钥原文；任何凭证错误不得在日志中回显值。
- Backend 开发者只写分配给自己的 `backend/` 文件；共享 `api/`、`go.mod`、根级配置和文档由集成/契约负责人协调单写。跨模块先确认契约、错误语义和文件所有权，禁止并发编辑同一文件。
- 多 Agent 协作须遵守 [`docs/architecture/development-workflow.md`](../docs/architecture/development-workflow.md)，完成时列明文件清单、契约/配置影响和验证结果。

## 责任边界

- Backend 服务整个 Axivow 支持的 AI Agent 生态。Claude Code 是首批接入对象，后续包含 Hermes、OpenClaw 等；不要把 Claude 专属 Hook/Mods、工具名、Session 假设或字段设计成通用业务模型的必填依赖。
- 资产、Agent 实例、Skill/MCP/Plugin、运行时 Session/Trace、策略和审计采用通用领域标识。保留 `agent_product`、产品/adapter 版本、运行表面、原生事件名/schema 与原始扩展字段，支持各 adapter 不同的能力和语义。
- Agent 能力目录按产品、客户端版本、表面、事件和动作记录支持状态；未实现/客户端不支持的能力显式表达，不推断其他 Agent 具备 Claude Code 的 Hooks、Mods 或阻断机制。
- Backend 是身份、资产/AI BOM、审批注册表、策略、检测结果、审计、DLP 规则、Skill 内容版本和端点控制命令的权威来源。
- HTTP REST API 服务浏览器控制台与平台集成；Agent gRPC 服务处理探针注册、事件流、ACK、策略分发和安全响应控制。
- API Server 和 Worker 是同一模块化 Backend 的独立运行进程；不得未经架构评审就拆成微服务。
- 生产目标使用 Docker Engine + Compose v2；API、Worker、可选 Gateway 和一次性 Migrator 从同一 Backend OCI 镜像以不同入口运行。Backend 目录目前尚无可部署 Dockerfile/Compose。
- Gateway 是平台可选接入能力，设计为独立入口和容器，不要求 Agent 接入依赖 Gateway；当前只预留 `internal/gateway/`，入口尚未实现。
- Skill/组件 AI 检测在异步 Worker 中编排；不可信内容的实际执行必须交给独立沙箱运行边界。
- Skill 完整内容由 Agent 通过授权的独立上传接口写入 PostgreSQL 内容版本表；该上传不走运行时事件 DLP 脱敏，也不进入 Agent gRPC 长连接事件流。
- Skill 内容和高频运行时 Event/Trace 分表存储。内容版本采用不可变哈希标识，并受租户授权、访问审计、保留/删除及数据库备份策略约束。
- Gateway 只对实际经过 Gateway 的模型请求/响应提供完整流量 DLP；端点 Agent 可见数据的 DLP 覆盖边界必须如实展示。

## 代码与接口约定

- 代码分析优先使用 codegraph：先通过 `codegraph_explore` 获取相关符号源码与调用关系，再决定是否需要直接读取文件。
- 禁止在单个 Go 文件中堆叠超长内容。新文件保持单一职责、规模可控（通常不超过约 500 行）；当文件因承担多个职责而明显超长时必须拆分到独立文件（类型/配置、领域逻辑、传输与存储适配、测试各自成文件），不得机械按行切割。已超长的现有文件不得继续在其中追加新职责或大段逻辑，新增内容放入新的聚焦文件。
- REST 路由使用 Go 标准库 `net/http` handler；OpenAPI 3.1 是浏览器 API 契约来源。只有在真实路由规模需要时再引入路由依赖。
- Agent 协议使用 `api/proto/axivow/agent/v1/` 中的 Protobuf 定义，并通过 Buf 校验/生成；`api/gen/` 生成物不得手工编辑。
- 依赖边界建议为 `transport → app/use cases → domain → ports`; PostgreSQL、Skill 内容存取、模型 Provider 由外层适配。
- PostgreSQL 访问使用 pgx/sqlc 生成查询，Schema 变更使用审查过的 SQL migration；Skill 原文使用 PostgreSQL `BYTEA`/TOAST 存于独立内容表。Session/Trace 领域数据和 Backend 服务自身的 OpenTelemetry Trace 不混为一套业务数据。
- API Server 与 Worker 共用 Backend 领域逻辑；可因故障隔离单独扩容，不重复实现授权规则。
- Backend 不得导入 `agent/internal/`；Agent 事件、身份、策略版本及响应动作通过版本化共享协议交换。
- 共享 Agent 协议定义通用外层信封与可版本化扩展字段；产品 adapter 保留原生事件语义，Backend 的通用处理不能因 Claude Code 专属字段缺失而失败。

## 安全与运维约定

- 每个 API 入口都执行服务端认证、租户边界检查、RBAC 与资源级授权；隐藏 UI 控件不构成授权。
- 密钥通过 YAML 中的受控 Secret 文件/凭证存储引用加载；禁止以环境变量作为配置或秘密注入来源，避免密钥进入源代码、日志、任务参数和事件详情。
- 日志用结构化字段记录请求 ID、调用方、资源 ID、动作、决策和结果；禁止写入未脱敏 Skill 原文、模型凭证或会话正文。
- Agent gRPC 长连接需有身份轮换、心跳、限流、断线恢复、重复事件去重及慢客户端保护。
- Kill Switch 记录发起、审批、目标、下发、Agent 确认、实际结果和恢复；不得把下发成功表述为动作已生效。
- PostgreSQL 中元数据、运行时事件和 Skill 原文的保留、删除、备份、加密与恢复流程由平台配置并审计。

## 当前脚手架状态

- `cmd/axivow-backend` 启动 HTTP API；启动时对 PostgreSQL 执行 goose 迁移（`backend/migrations/`）并在空库上幂等 bootstrap 单组织 + 内置角色 + 管理员 `admin/123456`（首次登录强制改密）。`/healthz` 与 `/api/v1/health` 仅返回进程存活，不得作为数据库可用或 Agent 服务就绪的探针。
- 已实现：本地账号登录/登出/`me`/改密（bcrypt cost 12、HttpOnly Secure SameSite 会话、CSRF、登录限流）、用户/RBAC（五个内置角色、permission code 服务端校验、组织作用域）、端点与设备组清单接口。领域逻辑在 `internal/identity`、`internal/inventory`、`internal/audit`，持久化在 `internal/storage/postgres`（pgx + 手写参数化查询 + goose 迁移），HTTP 在 `internal/transport/http`。
- `cmd/axivow-worker` 当前只验证独立进程启动和信号退出，尚未消费任务。
- 尚未实现：Agent gRPC（`internal/transport/agentgrpc/` 仍为占位）、资产/Skill 内容上传、评估、运行时 Session/Trace、策略分发、Kill Switch、Gateway。
- `api/openapi/` 已冻结完整管理 API 契约（Task 1）；Protobuf 尚未生成可运行服务代码。
- 本地命令：`go run ./backend/cmd/axivow-backend --config configs/backend.yaml`（需本地 PostgreSQL 与 `configs/secrets/postgres-password`）；测试 `go test ./backend/internal/...` 需要测试库 `axivow_test`、`axivow_test_app`、`axivow_test_http`。新增 HTTP 路由时继续放在 transport 层并通过 app 装配。
