# Backend 与 Agent 技术栈

- 状态：技术选型历史 + 当前实现对照
- 日期：选型 2026-10-31；当前实现对照 2026-12-05
- 范围：Axivow Backend、macOS/Windows/Linux Endpoint Agent、共享协议

> **文档定位：**下文保留 2026-10-31 的技术选型论证，其中标注“曾评估/历史方案”的内容不再代表当前实现。当前实现以代码、`backend/README.md` 和 `backend/CLAUDE.md` 为准；`phase-1-implementation-status.md` 为 2026-10-31 历史快照，仅作参考。当前实际：Go 1.26（`go 1.26.0` / `toolchain go1.26.10`）、PostgreSQL 18 + pgx/v5 + 手写参数化查询 + goose 迁移（未使用 sqlc）、gRPC/Protobuf（Buf 生成，生成代码在 `api/gen/agent/v1/`）、PostgreSQL 租约队列（`FOR UPDATE SKIP LOCKED`，未引入 River）、Backend/Worker 以 `CGO_ENABLED=1` 构建并依赖 tree-sitter 做 AST 检测（Gateway 纯 Go、`CGO_ENABLED=0`）、AI Security Gateway 已实现 P0–P3、部署资产位于 `deployments/docker/`、前端为 Umi Max + antd 6 + npm。

## 产品边界

Axivow Go 代码分成两个独立运行和发布的部分：

- **Agent**：安装在端点，负责多种 AI Agent 的本机资产发现、运行时 adapter、OS Probe 可视识别、可见字段 DLP、策略执行、事件缓冲和上报。首批提供 Claude Code Settings Hooks/Mods adapter；后续增加 Hermes、OpenClaw 等 adapter。Agent 原生运行在 macOS、Windows、Linux，不作为 Backend Docker 容器运行。
- **Backend**：企业自托管 Control Plane，负责端点身份与注册、资产/Agent BOM、Skill 内容和检测任务、策略、Session/Trace、DLP/Gateway、审计、管理 API 和控制台数据服务。
- **Worker**：Backend 的异步执行进程，负责 AI 检测编排、扫描任务、报表等后台任务。执行不可信 Skill 的沙箱运行器与普通 Backend Worker 隔离。

用户已确定 Agent 和 Backend 都使用 Go，端点覆盖 macOS、Windows、Linux，Control Plane 自托管 Docker。下表保留当时整理的目标技术基线；标注“曾评估/历史方案”的项未落地或已被替代，当前实际依赖以 `go.mod` 与 `deployments/docker/` 为准。系统边界属于已定设计，其他依赖版本须在对应模块变更时复核并锁定。

## 技术栈建议

| 层次 | Agent | Backend |
| --- | --- | --- |
| 语言与工具链 | Go 1.26.10；`go.mod` 最低语言版本 1.26.0 | Go 1.26.10；`go.mod` 最低语言版本 1.26.0 |
| 运行形态 | macOS/Windows/Linux 原生服务/探针，按 OS 与架构构建 | Go 模块化单体，拆分 API Server 与 Worker 进程/容器 |
| 管理与浏览器 API | — | REST/JSON、OpenAPI 3.1（`api/openapi/axivow.yaml`）、Go 标准库 `net/http`、手写 handler（`oapi-codegen` 曾评估，未采用） |
| Agent 控制与事件 | gRPC/HTTP2、Protobuf | gRPC/HTTP2、Protobuf |
| 协议生成 | Buf 统一 lint、兼容性检查和代码生成 | 同一 `api/proto/` 协议源；Buf 生成 Go 类型/服务代码到 `api/gen/agent/v1/` |
| 事件缓冲/主数据库 | 本地限量、可轮转的 spool 文件 | PostgreSQL 18、pgx/v5、手写参数化查询、goose SQL migrations（未使用 sqlc） |
| 后台任务 | — | PostgreSQL 租约队列（`FOR UPDATE SKIP LOCKED`）；由独立 Backend Worker 执行（River 曾评估，未引入） |
| Skill 内容 | Axivow Agent 按平台授权上传 Skill 完整原文；此数据不经过运行时事件 DLP 脱敏 | PostgreSQL 独立内容版本表保存原文（`BYTEA`/TOAST）及哈希、来源、授权和扫描状态 |
| 日志与服务遥测 | 结构化日志、Agent 健康/覆盖度/上报确认 | `log/slog` 结构化日志；标准库纯文本 `/metrics`（无 Prometheus/OpenTelemetry SDK）；OpenTelemetry 曾评估，未接入 |
| 部署 | 签名的系统原生安装包/服务；支持远程升级和完整卸载 | Docker Compose 自托管；部署资产在 `deployments/docker/`；PostgreSQL 必需 |

截至 2026-10-31，Go 1.27.3 是最新 Go 主版本线的补丁，但其 macOS 最低要求是 13。Axivow 选择仍受官方支持的 Go 1.26.10，以覆盖更广的端点版本；官方 Go 版本支持规则是在出现两个更新主版本前持续提供关键修复。Go 1.26.10 作为补丁工具链锁定于 `go.mod` 的 `toolchain` 指令，语言最低版本为 `go 1.26.0`。PostgreSQL 18 当时计划锁定 18.6（官方支持至 2030-11-14）；当前 `deployments/docker/compose.yaml` 使用 `postgres:18` 浮动标签，升级前需按 PostgreSQL 18 官方镜像的数据卷布局复核。pgx/v5 官方支持 Go 1.25+ 与 PostgreSQL 14–18，满足此组合。版本随官方安全修复更新。

**最大化三平台兼容的 Go 基线：Go 1.26.10。**截至 2026-10-31，它是最新 Go 1.26 补丁版；Go 1.26 支持 macOS 12 Monterey 起，而 Go 1.27 起提高到 macOS 13。Go 工具链的基础运行要求是 macOS 12+、Windows 10/Windows Server 2016+、Linux kernel 3.2+（Linux 3.2 的明确架构基线包括 amd64；其他架构需按官方矩阵验证）。因此先以 Go 1.26.10、macOS 12+、Windows 10/Server 2016+、Linux amd64 kernel 3.2+ 作为**工具链兼容下限**。目标架构建议包括 macOS amd64/arm64、Windows amd64/arm64、Linux amd64；Linux arm64 在确认具体发行版/内核矩阵后加入正式支持。默认使用 Go 的最低指令集目标（amd64 v1、arm64 v8.0）。Agent 构建使用 `CGO_ENABLED=0` 以获得静态二进制；Backend/Worker 因静态扫描的 tree-sitter AST 检测依赖 CGO，使用 `CGO_ENABLED=1` 构建并需要 C 工具链（曾计划统一 `CGO_ENABLED=0`，已按实际方案调整）；Gateway 为纯 Go，保持 `CGO_ENABLED=0`。WSL 1 不受 Go 支持。

以上是 Go 二进制的兼容下限，不等于 Axivow 全功能 Probe 的产品支持承诺。操作系统级网络/文件/进程控制、权限授权、签名与安装服务可能要求更新 OS。要保住最大兼容范围，Probe 必须按平台声明能力并对缺失能力降级；不把需要较新 System Extension、内核扩展或驱动的功能设为基础 Agent 运行前提。最终产品支持矩阵以各发行版真实 OS 上的安装、发现、Hook、采集、阻断、升级、卸载验收为准。对于已停止安全维护的旧系统，可以报告技术可运行性，但不应承诺为企业受支持平台。

与当前后端技术栈的兼容性也符合 Go 1.26：pgx/v5 支持 Go 1.25 及以上，gRPC-Go 文档支持 Go 的最近两个主版本；因此这些选用组件均覆盖 1.26。River 当时最低 Go 1.24，但已评估后未引入。Go 的官方策略是在出现两个更新主版本前为当前版本提供关键修复；Go 1.26 的支持窗口会在 Go 1.28 成为第二个更新主版本时结束，需要届时升级工具链并重新评估 macOS 最低版本。

## Agent 与 Backend 通信

- **Agent 控制面通道：gRPC 双向流。**用于 Agent 注册后的身份续期/心跳、事件流与确认、策略版本分发、Kill Switch/控制命令和执行结果回报。连接采用 TLS，并以设备/Agent 身份进行认证；事件需带稳定 ID/序号，Backend 幂等去重，断线后 Agent 按确认位置续传。
- **管理控制台 API：REST/JSON。**由 Go Backend 提供 OpenAPI 3.1 契约，浏览器不连接 Agent gRPC。HTTP handlers 使用标准 `net/http` handler。
- **运行配置：严格校验的 YAML。**Backend/Worker/Agent 配置通过显式文件路径加载，禁止环境变量和 dotenv 注入；未知字段、缺少必填值及非法范围必须在启动时失败。Go 使用 YAML 官方组织维护的 `go.yaml.in/yaml/v3` 稳定版本；此库 v3 API 冻结且接受安全修复，适用于当前架构。
- **Skill 全量上传：独立 HTTPS 上传接口写入 PostgreSQL。**Agent 将完整 Skill 文件集打成确定性归档，走经认证/授权的 HTTPS 上传接口；不能混入长连接事件流，也不能应用运行时事件 DLP 对内容做改写。Backend 将不可变归档存入独立的 Skill 内容版本表，字段使用 `BYTEA` 并由 PostgreSQL TOAST 负责大字段页外存储；同一记录保存 SHA-256、长度、格式、来源端点、授权人/策略和版本状态。内容表与高频 Trace/Event 表分开，内容删除与资产/扫描引用通过数据库事务和保留策略管理。PostgreSQL 单字段上限为 1 GB；Axivow 另设可配置上传上限并在接收前检查，不能等数据库报错。该限制适用于本期 Skill 包，不适用于无限大的附件/转储。超大制品将来若出现明确需求再重新评估外置存储。
- **协议分开演进：**Agent Protobuf 定义放在 `api/proto/axivow/agent/v1/`；Backend/Console OpenAPI 文件放在 `api/openapi/`；稳定的事件 schema 放在 `api/events/`。协议变化保持向后兼容，Agent 和 Backend 可分批发布。

gRPC 比单纯周期轮询更适合连续事件、策略推送和紧急控制；HTTP API 对浏览器、企业代理和第三方集成更直观。双协议会增加契约与发布管理，因此只用于这两个有明确消费方的边界，不在 Backend 内部模块之间引入 RPC。

## Backend 服务与存储

- **应用形态：模块化单体。**资产、身份、Assessment、Runtime Detection、Policy、Session/Trace、DLP/Gateway、Audit、存储等领域在同一 Backend 代码边界内；API Server 和 Worker 是同一模块化后端的不同进程，不先拆微服务。
- **HTTP：Go 标准库 `net/http`。**管理 API、Agent 安装/注册与健康检查均使用标准库，减少部署和依赖负担；当前未引入第三方 router，handler 不包含领域规则。
- **API 契约：OpenAPI 3.1。**`api/openapi/axivow.yaml` 作为 Go HTTP API 与前端 API Client 的共同来源；handler 与业务实现手写且可测试（`oapi-codegen` 曾评估，未采用）。
- **Agent 协议：Protobuf + gRPC-Go + Buf。**Buf 管理 Protobuf lint、生成和破坏性变更检查，生成代码输出到 `api/gen/agent/v1/`。消息定义按版本迭代，避免用任意 JSON map 作为长期协议。
- **关系/事件元数据：PostgreSQL 18。**承载企业身份、设备和资产关系、版本/哈希、策略与动作、Session/Trace/Span 元数据、审计及任务状态。大体量运行事件按时间范围规划索引/分区；Skill 原文单独放在内容版本表，不与高频事件或普通元数据行混存。
- **SQL：pgx/v5 + 手写参数化查询。**保留显式 SQL 与可审查的事务边界，避免在安全域依赖隐式 ORM 查询行为；`pgx` 同时支持 PostgreSQL 批量写入等原生能力。sqlc 曾评估但未采用。
- **迁移：goose + SQL migration。**Schema 变更按顺序提交，可审查、可回滚的迁移策略和备份恢复需配套实现。
- **异步任务：PostgreSQL 租约队列。**任务表以 `FOR UPDATE SKIP LOCKED` 领取，配合租约、尝试栅栏、退避和幂等键；用于 AI Skill 检测、沙箱任务编排、保留清理、动作过期、灰度自动推进和审计导出等。与业务数据同库，不增加 Redis/Kafka/NATS 运维依赖；River 曾评估但未引入。沙箱任务只在隔离 Runner 里执行不可信内容。
- **内容存储：PostgreSQL。**本阶段不引入对象存储服务。Skill 内容完整保存在 PostgreSQL `BYTEA`/TOAST 字段的独立不可变内容版本表中；优先考虑统一授权、事务、删除和 Docker 部署体验。此选择意味着数据库备份、WAL、复制、恢复和容量评估均包含 Skill 内容；需隔离高频事件表并避免把内容列拉入常规查询。超过单字段 1 GB 或内容体量使数据库备份/恢复目标无法满足时，再以容量数据为依据评估外置对象存储，而不是当前部署依赖。
- **身份：**首阶段采用本地账号密码登录及组织 RBAC，不依赖 OIDC/SSO；首次初始化管理员为 `admin` / `123456`，首次登录强制改密，密码以 bcrypt cost 12 或更高代价哈希保存。Backend 对请求执行认证、授权、租户隔离和审计；Agent 使用独立设备身份和可撤销的每 Agent Bearer 令牌接入。不能信任前端传入的角色或策略结果。
- **AI 能力：**Assessment/DLP 调用经配置的模型服务，通过 Provider Adapter 隔离供应商 API；服务端保护供应商密钥、超时、重试、限流和内容留存策略。此处不引入通用 Agent 框架作为主 Backend 架构依赖。
- 当前实现状态以代码、`backend/README.md` 和 `backend/CLAUDE.md` 为准（`phase-1-implementation-status.md` 为 2026-10-31 历史快照，仅作参考）：REST API、Agent gRPC、PostgreSQL 存储、异步 Worker、Gateway 与沙箱 Runner 均已落地；实际依赖见 `go.mod`，本表中 River、OpenTelemetry 等未接入项已标注为历史方案。

## Agent 工程边界

Agent 与 Backend 在一个 Go module monorepo 内协作，但拥有独立入口、内部包、配置、版本和构建产物。两者可依赖 `api/` 中的协议源及 `api/gen/` 的共享生成 wire types，并各自维护业务实现于 `agent/internal/`、`backend/internal/`；二者不能互相导入对方内部包。Go 官方未规定 `api/` 目录名；Axivow 将它作为跨语言契约边界，具体依据见 [`api/README.md`](../../api/README.md)。

Agent 内部将通用 adapter 契约、生命周期、事件缓冲、策略和上报，与各 AI Agent 产品 adapter 及 macOS、Windows、Linux 系统适配隔离。首批 Claude Code adapter 包含 Go Settings Hook handler 和 JS/TS Mods plugin；后续 Hermes、OpenClaw 等产品按各自公开扩展点实现独立 adapter，不能向通用核心添加 Claude 专属假设。Go Settings Hook handler 处理经典命令事件；随 Agent 发布的最小 JS/TS Mods 插件运行于 Claude Code 自带的受限 Mods runtime，无需端点单独安装 Node.js。两类适配器汇入统一事件/策略管线，Go Agent 是身份、策略、决策、本地 spool 和 Backend 通信的权威组件。Mods IPC 默认通过短时凭证保护的 loopback 请求；CLI 可回退到受控 `$.process.run` 本地命令，不能将 CLI-only 的进程接口用于 Desktop/VS Code。管理员策略可能禁用 Mods HTTP API，因此需逐版本/表面验证并报告桥接可用性，不允许公网绕传。按客户端版本和 CLI/Desktop/VS Code 表面逐事件协商能力，不支持项单独报告，其余事件继续工作。操作系统相关实现放在单独平台子包并使用平台构建约束；采集能力、阻断能力、权限需求分别声明。未收到服务端 ACK 的事件留在本地限量缓冲区，按重试策略续传；传输前执行本机可见字段的尽力 DLP 和凭证过滤。

通用 adapter 边界由 `agent/internal/adapter/` 定义；Claude Code 首批 adapter 的 Hook/Mods、IPC 与版本能力协商细节见 [`agent-distribution-and-hooks.md`](agent-distribution-and-hooks.md)。

## 部署边界

部署技术和镜像决策统一见[自托管容器部署架构](deployment.md)：Docker Engine + Compose v2；NGINX Unprivileged Console/Web 入口；Distroless nonroot Backend API、Worker 和可选 Gateway；PostgreSQL 持久化数据库；独立 gVisor `runsc` Sandbox Runner。Endpoint Agent 仍按 macOS/Windows/Linux 原生安装，不在容器内运行。当前实现资产在 `deployments/docker/`（`Dockerfile.backend`、`Dockerfile.frontend`、`compose.yaml`、`compose.gateway.yaml`），没有独立 Migrator 服务（API/Worker 启动时执行 goose 迁移）；`deployment.md` 中的一次性 Migrator、`postgres:18.6` 固定标签和 `CGO_ENABLED=0` 构建属于早期目标方案，当前 Compose 使用 `postgres:18`，Backend/Worker 因 tree-sitter 使用 CGO。

## 目录结构

```text
Axivow/
├── go.mod                         # 单一 Go module；Agent/Backend 独立入口和发布产物
├── agent/
│   ├── CLAUDE.md                  # Agent 专属约定
│   ├── cmd/axivow-agent/          # 端点 Agent 入口
│   ├── internal/
│   │   ├── app/                   # 生命周期和依赖装配
│   │   ├── adapter/               # Agent 无关契约、注册、能力协商和事件归一化
│   │   ├── adapter/claudecode/    # 首批 Claude Code Settings/Mods adapter 与 IPC
│   │   ├── discovery/             # Agent/Skill/MCP/Plugin/模型端点发现
│   │   ├── runtime/               # Session、Hook/Mods 事件、策略执行与本机 DLP
│   │   ├── transport/             # Backend gRPC 客户端、ACK、重试
│   │   ├── spool/                 # 本地事件缓冲与轮转
│   │   └── platform/              # darwin、windows、linux OS Probe 实现
│   └── mods/claude-code/          # JS/TS adapter 源码和插件资源
├── backend/
│   ├── CLAUDE.md                  # Backend 专属约定
│   ├── cmd/axivow-backend/        # REST API 与 Agent gRPC 服务入口
│   ├── cmd/axivow-worker/         # 异步任务 Worker 入口（PostgreSQL 租约队列）
│   ├── cmd/axivow-gateway/        # 可选 AI Gateway 数据面入口
│   ├── cmd/axivow-sandbox-runner/ # 独立沙箱 Runner 入口
│   ├── migrations/                # goose SQL 迁移
│   └── internal/
│       ├── app/                   # 依赖装配和应用用例
│       ├── transport/http/        # net/http、OpenAPI HTTP handlers
│       ├── transport/agentgrpc/   # gRPC 服务端、注册、流和事件 ACK
│       ├── identity/              # 本地账号认证、Agent 身份、RBAC
│       ├── inventory/             # 端点、Agent BOM、组件和批准状态
│       ├── assessment/            # Skill 静态/AI/沙箱评估编排
│       ├── runtime/               # Detection、Session/Trace 和事件分析
│       ├── policy/                # 策略版本、评估、下发和审计
│       ├── gateway/               # 模型请求/响应安全代理
│       ├── audit/                 # 审计和安全响应/Kill Switch 状态
│       ├── sandbox/               # 沙箱 Runner 客户端与证据契约
│       ├── modelprovider/         # 模型 Provider 配置与调用
│       ├── storage/postgres/      # 元数据、事件与 Skill 内容的 PostgreSQL 存储
│       ├── jobs/                  # 异步任务 Worker 实现
│       └── config/                # Backend 配置与密钥引用
├── api/
│   ├── proto/axivow/agent/v1/     # Agent gRPC/Protobuf 契约源
│   ├── openapi/                   # Browser/Backend REST API 契约源
│   ├── events/                    # 可跨进程复用的 JSON Schema/事件约定
│   └── gen/                       # 生成代码；禁止手工修改
├── frontend/                      # Umi Max + antd 6 + npm 控制台
├── configs/
│   ├── agent.yaml                 # Agent 示例配置，不含真实密钥
│   ├── backend.yaml               # Backend/Worker 示例配置，不含真实密钥
│   ├── gateway.yaml               # Gateway 示例配置
│   ├── models.yaml                # 模型目录示例
│   └── sandbox-runner.yaml        # 沙箱 Runner 示例配置
├── deployments/docker/            # Dockerfile.backend、Dockerfile.frontend、compose.yaml、compose.gateway.yaml
├── docs/architecture/             # Agent、Backend 与整体架构决策
├── scripts/                       # 跨平台构建、协议生成和开发辅助脚本
└── test/integration/              # Agent-Backend、Gateway、Assessment 跨边界验证
```

## 技术决策比较

| 问题 | 选择 | 放弃项与原因 |
| --- | --- | --- |
| Go 版本基线 | Go 1.26.10 | Go 1.27 更新，但最低 macOS 升为 13；选择 1.26.10 兼顾官方支持周期与 macOS 12 覆盖 |
| Agent/Backend 仓库结构 | 一个仓库、一个 Go module、顶层 `agent/` 与 `backend/` 分区 | 多 Go module/`go.work` 会增加共享协议与本地开发配置复杂度；现阶段用包边界和独立构建产物即可分开发布 |
| Backend 服务拆分 | 模块化单体，API 与 Worker 分进程部署 | 首期微服务增加容器、网络与升级负担；不可信沙箱仍单独隔离 |
| HTTP Router | 标准 `net/http` | 先以标准库减少依赖；若路由规模扩大，再评估 chi 等兼容 net/http 的 router |
| Agent 通道 | gRPC 双向流 + Protobuf | 仅 REST 轮询更简单但实时推送、续传确认与控制消息需更多自定义协议；gRPC 需做好 HTTP/2 代理与部署边界 TLS 终止说明 |
| 主数据库与队列 | PostgreSQL 租约队列（`FOR UPDATE SKIP LOCKED`） | 曾评估 River；独立 Redis/Kafka/NATS 提高首期自托管运维成本，有吞吐实测或跨节点事件流需求后再引入 |
| 数据访问 | pgx + 手写参数化 SQL + goose | sqlc 曾评估，未采用；通用 ORM 降低初期 CRUD 代码量，但复杂安全审计查询和事务边界要求更清楚可审查 |

## 仍需单独确定

- Agent OS Probe 使用的系统 API、安装服务/签名要求是否会高于 Go 基线（macOS 12、Windows 10/Server 2016、Linux kernel 3.2）。
- Agent 首次注册、设备令牌签发/撤销、离线撤销和组织租户绑定协议。
- gRPC 入口的反向代理/LB、HTTP/2、TLS 终止位置、保活与重连参数。
- Protobuf 消息兼容策略、事件 ACK 粒度、限流与端点断网保留上限。
- Skill 内容表的上传大小限制、分块/重试设计、内容加密/保留/删除，以及 PostgreSQL 备份恢复容量目标。
- PostgreSQL 事件表分区、保留期限、数据归档与大规模写入容量基准。
- PostgreSQL 租约队列是否足以覆盖评估/沙箱队列隔离、长任务和任务取消（River 已评估但未引入）；gVisor runner 的 Linux 发行版兼容性、隔离验证及容量数据。
- AI Provider SDK/模型路由、企业密钥管理，以及模型调用数据保留策略。
- RBAC 是否需增加自定义角色、审计保留期限及平台升级策略；首阶段使用本地账号、内置角色，不包含 OIDC/SSO。

## 官方资料

- Go： [Go 1.26.10 release history](https://go.dev/doc/devel/release)、[minimum requirements](https://go.dev/wiki/MinimumRequirements)、[Go 1.26 release notes](https://go.dev/doc/go1.26)、[Go release/support policy](https://go.dev/doc/devel/release)
- PostgreSQL： [versioning policy](https://www.postgresql.org/support/versioning/)、[PostgreSQL 18 docs](https://www.postgresql.org/docs/18/)
- YAML 配置解析：[go.yaml.in/yaml/v3](https://pkg.go.dev/go.yaml.in/yaml/v3)
- 容器部署：[Docker Compose Specification](https://docs.docker.com/reference/compose-file/)、[Distroless](https://github.com/GoogleContainerTools/distroless)、[NGINX Unprivileged](https://github.com/nginx/docker-nginx-unprivileged)、[PostgreSQL Official Image](https://hub.docker.com/_/postgres)、[gVisor](https://gvisor.dev/docs/)
- DB： [pgx](https://github.com/jackc/pgx)、[goose](https://github.com/pressly/goose)；曾评估 [sqlc](https://docs.sqlc.dev/)
- API： [gRPC Go quick start](https://grpc.io/docs/languages/go/quickstart/)、[Buf code generation](https://buf.build/docs/generate/)；曾评估 [oapi-codegen](https://github.com/oapi-codegen/oapi-codegen)
- Jobs/telemetry：曾评估 [River](https://github.com/riverqueue/river)、[OpenTelemetry Go](https://opentelemetry.io/docs/languages/go/)
