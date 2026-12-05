# 运行时规则说明元数据

> **历史文档（已废弃）。** 运行时规则目录、规则说明 JSON（`backend/internal/dlp/builtin_rule_guidance.json` 已不存在）、`builtin_rules[].guidance` API 与 Agent 本地规则执行均已删除。运行时策略不再接受 `spec.builtinRules`（`backend/internal/transport/http/policies.go`、`backend/internal/dlp/policy.go` 明确拒绝）；检测主路径是 AI 语义全链路，详见 [`runtime-detection-implementation-status.md`](runtime-detection-implementation-status.md)。以下内容仅保留为历史设计参考。

以下描述的是已退役设计：运行时规则列表使用 `title` 与 `description`，分别显示在「规则名称」与「规则描述」列。详细说明原由后端 `backend/internal/dlp/builtin_rule_guidance.json` 按稳定规则 ID 统一维护，并通过已删除的运行时防护响应 `builtin_rules[].guidance` 返回；该文件与接口均不存在：

| 字段 | 用途 |
| --- | --- |
| `objective` | 防护目标 |
| `attack_principle` | 攻击如何发生及其风险 |
| `attack_methods[]` | 常见手法，每项包含 `title`、`description` |
| `defense_mechanism` | 实际检查的内容、时机及处理机制 |
| `examples[]` | 命中示例，每项包含 `title`、`content` |

运行时防护 GET/PUT 响应的 `builtin_rules[]` 还可包含只读 `judgment_coverage`，用于控制台「AI 兜底」列：
`sync_status`、`async_status`、`decision_points`、`matched_events`、`products[]` 和 `stats`。
它按规则 `control_points` 的事件名与 AI 研判事件配置匹配，只表示 AI **可能**在该控制点提供建议，
不代表某条告警已命中或已排除风险；旧服务端省略该字段时，前端显示「未上报」。
`judgment_coverage` 是只读覆盖与统计，不写入策略 YAML，也不构成逐规则 AI 开关——
同步研判的启停仍由组织级 `/runtime/judgment-settings` 控制。

持续上下文研判（`trigger_kind=session_event`）按会话事件触发，不挂在单条规则上；
它计入组织/会话风险与会话研判时间线（`GET /api/v1/runtime/sessions/{sessionID}/judgments`），
但不改变 `judgment_coverage` 的语义：规则级 `sync_status`/`async_status` 仍只表示
AI **是否可能**在该规则控制点提供建议，不代表该规则已命中或已排除风险。
`shadow=true` 的研判不驱动告警状态，但风险分计入会话风险，展示时必须与策略决定、执行结果区分。

修改 rulepack 检测行为时，同步更新该规则说明和既有 `detection` 信号。
描述必须符合实际检测范围与产品控制点能力，不能把观察事件描述为可同步阻断，
不能把会话时间关联描述为精确数据流追踪。示例中的远程资源使用保留示例域名或地址。

元数据编译进后端，更新后随后端版本发布，不需要数据库迁移。
`Guidance` 使用 `yaml:"-"`，不进入策略 YAML、规则覆盖提交或 Agent 执行配置。
目录覆盖、返回数据副本隔离、GET/PUT 透传和不写入策略的行为由后端测试验证。

前端仅展示接口提供的纯文本，不按规则 ID 拼接原理或攻击手法；旧后端缺少 `guidance`
时隐藏对应详细说明，继续展示已有规则摘要及检测信号。「已知限制」不在详情抽屉展示。

详情分为规则概览、产品能力和最近告警。最近告警在打开对应标签时按 `protection_id`
请求 `limit=10&offset=0`；后端按 `last_seen DESC, id DESC` 返回，前端也限制为最多 10 条。
更多记录通过带规则过滤条件的「查看该规则的全部告警」入口进入告警页。
