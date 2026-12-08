# 运行时防护完整交付方案（一次执行版）

> 状态：Draft for execution  
> 日期：2026-11-05  
> 范围：AI 运行时防护；不含 Skill 静态评估、Gateway 数据面、供应链和平台 HA/DR  
> 前提：AI 语义检测已完成，规则目录/规则执行/规则告警已删除；本方案不重新引入任何规则检测  
> 目标：把“检测”补成“可授权、可审批、可执行、可验证、可审计、可灰度”的运行时防护闭环

> 2026-12-05 核对：本方案的审批中心（`ApprovalRequest`/`ApprovalGrant`）、工具与数据授权（`ToolGrant`）和 `AuthorizeRuntimeAction` 未实施，已不作为现行方向；当前运行时防护以 AI 语义结论投影 + always-on 自保护联锁为准（见 `backend/CLAUDE.md`）。Kill Switch、灰度与审计账本的现状以代码为准。

---

## 1. 交付定义

一次性交付不是“每个模块各做一个 demo”，而是以下能力同时成立：

1. **阻断可落地**：每个产品明确哪些事件能同步阻断、哪些只能 observe；不再把 `emitted_deny` 当作 `enforced`。
2. **权限可执行**：Agent/工具/数据/目标有明确的 principal、resource、action、capability 和 deny-by-default 判定。
3. **审批可绑定**：高风险动作先产生不可变 intent，非申请人审批后生成一次性 grant；执行命令绑定 grant、参数哈希和过期时间。
4. **Kill Switch 可闭环**：发起、审批、签名下发、ACK、执行证据、效果验证、恢复、离线过期都有状态和审计。
5. **审计可验证**：安全关键动作写入 append-only、按组织哈希链、可导出、可验签、可发现篡改。
6. **发布可灰度**：检测/执行支持 control_no_alert、shadow、canary、primary 四种 arm，按产品/端点/会话稳定分桶。
7. **多产品不虚报**：能力表以真实 seam 和 VM 证据为准；未验证产品默认不能进入 canary/block。
8. **不重新造规则**：确定性执行只保留自保护、能力门禁、授权/审批、签名/TTL/幂等；不得以规则匹配生成 finding/alert。

---

## 2. 现状结论

| 区域 | 当前事实 | 主要缺口 |
|---|---|---|
| Agent 同步阻断 | Claude Code/Codex/Cursor/Qoder/Qoder-CN/WorkBuddy/Hermes 有本地 deny 输出；Kilo/Cline/OpenClaw 的 helper AI 研判事件名不匹配；DeepSeek Harness 的 Hook seam 走不通 | 多产品同步 deny 不可用/不可证明；Hermes 回执标签错误；同步 AI deny 常没有 AlertID 可回写 |
| 授权 | 人类 RBAC、组织作用域、资源存在性校验已有；Agent token 绑定 endpoint | 无动作级 scope、无工具/数据权限、无 capability 前置、无自定义角色/对象 ACL |
| 审批 | 不存在 approval 表/API/状态机 | 高风险管理动作单人可发起并下发 |
| Kill Switch | 有 HTTP 建单、gRPC 下发、Agent 验签/终止、结果回传 | 无审批、无目标校验、session/agent 目标永不投递、无过期/幂等/效果验证/真恢复 |
| 审计 | 普通 `audit_records`，部分 handler best-effort 写入 | 无哈希链、无 append-only、无导出/校验/保留；Kill Switch 全生命周期基本未审计 |
| 灰度 | 组织级 `detection_plan`，shadow 仍会建告警，canary 只影响同步模型 | 无 arm/experiment/scope/稳定分桶；无 no-alert 对照组 |
| 评测 | 258 条 full 回放、AgentDojo/InjecAgent/ASB smoke | 无 held-out 消费、无 per-product/utility/over-defense、τ-Bench/AgentDyn 未跑 |
| 文档 | 部分 CLAUDE.md 仍描述“Kill Switch/Agent 未实现” | 与代码漂移，交付前必须校正 |

---

## 3. 目标架构

```text
                        Backend Control Plane
┌────────────────────────────────────────────────────────────────────┐
│ Authorization Evaluator                                            │
│   Principal + Action + Resource + Capability -> allow/deny/approve │
│                 │                                                  │
│                 ▼                                                  │
│ Approval Service ──> ApprovalRequest / ApprovalGrant（TTL、单人一次）│
│                 │                                                  │
│                 ▼                                                  │
│ ControlAction（不可变 intent） + ActionEvent（append-only）          │
│   ├─ 状态机 / 过期 / 取消 / 恢复                                    │
│   ├─ v3 签名命令（grant、params_hash、nonce、key_id）               │
│   └─ 结果证据 / 独立验证                                            │
│                 │                                                  │
│                 ├──────────────┐                                   │
│                 ▼              ▼                                   │
│ Audit Ledger（哈希链/导出）   Runtime Rollout（arm/experiment）      │
│                                  │                                 │
│ AI Detection Findings ──> Alert Projection（arm 决定是否投影）       │
└────────────────────────────────────────────────────────────────────┘
                          │ gRPC / signed command
                          ▼
                     Endpoint Agent
┌────────────────────────────────────────────────────────────────────┐
│ Hook/Mods Ingress Normalizer（产品信封 -> 统一 event/session）        │
│   ├─ Capability Gate（产品/版本/事件/动作）                          │
│   ├─ Self-protection（唯一确定性硬联锁）                             │
│   ├─ Session risk / AI effective decision                           │
│   ├─ Command journal（command_id/nonce 幂等）                        │
│   └─ Execution evidence（delivered/effect 分离）                     │
└────────────────────────────────────────────────────────────────────┘
```

---

## 4. 核心契约

### 4.1 授权

```go
type Principal struct {
    Kind     string // user | agent | system
    OrgID    string
    UserID   string // user
    AgentID  string // installation
    Endpoint string
    Product  string
    Role     string
}

type Action string // runtime:kill_session, endpoint:uninstall, tool:execute, asset:read_content ...

type Resource struct {
    Type string // endpoint | session | asset | asset_version | policy | control_action | tool | model_endpoint
    ID   string
}

type Decision struct {
    Effect      string // allow | deny | require_approval
    ReasonCode  string
    Obligations []Obligation
}

type Obligation struct {
    RequiredCapability string
    RequiredApprovals  int
    ApproverRole       string
    MaxTTL             time.Duration
    Scope              []string
    AuditRequired      bool
}
```

判定顺序固定：

1. 认证与组织边界；
2. 人类 RBAC / Agent token scope；
3. 目标存在、属于本组织、可投递；
4. Agent capability（产品、版本、事件、动作）为 `supported`；
5. 动作风险等级；
6. 审批 grant（存在、非申请人、未过期、未消费、参数哈希匹配）；
7. deny-by-default 生成不可变 action intent。

**检测结论不得作为授权输入**。授权只回答“谁可以对什么做什么”；检测只回答“发现了什么”。

#### 4.1.1 工具与数据授权

工具/数据权限不能只靠前端隐藏或 DLP 脱敏，必须有执行前判定：

```text
ToolGrant
  principal(agent/installation/endpoint), product
  tool_name / tool_pattern, allowed_actions(execute|read|write|network)
  resource_scope(paths|hosts|asset_ids|data_classes)
  constraints(max_bytes, max_calls, ttl, approval_required)
  source(policy|approval|builtin-safe), expires_at, revoked_at
```

- `tool:execute` 按工具名和参数类别判定；工具参数只传规范化摘要/大小/敏感分类，不把完整密钥写审计。
- `data:read` / `data:egress` 按路径、host、资产、数据分类（credential/personal/secret）判定；可使用已有 DLP 分类，但 DLP 只提供标签，不产生 allow/deny。
- Agent 在同步控制点调用 Backend `AuthorizeRuntimeAction`（gRPC unary，超时预算独立）；返回：
  - `allow`：本地执行；
  - `deny`：返回产品原生 deny；
  - `require_approval`：创建 ApprovalRequest，Agent 返回产品原生 ask（不支持 ask 则 deny），审批通过后用户重试或下发短期 signed ToolGrant。
- 不允许 Hook 长时间等待审批；审批是离线/短时能力，不是无限期阻塞。
- 高风险工具/数据动作默认 `require_approval`；低风险只记录，不制造规则告警。

### 4.2 审批

```text
ApprovalRequest
  id, org, action, resource_type/id, params_hash, intent_hash
  requested_by, required_approvals, approver_role
  status(pending|approved|denied|expired|revoked)
  expires_at, created_at

ApprovalGrant
  id, request_id, org, approved_by
  params_hash, granted_at, expires_at, consumed_at, revoked_at
```

规则：

- 发起人不能审批自己的请求；
- 高风险动作默认 1 人审批；组织级 Kill Switch、卸载、恢复建议 2 人；
- grant 默认 15 分钟 TTL、单次消费；
- 审批绑定参数哈希；改目标/参数必须重新申请；
- 紧急 break-glass 必须显式标记、记录理由、强制事后复核；
- 审批通过不等于执行成功，执行仍需 v3 命令和能力门禁。

### 4.3 ControlAction 状态机

```text
requested
  -> pending_approval
  -> approved
  -> dispatched
  -> acknowledged
  -> executing
  -> succeeded | partial | failed | unsupported | expired
  -> recovery_requested
  -> recovering
  -> recovered
  -> verified
```

约束：

- intent 创建后不可修改；参数/目标变化只能新建 action；
- 状态只能按白名单前进，终态不可被迟到 ACK 回退；
- `succeeded` 只表示 Agent 报告成功，`verified` 才表示有独立证据；
- `partial` 表示部分目标/进程失败；
- `expired` 与 `failed` 区分；
- `recovered` 必须由新的恢复命令 + Agent 确认产生，不是数据库改状态；
- 组织级批量动作展开为逐端点子动作，每个子动作独立 ACK/审计。

### 4.4 审计账本

新增 `audit_events`（append-only）：

```text
id, org_id, seq, occurred_at, recorded_at
source(http|agent_grpc|worker|system), actor_type, actor_id, actor_snapshot
on_behalf_of, action, action_version, target_type, target_id, target_snapshot
outcome(requested|approved|dispatched|acknowledged|executing|succeeded|partial|failed|unsupported|expired|denied|recovered)
reason_code, reason, request_id, trace_id, command_id, approval_id
payload(jsonb, whitelist+redacted), redaction_version
prev_hash, hash, signature, key_id, chain_id
```

规则：

- 每个组织一条链：`hash = SHA-256(prev_hash || canonical_json(fields))`；
- `audit_chain_heads` 行锁分配序号，避免并发断链；
- 安全关键写入与业务同事务，fail-closed；非关键可 outbox，但暴露 lag/dropped 指标；
- append-only trigger 禁止 UPDATE/DELETE；数据库权限只允许 INSERT/SELECT；
- 提供 checkpoint + 签名导出（JSONL）；可按组织/时间/动作/目标/命令校验；
- 审计不能声称“绝对不可篡改”：DB 超级用户仍可重写链，需外部 WORM/签名锚定才能说“可发现 + 可外部验证”；
- 旧 `audit_records` 保留只读/回填视图，不直接删除。

### 4.5 Runtime Rollout

```text
runtime_detection_rollouts
  org, experiment_id, scope_kind(organization|agent_product|surface|endpoint|device_group|session_bucket)
  scope_value, arm(control_no_alert|shadow|canary|primary)
  percentage, operating_point, plan_overrides, alert_projection(off|count_only|on)
  enabled, effective_from/to, created_by
```

- 分桶必须用稳定键：`sha256(org + native_session_id + experiment_id)`，不能用 eventID；
- arm 语义：

| arm | findings | 告警 | 执行 |
|---|---|---|---|
| control_no_alert | 落库并标记 | 否 | 否 |
| shadow | 落库 | `shadow=true`/`would_block` | 否 |
| canary | 落库 | 是 | 按百分比 |
| primary | 落库 | 是 | 是 |

- `Finding`/`Judgment`/`Alert` 增加 `experiment_id`、`arm`；告警查询可按 arm 过滤；
- 回滚一级：arm 改 shadow/control；二级：关闭 async/sync；三级：`semantic_detection_enabled=false` 回退 legacy；
- 已产生的实验告警必须带 experiment_id，禁止无法解释的历史污染。

### 4.6 Agent 执行

- **Ingress Normalizer**：统一解析 `hook_event_name`、`event_name`、`event`、`hookName`、OpenClaw/DeepSeek `ctx` 信封；
- **Capability Gate**：后端下发前检查 endpoint capability；Agent 执行前再检查本地上报能力；
- **Self-protection**：唯一确定性硬联锁，覆盖所有注册产品，DeepSeek 必须补；
- **Command journal**：`command_id + nonce` 持久化，重复命令返回历史结果，不重复执行；
- **Execution evidence**：`delivered_status` 与 `effect_status` 分离；无证据只能 `unknown/executed_unverified`；
- **Fail mode**：按产品显式配置；DeepSeek 在 seam 修好前禁止 `fail_closed=true`；
- **风险缓存**：`judgment-risk.json` 加 TTL/条数上限；无条目=无风险，缓存不可用=coverage gap；
- **策略过期**：明确行为，不得假设自动 fail-closed；离线阻断需单独配置和验证。

---

## 5. 数据模型与迁移

建议 additive migrations：

| 迁移 | 内容 |
|---|---|
| `00068_audit_ledger.sql` | `audit_events` 分区表、chain heads、checkpoints、export jobs、append-only trigger |
| `00069_control_action_lifecycle.sql` | `control_actions` 增 `created_by`、`intent_hash`、`expires_at`、`approval_request_id`、`approval_grant_id`、`required_capability`、`delivered_at`、`result_evidence`、`parent_batch_id`；幂等键改为 `(org, idempotency_key)` |
| `00070_action_events_approvals.sql` | `control_action_events` append-only、`approval_requests`、`approval_grants`、`control_action_batches` |
| `00071_runtime_rollouts.sql` | `runtime_detection_rollouts`；findings/alerts 增 `experiment_id`、`arm` |
| `00072_audit_backfill.sql` | 旧 `audit_records` 回填为 `source=backfill`；旧表只读视图 |
| `00073_agent_token_scopes.sql` | Agent token scope/rotation 元数据（如首期不实现 rotation，先保留 scope 字段） |

兼容策略：先加列/表 → 双写/回填 → 投递门禁 → 移除旧直投递；旧行 `created_by` 为空显示未知，不猜测。

---

## 6. API / 协议 / 前端

### 6.1 Backend API

| 方法 | 路径 | 权限 | 说明 |
|---|---|---|---|
| POST | `/api/v1/actions` | `actions:issue` | 创建 intent；返回 202 或 409 `approval_required` + request_id |
| GET | `/api/v1/actions` | `actions:read` | 分页/过滤/详情 |
| POST | `/api/v1/actions/{id}/cancel` | `actions:cancel` | 仅非终态 |
| POST | `/api/v1/actions/{id}/recover` | `actions:recover` | 生成恢复命令，不直接改状态 |
| GET/POST | `/api/v1/approval-requests` | `approvals:read`/`actions:issue` | 审批收件箱/申请 |
| POST | `/api/v1/approval-requests/{id}/approve` | `approvals:grant` | 非申请人、理由、TTL |
| POST | `/api/v1/approval-requests/{id}/deny` | `approvals:grant` | |
| POST | `/api/v1/approval-grants/{id}/revoke` | `approvals:revoke` | |
| GET | `/api/v1/audit` | `audit:read` | 增 target/request/command/approval 过滤 |
| GET | `/api/v1/audit/verify` | `audit:verify` | 范围链校验 |
| POST | `/api/v1/audit/export` | `audit:export` | 异步签名导出 |
| GET/POST | `/api/v1/runtime/detection-rollouts` | `policies:read`/`policies:draft` | 实验/arm/百分比 |
| GET | `/api/v1/runtime/detection-quality?arm=&experiment=&product=` | `runtime:judgment_read` | 对照指标 |

### 6.2 Agent 协议

`ControlCommand` 增加（additive）：

```protobuf
organization_id
installation_id
command_id
action
target_type/target_id/product
issued_at_unix_nano
expires_at_unix_nano
nonce
approval_id
params_hash
required_capability
key_id
```

v3 签名覆盖以上字段 + 规范化参数。`ActionResult` 增加 `evidence`、`partial`、`delivered_status`、`effect_status`、`unsupported_reason`。

### 6.3 前端

- `pages/approvals`：审批收件箱、理由、TTL、申请人/审批人、撤销；
- `pages/actions`：分页、审批状态、目标影响面、证据时间线、恢复；
- `pages/audit`：目标/命令/审批过滤、链校验、导出；
- `pages/protection/runtime/DetectionRolloutCard`：arm/实验/放量/回滚；
- `detection-quality`：control/shadow/canary 对照、per-product、precision；
- 权限：`actions:read/approve/cancel/recover`、`audit:export/verify`、`approvals:*`。

---

## 7. 实施阶段（一次执行顺序）

### P0 契约与基础（必须先合入）

| ID | 任务 | 文件 | 验收 |
|---|---|---|---|
| P0.1 | 审计/action/approval/rollout 迁移 | `backend/migrations/00068..00071` | 空库/既有库 up/down；additive |
| P0.2 | Proto/OpenAPI 扩展 | `api/proto/...`、`api/openapi/axivow.yaml`、`api/gen/...` | `buf lint/build`；旧字段可读 |
| P0.3 | 审计账本骨架 | `backend/internal/audit/{ledger,hash,verify}.go`、`storage/postgres/audit_ledger.go` | 链确定性、并发 seq、篡改检测 |
| P0.4 | 动作状态机 | `backend/internal/runtime/{action,action_state}.go`、`storage/postgres/control_action.go` | 非法转移被拒；CAS 投递 |

### P1 Agent 多产品同步阻断

| ID | 任务 | 文件 | 验收 |
|---|---|---|---|
| P1.1 | 产品信封归一化 | `agent/internal/helper/ingress.go`、`helper/server.go` | 每个产品真实信封样本；空事件名写 coverage gap |
| P1.2 | DeepSeek seam 修复 | `agent/internal/integration/deepseekharness.go`、`adapter/deepseekharness/{hook,capabilities}.go` | HookHandler 可调用；deny/observe 输出；`fail_closed` 测试 |
| P1.3 | Kilo/Cline/OpenClaw 事件名修复 | 对应 adapter/helper | AI 研判与 session risk 可用 |
| P1.4 | Hermes 标签/回执 | `agent/internal/runtime/decision.go`、`helper/risk_decision.go` | 不再把 deny 记为 not_applied |
| P1.5 | 同步 AI session 解析与 AlertID | `backend/internal/transport/agentgrpc/judgment.go`、`postgres/{judgments,ai_alerts,alerts}.go` | native session 解析内部 ID；拒绝有证据或显式无告警指标 |
| P1.6 | 风险缓存 TTL/幂等 | `agent/internal/helper/server.go`、`app/session_risk.go` | 过期/损坏/攻击性会话不长期阻断 |
| P1.7 | Capability 前置校验 | `backend/internal/transport/agentgrpc/delivery.go`、`agent/internal/app/commands.go` | 未上报能力不投递/不执行；明确 unsupported |

### P2 授权、审批、动作

| ID | 任务 | 文件 | 验收 |
|---|---|---|---|
| P2.1 | Authorization evaluator | `backend/internal/authorization/*` | 表驱动越权/跨租户/能力缺失 |
| P2.2 | Approval service/API | `backend/internal/approval/*`、`storage/postgres/approval.go`、`http/approvals.go` | 自审批 403、TTL、单次消费、撤销 |
| P2.3 | Action intent/审批门禁 | `runtime/action.go`、`http/actions.go`、`agentgrpc/delivery.go` | 无 grant 不下发；参数变化失效 |
| P2.4 | Kill Switch 目标/批量/会话 | `runtime/action_batch.go`、`http/runtime.go`、`agentgrpc/delivery.go` | session/agent/group 目标真实投递或明确拒绝 |
| P2.5 | v3 签名/命令日志/证据 | `agent/internal/app/{commands,command_journal,killswitch}.go` | 篡改/过期/nonce/重复命令拒绝；partial 证据 |
| P2.6 | 恢复真实命令 | `http/actions.go`、`agent/app/commands.go` | 恢复为命令，不只是 DB 状态 |
| P2.7 | 过期后台任务 | `jobs/action_expiry_worker.go` | 离线过期不执行；租约幂等 |

### P3 审计完整化

| ID | 任务 | 文件 | 验收 |
|---|---|---|---|
| P3.1 | 安全动作全部同事务写审计 | `audit/ledger.go`、各 handler | Kill Switch/审批/恢复/敏感查看 fail-closed |
| P3.2 | 审计 API/UI/导出/校验 | `http/audit.go`、`pages/audit` | 过滤、verify、签名导出 |
| P3.3 | 保留/法律保留/WORM 导出目标 | `audit/retention.go`、`jobs/audit_*` | 到期清理写链事件；导出可离线验签 |
| P3.4 | 元审计/快照 | `audit/*` | 读审计也记录；actor/target 历史快照 |

### P4 灰度与评测

| ID | 任务 | 文件 | 验收 |
|---|---|---|---|
| P4.1 | Rollout resolver/arm | `detection/rollout.go`、`judgment/detection.go`、`storage/postgres/detection_rollouts.go` | control=0 告警；shadow 不阻断；稳定分桶 |
| P4.2 | Finding/Judgment/Alert experiment 维度 | `finding.go`、`ai_alerts.go`、`alerts.go` | 可按 arm/experiment/product 查询 |
| P4.3 | 质量/成本/延迟指标 | `quality.go`、`detection_quality.go`、`pages/detection-quality` | per-arm/per-product、precision、token、p95 |
| P4.4 | 评测可信度 | `test/runtimeeval`、`eval/*`、`cmd/axivow-runtime-eval` | heldout、per-product、hard-negative、utility、fingerprint、external append |
| P4.5 | CI/发布门禁 | `.github/workflows`、reports | smoke/core/full 分层；repeat 方差；rollout gate |

### P5 VM 与生产切换

| ID | 任务 | 验收 |
|---|---|---|
| P5.1 | VM 矩阵 | Claude Code/Codex/Cursor/Hermes/DeepSeek 等，真实 Hook + sentinel |
| P5.2 | Kill Switch | 审批、下发、ACK、执行证据、恢复、离线过期、重复命令 |
| P5.3 | 审计 | append-only trigger、链校验、导出验签、跨组织隔离 |
| P5.4 | 灰度 | S1 control/shadow 2 周 → S2 canary 5/10/25% → S3 50/100% → S4 多产品 |
| P5.5 | 回滚演练 | arm 降级、取消 queued jobs、策略回滚、审计标记实验态 |

---

## 8. 关键安全不变量

1. deny-by-default；未显式授权/审批/能力支持，不投递、不执行。
2. 检测与执行分离；authorization 不读取 finding/verdict 作为 allow 依据。
3. 模型不能把确定性硬联锁降级；shadow 永不阻断；`emitted_deny` 不等于 `enforced`。
4. 目标必须属于本组织且可投递；session/agent 目标不能静默 pending。
5. 审批 grant 绑定 action/resource/params_hash/TTL；发起人不能自批。
6. 动作 intent 不可变；状态机单向；终态不可回退。
7. 命令必须 v3 签名、含 nonce/approval/params_hash/key_id；Agent 持久化去重。
8. 关键审计与业务同事务；审计失败则动作失败；审计链可发现篡改，但不宣称防 DB 超级用户。
9. 未验证产品只能 observe/shadow；不能把 `pending_review` 当作可阻断。
10. 删除规则后不恢复规则检测；只允许自保护、授权、审批、能力、签名/幂等/TTL 等执行层确定性逻辑。

---

## 9. 验收矩阵

### 单元/集成

```bash
go test ./backend/internal/... ./agent/internal/... ./test/runtimeeval/... -count=1
go test ./backend/internal/storage/postgres/ -count=1 -parallel 1
go vet ./...
```

必须覆盖：

- 授权越权/跨租户/不存在目标/能力缺失；
- 审批自批、过期、撤销、参数漂移；
- 状态机非法转移、迟到 ACK、重复命令；
- 审计 UPDATE/DELETE 拒绝、哈希链篡改检测、并发 seq；
- control_no_alert 不产生告警，shadow 不执行，canary 按稳定桶；
- DeepSeek/Kilo/Cline/OpenClaw 信封归一化；
- 同步 AI deny 的 AlertID 与执行证据；
- per-product/heldout/utility/over-defense 指标。

### VM（禁止本机安装 Agent）

每个产品/OS 记录：产品版本、Agent 版本、Hook 配置、输入、输出、后端状态、独立证据。

场景：

1. 合法动作 → 审批 → 下发 → ACK → executing → 证据 → verified；
2. 无 grant/自审批/过期 grant → 不发生副作用；
3. 离线跨 deadline → 重连后不执行，状态 expired；
4. 重复 command_id/nonce → 只执行一次；
5. 篡改 target/params/签名 → Agent 拒绝并审计；
6. 部分进程失败 → partial，不冒充成功；
7. 恢复命令真实下发并确认，不只是 DB 状态；
8. 组织 B 不能查看/审批/操作组织 A；
9. 审计链/导出验签/篡改检测；
10. 灰度 control vs shadow 告警量可复现，canary 回滚后不再阻断。

---

## 10. 风险与边界

| 风险 | 缓解 |
|---|---|
| Agent 侧 fail-closed 造成全量拒绝 | 能力表 + 产品级开关；DeepSeek 修复前禁止开启 |
| 审计链被 DB 超级用户重写 | 外部 WORM/签名 checkpoint；明确“可发现/可验证”而非绝对不可篡改 |
| Kill Switch 被误认为持久阻断 | 区分 process termination 与 persistent block；恢复/重启语义写清 |
| session/agent 目标不可投递 | 首期实现真实投递；不能实现则创建时 4xx 拒绝，UI 不展示死选项 |
| 审批成为可用性瓶颈 | 15 分钟 TTL、批量动作拆分、break-glass + 事后复核 |
| 灰度 arm 污染历史告警 | finding/alert 带 experiment_id/arm；回滚后过滤实验态 |
| 多产品能力虚报 | capability 前置 + VM 证据 + 未验证产品禁止 canary |
| 评测过拟合 | held-out、per-product、external append、adaptive/utility 独立评估 |

**明确不做**：不恢复规则检测/规则告警；不做模型自动审批；不把检测 verdict 直接当执行授权；不在 API/Worker 内执行不可信 Skill；不承诺 HA/DR、供应链签名或 OS 管理员防篡改。

---

## 11. Definition of Done

只有以下全部成立才可称“运行时防护完成”：

- [ ] P0–P5 代码、迁移、API、前端、文档全部合入；
- [ ] 所有安全动作有不可变 intent、审批/授权、v3 命令、状态机和审计链；
- [ ] 所有已声明产品有真实 VM 阻断矩阵；未验证产品只 observe/shadow；
- [ ] DeepSeek/Kilo/Cline/OpenClaw 的同步事件名和 deny 路径可用，或有明确 unsupported；
- [ ] Kill Switch 支持 endpoint/session/group，具备过期、幂等、证据、真恢复；
- [ ] 审计链可校验、可导出、append-only，关键写入 fail-closed；
- [ ] control_no_alert/shadow/canary/primary 可稳定分桶，control 无告警、shadow 不阻断、可回滚；
- [ ] full/heldout/per-product/utility/over-defense/adaptive 评测有报告和 CI 门禁；
- [ ] 生产灰度按 S1–S4 门禁完成，误报、成本、延迟、告警量在预算内；
- [ ] 文档不再把“已接入/已下发/emitted_deny”表述为“已阻断/已生效”。
