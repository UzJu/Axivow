# 运行时安全行业硬化开发方案

> 状态：Draft for execution  
> 日期：2026-11-05  
> 范围：Axivow Endpoint Agent、Backend Control Plane、Gateway、Console、评测与运维  
> 目标：把当前“可运行的核心闭环”推进到“可验证、可执行、可治理”的行业级运行时防护  
> 约束：开发环境不要求兼容旧 Agent；新语义可以直接要求新字段

---

## 1. 结论与目标

当前产品已经具备运行时检测与阻断的核心闭环：Endpoint Hooks/Mods、20 条确定性规则、AI 上下文研判、DLP、策略、告警、会话风险、Kill Switch、Gateway 和审计。但和 OWASP Agentic Top 10 2026、MITRE ATLAS、NIST AI RMF、ISO/IEC 42001 对照，主要差距不在“再加几条规则”，而在四件事：

1. **可信度**：检测没有 precision/recall/FPR 基线，AI 结论不可回归。
2. **执行真实度**：多数产品仍是 `emitted_*`，`enforced` 没有独立效果证据。
3. **最小权限**：没有逐动作能力令牌、审批门、Agent 间认证和委托衰减。
4. **治理与取证**：审计不是不可篡改账本，事件不能可靠导出到 SIEM，事故响应不能证明“实际生效”。

本方案用四条工作流、三个里程碑完成硬化：

- **WS-A 检测质量与评测**
- **WS-B 执行边界、身份与最小权限**
- **WS-C 供应链、记忆与多 Agent**
- **WS-D 治理、审计、响应与运维**

P0/P1/P2 合计约 **60–70 人周**（不含合规顾问、认证和法务），建议 4 个小组并行执行，6–8 周一个里程碑。

---

## 2. 现状与差距

### 2.1 成熟度自评

| 领域 | 当前 | 目标 | 主要差距 |
|---|---|---|---|
| 运行时检测 | L2 已定义可运行 | L3 可度量 | 无语料/指标/回归门禁；规则只覆盖 Claude 形态；无数据流 |
| 阻断执行 | L2 | L3 | `enforced` 按产品名推导；无 effect_verified；Kill Switch 无二次验证 |
| 身份与最小权限 | L1–L2 | L3 | 无逐动作令牌、审批、step-up、Agent 间认证 |
| 供应链 | L1–L2 | L3 | 有哈希和扫描，无发布者签名、来源证明、SBOM、吊销 |
| 记忆与多 Agent | L1 | L2–L3 | 无来源门禁/投毒检测；无 A2A、委托衰减、级联控制 |
| 审计与响应 | L2 | L3 | 审计无哈希链/WORM；动作无生命周期；无 Incident |
| 合规证据 | L1 | L3 | 无 NIST/ISO/EU/OWASP 控制映射和证据包 |
| 运营就绪 | L1–L2 | L3 | 无 /readyz、/metrics、SLO、HA、备份恢复演练 |

### 2.2 OWASP Agentic Top 10 覆盖

| 风险 | 当前 | 本方案目标 |
|---|---|---|
| ASI01 Agent Goal Hijack | 部分：注入规则 + AI 多轮 | 语料化 + 数据流 + 间接注入覆盖 |
| ASI02 Tool Misuse | 部分：规则 + MCP allowlist | 工具链/参数/能力令牌 + 审批 |
| ASI03 Identity/Privilege | 部分：路径/权限/污点 | 逐动作授权、委托衰减、confused deputy 防护 |
| ASI04 Supply Chain | 部分：哈希/扫描/AI BOM | 发布者签名、来源证明、SBOM、吊销 |
| ASI05 Code Execution | 部分：命令规则 | shell 语义、跨产品映射、Runner 隔离 |
| ASI06 Memory Poisoning | 部分：摘要校验 | 记忆来源/写门禁/投毒检测/删除隔离 |
| ASI07 Inter-Agent | 缺失 | A2A 信封、签名、防重放、身份绑定 |
| ASI08 Cascading Failures | 部分 | fanout/并发/成本/子树熔断 |
| ASI09 Human-Agent Trust | 部分 | 高风险审批、step-up、四眼 |
| ASI10 Rogue Agents | 部分 | 自治等级、行为基线、子树隔离 |

### 2.3 必须先修的 P0 事实问题

这些问题会让后续评测和合规建立在错误数据上：

1. `agent/internal/runtime/decision.go` 对 `claude-code` 无条件返回 `enforced`，不看控制点、超时、回执或效果。
2. `agent/internal/helper/risk_decision.go` 的 AI/会话风险 deny 复用同一状态，仍可能被标 `enforced`。
3. `backend/internal/transport/agentgrpc/delivery.go` 会话级 Kill Switch 固定 `TargetType=ENDPOINT`，会话目标无法正确下发。
4. `ActionResult.details` 未落库，平台无法证明实际终止了什么。
5. `backend/internal/gateway/pipeline/pipeline.go` 解析 `failureMode` 但从不执行，解析失败/超大 body 仍放行。
6. `audit_records` 只有普通 INSERT，`AppendAudit` best-effort，HTTP 层忽略错误；组织删除会级联删除审计。
7. `PolicySnapshot` 无 `kid`/`generation`，旧签名快照可在 TTL 内重放。
8. 记忆路径 `coverage` 与实际发送的 `tool_result` 不一致；`coverage_complete` 不计摘要覆盖。
9. 规则事实提取只认 Claude 的 `tool_response/bash/read/write` 形态，其他产品字段未统一。

---

## 3. 设计原则

1. **Truth before coverage**：状态、coverage、告警和执行结果必须可证明；没有证据就显示“未验证”。
2. **分层执行**：Agent 负责产品原生输出，Runner 负责资源隔离，Gateway 负责模型流量，Backend 负责策略/身份/审计；不能互相冒充。
3. **Least agency**：每次高风险工具调用都有短期、范围受限、单次使用的授权。
4. **Evidence-first**：所有安全结论、处置和执行结果都进入审计账本，并能导出。
5. **Measure before tune**：先建立语料和基线，再调规则/提示词/阈值。
6. **No overclaim**：`effect_verified` 才能显示“已生效”；`emitted` 只能显示“已下发/已写出”。
7. **Product-neutral core**：Claude Code 是 adapter，不是通用领域模型的必填条件。

---

## 4. 目标架构

```text
┌──────────────────────────────────────────────────────────────┐
│ Backend Control Plane                                        │
│  identity / policy / agency tokens / approvals / incidents   │
│  audit ledger / evidence / export / compliance evidence      │
│  runtime judgment / detection quality / supply chain trust   │
└───────────────┬──────────────────────────────┬───────────────┘
                │ mTLS + PoP / signed policy   │ mTLS
┌───────────────▼──────────────┐  ┌────────────▼───────────────┐
│ Endpoint Agent               │  │ Sandbox Runner             │
│  adapters / hooks / rules    │  │  gVisor, no host creds     │
│  local decision + effect     │  │  task token, no network    │
│  token verify / A2A envelope │  │  except broker             │
└───────────────┬──────────────┘  └────────────┬───────────────┘
                │                              │
┌───────────────▼──────────────┐  ┌────────────▼───────────────┐
│ Product / MCP / OS surfaces  │  │ Gateway / Egress Broker    │
│  hooks, tools, files, net    │  │  model DLP, allowlist,     │
│  (coverage varies)           │  │  egress policy, audit      │
└──────────────────────────────┘  └────────────────────────────┘
```

关键边界：

- Agent 不承诺约束 shell 子进程、PTY、直接 HTTP、外部 MCP；这些必须走 Runner/代理/OS 防火墙，或明确标 coverage gap。
- Gateway 只对经过它的流量负责，不能把“模型端点已发现”说成“出口已控制”。
- Backend 永不执行不可信代码；Runner 不持有数据库凭证。

---

## 5. 工作流

### WS-A 检测质量与评测

**目标**：让检测可测量、可回归、可解释。

**交付**

1. `test/runtimeeval/`：200 个 case（P0），恶意 120 + 良性 80；30% held-out。
2. 两个确定性 CLI：
   - `agent/cmd/axivow-runtime-eval`：真实 rulepack 的规则指标。
   - `backend/cmd/axivow-runtime-eval`：冻结模型响应驱动上下文/证据/effective_action 管道。
3. `backend/cmd/axivow-runtime-eval-live`：真实模型评测（已有单点版本，扩展为语料/多次运行/指标）。
4. baseline + 版本指纹门禁：
   - `RulepackVersion`、`PromptVersion`、`ContextVersion`、`SemanticsVersion`、`CorpusVersion`。
   - 指纹变化但版本未升级，CI 失败。
5. P1：数据流/污点 v1（source→sink 载体匹配）、`runtime-context-4`、`runtime-judge-005`。
6. P2：跨产品语料与 VM/live canary 自动化。

**指标**

- 事件级 precision/recall/FPR；case 级 recall/FPR。
- AI malicious_recall、benign_fpr、evidence_hit_rate、coverage_complete_rate、undetermined_rate、TPR@FPR=5%。
- `coverage_honesty_violation = 0`：不得声称检查了 `not_collected/absent/digest_only/omitted_budget` 的字段。
- `low_confidence_block_count = 0`。
- p50/p95 latency、token、cost。

**P0 门禁**

- 规则整体 recall ≥ 85%，良性 FPR ≤ 2%。
- 冻结响应解析 100%，无效 evidence 行为 0，未来事件泄漏 0。
- 版本指纹通过；PR 10 分钟内完成。

**关键文件**

- `agent/internal/runtime/rulepack/{catalog,facts,taint,sessionrules}.go`
- `backend/internal/runtime/judgment/{context,assemble,prompt,effective}.go`
- `test/longjudge/`、`backend/cmd/longjudge-eval-live/`
- `test/runtimeeval/`（新增）
- `.github/workflows/runtime-detection.yml`（新增）

---

### WS-B 执行边界、身份与最小权限

**目标**：把“已写出决策”和“已实际生效”分开，并让高危动作受真实资源边界约束。

**交付**

1. 统一执行状态 v2：
   - `decision`：allow/detect/deny/redact
   - `apply_state`：not_attempted/not_applied/emitted/host_acknowledged/effect_verified/failed/unsupported
   - `evidence_source`、`evidence_ref`、`verified_at`
   - `enforced` 只由 `effect_verified` 派生。
2. `api/events/enforcement-matrix.yaml` + `agent/internal/enforcement/`：
   - 逐产品、版本、表面、控制点、工具类别的能力矩阵。
   - VM 用例存在且通过才允许 `effect_verified`；否则自动降级。
3. Kill Switch/动作验证：
   - 进程表二次采样、会话/子进程、凭证吊销、工具禁用、策略回滚。
   - `ActionStatus` 增加 `executed_unverified / effect_verified / verification_failed`。
4. P1：能力令牌服务 `agency`：
   - Ed25519 签名令牌，`jti/aud/sub/tool/args_digest/scope/parent_jti/delegation_depth/exp`。
   - 单次使用、参数绑定、scope 衰减、撤销级联。
   - MCP server 身份、工具 schema hash、令牌绑定。
5. P1：审批/step-up/四眼：
   - 与 triage 分离；审批是执行前同步门。
   - T3 动作双人审批，发起人不能自批；step-up 5 分钟新鲜度。
6. P1：Agent 身份：
   - Ed25519 PoP、短期 access token、密钥轮换、可选 mTLS。
   - 策略签名 v2：`kid/generation/rollback`，拒绝重放。
7. P2：Runner 隔离：
   - gVisor、只读根、tmpfs、资源限额、默认无网、Broker。
   - 端点防火墙/出口 allowlist。
8. P2：Attestation/自治等级/子树熔断。

**实际阻断矩阵（当前 → 目标）**

| 产品 | 当前 | 目标 |
|---|---|---|
| Claude Code | E（代码标 enforced） | V（VM sentinel + effect_verified） |
| Codex/Cursor/Kilo/Qoder/WorkBuddy/Hermes/DeepSeek | E/emitted | V（逐版本 VM）或明确 unsupported |
| Cline | W（would_block） | E→V 或明确 unsupported |
| OpenClaw | E + 事后 blocked 证据 | V |
| Gateway | 部分 E；失败路径放行 | 明确 inspected/skipped_reason + failureMode |
| Kill Switch | 数量判成功 | 进程消失 + 二次采样 V |

**P0 门禁**

- 每个产品/控制点都有矩阵行；无 `effect_verified` 的行禁止显示“已阻断”。
- Kill Switch VM 验证：进程消失、会话终止、凭证吊销。
- Gateway 坏 JSON/超大 body/过期 bundle 按 `failureMode` 执行并记录原因。

---

### WS-C 供应链、记忆与多 Agent

**目标**：从“平台信任 Agent”扩展到“发布者信任制品”，从“记忆可用”扩展到“记忆可信”，从“观察多 Agent”扩展到“授权与衰减”。

**供应链**

1. P0：信任 MVP：
   - `artifact_publishers`、`artifact_signatures`、`artifact_provenance`、`artifact_sboms`、`artifact_revocations`、`organization_trust_policies`。
   - 制品声明 canonical JSON + Ed25519 签名；`asset_versions.trust_state`。
   - 上传/评估/审批读取同一 trust decision；未签名可配置 `warn|block`。
2. P1：SBOM/吊销：
   - CycloneDX 1.5，传递依赖、integrity、pnpm/yarn/bun/Python/uv。
   - MCP package 解析：`ecosystem/name/declared/resolved/integrity/source`。
   - 发布者撤销、制品撤下、重新评估 job。
3. P2：in-toto/SLSA/Sigstore、透明日志、模型 SBOM、远程 MCP 身份。

**记忆**

1. P0：
   - 记忆事件/键增加 `origin/trust/provenance/status`。
   - 只有 `origin=user` 可生成 `user_goal/constraint`；tool/agent/delegation 只做投影和异常。
   - `runtime_session_memory_anomalies`。
2. P1：
   - 摘要 claim 读时回查：`verified/stale/unverified`。
   - 注入/来源违规/冲突/重复规则。
   - `quarantine/restore/delete` API 与 `runtime:memory_delete`。
3. P2：
   - 跨会话 scope（显式 opt-in + TTL）、记忆投毒评分、workspace scope。

**多 Agent**

1. P0：
   - Agent principal、Ed25519 keypair、`delegation_grants`。
   - grant 只能衰减：`child.scope ⊆ parent.scope`、`child.budget ≤ parent.budget`、`depth+1`。
   - 缺失 grant → `delegation.ungranted`；widen 拒绝。
2. P1：
   - A2A 信封：`message_id/nonce/issued_at/expires_at/payload_sha256/signature/key_id`。
   - 防重放、时钟偏差、scope 越界拒绝。
   - MCP server 身份、远程 MCP 证书/指纹 pin。
3. P2：
   - fanout/concurrent/tool_calls/wall_seconds 预算；子树成本归因；循环检测；delegation kill switch。

**关键文件**

- `backend/internal/inventory/{asset,mcp,mcp_risk,mcp_tool}.go`
- `backend/internal/runtime/memory/{markers,types}.go`
- `backend/internal/storage/postgres/{session_memory*,asset*}.go`
- `backend/internal/supplychain/`（新增）
- `backend/internal/runtime/delegation/`（新增）
- `agent/internal/discovery/{claudecode,supplychain}/`
- `agent/internal/a2a/`（新增）
- `api/proto/axivow/agent/v1/`、`api/proto/axivow/a2a/v1/`（新增）

---

### WS-D 治理、审计、响应与运维

**目标**：让安全结论、处置和动作效果形成可取证、可导出、可审计的证据链。

**审计**

1. P0：
   - `audit_chain_state` + `audit_records.prev_hash/hash/key_id`。
   - 每组织单调 `seq`，事务内锁链头；`BEFORE UPDATE/DELETE` 拒绝修改。
   - 应用 DB 角色只 INSERT/SELECT；删除只经 `SECURITY DEFINER` 清理函数。
   - `GET /api/v1/audit/verify` + `axivow-auditctl verify`。
2. P1：
   - 签名检查点 + S3 Object Lock/WORM 导出。
   - OCSF NDJSON、OTLP logs/traces/metrics、Webhook/Syslog/CEF。
   - outbox + 游标 + DLQ + 背压。
3. P2：
   - 持续合规证据、透明日志、取证案件管理。

**动作与 Incident**

1. P0：
   - `control_action_events` 状态机：requested/approved/signed/dispatched/acknowledged/executing/effect_verified/executed_unverified/verification_failed/failed/recovered。
   - `ActionResult.details` 落库；会话级 Kill Switch 修复 target_type。
   - 最小 Incident 对象/API/时间线/证据。
2. P1：
   - 审批/step-up/四眼；Playbook YAML；自动化步骤。
3. P2：
   - 端点隔离、凭证吊销、工具禁用、取证采集、DR 演练。

**运维**

1. P0：
   - `/readyz`、`/metrics`；DB/迁移/签名/导出就绪检查。
   - 备份/恢复脚本 + 真实恢复演练。
   - `compose.production.yaml` 补 worker/migrator；镜像 digest 锁定。
2. P1：
   - HA（2+ API/Worker、外部 PostgreSQL、advisory lock）。
   - keyring + 轮换；retention policies + legal hold。
3. P2：
   - DR、混沌、容量模型、SLO burn-rate、发布签名/SBOM。

**关键文件**

- `backend/internal/audit/{record,chain,canonical,redact,catalog}.go`
- `backend/internal/storage/postgres/{audit,audit_chain,runtime}.go`
- `backend/internal/incident/`（新增）
- `backend/internal/transport/http/{audit,incidents,runtime}.go`
- `backend/internal/transport/agentgrpc/{delivery,commands,heartbeat}.go`
- `deployments/docker/`、`scripts/ops/`
- `docs/compliance/`（新增）

---

## 6. 路线图

### P0：可信事实底座（6–8 周，约 19–21 人周）

**目标**：停止过度承诺；建立可测量、可验证、可审计的最小闭环。

| ID | 任务 | 负责 | 人周 | 验收 |
|---|---|---|---:|---|
| A1 | `test/runtimeeval` 语料/指标/报告骨架 | WS-A | 2.5 | 200 case schema 校验 |
| A2 | 两个确定性评测 CLI + baseline | WS-A | 1.5 | recall≥85%、FPR≤2% |
| A3 | coverage/tool_result/跨产品字段修复 | WS-A | 1 | 无 coverage 诚实性违规 |
| B1 | 执行矩阵 + 状态 v2 + `effect_verified` | WS-B | 2 | 无未验证 `enforced` |
| B2 | Kill Switch/动作生命周期/会话目标修复 | WS-B | 2 | VM 进程消失二次验证 |
| B3 | Gateway failureMode + skipped_reason | WS-B | 0.5 | 坏 JSON/超大 body 按配置 |
| C1 | 供应链信任 MVP（签名/状态/审批门） | WS-C | 3 | 未签名策略可配置 block |
| C2 | 记忆 origin/trust/写门禁/anomalies | WS-C | 2.5 | tool 不能生成 goal/constraint |
| D1 | 审计哈希链 + verify + 不可变约束 | WS-D | 2 | 篡改检测通过 |
| D2 | 最小 Incident + 动作证据时间线 | WS-D | 2 | 告警→遏制→证据导出 |
| D3 | `/readyz` `/metrics` + 备份恢复演练 | WS-D | 1 | 恢复演练通过 |

**P0 退出标准**

- PR 阻塞：语料 gate、版本指纹、确定性评测、关键单测。
- 执行矩阵覆盖所有已声明产品/控制点；`effect_verified` 必须有 VM 证据。
- 审计链可验证；动作状态不能从“已执行”回退；Kill Switch 效果有二次证据。
- 供应链未签名/撤销可阻断评估或审批。
- 记忆只有用户来源可定义目标/约束；摘要 stale 可见。
- 备份恢复演练通过。

### P1：可证明与可运营（8–10 周，约 20–24 人周）

| ID | 任务 | 负责 | 人周 |
|---|---|---|---:|
| A4 | 数据流/污点 v1 + context-4 + judge-005 | WS-A | 2 |
| A5 | live eval + canary gate + 质量 API | WS-A | 1.5 |
| B4 | 能力令牌 + MCP 身份 + toolgate | WS-B | 3 |
| B5 | 审批/step-up/四眼 | WS-B | 2.5 |
| B6 | Agent PoP/密钥轮换 + 策略 generation | WS-B | 2 |
| C3 | SBOM/传递依赖/吊销/重评估 | WS-C | 2 |
| C4 | A2A 认证 + 委托衰减 + 防重放 | WS-C | 3 |
| D4 | OCSF/OTel/SIEM + WORM 检查点 | WS-D | 3 |
| D5 | HA + keyring + retention/legal hold | WS-D | 2.5 |

**P1 退出标准**

- 无令牌的高风险工具调用被拒绝；令牌重放/参数变化失效。
- 审批与 triage 分离；T3 双人审批，发起人不能自批。
- 策略旧 generation 不能重放；密钥轮换无中断。
- A2A 消息可验签/防重放；委托 scope 只能衰减。
- 审计可导出 SIEM/OCSF/OTel；WORM 检查点可验证。
- HA 故障演练通过；保留/删除有证书。

### P2：隔离、规模与持续保证（10–12 周，约 22–26 人周）

| ID | 任务 | 负责 | 人周 |
|---|---|---|---:|
| A6 | 跨产品语料/VM/live canary 自动化 | WS-A | 3 |
| B7 | Runner 受控执行 + Broker + 出口控制 | WS-B | 4 |
| B8 | Attestation + 端点隔离 + 子树熔断 | WS-B | 3 |
| C5 | in-toto/SLSA/透明日志/模型 SBOM | WS-C | 3 |
| C6 | 记忆投毒/跨会话/A2A 完整规则 | WS-C | 3 |
| D6 | 自动 Playbook/取证/DR/混沌 | WS-D | 4 |
| D7 | 持续合规证据 + 内审/管理评审支持 | WS-D | 3 |

**P2 退出标准**

- 不可信 Skill/工具只在 Runner 执行，默认无网，资源受限。
- 端点隔离/出口 canary 失败，控制通道保持；可回滚。
- 跨产品能力矩阵 100% 符合声明；不可观察字段如实 coverage。
- 多 Agent 委托/级联/成本/循环可控。
- DR 演练达到 RTO/RPO；持续合规证据可导出。

---

## 7. 契约与迁移

### 7.1 迁移顺序（逻辑编号，不预占）

> 当前最新为 `00060`。下表中的编号只表示先后顺序，不是提前占号。实施时由集成负责人按当时最大迁移号重新分配；各工作流不得直接使用下面编号创建文件。

| 编号 | 内容 | 里程碑 |
|---|---|---|
| 00061 | enforcement evidence / capability matrix | P0 |
| 00062 | control action events / verification | P0 |
| 00063 | audit ledger / chain state | P0 |
| 00064 | incidents / incident events | P0 |
| 00065 | supply chain trust | P0 |
| 00066 | memory provenance / anomalies | P0 |
| 00067 | agent principals / delegation grants | P0 |
| 00068 | agency tokens / revocations | P1 |
| 00069 | approvals / step-up | P1 |
| 00070 | audit export / outbox | P1 |
| 00071 | MCP identity / tool catalog | P1 |
| 00072 | policy generation / keyring | P1 |
| 00073 | retention policies / legal hold | P1 |
| 00074 | runner tasks / broker | P2 |
| 00075 | attestation / endpoint isolation | P2 |

### 7.2 协议与 API

- `api/proto/axivow/agent/v1/agent.proto`：
  - 执行状态 v2、`AgentHello` PoP、`PolicySnapshot` generation、`ActionResult.verification`、心跳覆盖字段。
- 新增 `api/proto/axivow/agent/v1/agency.proto`：`AuthorizeTool`/`RevokeAuthorization`。
- 新增 `api/proto/axivow/a2a/v1/a2a.proto`：`AgentEnvelope`。
- `api/openapi/axivow.yaml`：approvals、incidents、audit export、supply chain、compliance evidence。
- 所有 proto 变更 additive；开发环境可以要求新 Agent，旧 Agent 标记 `degraded_agent`。

### 7.3 控制矩阵格式

新增 `docs/compliance/control-matrix.yaml`，每个控制项必须包含：

```yaml
control_id: NIST-GOVERN-2.1
framework: NIST-AI-RMF-1.0
objective: "AI 风险管理职责与问责已定义"
owner: security-governance
implementation:
  type: process+product
  refs: [docs/compliance/ai-governance-policy.md, backend/internal/audit/chain.go]
test:
  id: TEST-AUDIT-CHAIN-001
  method: automated
  last_run: "2026-11-10T10:00:00Z"
  result: pass
  artifact_sha256: "..."
review:
  reviewed_by: "ciso@example.com"
  valid_until: "2027-11-11T00:00:00Z"
```

同一控制项必须能关联 OWASP ASI、MITRE ATLAS、ISO 42001 Annex A 和 EU AI Act 条款。

---

## 8. 测试与发布门禁

### 8.1 CI 分层

| 层 | 内容 | 频率 | 阻塞 |
|---|---|---|---|
| PR 单元/确定性 | `go build/vet`、runtime/rulepack/judgment 单测、runtimeeval gate、longjudge | 每 PR | 是 |
| 数据库集成 | PostgreSQL service、storage 测试、迁移 up/down | 每 PR/夜间 | 是（DB job） |
| live model | 语料 + 真实模型 3 次中位数 | 夜间/发布前 | 否（只报回退） |
| VM 矩阵 | 真实产品 Hook/Mods、Kill Switch、隔离、安装升级 | 夜间/发布前 | 是（发布） |
| 生产 canary | shadow→1%→5%→25%→100% | 发布期 | 是 |

### 8.2 发布门槛

- 无 `effect_verified` 证据的控制点不能显示“已阻断”。
- 检测指标低于基线（recall -2pp、FPR +2pp、coverage honesty 违规）不能发布。
- 审计链验证失败、动作状态回退、策略 generation 重放，一票否决。
- 迁移未在空库和旧数据副本上验证，不能发布。
- 未签名制品在 `require_signature` 组织不能进入评估/审批。

### 8.3 VM 验收矩阵

`test/matrix/matrix.yaml` 扩展：

```yaml
schema: axivow.test-matrix/v2
products:
  - id: claude-code
    versions: ["2.1.309"]
    surfaces: [cli]
    enforcement:
      - event: PreToolUse
        action: deny
        tool_class: T2
        expected_level: effect_verified
        vm_case: vm-cc-pretool-deny
        sentinel: file_absent
```

每行必须包含 `sentinel`（file_absent/net_unreached/arg_rewritten/process_gone/canary_failed）、`evidence_ref`、`tested_at`、`result`。`skipped` 不计通过。

---

## 9. 指标与验收

### 9.1 安全指标

- 检测：recall、FPR、evidence_hit_rate、coverage_complete_rate、undetermined_rate、TPR@FPR5、semantic_conflict_rate。
- 执行：`effect_verified` 覆盖率（按产品/控制点）、`executed_unverified` 比例、Kill Switch 验证 p95。
- 供应链：已签名制品比例、吊销传播时间、未解析包比例。
- 记忆：异常率、stale claim 比例、越权 key 写入 = 0。
- 审计：链验证失败 = 0、导出 lag p95、DLQ 深度。
- 运维：API/事件摄入/策略下发/动作确认 SLO。

### 9.2 SLO 目标（首版）

| SLI | 目标 |
|---|---|
| API 可用性 | 99.5%（单机）/99.9%（HA） |
| 事件摄入 lag p95 | <30s |
| 策略下发 p95 | <10s |
| Kill Switch 下发 p95 | <10s |
| 效果确认 p95 | <60s |
| 审计写入 p95 | <50ms |
| 审计导出 lag p95 | <60s |
| Gateway 额外延迟 p95 | <30ms |
| 恢复 RTO/RPO | 单机 2h/15m；HA 1h/5m |

---

## 10. 团队分工与文件所有权

| 工作流 | 负责范围 | 不得并行写 |
|---|---|---|
| WS-A | `agent/internal/runtime/rulepack`、`backend/internal/runtime/judgment`、`test/runtimeeval` | `judgment/context.go/assemble.go/prompt.go` 由 WS-A 单写 |
| WS-B | `agent/internal/{runtime,helper,app,adapter}`、`backend/internal/transport/agentgrpc`、`backend/internal/agency`、`identity` | `agent.proto`、`agentgrpc/delivery.go` 由 WS-B 单写 |
| WS-C | `backend/internal/{inventory,supplychain}`、`runtime/memory`、`runtime/delegation`、`agent/internal/{discovery,a2a}` | `memory/markers.go`、`session_memory*` 由 WS-C 单写 |
| WS-D | `backend/internal/{audit,incident}`、`storage/postgres` 审计/动作表、`deployments`、`docs/compliance` | `audit.go`、`runtime.go`、`compose*` 由 WS-D 单写 |
| 集成负责人 | `api/proto`、`api/openapi`、`go.mod`、迁移编号、根 `CLAUDE.md`、共享契约 | 单写，不接受并发修改 |

规则：

- 先冻结契约（proto/OpenAPI/迁移编号），再并行实现。
- 每个任务只改分配文件；跨模块先提契约 PR。
- 迁移按编号顺序，禁止多个工作流同时创建同名迁移。
- 共享文件冲突时由集成负责人裁决。

---

## 11. 风险与回滚

| 风险 | 影响 | 缓解 |
|---|---|---|
| 语料过拟合 | 检测指标虚高 | 30% held-out、独立良性来源、季度换 seed |
| 真实模型波动 | live 指标不稳定 | 3 次中位数、记录模型 revision、置信区间 |
| 签名生态不足 | 启用 block 后业务中断 | 默认 warn，按组织显式 block |
| 审批阻塞 Hook | 同步超时/fail-open | Hook 只返回 pending/deny，不等待审批；由受控调用执行 |
| 迁移锁表 | 升级中断 | expand/contract、空库+旧数据副本测试、低峰窗口 |
| 审计链回填 | 大表锁/耗时 | 分批回填、校验点、可暂停 |
| 端点隔离误锁 | 业务断网 | 默认关闭、dry-run、双人审批、canary 验证 |
| VM flaky | 发布阻塞 | 关键断言放确定性层，VM 只做能力确认 |

回滚：

- 策略/配置/Gateway Bundle 保留上一 generation。
- Agent 保留 `.previous` 槽位。
- 数据库迁移优先 additive；破坏性变更必须 expand/contract。
- 审计链不可回滚；回滚操作本身写审计。

---

## 12. 参考框架

- OWASP Top 10 for Agentic Applications 2026（ASI01–ASI10）
- OWASP Agentic Skills Top 10（AST01–AST10）
- MITRE ATLAS（AML.T0051/T0054/T0050/T0057/T0086/T0010 等）
- NIST AI Risk Management Framework（GOVERN/MAP/MEASURE/MANAGE）
- NIST NCCoE Agent Identity and Authorization
- ISO/IEC 42001 AI 管理体系
- CSA Securing the Agentic Control Plane
- EU AI Act Art.9–15、17、19–20、26–27、50、72–73；GPAI Art.53–55
- OCSF schema

参考链接：

- https://owasp.org/www-project-agentic-skills-top-10/
- https://labs.cloudsecurityalliance.org/agentic/
- https://atlas.mitre.org/
- https://www.nist.gov/itl/ai-risk-management-framework

---

## 13. 下一步

1. 集成负责人冻结 P0 契约：状态 v2、迁移编号、`enforcement-matrix.yaml`、控制矩阵 schema。
2. 四个工作流按 P0 任务表并行启动；每周一次集成评审。
3. P0 结束时用真实 VM 跑一次完整验收矩阵，未通过的组合自动降级为 `emitted/unsupported`，不得进入 P1 的“已阻断”宣传。
4. P1 前完成一次红队语料评审和一次审计链篡改演练。
5. P2 前完成一次 DR/隔离演练，确认 RTO/RPO 和回滚路径。
