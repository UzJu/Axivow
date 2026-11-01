# F：会话语义分析、处置和运营闭环

## F0. 范围

基于现有 backend runtime Session/Trace 和事件存储增加异步分析，不重建 Trace 系统。解决单条工具事件看不出的提示注入、敏感读取后外发、持续探测和组件行为漂移。自动处置只影响后续动作，不能说已经追回外发数据。

## F1. 事件关联与输入窗口

新增 `backend/internal/runtime/analysis/`：normalizer、window、rules、semantic、response。窗口按 org+endpoint+session/run 划分，关联 tool_call_id、父子 trace、组件 hash 和事件顺序；缺少 ID 时标弱关联，不强行判定同一次调用。

事件摘要包含来源信任等级、工具名、敏感分类、目标域/路径类别、动作与结果；默认不发送原始会话正文。需要正文的语义任务按组织外发策略获取授权片段并记录范围。摘要化可能丢语义，coverage 标明。

首版窗口建议最近 20 个相关事件/最多 16k token，按配置调节；以敏感读取、外发调用、低信任工具返回、连续拒绝触发分析，不对每个 token 调模型。高风险事件立即排队，普通事件合并短窗口。事件晚到使用 event_time+ingest_time 和 watermark，不能假设上报顺序等于执行顺序。

## F2. 确定性与语义规则

先实现有明确证据的关联：敏感源→外发 sink、同组件 hash 撤销后继续调用、Hook 配置变化后风险动作、短期反复权限探测。DLP 分类关联只是疑似传播，除非有内容指纹/canary 或更强证据，不称精确污点追踪。

LLM 分析任务输入窗口摘要与授权片段，输出 risk_category、referenced_event_ids、attack_hypothesis、conditions、counter_evidence、recommended_action、unknowns；验证 event_id 存在且同组织同窗口。模型推荐动作经独立响应策略判断，不能直接调用 Kill Switch。

## F3. 数据表与幂等

新增 runtime_analysis_jobs：org/session/window_start/end/input_hash/model_profile/config/prompt_revision/state/lease/attempt；唯一键窗口输入 hash+版本。新增 runtime_detections：category/severity/evidence_event_ids/confidence_basis/coverage/status/assignee；新增 detection_response_links 关联既有响应动作和策略版本，不重建已存在的 Kill Switch 表。

重复事件按已有 event ID 去重；窗口迟到信息形成新 revision；旧检测保留并标 superseded，不删除历史。分析超时仅影响检测完整度，不能阻塞端点本地规则。

## F4. 处置状态机

建议动作分三级：notify/review、发布组件或工具限制策略、暂停/终止。默认语义模型只触发 notify/review；自动限制必须组织显式启用、满足证据阈值且目标具备控制能力。终止等高影响动作沿用项目审批要求。

响应状态：proposed→authorized→dispatched→agent_received→applied/failed/unknown→recovered。ACK 代表接收，不代表生效； applied 必须使用该动作的结果契约与证据。超时重试用 action_id 去重，防止多次终止/重复发布。

无精确 Skill hash 归因时，不自动全局封禁同名 Skill。策略作用域默认最小到 org/endpoint/session/tool；恢复动作绑定原策略版本，禁止误撤销其他管理员后续策略。

## F5. API 与 Console

复用现有 runtime/detection/action 路由；缺失部分补列表/详情/复核/提出响应/恢复接口。所有 mutation 做 RBAC/CSRF/组织校验。检测详情显示攻击假设、支持与反证、引用事件、覆盖缺口、模型/提示版本；响应页显示实际推进状态。

例外规则要求 category/rule、内容或组件 hash、项目/组织 scope、理由、审批人和 expires_at；过期自动恢复检测，例外不能修改原始证据。运营看板展示按类别误报、未复核数、检测延迟、处置确认延迟、端点覆盖与 token/费用。

## F6. 实施顺序与验收

1. 窗口/归一化/任务去重与确定性关联，使用合成 Trace 回放。
2. 接 B 语义任务，做授权片段选择与证据事件校验。
3. 复核 API/页面，模型意见与规则事实分别展示。
4. 对接既有策略/动作通道，补接收、生效、未知状态和幂等恢复。
5. 灰度启用组织授权的自动限制与运营指标。

回放测试包含：正常读取后正常授权上传、读取后外传、工具返回注入但 Agent 忽略、跨会话相似事件、重复/乱序/缺失事件、模型虚构事件、断线处置、延迟 ACK、重复动作、例外到期。前两类对照用于控制误报；注入文本出现不等于攻击成功。

发布先仅告警并人工复核，记录保留集的类别 precision/recall、延迟与成本，再决定自动动作阈值。已确认规则可独立灰度，不等待模型达到某个未经测量的“准确率”。
