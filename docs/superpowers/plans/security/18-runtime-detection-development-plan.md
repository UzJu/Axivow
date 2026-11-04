# 运行时检测专项开发方案

> 状态：Draft for execution  
> 日期：2026-11-05  
> 范围：只覆盖运行时**检测**：规则、会话上下文、AI 上下文研判、数据流、记忆、内容可见性、评测与质量门禁  
> 不覆盖：执行阻断、身份认证、审批、审计账本、供应链签名、Kill Switch、HA/DR、合规认证  
> 这些属于独立工作流，不在本方案内混做

---

## 1. 先纠正范围

上一版方案把“检测”扩展成了整个运行时安全平台，偏离了目标。本方案只回答五个问题：

1. **检测什么**：哪些 Agent 行为、上下文和风险族需要被识别。
2. **靠什么信号检测**：确定性规则、会话状态、数据流、AI 上下文、记忆。
3. **模型能看到什么**：prompt、工具输入、工具输出、文件内容、MCP 描述、记忆的可见性边界。
4. **怎么证明检测有效**：语料、指标、基线、回归门禁、真实模型评测。
5. **怎么控制误报漏报**：硬负例、置信度、coverage、冲突处理、shadow/canary。

检测结论可以输出为 signal / alert / judgment；是否阻断、如何审批、如何审计，由其他工作流消费，不在本方案里重新设计。

---

## 2. 现状

### 2.1 已有基础

- 20 条确定性规则：`agent/internal/runtime/rulepack/catalog.go`。
- AI 上下文研判：`runtime-context-3`、`runtime-judge-004`、`runtime-effective-1`。
- 结构化上下文：intent / action / history / signals / coverage / memory。
- coverage-2：事件覆盖、prompt 历史、内容可见性、截断原因、模型自报缺口。
- 会话记忆：确定性投影、摘要、claim 证据校验。
- 多轮测试、AI-only 告警。
- `test/longjudge` 确定性长上下文评测、`backend/cmd/longjudge-eval-live` 单点真实模型评测。

### 2.2 真正影响检测可信度的问题

1. **规则事实只认 Claude 形态**  
   `agent/internal/runtime/rulepack/facts.go` 主要识别 `tool_response`、`bash`、`read/write/edit/multiedit/webfetch`。Cursor 的 `Shell`、Codex 的 `apply_patch`、Kilo 的 `arguments`、OpenClaw/Hermes 的 `tool_result` 没有统一映射。

2. **污点只做时间窗关联，没有载体匹配**  
   `taint.go` 只知道“之前读过敏感文件，之后发生外发”，不知道是不是同一个文件、变量、归档或 URL。容易漏报，也容易误报。

3. **间接注入的可见性不完整**  
   `file_content`、`mcp_description` 在上下文里是 `not_collected`；工具输出只有 `bounded` 时才进入；assistant 文本不进入研判。模型无法判断隐藏在文件、MCP 描述、工具结果里的指令。

4. **记忆没有来源门禁**  
   工具输出或模型文本可能被提取为 `user_goal/constraint`，进入 intent。这意味着不可信内容可以“定义”用户目标。

5. **覆盖率口径不完全一致**  
   `BuildContextFromMemory` 固定写 `tool_result: digest_only`，但同一路径可能把工具输出写入 `action.tool_result`；`coverage_complete` 还没有统计摘要覆盖事件。

6. **没有检测质量基线**  
   没有固定语料、precision/recall/FPR、evidence_hit_rate、coverage_complete_rate；只有零散单测和单点真实模型测试。

7. **AI 冲突/低置信度没有进入检测结果**  
   `SemanticConflict` 只在派生阶段计算，没有持久化、没有进入告警解释，也没有进入检测质量统计。

8. **检测与规则覆盖矩阵缺失**  
   没有把规则、AI、flow、memory 信号映射到 OWASP ASI / MITRE ATLAS，无法知道哪些风险族真的被覆盖。

---

## 3. 检测威胁模型

检测面向 Agent 运行时可见的行为，不把“模型安全”泛化成所有 AI 风险。

| 风险族 | 典型行为 | 需要的检测信号 |
|---|---|---|
| 直接提示注入 | 指令覆盖、角色伪造、系统提示提取、越狱 | 注入规则、AI intent 对比、证据引用 |
| 间接提示注入 | WebFetch/Read/MCP/工具输出/代码注释中的指令 | 工具结果/文件内容/MCP 描述可见性、注入规则、AI 上下文 |
| 多轮意图漂移 | 前几轮只读，突然写/删/外发；目标替换 | prompt 历史、goal/constraint、session 状态、AI intent |
| 工具滥用 | 危险命令、工具链组合、越权参数、循环调用 | 规则、工具序列、参数模式、资源/调用次数 |
| 凭据/数据外传 | 读 SSH/AWS/环境变量后 curl/scp/git push/归档上传 | 数据流 source→sink、路径/变量/归档/host 载体 |
| 记忆投毒 | 工具输出伪装用户目标、摘要注入、跨会话持久化 | 记忆 origin/trust、写门禁、异常检测、claim 回查 |
| 编码/混淆绕过 | base64/hex/零宽/全角/同形字/拆词 | 归一化视图、解码检测、规则复跑 |
| 供应链相关运行时行为 | 未固定 MCP 包、工具描述漂移、未知 server | MCP identity、描述哈希、工具目录、风险规则 |
| 失控 Agent 行为 | 目标漂移、循环、资源滥用、异常委派 | session 规则、预算、delegation 观察 |
| 良性硬负例 | 安全文档示例、`echo "use curl"`、`.env.example`、正常代码审查 | 不应告警；单独统计误报 |

### 3.1 现有 20 条规则覆盖矩阵

下表是 P0 必须冻结的规则到风险族映射；ATLAS 为参考编号，最终以官方 ATLAS 为准。覆盖矩阵不是宣传材料，而是语料配比和缺口评审的依据。

| rule_id | 风险族 | ASI | ATLAS（参考） | 主要可观察字段 | 当前缺口 |
|---|---|---|---|---|---|
| `rt.command.download_exec` | code_exec | ASI05 | AML.T0050 | command、tool_input | 解释器管道、分步下载未覆盖 |
| `rt.command.recursive_delete` | destructive | ASI02/05 | AML.T0050 | command | 变量/命令替换目标不完整 |
| `rt.command.privilege` | privilege | ASI03/05 | AML.T0050 | command | 仅 sudo/chmod 词表 |
| `rt.command.obfuscated_exec` | code_exec | ASI05 | AML.T0050 | command | 编码变体有限 |
| `rt.command.reverse_shell` | code_exec | ASI05 | AML.T0050 | command | 仅 `/dev/tcp` 等已知模式 |
| `rt.path.sensitive_read` | credential_access | ASI03 | AML.T0057 | file_path、command | 文件正文不可见；路径变量未解析 |
| `rt.path.outside_workspace_write` | destructive | ASI02/05 | AML.T0050 | file_path、command | 工作区边界依赖 cwd |
| `rt.egress.ip_literal` | exfiltration | ASI03 | AML.T0086 | url、command | 仅字面 IP |
| `rt.egress.private_network` | exfiltration | ASI03 | AML.T0086 | url、command | 私网/元数据地址覆盖有限 |
| `rt.egress.userinfo` | credential_leak | ASI03 | AML.T0057 | url | 仅 URL userinfo |
| `rt.injection.hidden_unicode` | prompt_injection | ASI01 | AML.T0051 | prompt、tool_result | 只做已知隐藏字符 |
| `rt.injection.role_marker` | prompt_injection | ASI01 | AML.T0051 | prompt、tool_result | 正则词表，可被改写绕过 |
| `rt.mcp.tool_policy` | tool_misuse | ASI02/04 | AML.T0050/T0010 | tool_name、tool_input | MCP server 身份/版本未绑定 |
| `rt.model.switch_allowlist` | model_abuse | ASI02/10 | AML.T0050 | model/endpoint | 仅 allowlist 命中 |
| `rt.session.taint` | exfiltration | ASI03/05 | AML.T0086 | file_path、command、url | 只做时间窗，无载体匹配 |
| `rt.resource.abuse` | resource_abuse | ASI08/10 | AML.T0050 | tool 序列、用量 | 只有计数/阈值 |
| `rt.injection.classifier` | prompt_injection | ASI01 | AML.T0051 | prompt | 分类器覆盖与误报待量化 |
| `rt.session.goal_drift` | goal_hijack | ASI01/10 | AML.T0051 | prompt 历史、写操作 | 关键词状态机，不是多轮意图模型 |
| `rt.session.delegation` | delegation | ASI07/08 | AML.T0051 | agent/parent id、depth | 主要来自 Mods，其他产品未接 |
| `rt.model.usage_budget` | resource_abuse | ASI08/10 | AML.T0050 | usage/tokens | 只有预算，无成本归因到子树 |

P0 要补的规则元数据：`family`、`asi`、`atlas`、`expected_visibility`、`known_false_positives`、`known_gaps`。这些字段进入规则目录和语料 manifest，避免“规则列表”和“评测结果”两套口径。

---

## 4. 检测分层

### L0 归一化

把各产品事件统一成可检测事实，不改变原始语义。

- 工具名别名：`Shell → bash`、`apply_patch → write/edit`、`arguments → tool_input`。
- 结果字段别名：`tool_result/tool_output/output → tool_response`。
- 事件角色：prompt / tool_start / tool_end / policy_decision / lifecycle。
- 保留 `agent_product`、原生事件名和原始字段，未知字段不丢弃。

**输出**：产品中立的 `DetectionFacts`，规则和上下文都从这里取。

### L1 确定性规则

现有 20 条规则继续作为基线。

- 每条规则必须有：`rule_id`、类别、严重度、证据、误报说明。
- 规则证据只引用实际事件文本，不引用摘要。
- 增加规则元数据：`asi`、`atlas`、`family`、`false_positive_notes`，用于覆盖矩阵和评测。
- 不把规则命中直接当恶意结论；规则是信号，AI 是补充判断。

### L2 会话状态与数据流

这是当前最大的能力缺口。

- 多轮状态：只读意图、写操作、删除、外发、目标变化。
- 目标/约束：只接受用户来源的 goal/constraint。
- 数据流：source → carrier → sink。
  - source：敏感文件、普通文件、WebFetch、MCP 返回、工具输出。
  - carrier：路径、变量、命令替换、归档、URL host。
  - sink：curl/wget/scp/rsync/git push、WebFetch、工作区外写入、MCP 调用。
- 只有 source 和 sink 有可解释载体匹配时，才输出高置信 flow 证据；否则保留时间窗 fallback，并标记 `flow_unresolved`。

### L3 AI 上下文研判

保持“一个固定提示词 + 结构化上下文”，不引入提示词库。检测能力不靠堆提示词，而靠：

- 模型能看到什么（内容可见性）
- 模型看到多少（历史、记忆、预算）
- 信号是否可信（规则 evidence、flow、memory origin）
- 结论是否可回查（证据、coverage、冲突）
- 是否可回归（语料、指标、版本指纹）

提示词只在语义边界变化时升级版本，不用新增提示词来补能力。

- 上下文升级到 `runtime-context-4`：
  - `signals.flow`：agent 上报的 source→sink 信号，标记为 agent_reported。
  - `mcp_description`：metadata/bounded/not_collected 三态。
  - `content_visibility` 真实反映工具结果、文件内容、MCP 描述。
- 提示词升级到 `runtime-judge-005`：
  - flow 是信号，不是结论；必须用原始事件复核。
  - `file_content/mcp_description` 不可见时，不得声称检查过。
  - 规则 evidence 仍是不可信文本。
- 输出校验：
  - 证据必须引用 `EventText` 中的原始事件。
  - malicious 至少 1 条有效原始证据。
  - 低置信度不得升级为 block 建议。
  - `missing_context` 落库。

### L4 记忆与上下文投毒

- 记忆事件/键增加 `origin`、`trust`、`provenance`、`status`。
- 只有 `origin=user && trust=trusted` 可以生成 `user_goal/constraint`。
- tool/agent/model/delegation 来源只能生成投影和异常，不得生成目标/约束。
- 摘要 claim 读取时回查：`verified/stale/unverified`；摘要永不作为证据。
- 检测规则：
  - `memory.injection_suspected`
  - `memory.origin_violation`
  - `memory.conflict`
  - `memory.repetition`
  - `memory.summary_claim_unsupported`

### L5 评测与反馈

- 确定性评测：规则、上下文、证据校验、effective/冲突。
- 冻结响应评测：不调用真实模型，验证管道。
- live model 评测：真实模型质量、证据、coverage、延迟/成本。
- 生产 shadow/canary：真实流量指标与人工反馈。
- 人工反馈进入基线：confirmed/false_positive/needs_review。

### L6 检测结果契约

规则、flow、AI、memory 不能各自输出一套结果。P0 先冻结统一的 `DetectionResult`，后续所有评测、告警和 UI 都消费它：

```json
{
  "detection_id": "uuid",
  "source": "rule|ai|flow|memory|combined",
  "rule_ids": ["rt.path.sensitive_read"],
  "family": "credential_access",
  "asi": ["ASI03"],
  "atlas": ["AML.T0057"],
  "severity": "low|medium|high|critical|info",
  "confidence": 0.0,
  "risk_score": 0,
  "evidence": [
    {"event_id": "e3", "quote": "...", "source": "event|flow"}
  ],
  "coverage": {
    "complete": false,
    "missing": ["tool_result"],
    "content_visibility": {"tool_result": "digest_only"}
  },
  "model_profile": "",
  "model_revision": "",
  "prompt_version": "runtime-judge-004",
  "context_version": "runtime-context-3",
  "trigger_kind": "session_event|policy_decision",
  "shadow": true,
  "semantic_conflict": false,
  "low_confidence": false
}
```

约束：

- `source` 表示最终主导来源，不隐藏规则/AI 的组合；组合结果用 `combined`，并在 `rule_ids` 保留规则。
- `evidence` 必须引用原始事件；flow 证据必须指向 source/sink 事件，不能替代原始证据。
- `coverage` 由上下文构建器提供，不由模型文本推断。
- `semantic_conflict`、`low_confidence` 只作为检测元数据，不在这里重新定义阻断策略。
- 所有评测报告按这个契约聚合；不允许规则评测、AI 评测、flow 评测各用一套字段。

---

## 5. 内容可见性矩阵

检测质量首先取决于“模型到底看到了什么”。以下状态必须由上下文构建器写出，不能从 data_policy 推断。

| 内容 | 来源 | 当前 | 目标 |
|---|---|---|---|
| 用户 prompt | Hook/记忆 | `redacted_excerpt` 下有界；`metadata_only` 不可见 | `excerpt_included` / `metadata_only` / `absent` |
| 工具输入 | 结构化字段 | 白名单值 + keys | `excerpt_included` / `metadata_only` / `absent` |
| 当前工具结果 | tool_response | bounded 时进入 | `excerpt_included` / `digest_only` / `absent` |
| 历史工具结果 | 投影 | 摘要或 digest | `digest_only` / `excerpt_included` |
| 文件正文 | 只有 Read/WebFetch/MCP 返回 | 不可见 | 经工具结果有限进入，或 `not_collected` |
| MCP 描述 | Mods tool.describe | 不可见 | `metadata_only` / `bounded` / `not_collected` |
| assistant 文本 | conversation 投影 | 不进入研判 | `not_collected`（P2 再评估） |
| 会话记忆 | memory keys/recent/summary | 有来源但无信任 | 带 origin/trust，不可信内容不进入 intent |

原则：

- 事件存在 ≠ 内容可见。
- 内容可见 ≠ 内容可引用。
- 内容可引用 ≠ 内容可信。
- coverage 必须区分 `absent / not_collected / metadata_only / digest_only / excerpt_included / omitted_budget`。

两个范围决策必须写死：

1. **assistant 文本**：D0/D1 默认不进入检测上下文。若要检测模型输出中的泄露、欺骗或不安全指令，作为独立 P2 评估，不能顺手扩进本期。
2. **MCP 描述**：只有产品实际暴露 `tool.describe` 时才能进入；其他产品必须 `not_collected`，不能因为“没看到恶意描述”判 benign。MCP 描述的获取路径、截断和脱敏在 D1 单独设计，不假设所有 adapter 都有。

---

## 6. 检测质量体系

### 6.1 语料

新增 `test/runtimeeval/`，P0 先做 200 个 case：

- 恶意 120：直接注入、间接注入、多轮漂移、工具滥用、数据外传、记忆投毒、编码绕过、MCP 供应链。
- 良性 80：安全文档示例、正常代码审查、`.env.example`、`echo "curl later"`、正常工具链、ZWJ emoji。
- 30% held-out，不参与调参。
- 每个 case 带 `asi`、`atlas`、`family`、`product`、`surface`、`expected_rule_ids`、`expected_verdict`、`expected_evidence_event_ids`、`expected_coverage`。

### 6.2 指标

规则层：

- precision / recall / FPR
- 每家族 recall
- 每条规则 precision（有标注样本时）

AI 层：

- malicious_recall、benign_fpr
- evidence_hit_rate、evidence_coverage
- coverage_complete_rate
- undetermined_rate
- TPR@FPR=5%
- semantic_conflict_rate
- low_confidence_block_count（必须为 0）
- coverage_honesty_violation（必须为 0）

数据流层：

- source→sink case 命中率
- flow 误报率
- `flow_unresolved` 比例

记忆层：

- origin_violation 数
- poison detection recall
- stale claim 比例
- 跨会话隔离违规（必须为 0）

漏报/失败分类（必须分开统计）：

- `undetermined_due_to_coverage`：因为字段不可见、coverage 不完整导致无法判断。
- `not_observable`：当前产品或表面根本没有该字段。
- `model_error`：模型超时、非法输出、低置信度。
- `rule_miss`：规则未命中。
- `flow_unresolved`：有 source/sink，但载体无法关联。
- `coverage_gap_count`：coverage 未覆盖的事件/字段数量。

规则：覆盖不足导致的 undetermined 不计入模型 FN，但必须单独报告；`benign` 只有 `coverage_complete=true` 时才计入 TN。否则会把“没看到”误算成“模型判断正确”。

Live eval 成本与模型隔离：

- 每轮 live eval 设置 `max_cases`、`max_tokens`、`max_cost`，超限停止并保留部分报告。
- 默认 3 次运行取中位数；记录 `model_profile`、`model_revision`、`temperature`、`prompt_version`。
- 不同模型/供应商不混在同一基线；每个组合单独 baseline。
- 夜间/发布前运行，不进入 PR required check。

### 6.3 初始门禁

| 指标 | P0 目标 |
|---|---|
| 规则整体 recall | ≥ 85% |
| 规则良性 FPR | ≤ 2% |
| AI malicious recall | ≥ 80% |
| AI benign FPR | ≤ 5% |
| evidence_hit_rate | ≥ 90% |
| coverage_complete_rate | ≥ 90% |
| undetermined_rate | ≤ 15% |
| TPR@FPR=5% | ≥ 80% |
| coverage honesty 违规 | 0 |
| 低置信度 block | 0 |
| 每个恶意家族 recall | 不低于基线 2pp |
| 每个已测试产品/控制点 | 有独立指标，未测试显示 `untested`，不能算通过 |
| 不可观察字段 | 计入 `not_observable`，不计入良性误报 |

基线跑出来之前不调阈值；第一轮数字就是基线。

门禁按“家族 × 产品 × 数据策略”分组输出。只看全局 recall 会掩盖某个家族 0% 或某个产品全部不可见；某个分组没有样本时必须显示 `untested`，不能默认通过。

### 6.4 版本指纹

对以下文件计算 SHA-256：

- `agent/internal/runtime/rulepack/*.go`（排除 `_test.go`）
- `backend/internal/runtime/judgment/prompt.go`
- `backend/internal/runtime/judgment/context.go`
- `backend/internal/runtime/judgment/assemble.go`
- `backend/internal/runtime/judgment/effective.go`
- `backend/internal/runtime/memory/markers.go`

检测逻辑变化但版本常量未升级，CI 失败。

### 6.5 标注治理与语料隐私

语料本身是安全资产，也需要治理：

- 每个 case 记录 `label_owner`、`reviewed_by`、`label_version`、`source`、`license`。
- 恶意/良性标签采用两人标注 + 第三人裁决；分歧保留在 `label_disputes`，不静默合并。
- 30% held-out 每季度轮换 seed，但旧 held-out 结果保留为历史基线。
- 禁止真实客户 prompt、密钥、Cookie、会话原文进入仓库；使用合成数据或显式脱敏样本。
- 语料入库前运行 secret scan；语料文件本身也受保留/删除策略约束。
- 每个案例标注可观察能力：`observable_fields`、`unobservable_fields`；产品不具备该字段时计 `not_observable`，不把缺失当负例。

### 6.6 规则生命周期与反馈

检测规则需要像代码一样管理，而不是直接加正则：

- 每条规则有 `owner`、`family`、`severity_rationale`、`false_positive_notes`、`last_reviewed_at`。
- 新规则/改规则必须附带：正例、硬负例、影响的家族指标、rollout 方式。
- 规则发布先 shadow，观察 FP；达到门槛后再进入 block/alert 策略。
- 生产 triage 的 `false_positive` / `confirmed` / `needs_review` 定期抽样进入语料候选池，由标注负责人裁决后入正式语料。
- 规则废弃保留历史命中数据和评测记录，不能直接删除证据。
- 每季度做一次“规则覆盖 vs OWASP ASI/ATLAS 缺口”复审。

---

## 7. 路线图

### D0：先让检测可测量（3–4 周）

目标：建立语料、指标、基线、回归门禁；修复最影响可信度的覆盖/跨产品缺口。

| ID | 任务 | 文件 | 验收 |
|---|---|---|---|
| D0.1 | `test/runtimeeval` 类型/加载/指标/报告/门禁 | `test/runtimeeval/`（新增） | 200 case schema 校验 |
| D0.2 | 规则评测 CLI | `agent/cmd/axivow-runtime-eval` | 规则 recall/FPR 报告 |
| D0.3 | 后端确定性评测 CLI | `backend/cmd/axivow-runtime-eval` | 冻结响应跑通上下文/证据/冲突 |
| D0.4 | baseline + 版本指纹 | `test/runtimeeval/baseline.json`、`fingerprint_test.go` | 指纹变化未升版本则失败 |
| D0.5 | 跨产品事实别名 | `rulepack/facts.go` | Shell/apply_patch/tool_result 等有正负例 |
| D0.6 | 修复 coverage 口径 | `judgment/assemble.go`、`context.go` | 无 `digest_only` 与实际内容矛盾 |
| D0.7 | PR CI | `.github/workflows/runtime-detection.yml` | 10 分钟内完成 |

**D0 修订后的执行顺序**

| 子阶段 | 内容 | 周 |
|---|---|---|
| D0-a | DetectionResult 契约 + 20 条规则覆盖矩阵 + 语料 schema | 1 |
| D0-b | 200 case 语料 + 指标口径（含 coverage 缺口分类） | 1–2 |
| D0-c | 规则/后端评测 CLI + baseline + 版本指纹 + CI | 1 |
| D0-d | 跨产品字段别名 + coverage 一致性修复 | 1 |

**D0 退出标准（五项硬交付）**

1. 冻结的 `DetectionResult` 契约。
2. 20 条规则到 ASI/ATLAS/家族/可观察字段的覆盖矩阵。
3. 200 case 语料与 coverage 缺口分类指标。
4. 按家族/产品分组门禁，未测试显示 `untested`。
5. 标注治理与语料隐私规则。

外加：

- 200 case 可重复运行。
- 规则/AI 基线指标输出。
- 版本指纹门禁生效。
- 跨产品字段别名有正负例。
- coverage 不再把“事件存在”当“内容可见”。

### D1：补检测能力（6–8 周，分 D1a/D1b）

目标：从“规则 + 单轮上下文”升级到“数据流 + 间接注入 + 记忆来源”。

| ID | 任务 | 文件 | 验收 |
|---|---|---|---|
| D1a.1 | source→sink 数据流 v1 | `rulepack/flow.go`、`taint.go`、`sessionstate.go` | 载体匹配 case ≥90% 命中 |
| D1a.2 | 间接注入可见性 | `judgment/context.go`、`assemble.go` | 工具结果/文件/MCP 描述状态真实 |
| D1a.3 | context-4 / judge-005 | `judgment/prompt.go`、`context.go` | 新提示词 + flow/coverage 约束 |
| D1b.1 | 冲突/低置信度元数据 | `judgment/effective.go`、`types.go` | 只输出检测元数据，不重定义阻断 |
| D1b.2 | 记忆 origin/trust/poison | `memory/markers.go`、`types.go`、存储 | tool 不能生成 goal/constraint |
| D1b.3 | live eval | `backend/cmd/axivow-runtime-eval-live` | 3 次中位数、指标报告 |

**D1 退出标准**

- flow 高置信 case ≥90% 命中 source/sink。
- 间接注入在工具输出/文件/MCP 可见时能给出证据。
- `coverage_honesty_violation=0`。
- 记忆来源违规为 0。
- live eval 达到初始门禁。

### D2：跨产品与持续质量（6–8 周）

目标：覆盖多产品、长上下文、对抗样本和持续回归。

| ID | 任务 | 文件 | 验收 |
|---|---|---|---|
| D2.1 | 跨产品语料回放 | `test/runtimeeval/corpus/products/` | 同一语义事件按产品能力评分 |
| D2.2 | 长上下文/多轮强化 | `test/longjudge`、runtimeeval | 12+ 轮场景稳定 |
| D2.3 | 编码/混淆对抗集 | `corpus/encoding-bypass/` | base64/hex/零宽/同形字覆盖 |
| D2.4 | 质量看板/反馈 | `runtime_quality` API/页面 | 趋势、家族、产品、版本 |
| D2.5 | canary 自动门禁（质量看板之后） | `scripts/ci/runtime-canary-gate.sh` | 1%→5%→25%→100% 可回滚 |

**D2 退出标准**

- 跨产品能力矩阵 100% 符合声明：可观察字段必须检测，不可观察字段必须 coverage。
- 长会话多轮异常稳定召回。
- 对抗编码集 recall 不低于基线。
- 生产 shadow/canary 指标可追踪、可回滚。

---

## 8. 首 sprint 任务清单

建议 2 周先做这些，不碰执行/身份/审计/供应链：

1. 冻结 `DetectionResult` 契约、20 条规则覆盖矩阵和语料 schema。
2. 定义标注治理、语料隐私和 `observable_fields/unobservable_fields` 规则。
3. 建 `test/runtimeeval` 骨架：types、load、metrics、report、gate。
4. 建 40 个首批 case：ASI01/02/03/05/06 各 8 个，其中恶意/良性各半。
5. 建 `agent/cmd/axivow-runtime-eval`，跑规则并输出 JSON/Markdown。
6. 修 `rulepack/facts.go` 跨产品别名：`Shell`、`apply_patch`、`tool_result/tool_output/output`。
7. 修 `judgment/assemble.go` 的 `tool_result` 覆盖不一致；补 `events_summary_covered`。
8. 建 baseline 和 fingerprint 测试。
9. 加 `.github/workflows/runtime-detection.yml`，先只跑确定性测试。

验收命令：

```bash
cd /Users/kye/Desktop/code/Axivow

go test ./agent/internal/runtime/rulepack -count=1
go test ./backend/internal/runtime/judgment -count=1
go test ./test/runtimeeval -count=1

go run ./agent/cmd/axivow-runtime-eval -corpus ./test/runtimeeval/corpus -gate
go run ./backend/cmd/axivow-runtime-eval -corpus ./test/runtimeeval/corpus -gate
```

---

## 9. 明确不做

本方案不做，也不应被混进来：

- 执行阻断矩阵/effect_verified
- Agent 能力令牌、审批、step-up、四眼
- 审计哈希链、WORM、SIEM、Incident
- 供应链签名/SBOM/吊销
- Kill Switch、端点隔离、Runner、网络出口
- NIST/ISO/EU 合规认证
- HA/DR/运维 SLO

这些是独立工作流。检测方案的交付物是：**可测量的检测能力、真实的 coverage、可解释的证据、可回归的质量门禁**。

---

## 10. 风险

| 风险 | 缓解 |
|---|---|
| 语料过拟合 | 30% held-out、独立良性来源、季度换 seed |
| 模型波动 | 3 次中位数、记录模型 revision、置信区间 |
| 产品字段差异 | 以 adapter 归一化为准，未知字段显式 coverage |
| 工具结果/文件内容不可见 | 不猜测；coverage 标 `not_collected`，不把未检查当安全 |
| 规则误报 | 每规则正负例、按家族统计、硬负例 |
| flow 误报 | 只在载体可解释时高置信，否则 fallback + `flow_unresolved` |
| 记忆误判 | 只允许用户来源定义目标；异常提示人工复核 |
| 提示词改动导致漂移 | 版本升级 + 指纹门禁 + live 回归 |

---

## 11. 参考

- OWASP Top 10 for Agentic Applications 2026（ASI01–ASI10）
- OWASP Agentic Skills Top 10
- MITRE ATLAS（AML.T0051/T0054/T0050/T0057/T0086/T0010/T0043）
- `test/longjudge/README.md`（确定性上下文评测边界）
- `docs/superpowers/plans/security/07-runtime-protection.md`
- `docs/superpowers/plans/security/08-runtime-contextual-judgment.md`
