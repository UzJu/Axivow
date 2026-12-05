# Backend 开发约定

本目录只实现 Axivow 自托管 Control Plane 和异步 Worker。产品目标与通用安全约定继承根目录 `CLAUDE.md`；组件技术栈、通信和容器部署见 `docs/architecture/backend-stack.md` 与 [`docs/architecture/deployment.md`](../docs/architecture/deployment.md)。

## 配置与协作约束

- Backend/Worker 的运行时配置必须以 YAML 文件提供；API 与 Worker 共用同一份 `backend.yaml`（默认根目录 `configs/backend.yaml`），通过 `--config` 指定。Worker 读取其中的 `database`、`policy_signing`、`audit`、`agent`、`agent_releases`、`agent_rollout`、`assessment_auto`、`runtime_judgment`、`sandbox` 等段，以及 `models_file` 指向的模型目录（`models`）。新增配置项必须同步更新 YAML 类型、校验、示例和文档，并由 `--config` 加载。禁止 `os.Getenv`、`os.LookupEnv`、环境变量覆盖、dotenv、`${VAR}` 插值和 Docker `environment:` 配置注入。
- 配置解析使用维护中的 `go.yaml.in/yaml/v3`；启用未知字段拒绝，并校验必填值、范围及跨字段约束。配置缺失或无效时启动失败，不能静默退回环境变量或代码内默认业务值。
- 新增/修改配置项必须在同一任务中同步更新 YAML 类型/schema、示例、校验、启动命令和本文档；CLI 只提供配置文件路径或一次性操作，不逐个暴露业务配置 flag。
- YAML 只保存受控 Secret 文件/凭证存储引用，不写密钥原文；任何凭证错误不得在日志中回显值。
- Backend 开发者只写分配给自己的 `backend/` 文件；共享 `api/`、`go.mod`、根级配置和文档由集成/契约负责人协调单写。跨模块先确认契约、错误语义和文件所有权，禁止并发编辑同一文件。
- 多 Agent 协作须遵守 [`docs/architecture/development-workflow.md`](../docs/architecture/development-workflow.md)，完成时列明文件清单、契约/配置影响和验证结果。

## 责任边界

- Backend 服务整个 Axivow 支持的 AI Agent 生态。Claude Code 是首批接入对象，后续包含 Hermes、OpenClaw 等；不要把 Claude 专属 Hook/Mods、工具名、Session 假设或字段设计成通用业务模型的必填依赖。
- 资产、Agent 实例、Skill/MCP/Plugin、运行时 Session/Trace、策略和审计采用通用领域标识。保留 `agent_product`、产品/adapter 版本、运行表面、原生事件名/schema 与原始扩展字段，支持各 adapter 不同的能力和语义。
- Agent 能力目录按产品、客户端版本、表面、事件和动作记录支持状态；未实现/客户端不支持的能力显式表达，不推断其他 Agent 具备 Claude Code 的 Hooks、Mods 或阻断机制。
- Backend 是身份、资产/AI BOM、策略、检测结果、审计、DLP 规则、Skill 内容版本和端点控制命令的权威来源。
- HTTP REST API 服务浏览器控制台与平台集成；Agent gRPC 服务处理探针注册、事件流、ACK、策略分发和安全响应控制。
- API Server 和 Worker 是同一模块化 Backend 的独立运行进程；不得未经架构评审就拆成微服务。
- 部署使用 Docker Engine + Compose v2；部署资产位于 `deployments/docker/`（`Dockerfile.backend`、`compose.yaml`、`compose.gateway.yaml`，另有 `Dockerfile.frontend`），API、Worker 和可选 Gateway 从同一 Backend 镜像以不同入口运行。没有独立 Migrator 服务；迁移由 API/Worker 启动时通过 goose 应用。`backend/` 目录不放 Dockerfile。
- Gateway 是平台可选接入能力，独立入口为 `cmd/axivow-gateway`，控制面在 `internal/gateway/admin`（挂在 `/api/v1/gateway/`，Bundle 端点 `/api/v1/gateway/bundles` 用 Bearer 令牌鉴权）。数据面通过 `trace.storage` 异步写 PostgreSQL。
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
- PostgreSQL 访问使用 pgx + 手写参数化查询 + goose 迁移（全仓未使用 sqlc）；Schema 变更使用审查过的 SQL migration；Skill 原文使用 PostgreSQL `BYTEA`/TOAST 存于独立内容表。Session/Trace 领域数据与 Backend 服务自身遥测（日志/指标）不混为一套业务数据。
- API Server 与 Worker 共用 Backend 领域逻辑；可因故障隔离单独扩容，不重复实现授权规则。
- Backend 不得导入 `agent/internal/`；Agent 事件、身份、策略版本及响应动作通过版本化共享协议交换。
- 共享 Agent 协议定义通用外层信封与可版本化扩展字段；产品 adapter 保留原生事件语义，Backend 的通用处理不能因 Claude Code 专属字段缺失而失败。

## 安全与运维约定

- 每个 API 入口都执行服务端认证、租户边界检查、RBAC 与资源级授权；隐藏 UI 控件不构成授权。
- 密钥通过 YAML 中的受控 Secret 文件/凭证存储引用加载；禁止以环境变量作为配置或秘密注入来源，避免密钥进入源代码、日志、任务参数和事件详情。
- 日志用结构化字段记录请求 ID、调用方、资源 ID、动作、决策和结果；禁止写入未脱敏 Skill 原文、模型凭证或会话正文。
- Agent gRPC 长连接需有身份轮换、心跳、限流、断线恢复、重复事件去重及慢客户端保护。
- Kill Switch 记录发起、目标、下发、Agent 确认、实际结果和恢复；不得把下发成功表述为动作已生效。
- PostgreSQL 中元数据、运行时事件和 Skill 原文的保留、删除、备份、加密与恢复流程由平台配置并审计。
- Agent 安装与注册链路：`publicBase` 只接受 `http`/`https` scheme 与白名单字符组成的 Host（含可选端口，长度受限），非法返回 400 `invalid_host`；插入安装脚本的值再做 shell/PowerShell 单引号转义。一次性注册码不经 URL、命令行参数或环境变量传递，由脚本在终端隐藏回显读取；重装先运行 `axivow-agent verify` 调用无副作用的 `GET /api/v1/agent/auth-check`（Bearer 校验，204/401），令牌失效才备份身份目录并重新注册。`expires_in_seconds` 与 `enrollment.token_ttl` 上限 24h；`device_group_id` 必须存在且属于当前组织（无效时不创建注册码）；注册码创建与设备注册分别写 `agent.enrollment_token.create` / `agent.enroll` 审计，审计不记录注册码或令牌原文。
- 安装密钥与设备复用：组织级可复用安装密钥保存在 `enrollment_tokens`（`kind='install'`、`max_uses=0` 表示不限台数、`expires_at` 远期），完整值用 AES-GCM 加密（`installer.secret_file`，缺失时自动生成 32 字节 0600 文件）后写入 `secret_ciphertext`，`token_hash` 用于注册查找。`GET /api/v1/install-settings`（`endpoints:enroll`）返回完整密钥供控制台生成部署命令；`POST /api/v1/install-keys/rotate|revoke` 仅 `install_keys:write`（platform_admin）。`POST /api/v1/agent/enroll` 接受客户端稳定 `installation_id`，按 `(organization_id, installation_id)` upsert endpoint：重装复用原设备并换发令牌，不新增设备记录；轮换安装密钥只吊销安装凭据，不影响已注册设备的设备令牌。审计只记录前缀和标识，不记录密钥原文。
- Agent 制品发布：`POST /api/v1/agent-releases`（`agent_releases:write`，仅 platform_admin）接收 tar.gz 发布包（根目录 `release-index.yaml` + 扁平制品文件），校验结构、每个制品的 SHA-256；配置 `agent_releases.public_key_file` 时还要求并验证 `file_signature`（RSA/ECDSA）。校验全部通过后才原子写入 `agent_releases.uploads_dir`（省略时写 `dir`，要求可写）：同一 version/os/arch 覆盖只读目录条目，索引合并读取，失败不改变已发布集合。上传上限 512 MiB（NGINX 对 `/api/v1/agent-releases` 单独放宽）。制品列表与下载仍为公开只读；发布写入 `agent.release.publish` 审计。

## Agent 升级计划自动推进（agent_rollout）

- 配置段 `agent_rollout`（YAML 严格校验，未知字段启动失败，禁止环境变量覆盖）：`scan_interval_seconds`（默认 15，5–300）是 Worker 扫描周期；`advance_interval_seconds`（默认 300，30–86400）是上一波全部 target 结束后到激活下一波的最小停留。两值都是部署级容量参数，修改后重启 Worker。自动推进只在 `auto_advance=true` 的计划上生效，且 Worker 必须运行（`axivow-worker`，compose 中为独立 `worker` 服务，同一 Backend 镜像切换 entrypoint）。
- 扫描候选为 `status=active`、`auto_advance=true`、`started_at IS NOT NULL` 且 `window_start` 未晚于当前时间的计划。`window_end` 到点仍未完成 → `paused`，`pause_reason=window_elapsed`；`window_start` 之前不推进。窗口已过期的计划仍进入候选，由 Service 执行一次暂停。
- 失败率 = `failed / (failed + verified + rolled_back + skipped)`，`restarted` 仍是中间态、不计入分母；只有已结束 target 非空且失败率**严格大于**计划 `failure_threshold` 时才暂停，`pause_reason=failure_threshold_exceeded`。
- 状态迁移复用升级计划状态机的 `Promote`/`Pause`，最终走 `ApplyRolloutTransition` 的 From 状态 CAS：两个 Worker 同时扫描时只有一个生效，失败方得到状态冲突/波次未完成并按 no-op 处理，不写重复审计。波次停留时间取当前波 target `updated_at` 的最大值，不新增列。
- 审计与告警由 Worker 写：`agent.rollout.promote`（diff 含 `trigger=auto`、`wave_seq`）、`agent.rollout.complete`（最后一波完成；优先级高于 promote）、`agent.rollout.pause`（diff 含 reason 与失败率统计），Actor 均为 `system/system`；暂停同时输出结构化 WARN 日志。审计写入失败只记日志，不回滚状态迁移。
- 自动推进不修改端点本地行为，也不新增 Agent 拉取逻辑；升级仍只由控制面物化的 upgrade action 经 gRPC 投递。`Start`/`Promote`（自动推进复用 `Promote`）在波次激活后立即物化该波 pending target 的 upgrade action（幂等键 `upgrade-rollout-<rollout_id>-<target_id>`），action 的 `expires_at = now + agent.upgrade_offer_ttl`；物化失败返回错误但不回滚已提交的波次状态，重复调用不重复创建 action。Worker 每轮对所有 `active` 计划（含 `auto_advance=false`）做一次幂等补物化，恢复物化失败后的现场，但绝不自动推进手动计划；补物化失败由 Worker 记录 WARN 并继续扫描其他计划，状态竞争按 no-op 处理。Worker 同轮还收敛 offered target，以 From=offered CAS 迁移（单轮有界，重复/并发扫描幂等）：关联 action 从未投递（`delivered_at` 为空）时，计划已终态或 `offered_at + agent.upgrade_offer_ttl < now` 置 `skipped`；action 已投递且 `COALESCE(delivered_at, offered_at) + agent.upgrade_offer_ttl < now` 仍无回报时置 `failed(error_code=offer_expired)`。过期口径以实际投递时间为准，暂停很久后才投递的 offer 不会立即被判失败。`Abort` 同步把计划中所有仍在 `offered` 的 target（含已投递未执行）置 `skipped` 并写 `error_code=rollout_aborted` 与原因；已进入执行阶段的 target 留给 Agent 回报。装配层在 `agentgrpc.NewServer` 前断言 runtime store 实现 `GetRollout`/`GetRolloutTarget`，防止 wrapper 静默关闭已中止计划的 offer 守卫。
- 计划级回滚只对源计划中 `verified` 且端点 `capabilities` 声明 `agent:upgrade_offer_v2=supported` 的 target 建反向计划；缺少能力的端点不进入计划，全部被排除时按 `ErrNoVerifiedTargets` 返回 409 `no_verified_targets`。审计 diff 同时记录 `excluded_targets` 总数与 `capability_excluded_targets`。
- heartbeat/Hello 的版本确认按 `endpoint_id + status='restarted'` 走端点索引读取唯一 target，再校验计划目标版本；不得扫描组织内全部非终态 target。

### 手工升级与端点升级进度

- 手工升级（`POST /api/v1/endpoints/{id}/upgrade-jobs`）把目标版本固化在 `parameters.release_version`：`reason` 列会被后续状态迁移覆盖，投递与列表展示都优先读参数，旧行动回退 `reason`。
- Agent 每次 `UpgradeResult`（中间阶段与终态）以 `stage`/`outcome`/`reason`/版本与 `reported_at` 合并写入 `control_actions.result_evidence`；`GET /api/v1/endpoints` 返回 `target_agent_version`（灰度计划目标优先，其次最近一次手工升级目标）与 `upgrade` 装饰（action_id、status、stage、outcome、reason、updated_at），控制台据此展示下载中/应用中/失败原因等进度，未回报时明确显示“已下发·等待回报”。阶段是 Agent 自报证据，不等于平台已验证生效。
- 终态动作不阻挡重试：重复提交先按幂等键回查，终态（succeeded/failed/rolled_back/expired/cancelled/unsupported）时以 `-retry-<纳秒>` 新键新建，进行中的尝试返回 409。已投递但超过 `expires_at` 仍无任何 Agent 回报的 upgrade 动作会被过期 Worker 收敛为 `expired`（`deadline_exceeded`），避免控制流中断后永远停在 dispatched；晚到的终态回报被忽略并记 WARN。
- 升级结果处理中的投递观察（requested→dispatched）与投递循环并发写同一行属正常竞争：冲突时重新读取 action 继续处理，不向 Agent 流返回错误；`UpdateActionStatus` 对陈旧期望重试一次。

### Agent 灰度指标出口

- `GET /metrics`（根路径、无会话认证，与 Gateway `/metrics` 一致）以标准库纯文本格式输出：`agent_rollout_rollouts{status}`、`agent_rollout_targets{status}`、`agent_rollout_waves{status}`、`agent_rollout_paused{reason}`、`agent_rollout_upgrade_seconds{quantile="0.5"|"0.95"}`、`agent_rollout_upgrade_seconds_max`、`agent_rollout_upgrade_verified_total`。不新增 Prometheus/OpenTelemetry 依赖。
- 指标是部署级聚合（单组织部署，不带组织标签），每次抓取直接查询数据库；查询失败返回 503 `metrics_unavailable`，不会输出全 0 伪装成功。固定状态列表会把缺失状态补 0，`pause_reason` 为空不计入暂停指标。
- `agent_rollout_paused{reason}` 的标签有界：只有系统写入的 `failure_threshold_exceeded`、`window_elapsed` 保留原值，管理员自定义备注、空串和其他值一律合并为 `manual`；`pause_reason` 是用户可控文本，绝不能原样写入无认证的指标出口。所有标签值经 Prometheus 文本格式转义（反斜杠、双引号、换行）。
- 该端点仅供指标抓取，生产必须由 NGINX 等反向代理限制为运维网段可访问；不在应用层新增匿名权限模型。失败率暂停的唯一告警出口仍是 Worker 的 WARN 日志 + `agent.rollout.pause` 审计 + `agent_rollout_paused{reason="failure_threshold_exceeded"}` 指标；仓库不内置 Webhook/邮件发送。

## 当前实现状态

- `cmd/axivow-backend` 启动管理 HTTP API 与 Agent gRPC 服务；启动时对 PostgreSQL 执行 goose 迁移（`backend/migrations/`）并在空库上幂等 bootstrap 单组织 + 内置角色 + 管理员 `admin/123456`（首次登录强制改密）。`/healthz` 与 `/api/v1/health` 仅返回进程存活，不得作为数据库可用或 Agent 服务就绪的探针。
- `cmd/axivow-worker` 已消费异步任务：快速阶段评估、沙箱任务编排、评估 Sweeper 与存量回填、保留期清理、控制动作过期、Agent 灰度自动推进与 offer 补物化、审计导出/保留、运行时研判和会话记忆摘要。Worker 与 API 共用 `backend.yaml`（见“配置与协作约束”）。（审计完整性巡检在 API 进程内运行。）
- 已实现身份/RBAC（本地账号、bcrypt、会话/CSRF、登录限流、内置角色与组织级自定义角色、按数据库角色权限判定、组织作用域）、端点与设备组清单、资产/AI BOM、Skill 内容版本上传、静态/AI/沙箱评估与 findings、Session/Trace、策略签名与分发、Kill Switch、审计与导出、Agent 发布/升级/灰度，以及 Gateway P0–P3。领域逻辑在 `internal/identity`、`internal/inventory`、`internal/assessment`、`internal/runtime`、`internal/policy`、`internal/audit`、`internal/gateway`，持久化在 `internal/storage/postgres`（pgx + 手写参数化查询 + goose 迁移），HTTP 在 `internal/transport/http`。
- `internal/transport/agentgrpc/` 已实现 Agent gRPC 双向流并由 `internal/app` 装配：Bearer 鉴权、心跳/注销、事件流与 ACK、资产快照、策略快照下发、控制命令（含 Kill Switch）、远程升级/灰度 offer、出站策略与能力协商、同步研判。异步队列基于 PostgreSQL 租约（`FOR UPDATE SKIP LOCKED`），未引入 River 等外部队列。
- `api/proto/axivow/agent/v1/` 为协议源，`api/gen/agent/v1/` 为已生成的 Go 代码（不得手工编辑）；`api/openapi/axivow.yaml` 是管理 API 契约源，HTTP handler 手写。
- Gateway 控制面补充：Key/路由/Provider 变更通过 `/api/v1/gateway/policy/status` 暴露 dirty 状态；Key 创建/禁用自动发布，路由/Provider 需显式发布；`/policy/revisions` 与 `/policy/rollback` 提供历史查询和回滚；Bundle ETag 使用内容哈希，发布版本以组织内 `MAX(version)+1` 为基线。
- Gateway 保留期：`gateway.request_log_retention_days`（默认 7）、`gateway.audit_retention_days`（90）、`gateway.trace_retention_days`（90）与 `gateway.trace_content_retention_days`（7）；API 启动及每小时清理行级数据，启动及每 24 小时创建未来 7 天 trace 分区、回填 default 分区并 DROP 过期分区。
- Gateway 敏感数据：请求记录与 trace 正文读取需要 `gateway:body_read`（默认仅 platform_admin），每次读取写唯一审计；Provider 凭证、trace 正文、请求记录使用 v2 AAD 密文（旧密文仍可读，建议离线重加密）；`/api/v1/gateway/audit/ingest` 已移除，审计写入只走服务令牌 ingest。
- Gateway 服务令牌可按端点拆分：Backend `gateway.bundle_token_file` / `credential_token_file` / `ingest_token_file`，网关 `controlPlane.bundleTokenFile` / `credentialTokenFile` / `ingestTokenFile`；为空回退 `token_file`/`tokenFile`，配置后对应文件缺失或为空启动失败。
- 部署资产：`deployments/docker/Dockerfile.backend`、`compose.yaml`（postgres/api/worker/web）、`compose.gateway.yaml`（可选 gateway profile）、`Dockerfile.frontend`；沙箱 Runner 是独立入口 `cmd/axivow-sandbox-runner`，部署在隔离主机。
- 本地命令：`go run ./backend/cmd/axivow-backend --config configs/backend.yaml`（需本地 PostgreSQL 与 `configs/secrets/postgres-password`）；Worker 和 Gateway 分别用 `go run ./backend/cmd/axivow-worker --config configs/backend.yaml`、`go run ./backend/cmd/axivow-gateway --config configs/gateway.yaml`。测试 `go test ./backend/internal/...` 需要测试库 `axivow_test`、`axivow_test_app`、`axivow_test_http`（`agentgrpc` 用例另用 `axivow_test_agentgrpc`：不存在时尝试经维护库自建，无 CREATEDB 权限则跳过）。新增 HTTP 路由时继续放在 transport 层并通过 app 装配。

## Skill 静态扫描与检测模型配置

- 静态扫描器 `static-0.8.0` 按完整归档执行，限制单文件 4MiB、文件总量 32MiB、条目 2048；非法路径/重复路径/链接/特殊文件/损坏归档使任务失败，二进制或非 UTF-8 文件返回 inconclusive，不输出安全结论。关键词规则仅供复核。
- 每条 finding 带 `rule_id`、`quote`、`column_start`/`column_end`、`evidence_redacted`；密钥证据只保存 `secrets` 包输出的掩码值。隐藏字符按行与风险等级聚合，全角/同形字/零宽绕过在 delineated、skeleton 归一化视图上复跑规则并映射回原文行列；AST 检测（Python/JS/TS，tree-sitter）已接入，解析失败会记录 `coverage.ast` 缺口。构建启用 CGO，需要 C 工具链，运行镜像不携带编译器。
- 归档级 AST（`astscan.AnalyzeArchive`）是生产静态阶段的权威结果：`ScanAndCorrelate` 一次解压后先做跨文件 import/require 与参数/返回值传播，再把结果注入逐文件检测，同一文件不再重复 AST 解析；来源证据写入落库 trace 的 source 节点（`OriginFile`/`OriginLine`）。跨文件模块必须能解析到归档内相对路径，裸模块跳过、越界路径和无法解析的导入记录低严重度 `ast.cross-file-incomplete` 缺口，不猜测。
- 每条 AST finding 生成有界数据流图（source→赋值/参数/返回/导入→sink）：节点 ≤50、标签 ≤200 字符、边去重，只保存类型/文件/行/列/标签/严重度，不含完整源码；标签收敛空白、掩码 URL 并截断。trace 存 `findings.trace jsonb NOT NULL DEFAULT '{}'`（与 finding 一一对应，列表查询不加载），并绑定 finding 的 `content_hash`；`GET /api/v1/findings/{id}/trace`（`findings:read`）按组织校验归属，返回 `{finding_id, content_hash, origin, truncated, nodes, edges}`。`origin=ast` 为 AST 数据流；没有 AST 数据流或存储 trace 已过期时，用 finding 的 file/line/quote/trigger/category 合成 `origin=evidence` 的三节点判定链路（证据→判定依据→结论，覆盖缺口只有结论节点），不读取或执行 Skill 内容，也不冒充运行时数据流。两种情况都绑定当前内容哈希，跨组织或内容版本不匹配时不会返回旧图。
- 可视化端点均绑定任务的内容哈希、按组织校验任务归属，不跨版本、不执行 Skill：`GET /api/v1/skill-assessments/{id}/structure`（`findings:read`）用 `reference` 的归档内引用图与该 run 的 findings 构建结构图，节点 ≤100、标签 ≤200 字符、URL/密钥脱敏，只包含归档内成功解析的相对引用（越界/绝对路径不生成节点或边）；`GET /api/v1/skill-assessments/{id}/ast?file=&focus_line=&depth=`（`findings:read`）从归档文件解析有界 AST 子图，仅支持 py/js/mjs/cjs/ts/tsx，节点 ≤300、深度 ≤8、标签 ≤200 字符，围绕 focus_line 的节点优先，按 child/call/import 边连接且不返回完整源码。文件不在归档内返回 404，不支持语言/解析失败返回 422（`unsupported_language`/`parse_failed`），参数非法返回 400，均不返回 500；解析只读文本，不执行 Skill。
- 示例/文档上下文（`assessment/mdcontext`，只做文本解析）：逐行识别 Markdown 代码围栏（含语言标记）、块引用（`>`），以及 `docs/`、`README*`、`testdata/`、测试/示例路径，取值 `code_fence`、`blockquote`、`docs_file` 或空（普通正文/无法判断）。仅文本指令类 finding（类别前缀 `instruction.`、`security.`、`role.`、`context.`、`prompt.`、`tool.`、`encoding.`，以及 `credential.access`）在非空上下文降一级（critical→high、high→medium、medium→low），每条只降一次，并写入 `Finding.context`（DB `findings.context`，`text NOT NULL DEFAULT ''`，旧数据为空串）。secrets、shell、AST、correlation、behavior 与覆盖缺口不降级；代码围栏中的真实脚本执行保持原级。控制台对非空 `context` 显示“示例/需复核”标签和人工确认提示，统计口径不变。
- 跨文件引用图（`assessment/reference` + `assessment/correlation.go`）只在归档内解析：读取 Markdown frontmatter（name/description/allowed-tools）、Markdown 链接、行内代码与代码块中的相对路径，规范化后匹配归档文件；`..`、绝对路径、盘符/反斜杠与链接条目一律拒绝并以低严重度 `reference.unsafe-path` 记录，找不到目标只报 `reference.unresolved` 覆盖缺口，不做相似路径猜测。Worker 在逐文件扫描完成后调用 `assessment.CorrelateArchive`，把关联结果与既有 findings 按规则/位置去重合并。
- 关联规则：文档指令（运行/安装/执行/部署，或解释器/`./` 命令位置）指向的脚本若存在动态执行、凭据访问或外传证据，产出 `correlation.instruction-executes-risky-script`，位置指向指令行，`trigger` 同时给出目标文件:行与规则 ID，置信度表示静态关联推断（0.65），严重度取目标 finding（至少 medium）。描述-行为一致性只在明显矛盾时产出 `behavior.mismatch`：声明为本地文本处理（发布说明/变更日志/格式化/文档等）却访问 `~/.ssh`、`~/.aws` 等凭据、上传到外部 URL 或执行 Shell，或显式 `allowed-tools` 未授权但存在执行/外传证据。缺少 description 或 allowed-tools 时不做权限推断；单纯网络或文件访问不触发。
- 关联分析只解析文本，不执行 Skill 内容、不联网、不读取归档外文件；`quote` 会收敛空白、掩码 URL 的路径/查询部分并截断，避免把 webhook 令牌写入证据。静态关联不是动态验证，执行结果需由沙箱另行确认。
- Shell 管线检测（`assessment/shellflow`，`mvdan.cc/sh/v3` 纯 Go 语法解析，只解析不执行）已在 `ScanFile` 中接入：覆盖 `.sh`/`.bash`/`.zsh`、带 Shell shebang 的无扩展名脚本，以及 Markdown 中明确标注 bash/sh 的代码块；识别下载→解释器管道、命令替换/变量进入 `eval`/`sh -c`、`base64 -d` 进 Shell 与破坏性命令（`rm -rf /`、`chmod 777 /`）。解析失败、文件超限或超时记录低严重度 `coverage.shell` 缺口，不能视为安全；shellflow 已覆盖的文件不再重复上报 `coverage.ast`，与规则引擎同类别同/重叠行命中按置信度跨规则去重。
- OpenAI 兼容 Provider 默认用 `max_tokens` 传递 `max_output_tokens`；可通过 `max_tokens_field: max_completion_tokens` 适配只接受新字段的供应商。模型输出因上限被截断（finish_reason=length / stop_reason=max_tokens）记 `model_output_truncated`，不会误报为 `invalid_model_output`；提高 profile 的 `max_output_tokens`（上限 16384）或缩小分块后重试。
- AI 阶段失败时执行详情额外记录 `ai_error`（截断到 200 字符）与上游 `ai_http_status`（有 HTTP 响应时），用于区分 429 限流、鉴权失败和 5xx；模型响应正文始终不落库、不写日志。推理模型单块调用通常需要 20–60 秒，`timeout_seconds` 上限为 120，建议不低于 90；超时或上游 5xx 先确认供应商状态与网络后重跑，不要改判定语义。
- `models` 为可选 YAML 配置（见 `configs/backend.yaml` 注释示例）；Provider 支持 `openai_compatible`/`anthropic`，密钥从相对配置文件的 `secret_file` 加载，Unix 权限不得开放给组或其他用户；修改配置后重启。禁止环境变量覆盖。
- AI 语义复核（`assessment/semantic.go`，检测器 `semantic-0.3.2`、提示词 `skill-review-004`）只在任务提交时绑定的模型配置执行。分块按字符类别加权的 token 预算（ASCII 约 4 字符/token、CJK/全角约 2 字符/token、其他非 ASCII 约 1 字符/token；单块 6000 token、总量 120000 token，最多 64 块），每块附带归档文件清单（路径/大小/语言，上限 4096 字符与 256 项，超限标记 `archive_list_truncated`）以减少跨文件盲区；清单计入块预算，不挤占正文。单行仍限制 24000 字符，超限明确不完整，不静默截断。预算仍为近似值，未接入供应商 tokenizer。提示词要求单块结论不超过 20 条；解析容忍 ```json 代码围栏或说明文字包裹的 JSON（仍严格校验结构、`findings` 必填与 100 条上限），结构无效仍为 `invalid_model_output`。模型返回的 trigger/impact/recommendation 在落库前用 secrets 包掩码，避免复制密钥原文；提示词要求这三项使用简体中文。校验通过的 quote 连同 rule_id 与字符列号随 finding 落库，供命中片段、证据高亮与判定链路使用（缺少 quote 时控制台无法对齐证据）。
- 模型证据逐条校验 file/line/quote：只有精确匹配原文的条目落库，无效条目丢弃并累计 `rejected_evidence`，单条坏引文不再导致整段 inconclusive；模型 JSON 结构无效仍为 `invalid_model_output`，调用失败、文件覆盖不全或预算溢出才判 `evidence_incomplete`，超时/额度/不可用保持区分。执行详情 `ai` 记录 profile、model、config_revision、detector/prompt 版本、chunks、calls、input/output tokens 与 `rejected_evidence`；模型说明文本始终按不可信纯文本展示。
- `GET /api/v1/model-configuration` 返回脱敏配置；`POST /api/v1/model-profiles/{id}/test` 使用固定合成提示验证模型返回，分别要求 `models:read`/`models:test`，首版仅 platform_admin。POST 沿用 session/CSRF，结果计入审计；测试可能产生供应商费用。
- 当前模型底座提供受限调用/连通测试与用途绑定（含每日 token 预留/结算）；不得把连接成功或模型测试通过描述为语义检测已启用。AI 语义阶段仅在提交时绑定模型且配置未变更时执行，否则该阶段保持 inconclusive；沙箱阶段 `completed` 才计入 completed，未观察、超时、失败或 unsupported 计为覆盖缺口（partial/inconclusive），按策略未触发不构成缺口，零沙箱发现不等于安全通过。

### 全局模型配置修订

模型目录是系统级共享能力，管理入口 `/system/settings`，规范 API 为 `/api/v1/system/model-configuration`。`default_profile` 替代开发中的 Skill 专属字段，各业务复用通用 Generate/ResolveProfile 接口。控制台使用结构化供应商/模型表单；API Key write-only 保存到 0600 Secret 文件，YAML 仍只保存引用。`models_file` 配置支持 API/Worker 自动读取新 revision。以上规则优先于前文初版仅只读/测试接口的状态描述。

### 跨模块引用目录

- `references:read` 是独立的低敏感读取权限（仅 `platform_admin` 与 `security_admin` 默认拥有），用于渲染“选择已配置资源”的表单控件；不随模型、用户、端点等资源的管理权限授予。
- 目录端点只返回选择所需字段，不包含 provider、base_url、凭据或 Secret 引用：`GET /api/v1/references/model-profiles?kind=`（`id/name/model/kind/default`）、`/references/users`（`id/username/display_name/role/disabled`，cursor 分页）、`/references/agents`（端点 `installation_id` 与已上报 `agent_instance_id`，以 `type` 区分）、`/references/endpoints`（`id/hostname/status/installation_id`）。
- 保存路径校验引用存在性并返回 400 `invalid_reference`：研判设置的 `profile_id` 与 `session_memory.summary.profile_id` 必须是 text Profile，`detection_plan.embedding_profile`（含产品级覆盖）必须是 embedding Profile。`system` principal 与审计法律保留的 `target_type`/`target_id` 仍是自由标识，不校验。
- 存储或模型服务未装配时（测试、旧部署）跳过对应校验；引用目录读取不写入审计。

## Skill 沙箱与自动评估

- 配置段 `assessment_auto`（YAML 严格校验，未知字段直接启动失败）控制部署默认值与容量参数：`enabled`（默认 `true`）、`detectors`（默认 `[ai]`，仅允许 `ai`/`static` 且不可重复）、`model_profile`、`sweep_interval_seconds`（默认 60，30–3600）、`batch_limit`（50，1–500）、`max_runs_per_hour_per_org`（120，1–10000）、`retry_backoff_seconds`（900，60–86400）、`concurrency`（2，1–8）、`task_timeout_seconds`（2700，300–3600）以及 `sandbox` 子段。显式零值不会被默认值静默替换，而是作为越界值在启动时被拒绝。
- `assessment_auto.sandbox`：`enabled`（默认 `false`）、`trigger`（`all` 或 `risk_findings`，默认 `all`）、`min_severity`（默认 `medium`，仅 `risk_findings` 生效）、`concurrency`（2，1–8）、`queue_limit`（500，1–10000）、`max_runs_per_hour_per_org`（20，1–1000）、`max_attempts`（3，1–5）、`retry_not_exercised`（默认 `true`）。`sandbox.enabled=true` 时顶层 `sandbox.url` 必须已配置，否则启动校验失败。Runner 侧自身 `concurrency`（1–8，默认 2）决定单进程槽位，启动时用 `docker info` 校验节点至少提供 `concurrency × 1 CPU / 512MiB`；`assessment_auto.sandbox.concurrency` 不应高于所有 Runner 槽位之和。证书文件不在配置校验阶段读取，由 Worker 构造 `sandbox.NewClient` 时读取，失败会使 Worker 启动失败；`sandbox.configured` 只表示 URL 已配置，不代表 Runner 可达或证书有效。
- `enabled`、`sandbox.enabled`、`sandbox.trigger`、`sandbox.min_severity` 只是部署默认值。组织在 `skill_assessment_settings` 保存后，`GET/PUT /api/v1/skill-assessment-settings` 以数据库为准；`source=yaml` 表示组织尚未保存。`concurrency`、`queue_limit`、`max_runs_per_hour_per_org`、`max_attempts`、`task_timeout_seconds` 是部署级容量参数，组织不能覆盖。开启沙箱但 Runner 未配置时 PUT 返回 409 `sandbox_unavailable`；GET 的队列统计失败只省略 `queue` 并置 `queue_error`，不阻断设置读写。
- 自动评估默认只跑 AI：`detectors=[ai]` 且模型配置不可用时整轮跳过，不回退静态检测、不静默缩减检测器集合；只有显式配置 `static` 才执行静态阶段。上传触发（`origin=auto`）在每次请求重新读取模型视图，Sweeper（`origin=backfill`）每轮通过 `PolicyProvider` 读取当前模型视图，模型配置热更新后无需重启。
- Sweeper 按 `sweep_interval_seconds` 扫描全部组织：先处理沙箱开关（与 `auto_enabled` 独立），再做模型日额度预检、瞬时失败重试、存量回填和沙箱补建。`auto_enabled=false` 只停止新建快速阶段任务，不阻止关闭沙箱时取消已排队任务。自动任务按“版本 + 策略修订 + 检测器”的请求哈希幂等去重；`policy_revision` 绑定已启用检测器版本与模型 digest/profile。
- 沙箱队列在 `sandbox_tasks`：状态为 `queued`、`retry_wait`、`running`、`completed`、`failed`、`cancelled`；唯一键 `(assessment_run_id, policy_revision)`。Worker 用 `FOR UPDATE SKIP LOCKED` 按 `priority, available_at, created_at` 全局领取，领取时 `attempt+1` 并写入 15 分钟租约；过期租约的 `running` 任务可被重新领取，旧 attempt 的回写被栅栏拒绝。失败退避为 30 秒 / 2 分钟 / 10 分钟（±20% 抖动），Runner 返回 429 时 5 秒后快速重试且不累计失败，空闲轮询 2 秒；真实失败达到 `max_attempts` 后任务 `failed`，`retry_not_exercised` 控制未观察到激活时是否自动重试一次（总执行次数上限 2）。
- 沙箱策略修订由 `sandbox.eval_revision`（默认 `"1"`，允许 `[A-Za-z0-9][A-Za-z0-9._-]{0,63}`）与场景/检测器版本共同派生。升级 Runner 镜像、Harness、场景或影响观测语义的采集脚本（包括 `collect.py`）时必须显式递增 `eval_revision`；否则已完成快速阶段的 run 不会按新策略重扫。递增后 Sweeper 会把最近沙箱任务绑定旧修订的终态 run 重新置为 `sandbox_pending` 并补建任务，旧修订的非终态任务同时取消。
- `task_timeout_seconds` 是快速阶段单次执行预算（默认 45 分钟，覆盖大 Skill 多块 AI 调用），装配层把快速阶段领取租约设为 `timeout + 5 分钟`，避免长任务被其他 Worker 重复领取。沙箱租约是独立的固定 15 分钟：Runner 容器执行超时 5 分钟、Backend 客户端超时 7 分钟，均小于租约；不要用提高 `task_timeout_seconds` 的方式延长沙箱执行。
- 沙箱证据写入 `sandbox_runs`（按 `assessment_run_id + policy_revision + attempt` 唯一），`GET /api/v1/skill-assessments/{id}/sandbox?attempt=N`（`findings:read`）返回最新或指定 attempt 的 `SandboxEvidence`；`attempt` 仅在大于 0 时过滤，省略/非法值返回最新一次。没有证据返回 404 `sandbox_not_run`，读取写审计 `assessment.sandbox_evidence.read`。证据只读、不含 Skill 原文，`coverage`/`evidence` 为 Runner 原始 JSON，由读取方按 harness 版本解释。保留由 `RetentionWorker` 按 `skill_contents.retention_until` 清理：删除已到期内容的 `sandbox_runs` 和终态 `sandbox_tasks`，非终态任务不删除；证据也随评估任务/组织删除级联清理。没有独立于 Skill 内容的证据保留配置，需要更短保留期必须另行制定清理流程。
- 审计（best-effort，失败只记日志，不影响评估或上传）：自动/回填 run 真正新建时写 `assessment.create.auto`（字段 `origin`、`policy_revision`、`detectors`、`reason`），幂等复用不重复写；Worker/Sweeper 使用 `ActorType="system"`、`ActorID="system"`，上传触发的自动 run 使用安装身份 `ActorType="agent"`、`ActorID=<installation_id>`。沙箱任务只有在 `sandbox_tasks` 实际插入新行时才写 `assessment.sandbox.enqueue`（`ON CONFLICT DO NOTHING` 的幂等冲突不写）；平台开关关闭、run 取消或 run 不再等待沙箱时写 `assessment.sandbox.cancel`。审计 diff 只含标识、版本和队列原因，禁止写入 Skill 内容或证据正文。
- 终态聚合：所有实际执行阶段 `completed` → `completed`；没有任何阶段 `completed` → `inconclusive`；至少一个 `completed` 且存在覆盖缺口（AI 不可用/超时/证据不完整、沙箱未激活/超时/失败/unsupported、队列 `deferred`）→ `partial`。`not_triggered` 和开关关闭的空沙箱状态不构成缺口。`partial`/`inconclusive` 不是安全通过，控制台必须展示覆盖缺口；零沙箱发现也不等于 Skill 安全。

## 运行时研判与会话记忆

- `runtime_judgment` 是部署默认值；组织级配置保存在 `runtime_judgment_settings`，由控制台 `GET/PUT /api/v1/runtime/judgment-settings` 管理并在每次摄入/研判/摘要任务中读取。YAML 仅在组织没有保存行时提供默认值；修改控制台开关无需重启 API/Worker。
- `session_memory` 参数：`recent_window_events`（1–200）、`relevance_limit`（1–100）、`max_input_tokens`（1000–32000）；`summary` 参数：`enabled`、`profile_id`、`segment_events`（1–200）、`segment_bytes`（4096–262144）、`max_calls_per_session`（1–500）、`max_input_tokens`（1000–32000）、`idle_timeout_seconds`（60–86400）。未知字段拒绝，禁止环境变量覆盖。
- 记忆表为 `runtime_session_memory`、`runtime_session_memory_keys`、`runtime_session_memory_events`、`runtime_session_memory_facets`；P1 摘要版本/任务表为 `runtime_session_memory_versions`、`runtime_session_memory_jobs`。`GET /api/v1/runtime/sessions/{sessionID}/memory`（`runtime:judgment_read`）返回 coverage、keys、确定性 digest、最近投影和可选摘要；关闭时返回 503。
- `runtime_session_memory_facets` 在摄入时增量维护 event_kind/tool/path/host 计数，digest 读取只做有界 top-N，不再每次研判扫描全部投影。`recent_window_events` 对连续研判生效（API 默认 20）。
- 记忆写入按会话在 `IngestEvents` 末尾批量执行（单 savepoint + 批量 key/projection/facet），不再每事件创建 savepoint；相关性检索按当前动作的 tool/path/URL/command 维度和 PostgreSQL FTS（`runtime_session_memory_events.search` GIN）分别查索引后在 Go 合并，`relevance_limit` 控制上限。
- P1 语义摘要由 `jobs.SessionMemoryWorker` 异步生成：严格 JSON、claim event_ids 必须属于本次段输入、source_hash 幂等、租约/退避、会话调用预算和空闲扫描（`EnqueueIdleSummaryJobs`，按组织 `idle_timeout_seconds`）；摘要只进入 `memory.summary` 作为索引，不进入 EventText，不能替代原始证据。Worker 的启用、模型 Profile、分段与调用预算按任务所属组织读取控制台设置；摘要仅在 `data_policy=redacted_excerpt` 时入队/执行，`metadata_only` 不生成空摘要。`GET .../memory/versions` 返回版本历史，`POST .../memory/rebuild`（`runtime:judgment_run`）只入队重建。
- `data_policy=metadata_only` 时记忆只保存结构/计数，不保存 prompt、命令、路径或 URL 内容；`redacted_excerpt` 才保存脱敏摘录。记忆表已接入保留清理，不能比源事件保留更久。
- 会话对话读取按 `(organization, endpoint, agent_product, native_session_id)` 合并同原生会话的全部非 synthetic 内部片段（Hook/Mods 可能因身份字段不同被拆成多行），再按 `(observed_at, sequence, event_id)` 去重；`/sessions/{id}/conversation` 与 `/runtime/alerts/{id}/conversation` 共用此窗口。Mods 的 turn answer、session.append 消息和工具事件在 `conversation` 投影中补齐，正文仍受 `runtime:read_sensitive` 门控。
- 同步 gRPC 研判和异步告警研判按组织读取 `profile_id`、`data_policy`、`max_events`、`max_input_tokens`、`shadow`；组织设置覆盖部署默认值。连续会话、告警和同步 gRPC 路径均优先使用有界会话记忆快照（同步路径按 native session 解析，当前事件仍来自请求，不伪造证据）；快照不可用时回退原事件窗口。
- 上下文契约版本为 `runtime-context-3`，提示词为 `runtime-judge-004`。`signals.rule_match` 只放规则标识/枚举，`signals.rule_observation` 才放可能引用 prompt/工具输入的 reason/evidence；提示词必须把后者明确标为不可信，不能把规则 evidence 当 trusted metadata。
- `context_coverage` 使用 `coverage-2`：`events_total`/`events_selected`/`events_uncovered`/`coverage_complete`、`prompt_history`、`content_visibility`、`truncation_reasons` 和模型 `model_missing_context`。coverage 必须由上下文构建器在写字段时记录，不能用“事件存在”推断“内容可见”；`tool_result` 正文仅在 `content_sources.tool_result=bounded`（默认）时以脱敏摘录发送（上限 1200 字符），其余配置只能声明为 `digest_only` 或 `absent`。
- 新组织默认 `data_policy=redacted_excerpt`，支持多轮意图检测；已有组织行保持原值。`metadata_only` 必须在控制台明确提示“不发送提示正文，AI 无法判断多轮意图”。默认变更不自动改写已有组织配置。
- 模型结论与执行语义分离：`verdict` 是分类，`recommended_action` 只是建议；后端派生 `effective_action`（allow/review/block）和 `enforceable`，Agent 只在 `effective_action=block && enforceable && !shadow` 时阻断，不能自行按 verdict/confidence 重新推断。`semantics_version=runtime-effective-1` 时按新语义执行，缺失时走旧 Agent 兼容分支。
- `model_missing_context` 持久化在 `runtime_judgments.model_missing_context`；它只表达模型自报缺口，平台 `context_coverage` 是权威覆盖率。shadow 研判不产生实际阻断，告警必须显式展示影子标记；会话风险快路径只消费非 shadow 风险。
- AI 告警使用 `aggregation_version=2`：`runtime_alerts` 保存首次/最新检测名称、峰值严重度、shadow 和 `latest_judgment_id`；每次命中写入不可变 `runtime_alert_detections`。告警 upsert 不允许把已执行状态、严重度或首次理由降级。`GET /api/v1/runtime/alerts/{alertID}/detections` 返回检测实例历史。
- `runtime_judgment_settings` 支持 `context_profile`（minimal/balanced/extended）和 `content_sources`（user_prompt/tool_input/tool_result/memory_excerpt/memory_summary/rule_observation）；`bounded` 才发送脱敏正文，`keys_only`/`digest`/`off` 不发送正文。context builder 必须按这些值写 `content_visibility`，不能用 data_policy 推断。

## AI 语义全链路检测

- 组织设置 `semantic_detection_enabled` 与 `detection_plan` 控制语义检测；`mode=shadow` 只落库 findings，`primary` 才进入现有研判/执行链路。运行时规则目录、规则告警和 Agent 本地规则执行已删除；只保留 always-on 自保护联锁与审计字段，AI findings 投影 AI 告警。自保护命中（`rule_id=self-protection` 的 denied/would_block 决定）在事件摄入时投影为独立运行时告警（`protection_id=runtime.self-protection`，按端点会话聚合，来源为“端点自保护”），它不经过 AI 研判、不参与检测评分，也不依赖 `runtime_judgment` 开关。
- 检测主链在 `internal/runtime/detection/`：Canonical Facts → Session Graph + Semantic State → 一次语义调用输出 family-scoped findings → Coverage/Confidence 门禁 → 融合。证据必须逐字匹配 `facts[].text`，状态/图/覆盖率不是证据。
- `api/events/v1/runtime-fact.schema.json` 是跨进程事实契约；`runtime_detection_facts/edges/state/findings/campaigns` 是 Backend 持久化缓存，原始 `runtime_events` 才是证据。事实/边/状态可重建。
- `GET /api/v1/runtime/detection-findings`、`GET/PATCH .../{id}`、`GET /api/v1/runtime/detection-campaigns` 分别提供结论、人工处置和跨会话活动；`family_label` 由后端返回，前端不得硬编码家族语义。
- 风险门控只跳过低信息事件；工具结果中的指令性内容、敏感来源、外联 sink 必须进入分析。长会话按相关性保留当前事件、注入载体、敏感源和外联 sink，token 预算裁剪不得丢掉当前证据正文。
- `test/runtimeeval` 保存完整语料与 smoke/core/extended/full 分层（12/≥40/≥80/258）；`test/runtimeeval/external` 定义 AgentDojo/ASB/InjecAgent/τ-Bench/AgentDyn 归一化导入格式。`backend/cmd/axivow-runtime-eval` 用真实模型回放并输出 recall/FPR/evidence/coverage；百分比门禁只对 full 语料生效。
- 语义污点 L0/L1 为确定性，L2 目前是本地词与 3–5 字符 n-gram 特征哈希的余弦相似度、L3 反事实判断由受限模型调用完成（另有确定性 source-removal 近似信号）；Metadata Critic 是 metadata-only 第二意见，默认关闭，均不得成为唯一告警依据。
