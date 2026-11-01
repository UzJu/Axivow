# 运行时告警内容契约

- 日期：2026-11-01
- 目标：告警能回答“发生了什么、实际结果、影响面、下一步”，而不只是规则 ID 和计数。
- 非目标：改变规则执行逻辑、把观察命中表述为已阻断、在告警中保存命令/提示原文。

## 1. 数据来源

Agent 同步控制点产生 `AxivowPolicyDecision` 事件，包含：

- 顶层：`action`、`rule_id`、`rule_source`、`control_point`、`reason`、
  `policy_version`、`execution_status`、`target_event_id`。
- `findings[]`：`rule_id`、`category`、`control_point`、`severity`、`mode`、
  `action`、`reason`、`evidence[]`（adapter 已脱敏、单条有界）。

Backend `AlertFromEvent` 取与决策 `rule_id` 匹配的 finding（否则取首个阻断性
finding），把上下文投影到告警行，不复制原始事件正文。

## 2. 告警字段

| 字段 | 含义 |
|---|---|
| `decision_action` | `denied` / `redacted` / `would_block` / `would_redact` |
| `rule_severity` | 规则自身严重度 |
| `severity` | 有效严重度：规则严重度与动作严重度取较高者 |
| `category` | 规则类别（command/path/injection/...） |
| `control_point` | 命中的原生控制点，如 `PreToolUse` |
| `rule_mode` | 决策时的规则模式：`observe` / `block` |
| `reason` | 匹配 finding 的原因，截断到 1000 字节 |
| `evidence` | 匹配 finding 的脱敏证据，最多 5 条、单条 300 字节 |
| `evidence_event_ids` | 可下钻的事件引用，不是证据原文 |

`severity` 不能因为处于观察模式而降级：观察模式下命中 high 规则仍是 high 告警。
规则 action 仅决定 `decision_action` 与执行结果，不隐藏风险本身。

聚合规则：同一 `endpoint|session|rule|action` 的活动告警累加计数、合并证据事件
ID；后续事件缺少 finding 上下文时不覆盖已有的 `rule_severity`、`category`、
`control_point`、`rule_mode`、`reason`、`evidence` 与 `severity`。

## 3. 界面信息架构

列表：严重度（图标+文字）、规则标题+ID、AI Agent、端点、执行结论、命中次数、
最近出现、状态。

详情抽屉按渐进披露：

1. 结论条：已阻断 / 未实际阻断（观察模式）/ 已改写 / 未实际改写 / 执行结果未确认。
2. 关键事实：规则、类别、控制点、规则严重度、执行模式、执行结果、计数、时间。
3. 命中依据：原因 + 脱敏证据。
4. 检测逻辑：确定性/启发式标签、信号、局限（来自规则目录）。
5. 上下文：AI Agent、端点、OS 用户、原生会话、策略版本。
6. 证据事件与会话 trace 下钻。
7. 分诊。

缺失字段一律显示“未上报/未提供”，不得从规则名称或端点状态推断结论。颜色必须
同时配合图标与文字；列表与详情使用同一套结论词，避免“未执行”与“未实际阻断”
混用。

## 4. 验收

- VM 真实命中后，`runtime_alerts` 行包含规则严重度、类别、控制点、模式、原因、
  证据；观察命中 high 规则时 `severity=high`。
- `GET /api/v1/runtime/alerts` 返回新增字段；旧数据为空且页面不推断。
- 列表与详情对 denied / would_block / 旧数据三种情况显示正确结论。
