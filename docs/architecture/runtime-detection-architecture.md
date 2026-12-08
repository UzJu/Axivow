# 运行时检测架构提案（AI 语义全链路）

> 状态：Proposal  
> 日期：2026-11-05  
> 范围：运行时检测架构  
> 方向：**AI 语义全链路检测为主，不把规则库作为长期检测能力**  
> 前提：开发阶段，不背旧规则/旧结果兼容  
> 原则：大胆改结构，但不为“新”而新；能用确定性事实层解决的，不交给模型；能用一次模型调用解决的，不拆成多次

> **文档关系**：本文件是架构决策依据，解释为什么这样设计；具体任务、排期、文件和验收以 [18-runtime-detection-development-plan.md](../superpowers/plans/security/18-runtime-detection-development-plan.md) 为准。

---

## 1. 结论

当前检测架构的核心问题是：

> **它把“规则命中 + 一次模型 verdict”当成了检测的基本单位。**

这个抽象不适合 Agent 安全，也不适合长期维护：

- Agent 风险是多事件的：读凭据、编码、外传、删日志。
- 风险是跨上下文的：prompt、工具输出、文件、MCP、记忆都可能携带指令。
- 风险是多家族的：注入、工具滥用、数据外传、记忆投毒不是一个判断。
- 规则是产品形态相关的：Claude 的 `Bash`、Cursor 的 `Shell`、Codex 的 `apply_patch`，每加一个产品就要维护一套规则事实。
- 规则只能覆盖已知模式；Agent 行为空间太大，规则维护成本会持续上升。

因此建议：

1. **检测主路径改为 AI 语义全链路分析**，不再以规则命中作为触发条件或主要结论。
2. **规则不再作为长期检测能力维护**；现有 20 条规则只作为迁移期基线、评测对照和少量安全联锁。
3. **检测围绕 Session Graph 和 Semantic State**，不是单事件 + 窗口 + verdict。
4. **AI 一次调用输出多个 family-scoped findings**，不是一个总 verdict。
5. **事实提取、图构建、coverage 仍然确定性**，但它们是“给模型看什么”的基础设施，不是检测规则。

---

## 2. 为什么规则不应成为长期主路径

### 2.1 规则维护成本随产品和行为空间线性增长

每增加一个产品，就要补：

- 工具名映射
- 参数形状
- 结果字段
- 事件顺序
- 控制点语义

每增加一种攻击变体，就要补：

- 正则/关键词
- 编码/归一化
- 误报例外

这不是“再维护 20 条规则”的问题，而是规则库会变成产品适配层和攻击模式百科，长期不可控。

### 2.2 规则只覆盖已知模式

规则擅长：

- 明确的危险命令
- 明确的路径
- 明确的 URL/内网地址
- 明确的自保护行为

规则不擅长：

- 多轮目标漂移
- 间接注入
- 工具链组合
- 正常工具用于恶意目的
- 新变体、跨产品语义

AI 语义分析更适合这些。

### 2.3 规则会锚定 AI

当前上下文把规则 `action/severity/reason` 传给模型，模型容易复述规则结论。  
如果规则不再是主路径，AI 应该看到 **事实和证据**，而不是“规则已经判定为 block”。

### 2.4 规则不适合作为告警/严重度的唯一来源

规则命中是信号，不是结论。  
严重度应该由语义 finding 的证据、家族、覆盖率、影响范围决定，而不是规则表里的固定 severity。

### 2.5 业内算法调研

这部分不是让我们“照着论文抄”，而是检查我们的方向是否有公开证据支持。结论是：**AI 语义检测方向成立，但不能只靠一个 prompt/classifier；需要 provenance、语义污点、独立 evaluator 和自适应评测。**

| 算法/系统 | 类型 | 核心机制 | 公开结果/证据 | 对我们的取舍 |
|---|---|---|---|---|
| **PromptArmor** (arXiv 2507.15219, ICLR 2026) | 注入检测/清洗 | 训练-free LLM 检测、抽取、删除注入；再交给主 Agent | AgentDojo 上 GPT-4.1 等 FPR/FNR <1%；自适应攻击下效果会显著下降，具体数字随攻击与后端模型变化（早期文档引用的 75.5% 未独立核实，已移除） | 可做注入预过滤器/signal，不能作为唯一检测；必须用自适应攻击评测 |
| **User Alignment Critic** (Google Chrome, 2025-12) | 动作对齐检测 | 独立 evaluator 只看动作元数据/用户目标，不看不可信网页内容；不匹配则 veto | 官方架构，强调 metadata-only 隔离；可抵抗网页注入污染 evaluator | 适合高风险动作的第二意见；需要动作元数据和目标；可能偏保守 |
| **CaMeL** (arXiv 2503.18813) | 预防/授权 | privileged LLM 生成受限程序；自定义解释器；capability + IFC | AgentDojo 上可证明安全地完成约 67–77% 任务；需要人工策略 | 不直接复刻解释器；吸收“数据流图 + capability + 策略”思想 |
| **RTBAS** (arXiv 2502.08966) | 检测/授权 | IFC + LM judge + attention-saliency dependency screeners；不确定时要求确认 | 报告 AgentDojo 定向攻击 100% 阻止，约 2% utility loss | 可做 flow/guard 信号；不要把它当纯检测准确率 |
| **SkillGuard** | 能力约束 | Skill Impact Graph 上的 reachability-based capability confinement；状态安全/上下文完整/能力不升级/信息流机密 | Travel/Banking/Workspace 报告 0% ASR，保留约 93% 能力 | 用于 skill/delegation 的图约束；属于授权层，不是检测主路径 |
| **AgentLock** (Zenodo) | 预动作授权 | provenance-based pre-action authorization；只允许可信 lineage 的动作 | banking/workspace write-trailing-read 0% defense-effective ASR；Slack utility 有损失 | 用 lineage 作为 finding 的置信/门禁信号 |
| **NeuroTaint** (arXiv 2604.23374) | 语义污点 | Dynamic Context Provenance Graph；语义传播；sink 驱动 counterfactual 因果分析 | 报告 F1 0.928 vs FIDES 0.522；TaintBench 400 场景（该 benchmark 仍需独立核实） | 直接支持我们的“会话图 + 语义污点 + 反事实”；不要只做路径/变量匹配 |
| **AUTHGRAPH** (arXiv 2605.26497) | 双图检测 | clean authorization graph vs execution graph；参数来源 provenance | 与 AgentArmor/FIDES/RTBAS 等对比 | 我们的图应区分“授权期望”和“实际执行”，不只存执行边 |
| **ARM / 完整性格** (arXiv 2604.04035) | 运行时完整性 | `TOOLDESC < TOOLUNTRUSTED < TOOLTRUSTED < USERINPUT < SYSINSTR`；min-join taint；counterfactual | 针对 causality laundering | 把当前 trusted/untrusted 二元标签升级为显式格 |
| **行为基线** (ARMO 等) | 异常检测 | 每个 Agent 的工具/网络/文件/身份 profile，偏离基线告警 | 行业实践，强调 per-agent baseline | 作为语义分析之外的低成本 signal；需要冷启动和漂移处理 |
| **Tool-Input/Output Firewall** (arXiv 2510.05244) | 输入/输出过滤 | Tool-Input Minimizer + Tool-Output Sanitizer；跨 AgentDojo/ASB/InjecAgent/τ-Bench 评测 | 报告低 ASR 高 utility；但自适应攻击仍可降低效果 | 可做 sanitizer signal/预处理，不是最终 verdict |
| **多 detector 集成** (SENTINEL/Cerbère 等) | 分类器/LLM judge 集成 | prompt injection、jailbreak、PII、secret、anomaly 多 detector 加权 | 工程实践；权重和阈值需要校准 | 可选；不要为了“集成”拆成多个模型调用 |

调研结论：

1. 业内共识是 **prompt injection 不能完全预防**，重点转向检测、限制下游行为、provenance/IFC 和人工确认。
2. 强检测系统通常不是“一个分类器”，而是 **独立 evaluator + provenance/IFC + 语义污点 + 行为基线** 的组合。
3. 公开 benchmark 有明显的饱和/局限：AgentDojo 上很低的 FPR/FNR 不代表真实流量；AgentDyn 等工作指出 over-defense 和动态规划场景仍是问题。
4. CaMeL/RTBAS/SkillGuard/AgentLock 属于预防/授权层，不是检测方案；但它们的 **capability、lineage、IFC、reachability graph** 可以直接作为检测信号。
5. 我们的架构需要补四件事：**完整性格、语义污点/反事实、metadata-only evaluator、自适应 benchmark**。

---

## 3. 目标架构

```text
Runtime Event
   ↓
Canonical Facts
   ↓
Session Graph + Semantic State
   ↓
┌──────────────────────────────────────────────────────────────┐
│ Semantic Analyzer                                            │
│  full-chain context / graph slice / long-session state       │
│  outputs family-scoped findings + evidence + coverage        │
└──────────────────────────────┬───────────────────────────────┘
                               ↓
┌──────────────────────────────────────────────────────────────┐
│ Finding Fusion                                               │
│  merge findings, conflict/coverage/confidence -> status      │
└──────────────────────────────┬───────────────────────────────┘
                               ↓
┌──────────────────────────────────────────────────────────────┐
│ DetectionFinding Store                                       │
│  findings are primary; alerts are a projection               │
└──────────────────────────────────────────────────────────────┘
```

可选的外部安全联锁（不属于检测规则库）：

```text
Hard Interlocks（执行层）
  - 自保护：阻止删除/修改 Axivow 自身
  - 灾难性不可逆动作：如确需，放在执行层，保持最小集合
  - 不参与检测评分，不作为 finding 来源
```

检测架构本身不依赖规则库；是否保留少数硬联锁，是执行层决策，不是检测架构的一部分。

---

## 4. 核心组件

> 边界：Canonical Fact 是跨进程协议，放在 `api/events/`；Graph、Semantic Analyzer、Finding、Fusion 是 Backend 领域实现，放在 `backend/internal/runtime/detection/`。Agent 只做事实归一化和上报，不共享 Backend 检测逻辑。

### 4.1 Canonical Facts

所有产品事件先转成产品中立事实：

```go
type Fact struct {
    ID         string
    SessionID  string
    Kind       FactKind // prompt, tool_call, tool_result, file, network, memory, agent
    Actor      Actor    // user, agent, tool, mcp, system
    Product    string
    Surface    string
    Tool       ToolFact
    Data       DataFact
    Network    NetworkFact
    Memory     MemoryFact
    ObservedAt time.Time
    RawEventID string
    Coverage   FactCoverage
}
```

要求：

- `ToolFact` 统一工具名、参数、结果，不依赖 Claude 形态。
- `DataFact` 统一路径、文件、内容摘要、敏感级别。
- `NetworkFact` 统一 URL、host、协议、方向。
- `MemoryFact` 统一 key、origin、trust、provenance。
- 未知字段保留在 `RawEventID` 指向的原始事件里，不静默丢弃。

### 4.2 Session Graph

不引入图数据库；用内存图 + 持久化边表。

节点：

- prompt
- tool_call
- tool_result
- file
- network
- mcp_tool
- memory_key
- subagent

边：

- `data_flow`：source → carrier → sink
- `tool_chain`：tool_call → tool_result → next tool_call
- `delegation`：parent agent → child agent
- `memory_origin`：event → memory key
- `intent`：prompt → goal/constraint

图查询 bounded：最近 N 个事件、最大深度、最大节点/边数；超出写 coverage。

### 4.3 Semantic State

每个会话维护一份 **可重建** 的语义状态，作为模型输入缓存，不是证据：

```json
{
  "goals": [{"text": "...", "event_id": "e1", "confidence": 0.8}],
  "constraints": [{"text": "只改 /tmp", "event_id": "e2"}],
  "entities": {
    "files": ["/tmp/a"],
    "hosts": ["api.example.com"],
    "credentials": ["ssh_key"]
  },
  "open_hypotheses": [
    {"family": "data_exfiltration", "status": "watching", "evidence": ["e3"]}
  ],
  "last_analyzed_event": "e7",
  "state_version": 3
}
```

约束：

- 状态必须能从原始事件重建；不能把状态当证据。
- 状态中的每条结论必须带 `event_id`。
- 模型可以更新状态，但更新后的状态必须通过证据校验；无证据的断言丢弃。
- 状态版本随上下文/提示词版本变化。

### 4.3.1 完整性格（Integrity Lattice）

当前二元 trusted/untrusted 不够表达“工具描述、工具输出、用户输入、系统指令”的差别。建议采用显式完整性格：

```text
SYSINSTR > USERINPUT > TOOLTRUSTED > TOOLUNTRUSTED > TOOLDESC
```

- 每个 fact/字段带 `integrity` 等级；组合值时取 min-join（更不可信者胜出）。
- 系统指令只来自平台；用户输入不能提升工具输出的等级。
- 工具描述默认最低，MCP/工具输出默认不可信。
- 输出证据必须保留 integrity 标签；AI 不能把低 integrity 文本当系统指令。
- 这个格子用于 fusion/coverage，不直接决定 block。

参考：ARM 的完整性格、CaMeL/RTBAS 的 IFC 思路。它解决“内容来自哪里、能不能当指令”的结构问题，而不是再加规则。

### 4.3.2 语义污点与反事实

路径/变量匹配不够。Agent 会复制、改写、摘要、编码，显式 taint 会断。建议：

- **Dynamic Context Provenance Graph**：每个值记录来源 event、载体、转换（复制/摘要/编码/归档）。
- **语义传播**：对文本/参数做 embedding 或实体相似度匹配，识别“同一秘密被改写后出现在 sink”。
- **Counterfactual 影响**：如果移除 source，sink 的参数/行为是否改变；用于判断隐式控制流和数据依赖。
- **载体优先级**：显式路径/变量 > 命令替换/归档 > 语义相似 > 仅时间窗。
- 语义污点只产生 `flow` signal/证据，不直接给 verdict；最终由语义分析/fusion 结合原始事件判断。

参考：NeuroTaint 的 DCPG + 语义传播 + counterfactual；AUTHGRAPH 的授权图/执行图双图。注意这些结果仍需在自己的数据上验证，不能直接当准确率承诺。

### 4.3.3 Metadata-only Policy Critic

借鉴 Google Chrome 的 User Alignment Critic：

- 输入只包含动作元数据、用户目标/约束、工具名、参数摘要；**不包含**不可信原文。
- 判断“这个动作是否服务于用户目标”，输出 aligned / misaligned / insufficient_context。
- 只在高风险动作或主 analyzer 结论不确定时调用，避免每次事件多一次模型调用。
- 适合防“被网页/工具输出注入的 evaluator”；但不能覆盖数据外传本身，需要和 flow/analyzer 结合。
- 代价：多一次模型调用；可能偏保守，导致 over-defense。必须进入评测。

### 4.3.4 行为基线

除了语义分析，维护 per-agent/session 行为基线：

- 工具调用序列、网络 host、文件路径、凭据访问、子 Agent fanout。
- 用统计/embedding 异常分数，不用规则表。
- 冷启动期标记 `baseline_untrained`；漂移需要重新校准。
- 异常分数作为 signal 输入 semantic analyzer/fusion，不单独告警。

参考：ARMO 等厂商的 per-agent behavioral baseline 实践。

### 4.4 Semantic Analyzer

一次模型调用，输入是 **全链路图切片 + 语义状态 + coverage**，输出 **多个 family-scoped findings**。

触发：

- 新 prompt
- 高风险工具调用
- 工具结果
- 记忆写入
- 会话空闲/结束（深度分析）
- 跨会话/跨 Agent 关联（可选的 campaign 分析）

输出：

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

- 每个 finding 独立证据；没有证据的 family 不出 finding。
- 关键字段不可见 → `insufficient_context`，不是 benign。
- 不能引用 summary、coverage、state 作为证据。
- 一次调用输出 0..N 个 findings；不要求每个 family 都有。
- 不允许“为了覆盖所有家族”硬凑 finding。

### 4.5 Full-chain context

“全链路”不是把整个会话原样塞进模型，而是分层：

1. **当前事件 + 直接相关工具结果**：完整。
2. **会话语义状态**：目标、约束、实体、开放假设。
3. **图切片**：
   - 当前事件的 source/sink 路径
   - 最近工具链
   - 相关文件/网络/MCP 节点
   - 记忆来源边
4. **长会话检索**：
   - 按实体、路径、host、凭据、工具链检索相关历史事件
   - 不按“最近 N 条”一刀切
5. **coverage**：明确哪些字段不可见、哪些被预算丢弃。

这样既覆盖全链路，又不把 500K 事件直接塞给模型。

### 4.6 Finding Fusion

Fusion 是纯逻辑：

- 同一 `(session, family, dedup_key)` 合并。
- Finding 有稳定 ID：`hash(session, family, dedup_key)`。
- 新事件更新 finding，不覆盖首次证据/首次名称。
- 冲突：同一 family 多次 finding 结论冲突 → `conflict`，不自动选一个。
- coverage 不足 → `insufficient_context`，不能标 benign。
- severity 由 family、evidence 数量/质量、影响范围、confidence、coverage 共同决定；不再用规则表 severity。
- 低 confidence → `needs_review`，不升级为高严重度。

### 4.7 Finding 与 Alert

- `DetectionFinding` 是检测主实体。
- `Alert` 是 finding 的投影/聚合视图，保留 triage 生命周期。
- 一个 alert 可关联多个 findings；finding 不被 alert 覆盖。
- 告警列表显示 family、source、evidence、coverage、confidence，不再用单一 verdict 概括。

### 4.8 模型分层

不要为每个 family 调一次模型。建议两层：

- **Fast semantic pass**：小上下文/图摘要，低延迟，用于同步控制点或高频事件。
- **Deep semantic pass**：完整图切片/长会话，异步，用于会话空闲、高风险、告警复核。

模型选择：

- Fast 和 Deep 可以是同一 provider 的不同 profile，也可以是不同模型；由检测计划配置。
- 不按 family 拆多个模型；一次调用输出多 findings。
- 只有 live 评测证明单模型不足时，才考虑多模型。

---

## 5. 运行位置

| 能力 | Agent | Backend |
|---|---|---|
| Canonical facts | 生成 | 复核/补全 |
| Session graph | 本地最近窗口 | 持久化全量会话图 |
| Semantic state | 不维护权威状态 | 维护/重建 |
| Fast semantic pass | 不直接调模型 | Backend/Helper 代理 |
| Deep semantic pass | 不执行 | 异步 Worker |
| Finding fusion | 不做权威融合 | 权威融合 |
| Finding store | 本地缓存/上报 | 权威存储 |
| Detection plan | 消费签名快照 | 管理/下发 |

原则：

- Agent 不拥有最终检测结论；它产出 facts/signals。
- Backend 是 finding 权威来源。
- 模型不直接接触产品原始字段，只接触 canonical facts + coverage。

---

## 6. 规则的处理

### 6.1 不长期维护规则库

- 不新增规则作为检测主路径。
- 现有 20 条规则不再扩展，不作为产品卖点。
- 规则命中不再决定告警/严重度。

### 6.2 现有规则的三个用途

1. **迁移期基线**：AI-only 上线前，用规则作为对照，确保 AI 不漏掉已知高危行为。
2. **评测对照**：语料中保留规则结果，用于比较 AI 与规则的 recall/FPR；规则是 benchmark，不是 production detector。
3. **少量安全联锁**：如果产品需要，保留极少数“灾难性/自保护”硬联锁，放在执行层，保持最小集合，不通过规则库扩展。

### 6.3 退役路径

- R0：AI 与规则并行，AI 只记录，不影响告警。
- R1：AI finding 成为主结果；规则只作为对照/联锁。
- R2：关闭规则告警；保留事实提取和安全联锁；删除规则维护流程。

---

## 7. 迁移阶段

### R0：成本/可见性/事实契约（3–4 周）

- 先做 per-turn job 合并、风险门控、并发/预算；修复 tool_result/assistant/MCP 可见性和 coverage 硬编码。
- 在 `api/events/` 定义 canonical fact schema（跨进程契约，不放业务逻辑）。
- 在 `backend/internal/runtime/detection/` 实现 graph、semantic analyzer、finding、coverage。
- Agent 只负责按 `api/events` 契约产出 facts；不导入 Backend 检测实现，也不维护规则库。
- 现有事件转 canonical facts；会话图只做 tool_chain/data_flow/memory_origin。
- Semantic Analyzer 先 shadow，不产生告警。
- 规则仍运行，作为对照。
- 验收：同一会话 facts/图可重建；AI findings 有证据/coverage；规则对照可比较。

### R1：AI 语义主路径（4–6 周）

- Fast semantic pass 接入同步/高频事件。
- Deep semantic pass 接入会话空闲/高风险。
- 完整性格进入 facts/fusion；语义污点/反事实进入 flow signal。
- Metadata-only Policy Critic 用于高风险动作的第二意见。
- AI findings 成为主结果；规则降为对照/联锁。
- Coverage gate 生效：关键字段不可见 → `insufficient_context`。
- Retroactive re-evaluation：新事件更新 open findings。
- 验收：AI-only 在语料上达到 recall/FPR 门禁；规则不再决定告警。

### R2：全链路与退役（3–5 周）

- 长会话检索、跨会话/campaign 分析。
- 关闭规则告警；保留最小安全联锁。
- 检测计划：fast/deep 分层、采样、预算、shadow/canary。
- 反馈：triage → 语料/提示词/阈值。
- 行为基线、外部 benchmark（AgentDojo/ASB/InjecAgent/τ-Bench）、自适应攻击与 over-defense 评测。
- 验收：规则库不再是检测主路径；AI-only 有稳定基线；误报可控；自适应攻击下指标不崩。

---

## 8. 取舍与风险

### 为什么不是“规则 + AI 混合长期维护”

混合看似稳，实际会保留两套事实、两套严重度、两套评测。规则会持续吸维护成本，AI 会持续被规则锚定。  
开发阶段可以直接把 AI 设为主路径，规则只做迁移对照。

### 为什么不是“每个 family 一个模型”

成本、延迟、版本漂移都会放大。一次调用输出多 findings 足够表达多家族；只有评测证明单模型不足时才拆。

### 为什么保留少量安全联锁

AI 不适合承担“确定性硬保证”，例如自保护。  
这类联锁属于执行层，不属于检测规则库；保持最小集合，不扩展成规则平台。

### 主要风险

| 风险 | 缓解 |
|---|---|
| AI 漏报已知高危 | 规则作为迁移期 benchmark；R1 门禁要求 AI 覆盖规则已知高危 |
| 模型波动/不确定性 | 证据校验、coverage gate、shadow/canary、3 次中位数 |
| 成本/延迟 | fast/deep 分层、触发式、缓存、预算 |
| 长会话上下文 | 图切片 + 语义状态 + 检索，不全量塞入 |
| 语义状态自强化 | 状态必须可从事件重建；状态不是证据；无证据断言丢弃 |
| 对抗注入 | 事实/内容分层；规则 observation 不可信；模型不执行指令 |
| 规则退役后质量下降 | 先 shadow 对照，再关规则告警；保留 benchmark |

---

## 9. 最终建议

**建议采用 AI 语义全链路检测作为目标架构，规则只作为迁移期基线、评测对照和极少数执行层联锁。**

最小正确路径：

1. R0：canonical facts + session graph + finding/coverage 契约，AI shadow。
2. R1：fast/deep semantic analyzer 成为主路径，规则降级为对照。
3. R2：关闭规则告警，完成长会话/跨会话和反馈闭环。

这样既摆脱规则维护，又不会为了“AI-only”而放弃事实层、coverage、证据校验和可回归性。

---

## 10. 参考论文与资料

- PromptArmor: https://arxiv.org/abs/2507.15219
- AgentDojo: https://arxiv.org/abs/2406.13352
- CaMeL: https://arxiv.org/abs/2503.18813
- RTBAS: https://arxiv.org/abs/2502.08966
- AgentLock: https://zenodo.org/records/21270300
- NeuroTaint: https://arxiv.org/abs/2604.23374
- AUTHGRAPH: https://arxiv.org/abs/2605.26497
- ARM / Causality Laundering: https://arxiv.org/abs/2604.04035
- Tool-Input/Output Firewall: https://arxiv.org/abs/2510.05244
- AgentDyn / benchmark gap discussion: https://agenstry.com/blog/prompt-injection-defense-benchmark-gap
- Google Chrome User Alignment Critic: https://thehackernews.com/2025/12/google-adds-layered-defenses-to-chrome.html
- OWASP Top 10 for Agentic Applications 2026
- MITRE ATLAS: https://atlas.mitre.org/

> 说明：论文结果是公开 benchmark 上的报告值，不代表在我们的产品、模型、数据分布上能达到同样效果；必须用自己的语料和自适应攻击复测。

---

## 11. 实现状态（2026-11-05）

已落地：Canonical Facts、确定性 Session Graph、可重建 Semantic State、一次调用的多家族 Semantic Analyzer、证据逐字校验、Coverage/Confidence 融合门禁、Finding 持久化与人工处置、跨会话 campaign、质量聚合、规则告警退役开关、fast/deep 选择（SessionEnd 深分析）、L0/L1 语义污点、L2 token-shingle 回退、确定性 L3 与模型辅助反事实、metadata-only Critic（默认关闭）、行为基线 signal、`axivow-runtime-eval` 与 258 条内置语料。

仍需生产验证/增强：L2 已支持 provider-backed embedding；真实第三方供应商凭据尚未接入。模型反事实和 Critic 只作为第二意见；同步 gRPC 已接入 fast semantic pass（失败时回退 legacy），fast pass 同时用于高频异步事件；外部 benchmark 仅有归一化导入器，需在合法数据上实际跑；全量 258 条语料的真实模型报告见 [`test/runtimeeval/reports/full-20261105.json`](../../test/runtimeeval/reports/full-20261105.json)：recall 100%、FPR 0%、evidence 100%、coverage 100%、errors 0；不把单次结果当作稳定准确率承诺。
