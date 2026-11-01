# A：运行时同步检测与拦截可靠性

## A0. 范围与现有实现

复用 `agent/internal/runtime/{policy,policy_verify,decision,dlp,surface}.go`、各 adapter 和 helper；复用 backend 的策略下发与运行时存储。不重新造策略引擎。新增的是决策预算、能力版本、证据分级、降级状态与外部效果验证。首版同步检测包括敏感数据、危险命令、敏感路径、外发目标、已撤销组件 hash；会话语义另见 F。

## A1. 协议与领域对象

在 `api/events/v1/runtime-event.schema.json` 和 Protobuf 增加可选 `enforcement`，不改变已有 action 含义：

```text
decision_id, policy_version, capability_revision
control_point: product/version/os/native_event/tool
phase: pre_execution | post_execution
requested_action: allow | deny | redact
delivery_status: not_attempted | emitted | acknowledged | failed
effect_status: unknown | verified_blocked | verified_allowed | contradicted
failure_reason, deadline_ms, elapsed_ms, evidence_refs[]
```

`verified_blocked` 必须有关联证据；普通线上调用通常只能 emitted/unknown。VM 认证结果是控制点的契约等级，不是每次动作的执行回执。保留旧 execution_status 兼容字段，由新字段派生展示；历史 enforced 显示“旧版状态，无独立效果证据”，不伪造回填。

新增 `CapabilityProfile`：匹配产品精确版本/已测试范围、OS、原生事件、支持动作、可见字段、超时、错误语义、验证报告 hash。由发布包提供签名 profile，客户端未知版本归为 unverified。现有 surface/capability 定义先做字段对照，缺什么补什么。

## A2. 同步流水线

在 runtime 新增 `pipeline.go`、`budget.go`、`health.go`；adapter 只做解析和原生输出，不写通用检测规则。

```go
type EvaluationInput struct {
    Event NormalizedEvent
    Snapshot PolicySnapshot
    Capability CapabilityProfile
    Deadline time.Time
}
type Evaluator interface {
    Evaluate(context.Context, EvaluationInput) (Decision, EvaluationEvidence, error)
}
```

这些为设计类型，实际实现映射现有 RuntimeEvent/Policy/Decision，避免重复领域模型。顺序：检查版本与输入上限→固定策略快照→归一化工具参数→确定性检测→优先级决策→检查控制点能力→原生输出→有界异步写证据。快照固定后本次不受热更新影响。

规则匹配采用 deny 优先；redact 仅在验证过的改写点生效；禁止用原生 allow 绕过客户端原有审批。Observe 只产生 would_action。未知工具/字段缺失不能当规则未命中，返回 coverage_gap，由动作风险决定默认行为。

输入限制建议初始值：单事件 1MiB、JSON 深度 32；产品限制更小时取更小值。超限/解析失败使用适配器支持的拒绝响应；不支持可靠拒绝则记 degraded。shell 首先做保守结构分析，命令替换、重定向、管道、解释器嵌套不可按简单前缀放行。

## A3. 超时、失联与自检

预算从原生超时减去启动/解析/输出余量；初始运行目标见总体方案，必须按 VM 基准调整。超时取消后续检测，禁止任何远程调用进入本地必经路径。策略过期沿用现有 FailureMode，但 Console 必须展示 expired_fail_open/closed 与失效原因。

helper 故障与 Hook 未触发分别记录：前者可由包装器按原生契约拒绝，后者只能通过配置完整性、自检和受控启动发现，不能宣称 closed 已解决。

新增健康信号：hook_config_integrity、helper_reachable、policy_signature_valid、policy_expires_at、profile_verified、last_selfcheck_at、spool_pressure。Backend 聚合为 protected/degraded/unverified/offline，并附具体控制点清单。自检只检查状态；会执行 sentinel 的验证在专用测试环境运行。

## A4. 后端与前端

扩展 runtime 存储 enforcement JSON/结构字段及 decision_id 索引，旧客户端字段为空允许入库。拟增 `GET /endpoints/{id}/protection-status`，返回按控制点的能力、健康、版本、最近验证，不泄露本地秘密路径。权限复用端点查看权限；策略发布仍复用现有策略 API。

策略页发布前展示目标内 verified/unverified/offline 数量；严格模式可拒绝发布到不具备指定控制点的对象。事件详情分开显示“策略决定”“响应写出”“效果证据”，避免一个 blocked 图标混淆三者。

## A5. 任务顺序与完成条件

1. A1：补 profile/schema/兼容映射与历史状态展示；验收旧事件仍可读，新状态不把 emitted 显示成效果验证。
2. A2：将既有 DLP/Decide 串入统一 budget pipeline；验收同一输入与快照决策稳定，超限、超时有显式结果。
3. A3：适配器逐个接入并完成健康聚合；验收未知版本不能获得 verified 等级。
4. A4：完成状态 API、策略预检和 Console；验收权限与组织边界。
5. A5：专用 VM 认证矩阵，认证通过后逐项启用 Block。

VM 用例：允许命令产生 sentinel；拒绝命令不产生 sentinel且有正向对照；拒绝上传接收端无请求；子进程/嵌套 shell/符号链接绕行；helper 退出、Hook 删除、策略过期、磁盘满、审计慢、输入畸形。无接收请求须配合网络健康对照，不能把网络故障当阻断成功。每项保存产品/OS/配置版本、输入、输出与独立证据。

单测覆盖决策优先级、deadline、兼容序列化；集成覆盖策略下发与状态汇总；性能测试记录进程启动和引擎耗时两个分位值。发布先 Observe→小范围 Block→扩展，策略回滚不回退事件 schema。
