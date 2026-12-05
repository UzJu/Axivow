# 运行时告警调查：设计与数据链路核验

本次范围：运行时告警列表、调查抽屉、全屏展开、运行时防护规则的产品能力摘要。所有关联数据使用现有接口；不生成虚构统计、处置历史或执行结果。

> 现状注记（2026-12-05）：本文记录 2026-11-01 的调查链路。运行时规则目录与规则告警已退役（运行时策略不再接受 `spec.rules`/`spec.builtinRules`），当前告警来源为 AI 检测结论投影与端点自保护联锁；告警详情另可使用 `GET /api/v1/runtime/alerts/{alertID}/detections` 与 `/judgments`。调查接口（`/api/v1/sessions/{id}/trace`、`/events/{eventID}`）与权限投影仍适用。

## 已追踪的链路

1. `agent/internal/adapter/claudecode/hook.go`：解析 Hook，规范化 cwd/tool_input/tool_use_id/agent_id，脱敏后产生观察事件；规则命中产生 `AxivowPolicyDecision`，其 `target_event_id` 指向观察事件，并携带 action、execution_status、findings。
2. `agent/internal/runtime/eventlog.go`：事件写入本地 spool。`agent/internal/app/events.go` 的 eventLoop 读取记录，toProtoEvent 保留原生会话、工具、Agent 标识、产品版本、surface、规范化字段。
3. `agent/internal/transport/client.go`：队列分批发送 RuntimeEventBatch。`backend/internal/transport/agentgrpc/events.go` 转换字段，按认证安装记录确定端点/组织，入库成功后 ACK。
4. `backend/internal/storage/postgres/runtime.go`：按端点、OS 用户、Agent 实例、产品、原生会话创建内部 Session；事件以 installation_id/event_id 去重；同一事务写入事件、policy_decisions 和告警聚合，重复投递不增加命中次数。
5. `backend/internal/runtime/alerts.go`：仅 denied/redacted/would_block/would_redact 产生告警；scope 保存内部 Session UUID；evidence_event_ids 包含决策事件和其 target_event_id。
6. 告警列表通过 `/api/v1/runtime/alerts` 查询；调查使用 `/api/v1/sessions/{internalID}/trace`、`/events/{eventID}`。后端按组织和会话限定事件查询；敏感内容受 ProjectEvents 权限投影控制。
7. 分诊 POST 更新告警状态/负责人/最近备注，并记录审计。当前接口没有返回完整处置历史。

Codex、Cursor、Cline、Kilo Code、OpenClaw、Qoder、WorkBuddy、Hermes 的适配器代码也存在策略决策与目标事件引用生成路径；这只证明实现存在，不等于所有产品/版本均已实机验证。

## 展示字段及约束

| 页面信息 | 真实来源 | 核验结果与展示约束 |
| --- | --- | --- |
| 规则、风险、命中原因、证据片段 | 决策 findings → runtime_alerts | 已有采集/入库路径；旧数据可能缺失 |
| Agent/用户/端点 | 事件信封 → alert.scope；端点 API 映射主机名 | 映射失败保留 ID |
| 会话关联 | 后端入库生成 runtime_session_id | 不拿原生 session_id 猜测内部 UUID |
| 环境 cwd | 命中观察事件 normalized_fields.cwd | Agent 已上报，但原会话表写入未投影 cwd；本页面改为直接读证据事件，并标出来源 ID/时间 |
| 产品版本、接入方式 | runtime_events.product_version/surface | 不从不存在这些字段的会话响应读取；产品版本不是每个适配器都上报，缺失如实标注 |
| 原生工具/子 Agent ID | Hook → EventRecord → protobuf → runtime_events | 修复 Claude Code recordHookEvents 没有复制 ToolUseID/AgentID 的缺口；新事件需更新 Agent 后产生 |
| 执行链 | trace.events | 默认最多返回最近 1000 条；显示截断提示，证据 ID 可单独请求；缺事件不能推断无行为 |
| 策略决策 | policy_decisions，event_id 指向原始观察事件 | 用命中事件引用或同规则筛选；策略动作与执行回报分列 |
| 同端点告警 | alerts?endpoint_id=... | 最近 20 条中的其他告警；仅空间关联，不断言因果 |
| 检测逻辑 | AI 检测结论投影与自保护联锁（`builtin_rules` 目录已退役） | 显示来源与检测家族；不把“无告警”当作通过 |
| 处置 | alert.status/assignee_id/comment/updated_at | 仅当前状态与最近备注，更新时间是告警更新时间，不冒充处置时间线 |

## 执行结论的边界

execution_status 的定义来自 `agent/internal/runtime/decision.go`。当前 Claude Code 按同步 Hook 契约报告 enforced；多个其他产品仅报告 emitted_*，不等于工具已被阻断。observe 命中报告 would_block/not_applied。界面沿用现有结论模型，不能凭策略配置或 rule mode 宣称阻断成功。

适配器在 recordHookEvents 中记录决策与实际 stdout 写入存在先后关系，因此这是 Agent 的契约级回报，不是独立的系统调用或文件结果核验。本轮没有改变全产品执行回执协议。

## 验证

- 前端：告警/防护/服务共 71 个浏览器测试通过，涵盖按需加载、全屏保持状态、单事件查询、缺内部 ID、权限和分诊。
- Go：Claude Code 适配器、App 事件转换、transport、后端 runtime、agentgrpc、HTTP 测试通过。
- PostgreSQL：在专用 axivow_test 库真实运行告警聚合、分诊隔离、事件去重以及新增 `TestAlertInvestigationReferencesRoundTrip`；检查告警 scope 的内部会话、每个证据引用、cwd/版本/工具 ID、决策目标引用和跨组织不可见性。
- TypeScript、Biome、Ant Design lint 检查。

以上是分层测试和真实测试数据库验证，不是本次对用户虚拟机已部署 Agent 的实机全链路重放。未部署 Agent 修复；历史事件缺失的顶层原生标识不会自动补齐。全屏详情是同一抽屉展开，不是新增独立路由。
