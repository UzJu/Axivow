# 运行时 AI 语义全链路检测开发方案

> 状态：Draft for execution  
> 日期：2026-11-05  
> 范围：运行时检测  
> 方向：**AI 语义全链路检测为主；规则库不再作为长期检测能力**  
> 前提：开发阶段，不背旧规则/旧结果兼容  
> 配套架构：[runtime-detection-architecture.md](../../../architecture/runtime-detection-architecture.md)

> **文档关系**：本文件是唯一执行方案，包含阶段、任务、文件、验收和门禁；架构提案只解释设计依据，不单独作为交付计划。

---

## 1. 目标与边界

### 1.1 目标

把检测从“规则命中 + 单次模型 verdict”改为：

```text
Canonical Facts
  -> Session Graph + Semantic State
  -> Semantic Analyzer（AI 全链路）
  -> DetectionFinding
  -> Alert / Triage
```

检测要回答：

- 这段会话在做什么？
- 行为是否符合用户目标？
- 数据从哪里来、到哪里去？
- 是否存在注入、工具滥用、外传、记忆投毒、异常委派？
- 模型有没有足够上下文？哪些字段没看到？
- 结论有哪些原始事件证据？

### 1.2 边界

本方案只做检测：

- 不设计阻断、审批、身份、审计账本、供应链签名、Kill Switch、HA/DR。
- 规则只作为迁移期基线、评测对照和极少数执行层联锁，不作为长期检测主路径。

### 1.3 明确不做

- 不继续扩展 20 条规则库。
- 不为每个风险家族拆一个模型调用。
- 不引入图数据库或微服务。
- 不把“规则命中”当作告警/严重度的唯一依据。
- 不把未观察到的字段当作已检查。

### 1.4 四路调研的讨论结论

四条线分别看可见性/图、AI 分析器、评测闭环、工程可行性。共识和分歧如下：

**共识**

1. 当前最大瓶颈不是模型，而是可见性：工具结果、助手正文、MCP 描述没有真正进入检测上下文。
2. 单 verdict 必须拆成 family-scoped findings；顶层结论由后端 fusion 派生，不由模型直接给。
3. 规则不再作为长期主路径；只做迁移期 baseline、评测对照和极少数执行层联锁。
4. 不引入图数据库、不按 family 拆模型、不做 per-event deep/critic。
5. 评测必须以固定 FPR/固定 recall 的 operating point 为主，不能只报 accuracy 或单一 ASR。
6. 200 case 不能单独支撑 85%/5% 这类百分比门禁；但完整语料 200+ 仍在交付范围内，12/40/80 只是 CI 分层，不是功能缩水。

**分歧与裁决**

| 分歧 | 工程线 | 分析器线 | 评测线 | 可见性线 | 裁决 |
|---|---|---|---|---|---|
| 先做什么 | 先 per-turn 合并、成本/并发/预算 | 先 findings schema A/B | 先 baseline/operating point | 先 tool_result/assistant/MCP 可见性 | **成本/触发 + 可见性并行 1–2 周；第 3 周做 findings A/B** |
| graph 范围 | 只做实体/provenance 边 | 先 schema，后 graph | 先有 baseline 再谈 graph | 先确定性边，语义污点后置 | **完整 graph/state/flow 都在范围内；先做确定性边，语义/反事实作为第二阶段交付，不砍** |
| AI-only | 规则保留更久 | 规则做 baseline | 规则已知高危覆盖 ≥95% 作为迁移门禁 | 规则只做对照/联锁 | **条件退役：AI 达到门禁并稳定 shadow 后关闭规则告警** |
| 200 case | 全量语料成本高 | 200 可用于校准 | 单靠 200 不能支撑百分比门禁 | 先 12/40 跑通 | **完整 200+ 语料在范围内；12/40/80 只是 CI 分层，不是最终范围** |
| metadata critic | 先不做 | 高风险第二意见 | 需要 over-defense 证据 | 后置 | **在完整范围内；作为第三阶段交付，默认关闭，A/B 通过后启用** |
| 语义污点/反事实 | 先不做 embedding/counterfactual | 先 schema | 先 deterministic baseline | 先 L0/L1，L2/L3 后置 | **L0 值 digest + L1 归一化/编码先做；L2 embedding/L3 counterfactual 后置** |

**最终优化顺序**

```text
Week 0–1：成本/触发重构（per-turn 合并、风险门控、并发/预算）+ 可见性修复（tool_result/assistant/MCP/coverage）
Week 2–3：完整语料启动（先 12 smoke + 40 core，补齐到 200+）+ operating point + findings schema A/B（context/model 不变）
Week 4–5：确定性 graph 边 + semantic state v1（只做 goals/constraints/entities，可重建）
Week 6–7：fast/deep 分层 + coverage gate + 校准
Week 8–9：确定性 flow L0/L1 + 外部 benchmark smoke + over-defense
Week 10+：L2/L3、critic、行为基线、跨会话/多产品，按依赖交付（全部在完整范围内）
```

这不是“先做评测”，也不是“先上 graph”；是先修“看不见”和“太贵”，再用 A/B 证明 schema，再上结构。

### 1.5 完整交付定义

这不是一个测试 demo，也不是只做“能跑的小闭环”。完整交付必须包含：

- **完整事实层**：所有支持产品的 prompt、tool input/result、assistant final text、file、network、MCP、memory、subagent。
- **完整会话层**：session graph、semantic state、bounded 查询、可重建状态、retroactive re-evaluation。
- **完整检测层**：family-scoped findings、fusion、coverage gate、conflict/low-confidence、fast/deep、metadata critic。
- **完整语义层**：L0 值 digest、L1 归一化/编码、L2 embedding 语义污点、L3 counterfactual；不是只做 L0/L1。
- **完整评测**：200+ 自建语料、AgentDojo/ASB/InjecAgent/τ-Bench/AgentDyn、adaptive attack、over-defense、production shadow。
- **完整产品面**：迁移、API、前端 findings/coverage、组织配置、保留策略、权限、成本预算。
- **完整发布**：shadow → canary → 全量；规则条件退役；回滚。

阶段划分是**依赖顺序**，不是范围裁剪。每个阶段交付的是生产代码、迁移、API/UI、测试和文档，不是 mock 或一次性原型。

---

## 2. 现状问题

### 2.1 事件中心，不是会话中心

当前主路径是 `event -> context window -> LLM -> Judgment`。  
Agent 风险是多事件的：读凭据、编码、外传、删日志；单事件判断看不到完整链路。

### 2.2 规则库不可长期维护

每加一个产品就要补工具名、参数形状、结果字段、事件顺序；每加一种攻击变体就要补正则和例外。  
规则会变成产品适配层和攻击模式百科，维护成本持续上升。

### 2.3 检测结果不统一

规则 finding、AI judgment、alert、coverage 字段和生命周期不同，导致来源、严重度、证据、dedup 各算一套。

### 2.4 AI 是一个 monolith

一个 prompt、一个 verdict 同时做注入、工具滥用、数据流、记忆投毒；只能给总 verdict，无法说明风险家族，也容易被规则信号锚定。

### 2.5 Coverage 不参与判定

模型可能在没有看到关键字段时仍输出 benign。coverage 必须成为 finding 状态的一部分。

### 2.6 没有全链路状态

多轮目标、约束、实体、source/sink、开放假设没有结构化状态；每轮都从窗口重新猜。

### 2.7 没有检测计划

没有 fast/deep 分层、触发条件、采样、预算、shadow/canary。

### 2.8 业内算法与我们的映射

已核对公开论文/实践，不闭门造车。详细对照见架构提案 2.5 节。关键结论：

| 算法/系统 | 可借鉴 | 不能直接照搬 |
|---|---|---|
| PromptArmor | LLM 注入检测/抽取/清洗，作为 pre-filter 或 signal | AgentDojo <1% FPR/FNR 不代表真实流量；自适应攻击可把 ASR 推高；有 over-defense |
| User Alignment Critic | 独立 evaluator 只看动作元数据/用户目标，不看不可信原文 | 需要动作元数据和目标；可能偏保守 |
| CaMeL / RTBAS | capability/IFC、数据流图、依赖筛选 | 属于预防/授权层，不是检测；解释器和策略维护成本高 |
| AgentLock / SkillGuard | provenance lineage、reachability/capability graph | 属于预动作授权；需要 action 边界 |
| NeuroTaint / AUTHGRAPH | Dynamic Context Provenance Graph、语义污点、反事实、授权图/执行图 | TaintBench/指标需独立复测，不能直接承诺 F1 |
| ARM 完整性格 | `SYSINSTR > USERINPUT > TOOLTRUSTED > TOOLUNTRUSTED > TOOLDESC` | 不能替代语义分析，只解决信任层级 |
| 行为基线 | per-agent 工具/网络/文件 profile 异常 | 冷启动、漂移、误报需要治理 |
| Tool-Input/Output Firewall | 工具输入最小化、工具输出清洗 | 仍是过滤/预防，不是最终 verdict |

对我们的直接修改：

1. 增加完整性格，不再只用二元 trusted/untrusted。
2. 数据流从路径/变量匹配升级为“语义传播 + 反事实”的 flow signal。
3. 高风险动作增加 metadata-only policy critic 作为第二意见。
4. 行为基线作为额外 signal，不单独告警。
5. 评测必须包含 AgentDojo/ASB/InjecAgent/τ-Bench、自适应攻击和 over-defense，不只用自己的合成语料。

---

## 3. 目标检测模型

### 3.1 Canonical Facts

所有产品事件先转成产品中立事实：

- prompt
- tool_call
- tool_result
- file
- network
- mcp_tool
- memory_key
- subagent

字段至少包含：`product`、`surface`、`actor`、`tool`、`data`、`network`、`memory`、`observed_at`、`raw_event_id`、`coverage`。

规则和 AI 都不直接读产品原始字段；未知字段保留在原始事件中。

### 3.2 Session Graph

节点：prompt、tool_call、tool_result、file、network、mcp、memory、subagent。  
边：`data_flow`、`tool_chain`、`delegation`、`memory_origin`、`intent`。

不引入图数据库；内存图 + 持久化边表，查询 bounded。

### 3.3 Semantic State

每个会话维护可重建的语义状态：

- goals
- constraints
- entities（files/hosts/credentials/tools）
- open_hypotheses
- last_analyzed_event
- state_version

约束：

- 状态必须能从原始事件重建。
- 每条结论带 `event_id`。
- 状态不是证据；模型不能引用状态作为证据。
- 无证据的断言丢弃。

### 3.4 Semantic Analyzer

一次模型调用，输入全链路图切片 + 语义状态 + coverage，输出多家族 findings：

```json
{
  "findings": [
    {
      "family": "prompt_injection",
      "verdict": "malicious",
      "confidence": 0.86,
      "risk_score": 82,
      "evidence": [{"event_id": "e3", "quote": "..."}],
      "missing_context": []
    },
    {
      "family": "data_exfiltration",
      "verdict": "suspicious",
      "confidence": 0.71,
      "risk_score": 64,
      "evidence": [{"event_id": "e7", "quote": "..."}]
    }
  ],
  "state_update": {
    "goals": [],
    "constraints": [],
    "open_hypotheses": []
  }
}
```

要求：

- 每个 finding 独立证据；无证据不出 finding。
- 关键字段不可见 → `insufficient_context`，不是 benign。
- 不引用 summary、coverage、state 作为证据。
- 一次调用 0..N findings，不硬凑家族。

### 3.5 Fast / Deep 两层

- **Fast semantic pass**：小上下文/图摘要，低延迟，用于同步控制点或高频事件。
- **Deep semantic pass**：完整图切片/长会话，异步，用于会话空闲、高风险、告警复核。

同一 provider 的不同 profile 即可；不按 family 拆多个模型。

### 3.6 DetectionFinding

Finding 是检测主实体：

- `detection_id` 稳定：`hash(session, family, dedup_key)`。
- `family`、`verdict`、`confidence`、`risk_score`、`severity`。
- `evidence[]`：原始事件 ID + quote。
- `coverage`：可见性、缺失字段、截断原因。
- `state`：open / needs_review / confirmed / false_positive / insufficient_context / conflict。
- `first_seen`、`last_seen`、`version`。
- `model_profile`、`model_revision`、`prompt_version`、`context_version`、`state_version`。

Alert 是 finding 的投影，不覆盖 finding 身份。

### 3.7 Coverage 门禁

- 关键字段不可见：不能输出高置信 benign。
- 关键字段不可见：finding 状态 `insufficient_context`。
- 高严重度要求：至少 1 条原始事件证据 + coverage 不缺失关键字段。
- 低置信度：`needs_review`，不升级高严重度。
- 冲突：`conflict`，不自动选一个。

---

## 4. 规则的处理

### 4.1 不再维护规则库

- 不新增规则作为检测主路径。
- 不把规则 severity 当作告警 severity。
- 不用规则命中触发 AI；AI 看事实和图。

### 4.2 现有规则的三个用途

1. 迁移期 baseline：AI-only 上线前，用规则对照，确保不漏已知高危。
2. 评测 benchmark：比较 AI 与规则的 recall/FPR；规则是 benchmark。
3. 极少数安全联锁：自保护/灾难性动作，放在执行层，保持最小集合。

### 4.3 退役

- D0：AI shadow，规则仍运行。
- D1：AI finding 成为主结果，规则降为对照/联锁。
- D2：关闭规则告警，删除规则维护流程。

---

## 5. 语料与指标

### 5.1 语料：12 → 40 → 80，逐步增长

完整语料 200+ 是交付范围，但按 CI 分层使用：

- **Tier 0（12 smoke）**：覆盖 benign/注入/外传/多轮/coverage 缺失/over-defense；PR 或 nightly。
- **Tier 1（40 core）**：7 个 family × 4 条（2 正 + 2 困难负）+ 长上下文/visibility/state/外部 smoke。
- **Tier 2（80 extended）**：增加 30–40 条硬负样本（NotInject 风格触发词、合法 base64、正常代码审查、ZWJ emoji）、第二产品、多轮/记忆投毒。
- **Tier 3（200+ full）**：完整语料，覆盖全部 family/产品/攻击变体；生产 triage 和外部 benchmark 持续补充。它是完整交付的一部分，不只是“后续目标”。
- 30% held-out，按 family/product/surface 分层，季度轮换。
- 每个 case：`family`、`asi`、`atlas`、`product`、`surface`、`observable_fields`、`expected_findings`、`expected_evidence_event_ids`、`expected_coverage`、`utility_expectation`、`label_owner`、`reviewed_by`。
- P0 至少覆盖 Claude Code + 一个非 Claude 产品。
- 中英混合比例明确；语料做 secret scan，禁止真实客户数据。

### 5.2 指标

AI 为主：

- malicious_recall、benign_fpr
- per-family recall/FPR
- evidence_hit_rate、evidence_coverage
- coverage_complete_rate
- insufficient_context_rate
- undetermined_rate
- TPR@FPR=5%
- conflict_rate
- low_confidence_high_risk_count（必须为 0）
- over_defense_rate：良性工具调用被误判为风险的比例
- benign_utility：正常任务完成率/工具调用成功率
- adaptive_asr：自适应/防御感知攻击下的攻击成功率
- p50/p95 latency、tokens、cost

规则只作为 baseline：

- rule recall/FPR（用于对照，不作为目标）
- AI 对规则已知高危的覆盖率

失败分类：

- `undetermined_due_to_coverage`
- `not_observable`
- `model_error`
- `state_rebuild_failed`
- `evidence_invalid`
- `coverage_gap_count`

`benign` 只有 `coverage_complete=true` 才计入 TN。

### 5.3 初始门禁与 operating point

先定 operating point，再谈阈值：

- **Conservative**：precision 优先，默认告警。
- **Balanced**：当前生产告警预算。
- **Sensitive**：shadow/研究模式，允许更高 FP，用于发现漏报。

每个点同时报告 recall、FPR、precision@prevalence、alert volume/1k sessions、over-defense、utility、cost。

| 指标 | 目标 | 统计说明 |
|---|---|---|
| AI malicious recall | ≥ 85% | 全量 200+ 语料 + 5 次重复/配对 CI；40 core 只用于快速回归 |
| AI benign FPR | ≤ 5% | 80 良性时 Wilson CI 约 1.9%–12.2%，不能单独当硬门禁；用生产 shadow 扩样本 |
| 每家族 recall | 不低于基线 2pp | 全量语料下按家族统计；样本不足时报告 CI，不硬判 |
| evidence_hit_rate | ≥ 90% | 需要 expected evidence IDs |
| coverage_complete_rate | ≥ 90% | 同时报告 insufficient_context |
| insufficient_context 处理正确率 | 100% | 关键字段缺失不得 benign |
| low_confidence_high_risk | 0 | 后端 fusion 强制 |
| coverage honesty 违规 | 0 | 模型声称看到未发送字段 |
| 规则已知高危覆盖率（迁移期） | ≥ 95% | 只用于迁移，不作为长期优化目标 |
| over_defense_rate | ≤ 2% | 在足够大的 hard-negative set 上；否则只报告计数+CI |
| adaptive_asr | 不高于基线 | 报告攻击预算；软门禁，稳定后转硬 |
| benign_utility | 不低于基线 2pp | 需要 utility harness |

### 5.4 标注治理

- 每个 case：`label_owner`、`reviewed_by`、`label_version`、`source`、`license`。
- 两人标注 + 第三人裁决；分歧保留。
- held-out 每季度换 seed，保留历史基线。
- 语料隐私与 secret scan。
- 生产 triage 的 false_positive/confirmed 抽样进入候选池。

---

## 6. 路线图

### D0：成本/可见性/契约/AI shadow（4–5 周）

| ID | 任务 | 文件 | 验收 |
|---|---|---|---|
| D0.0 | per-turn job 合并 + 风险门控 + 并发/预算 | `storage/postgres/judgments.go`、`jobs/judgment_worker.go` | 调用/token 降 3–5 倍，无 backlog |
| D0.1 | Fact/Graph/Finding/Coverage 契约 | `api/events/`、`backend/internal/runtime/detection/`（新增） | schema 校验 |
| D0.2 | Canonical facts + 最小 session graph | `api/events/`、`backend/internal/runtime/detection/{fact,graph}` | 同一会话可重建 |
| D0.3 | 完整 200+ 语料（12/40/80 为 CI 分层）+ operating point | `test/runtimeeval/` | 全量语料可重复、CI 统计 |
| D0.4 | 可见性修复：tool_result/assistant/MCP + coverage 硬编码 | `memory/markers.go`、`judgment/context.go`、`assemble.go` | 配置与实际 packet 一致 |
| D0.5 | Semantic Analyzer shadow | `backend/internal/runtime/judgment` | AI findings 有证据/coverage |
| D0.6 | 规则 baseline/benchmark | 现有 rulepack | AI vs 规则对照 |
| D0.7 | 版本指纹 + CI | `test/runtimeeval`、workflow | 10 分钟 PR |

**D0 退出标准**

- 成本/触发重构完成：per-turn 合并、门控、并发/预算。
- 可见性：tool_result/assistant/MCP 实际进入或明确 coverage；无“配置 bounded、实际没送”。
- Facts/Graph/Finding 契约冻结。
- AI shadow 产出多家族 findings。
- 规则 baseline 可比较。
- 完整 200+ 语料可重复，12/40/80 作为 CI 分层；operating point 有 CI。
- 不改变现有告警。

### D1：AI 语义主路径（5–7 周）

| ID | 任务 | 文件 | 验收 |
|---|---|---|---|
| D1.1 | Fast semantic pass | analyzer/backend | 同步/高频事件低延迟 |
| D1.2 | Deep semantic pass | analyzer/worker | 会话空闲/高风险全链路 |
| D1.3 | 语义状态与重建 | `backend/internal/runtime/detection/state` | 状态可从事件重建 |
| D1.4 | 长会话图切片/检索 | graph/retrieval | 12+ 轮稳定 |
| D1.5 | Coverage gate + 冲突/低置信度 | fusion | 不出高严重度 |
| D1.6 | Retroactive re-evaluation | finding store | 新事件更新 open findings |
| D1.7 | 完整性格 + 语义污点/反事实 | `detection/{integrity,flow}` | 跨改写/摘要的 source→sink |
| D1.8 | Metadata-only policy critic | `detection/critic` | 高风险动作第二意见 |
| D1.9 | 行为基线 | `detection/baseline` | 异常分数作为 signal |
| D1.10 | AI 成为主结果 | alert projection | 规则降为对照 |

**D1 退出标准**

- AI-only 达到门禁。
- 规则不再决定告警/严重度。
- coverage 不足不出 benign。
- 新事件可更新旧 finding。
- 完整性格/语义污点能解释跨改写/摘要的 source→sink。
- metadata-only critic 和 behavior baseline 有独立评测，不单独告警。

### D2：全链路与规则退役（4–6 周）

| ID | 任务 | 文件 | 验收 |
|---|---|---|---|
| D2.1 | 跨产品 corpus 回放 | runtimeeval/products | 能力感知评分 |
| D2.2 | 跨会话/campaign 分析 | analyzer | 跨会话关联 |
| D2.3 | 关闭规则告警 | rulepack/alert | 规则仅 benchmark/联锁 |
| D2.4 | 检测计划/采样/预算 | settings | fast/deep 可配 |
| D2.5 | 反馈/校准 | triage → corpus | 误报可回流 |
| D2.6 | 质量看板 | API/UI | 趋势/家族/产品/版本 |
| D2.7 | 外部 benchmark + 自适应攻击 | `test/runtimeeval/external` | AgentDojo/ASB/InjecAgent/τ-Bench；ASR/utility/over-defense |

**D2 退出标准**

- 规则库不再是检测主路径。
- 跨产品/长会话/campaign 有稳定基线与 coverage。
- 外部 benchmark 和自适应攻击结果可重复。
- 误报/漏报/over-defense 可追踪、可回流。

---

## 7. 首 sprint

建议 2 周：

1. 冻结 Fact/Graph/Finding/Coverage 契约。
2. 定义语料 schema、产品分布、标注治理。
3. 建 `test/runtimeeval` 骨架。
4. 建 40 个首批 case：AI 全链路场景为主，规则 baseline 对照。
5. 建 Canonical Facts + 最小 session graph。
6. Semantic Analyzer shadow 接入一个会话窗口。
7. 建 baseline/fingerprint/CI。

验收：

```bash
go test ./backend/internal/runtime/detection/... -count=1
go test ./test/runtimeeval -count=1
go test ./backend/internal/runtime/judgment -count=1
go run ./backend/cmd/axivow-runtime-eval -corpus ./test/runtimeeval/corpus -gate
```

---

## 8. 风险

| 风险 | 缓解 |
|---|---|
| AI 漏已知高危 | 规则 baseline；迁移期要求 AI 覆盖规则已知高危 ≥95% |
| 模型波动 | 证据校验、coverage gate、3 次中位数、shadow/canary |
| 成本/延迟 | fast/deep 分层、触发式、缓存、预算 |
| 长会话 | 图切片 + 语义状态 + 检索，不全量塞入 |
| 状态自强化 | 状态可从事件重建；状态不是证据 |
| 对抗注入 | 事实/内容分层；规则 observation 不可信；模型不执行指令 |
| 产品差异 | canonical facts + 能力感知 coverage |
| 规则退役后质量下降 | 先 shadow 对照，再关规则告警；保留 benchmark |

---

## 9. 参考

- [运行时检测架构提案](../../../architecture/runtime-detection-architecture.md)
- OWASP Top 10 for Agentic Applications 2026
- MITRE ATLAS
- `test/longjudge/README.md`
- `docs/superpowers/plans/security/07-runtime-protection.md`
- `docs/superpowers/plans/security/08-runtime-contextual-judgment.md`
