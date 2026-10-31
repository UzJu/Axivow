# Task 1 详细设计：共享契约、API 与领域状态

- 总体计划：[Axivow 首阶段产品闭环实施计划](../2026-10-31-axivow-phase-1-implementation-plan.md)
- 共享设计索引：[首阶段功能实现细节](../../../architecture/phase-1-implementation-details.md)
- 范围依据：[首阶段开发设计](../../../product/phase-1-development-design.md)
- 前置关系：先冻结 OpenAPI、Protobuf 与 JSON Schema；后续任务不得自行改变字段或状态语义。
- 本文是 Task 1 的功能实现细化；通用配置、组织、Agent 无关性、Docker/安全约束以全局文档为准。

## Task 1: 冻结首阶段共享契约与领域状态

**Files:**
- Modify: `api/openapi/axivow.yaml`
- Modify: `api/proto/axivow/agent/v1/agent.proto`
- Create: `api/events/v1/runtime-event.schema.json`
- Create: `api/events/v1/asset-snapshot.schema.json`
- Modify: `api/README.md`
- Modify: `docs/architecture/development-workflow.md`

**Interfaces:**
- HTTP families: `/api/v1/auth/*`, `/api/v1/users`, `/api/v1/roles`, `/api/v1/endpoints`, `/api/v1/endpoint-groups`, `/api/v1/agent-releases`, `/api/v1/agent/*`（Bearer 令牌 enrollment/content upload）, `/api/v1/assets`, `/api/v1/assessments`, `/api/v1/findings`, `/api/v1/sessions`, `/api/v1/traces`, `/api/v1/policies`, `/api/v1/actions`, `/api/v1/audit`。
- Agent gRPC stream messages: enrollment/identity, heartbeat, capability report, asset snapshot + tombstone/delta, runtime event batch + ACK, policy snapshot, upgrade offer, kill-switch/action result。
- Skill archive upload is a distinct authenticated HTTPS endpoint; archive content is not embedded in gRPC event messages.
- Common objects: Organization, User, Role/Permission, Endpoint, AgentInstallation, Asset/AssetVersion/Relationship, SkillContentVersion, AssessmentRun/Finding, AgentInstance, Session/Trace/Span/RuntimeEvent, Policy/Decision, Action, AuditRecord。

- [ ] 写 OpenAPI 与 Protobuf 契约，给出字段含义、ID 来源、幂等键、错误/重试语义、版本兼容规则、权限要求和内容大小边界。
- [ ] 给 runtime event 与资产清单定 JSON Schema，统一 `agent_product`、`adapter_version`、`surface`、原生事件名、能力状态、采集时间及 `unknown/not_collected` 语义。
- [ ] 将每个契约列出的生产者/消费者映射至 `development-workflow.md` 文件责任表，并由 Agent、Backend、Frontend 消费方逐项确认。
- [ ] 运行 `buf lint api/proto`、`buf breaking api/proto --against <previous-release>`（首个版本对比基准由仓库建立）和 OpenAPI schema lint；全部无错误后标记契约冻结。

## 功能实现设计

### 1. 运行架构与数据路径

```mermaid
flowchart LR
  UI[React Console] -->|HTTPS + Session Cookie| WEB[NGINX Web]
  WEB --> API[Go Backend API]
  API --> DB[(PostgreSQL)]
  W[Go Worker] --> DB
  subgraph Endpoint[macOS / Windows / Linux]
    H[Claude Code Settings Hooks]
    M[Claude Code Mods JS/TS]
    U[Per-user Go Helper]
    P[Machine Go Service + OS Probe]
    S[本地有界加密事件队列]
    H -->|用户 IPC：同步决策| U
    M -->|用户 IPC：事件/决策| U
    U -->|受限本机 IPC| P
    P --> S
  end
  P -->|gRPC（每 Agent Bearer 令牌）：资产、心跳、事件、策略、响应| API
  P -->|独立 HTTPS（每 Agent Bearer 令牌）：Skill 完整归档| API
  API -->|事务入队| DB
  W -->|规则/AI 评估| DB
  W -->|短期任务凭证 + 只读归档| R[独立 gVisor Sandbox Runner]
```

数据分三条路，不能混用：

1. **资产路**：Agent 做完整扫描后发送有版本的资产快照/差异。Backend 按来源与幂等键 upsert，完成的扫描才允许标记旧资产移除。
2. **运行时路**：Hook/Mods/OS Probe 产生小型事件；Hook 的同步调用只用于本地策略决定。事件先进入本地 spool，再经 Agent gRPC 送达 Backend，服务端持久化并 ACK。
3. **Skill 内容路**：Agent 对每个已授权 Skill 生成确定性 tar.gz，单独 HTTPS 上传；服务端验证大小和 SHA-256 后保存不可变版本。运行时 DLP 不修改此内容。

首阶段每个自托管 Axivow 部署仅初始化一个企业 Organization；所有数据库行仍带 `organization_id`，服务端查询必须显式使用部署绑定的 Organization。首阶段不提供跨组织 SaaS 管理界面或跨组织切换 API；repository 仍强制以 Organization ID 作为查询参数，防止未来扩展时跨组织读写。
#### 2.5 首阶段 API 路由清单

所有管理 API 使用 `/api/v1`、JSON envelope、统一错误 `{code,message,request_id,details?}`；列表使用 cursor pagination `{items,next_cursor}`，筛选字段白名单化。Agent 专用 API 必须携带每 Agent 的设备 Bearer 令牌（HTTP `Authorization: Bearer` 与 gRPC metadata），不接受 Web Cookie。

| Method + path | 调用方/权限 | 行为和关键字段 |
| --- | --- | --- |
| `GET /api/v1/agent-releases` | 已登录 / `endpoints:read` | 返回 OS/arch/version/sha256/signing identity，不含私钥 |
| `GET /api/v1/agent-releases/{version}/{os}/{arch}` | 已登录下载；Agent 更新走短期任务授权 | 返回固定 manifest 中签名文件，ETag=SHA256；不从用户输入拼本机路径 |
| `POST /api/v1/enrollment-tokens` | `endpoints:enroll` | 输入 `{os?,device_group_id?,expires_in_seconds}`；返回一次性 code，只返回一次 |
| `POST /api/v1/agent/enroll` | TLS + one-time code | 请求头 `X-Enrollment-Code`；体 `{os,architecture,agent_version,hostname}`；返回 endpoint_id、installation_id、仅返回一次的 agent_token、策略摘要 |
| `PUT /api/v1/agent/skill-contents/{sha256}` | Bearer 令牌 Agent | `application/gzip` + `Idempotency-Key` + declared length；流式接收、限额内验 hash，完成事务提交后才返回 201/204 |
| `GET /api/v1/endpoints` / `GET /api/v1/endpoints/{id}` | `endpoints:read` | OS、状态、能力、最后心跳、版本、policy version、扫描和 spool 状态 |
| `GET/POST /api/v1/endpoint-groups` / `PATCH /api/v1/endpoint-groups/{id}` | `endpoints:read` / `endpoints:update` | 管理设备组；组不能跨组织，策略分配/升级 rollout/enrollment 均引用 group ID |
| `POST /api/v1/endpoints/{id}/upgrade-jobs` | `endpoints:update` | `{release_version,rollout_id}`；返回 queued job ID，不返回 succeeded |
| `POST /api/v1/endpoints/{id}/uninstall-jobs` | `endpoints:update` + step-up password confirmation | `{reason,idempotency_key}`；在线 Agent 收到签名 `UninstallCommand` 后清理 Axivow 文件和自有 Claude Code 集成、回报结果后撤销设备令牌；离线保持 pending，不报告完成 |
| `POST /api/v1/endpoints/{id}/revoke` | `endpoints:revoke` | 输入 `{reason,idempotency_key}`；清空设备令牌并关闭现存 stream；不声称远程卸载成功 |
| `GET /api/v1/assets` / `GET /api/v1/assets/{id}` | `assets:read` | 类型、端点、Owner、Observed/Approved、版本、来源、关系、发现时间、覆盖状态 |
| `PATCH /api/v1/assets/{id}/approval` | `assets:approve` | 输入审批状态、Owner 和理由；记录 actor/time，不覆盖 Agent observed evidence |
| `GET /api/v1/assets/{id}/content` | `assets:content_read` | Skill archive 下载；逐次记录内容访问 AuditRecord |
| `POST /api/v1/assessments` | `assessments:run` | `{asset_version_id,static,ai,sandbox,task_template_ids[]}`；按 hash 建幂等任务 |
| `GET /api/v1/assessments/{id}` / `GET /api/v1/findings` | `findings:read` | 返回 run state、检测器版本、Finding 和精确文件/行证据 |
| `PATCH /api/v1/findings/{id}` | `findings:triage` | 只允许状态、责任人、comment 和 due date；每次更改审计 |
| `GET /api/v1/sessions` / `GET /api/v1/sessions/{id}/trace` | `runtime:read`；敏感正文需额外 `runtime:read_sensitive` | 返回多 Session 时间线、Trace/Span、事件来源、字段脱敏/未检查和策略决定 |
| `GET/POST /api/v1/policies` / `GET /api/v1/policies/{id}` | `policies:read` / `policies:draft` | 列表/详情；创建只能产生 draft，不即时分发 |
| `PUT /api/v1/policies/{id}/revisions/{n}` | `policies:draft` | Body `application/yaml`；返回 parser error 的 YAML path/line，不接收 JSON 规则对象 |
| `POST /api/v1/policies/{id}/publish` | 根据 mode 校验 `policies:publish_observe` 或 `policies:publish_block` | 输入 revision hash、mode、target group、rollout；先模拟再创建异步发布 job |
| `POST /api/v1/policies/{id}/rollback` | `policies:rollback` | 指定已知 revision，生成新的回滚 revision 并重新分发，不删历史 |
| `POST /api/v1/actions/kill-switch` | `actions:issue` | action type、endpoint/agent/session target、reason、idempotency key；返回 pending ID |
| `POST /api/v1/actions/{id}/recover` | `actions:recover` | 记录恢复命令/结果，不直接更改未确认端点的实际状态 |
| `GET /api/v1/audit` | `audit:read` | cursor pagination + 时间/actor/action/target 筛选；导出也写 audit |

Agent gRPC `Connect` 首帧必须是 `AgentHello`；5 秒内校验 Bearer 令牌所绑定的 installation ID。`AgentHello` 包含 `installation_id/agent_version/os/arch/protocol_version/last_acked_sequence`。之后只接收 Heartbeat（状态、能力摘要、策略版本、队列水位）、CapabilityReport（逐 Adapter/Hook/Mods/OS API 的可见/控制能力及原因）、AssetSnapshot（`scan_id/source_scope/complete/items[]`）、RuntimeEventBatch（事件 ID、连续序号、Session/Trace 关联键、观察时间、字段覆盖状态）、ActionResult 和 UpgradeResult。服务端下行 `AgentWelcome`（端点身份/服务时间/策略摘要）、PolicySnapshot（版本化签名 YAML）、UpgradeOffer（版本、平台、架构、摘要、签名、截止时间）、ControlCommand（幂等 action ID、目标、到期时间、动作/原因，包括独立的 UninstallCommand）。

单批最多 500 事件/1 MiB；ACK 返回已收事件 ID、最高连续 sequence 和拒绝项原因。重复事件返回 accepted ACK 但不会重复建表/重放 action。服务端先事务提交事件、游标和 outbox，再 ACK；策略和升级包先完整校验签名再应用。协议实现以 `api/proto/` 源文件冻结字段号与兼容规则，本文字段语义不可代替 Protobuf 契约。

**推荐数据表及索引：**

| 数据域 | 表/约束 |
| --- | --- |
| Endpoint | `endpoints`（org, hostname fingerprint, OS, group, lifecycle state）；`agent_installations`（endpoint, installation id, version, token hash, last_seen） |
| Asset | `assets`；`asset_versions` 唯一 `(org_id,asset_id,sha256)`；`endpoint_asset_observations` 唯一 `(endpoint_id,source_scope,source_key)`；`asset_relationships` 唯一 `(src,dst,relation,version)` |
| Endpoint Groups | `endpoint_groups`（org、name、labels）；`endpoints.group_id` 受同组织 FK 约束 |
| Skill 原文 | `skill_contents` 唯一 `(org_id,sha256)`、`BYTEA archive`、manifest、byte_size、retention_until；高频事件表不含 archive 列 |
| Runtime | `agent_sessions`；`session_runs`；`runtime_events` 唯一 `(installation_id,event_id)` 且索引 `(org_id,endpoint_id,session_id,observed_at)`；`policy_decisions` 单独索引 event_id |
| Assessment | `assessment_runs` 唯一 `(asset_version_id,request_hash)`；`findings` 索引 `(org_id,asset_id,severity,state)`；`sandbox_runs` 保存镜像/模板/模型版本、结果摘要与 evidence hash |
| Policy/Action | `policies`、`policy_revisions`（规范 YAML/hash）、`policy_assignments`、`policy_delivery_states`；`control_actions` 唯一 idempotency key |
| Agent queue | `agent_ack_state` 持久化连续序号；事件写入和 ACK/outbox 在一个 DB transaction 内 |

所有外键/唯一键含组织 scope，删除采取状态 tombstone 与保留期清理；DB transaction 完成前不得向 Agent ACK 或向 Browser 返回成功。
### 7. Runtime 和 Assessment 的数据库状态

| 实体/状态 | 状态转换 |
| --- | --- |
| `asset_scan` | queued → running → complete / partial / failed；完整扫描后才确认 tombstone |
| `skill_content` | pending_upload → uploaded → retained/deleted；上传 hash 不匹配转 rejected，不保存字节 |
| `upgrade_job` | queued → offered → downloading → verifying → applying → succeeded / failed / rolled_back / expired；离线端点保持 queued |
| `uninstall_job` | queued → sent → acknowledged → uninstalling → succeeded / partial / failed / expired；离线保持 pending；成功上报后才撤销设备令牌 |
| `assessment_run` | queued → static_running → ai_running → sandbox_pending → sandbox_running → completed / partial / inconclusive / failed / cancelled |
| `finding` | open → triaged → remediation_requested / accepted_risk / false_positive → resolved；每次带 actor/time/comment |
| `agent_session` | active ↔ resumed；SessionEnd → ended；无 SessionEnd 但 endpoint offline 超时则 stale，不伪装 ended |
| `policy_revision` | draft → validated → observe_published → block_published → superseded/rolled_back |
| `kill_switch_action` | requested → authorized → sent → acknowledged → executing → succeeded/failed/unsupported → recovered；Agent offline 为 pending，不可显示成功 |

每个状态变化都由一个事务写业务行和 outbox/audit，再由 Worker 或 gRPC sender 异步完成外部步骤。任务重试用 `job_id + attempt` 幂等；只对可重试网络/暂时服务错误指数退避，签名失败、hash 不符、权限失败为终态并显示原因。
