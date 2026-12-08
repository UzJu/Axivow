# DeepSeek Harness 会话可观测性修复设计

## 0. 一句话命题

在 Axivow 插件已加载到实际使用的 Harness profile、事件能到达 Backend 的条件下，DeepSeek Harness 的运行时会话应可查询、可刷新，并按真实会话、运行和工具调用关联；缺失证据不得转换成正常结束或已验证能力。

本文是设计契约。实施状态见文末 §7；执行步骤见[实施计划](../superpowers/plans/2026-11-01-deepseek-harness-session-observability-implementation-plan.md)。当前协议事实见[已有接入契约](deepseek-harness-adapter-hooks.md)。

## 1. 定义与记号

### 1.1 对象

| 对象 | 定义 | 不等于 |
| --- | --- | --- |
| 资产发现 | 发现安装、配置、bundle、Skill 等静态证据 | 收到了运行时会话 |
| 会话 Session | 一份原生持久对话，键为组织、端点、OS 用户、产品实例、产品、原生 Session ID | 一个进程或一次模型请求 |
| 运行 Run | 插件观察到的一个 live Agent 从注册到释放的期间 | 一个 turn；一次 idle/running 变化 |
| Turn | Harness 原生 turn/start 到 turn/end | 会话生命周期 |
| 工具调用 | 同一 run 内由原生调用 ID 标识的一次调用 | 同名工具；另一个 run 的同名调用 ID |
| 会话可见 | Session 出现在现有列表/树 API，点击可读取对应事件 | 完整聊天历史导入 |
| 过程可见 | 已收到的轮次、输入、回复、工具和策略事件能正确归属并展示 | 模型全部网络流量或全部思维内容 |

`instance_id` 保持当前 `(Harness home, profile)` 实例算法；用户维度仍由独立 OS 用户字段隔离。本次不重写既有实例算法，避免已有会话被拆成新实例。

### 1.2 前提和边界

- 前提 A：运行者使用 DeepSeek Harness，而不只是通过 Claude/OpenCode 调用 DeepSeek 模型。后者应归属实际 Agent 产品。
- 前提 B：插件安装在实际 home/profile，集成开关开启，实际运行的 Agent 使用所订阅的原生事件。默认配置为关闭，只发现资产是合法结果。
- 前提 C：helper 或回退 CLI 至少能将事件写入被 daemon 读取的 spool，Backend 注册、认证和上传正常。
- 前提 D：本方案复用组织授权与事件内容访问控制，不扩大正文读取权限。
- 前提失效时，不能承诺会话可见。应定位失效层，不通过伪造 SessionStart 或历史聊天补录掩盖它。
- 本次修复现有 profile 的运行时会话；不增加自动管理所有 profile、网关、会话 Kill Switch、结果改写、历史日志导入或 PTC 专用展示。

### 1.3 必须保持的不变量

1. 原生 Session ID 保留原值；产品、用户、home/profile 不同的会话不合并。
2. 同一 run 的重复传输不产生新 run；Agent 重新注册后产生新 run，即使 Session ID 相同。
3. 在现有幂等记录保留范围内，同一事件重试不产生第二个业务事件、第二个策略计数或第二次生命周期状态变化。
4. `agent/status=idle`、`turn/end`、`step/end` 不作为会话结束。
5. 未观察到结束只表示结束未知，不证明进程仍在运行。
6. 工具开始/结果按 `(run_id, native_tool_id)` 配对；存在 ID 时不回退到其他 ID 的同名工具。
7. Observe 不因本次会话修复改变执行结果；不修改既有安全策略裁决。
8. 缺少原文、缺少结束、字段截断和版本未验证都必须有可见说明。

## 2. 已知与未知

### 2.1 Claude 提供的现有结构

| 动作 | 当前源码依据 | 本次如何使用 |
| --- | --- | --- |
| 注册生命周期、输入、工具、回复等 Settings Hooks | [settings.go](../../agent/internal/adapter/claudecode/settings.go) | 复用分层思路，不复制 Claude 事件名 |
| 从原生 ID 关联会话；缺失时有 transcript 路径哈希回退 | [hook.go](../../agent/internal/adapter/claudecode/hook.go) | 保留 Harness 原生 ID；不把路径当聊天正文 |
| DLP 后追加事件到用户 spool | 同上；[events.go](../../agent/internal/app/events.go) | 使用同一事件上报通道 |
| 以复合键创建会话、保存 run 和事件 | [runtime.go](../../backend/internal/storage/postgres/runtime.go) | 修正幂等和生命周期处理 |
| 通过产品 TraceProfile 构建过程 | [traceprofile.go](../../backend/internal/runtime/traceprofile.go) | 修正 Harness 事件语义 |
| 通用列表、图、详情和 SSE | [SessionObservability.tsx](../../frontend/src/components/SessionTrace/SessionObservability.tsx) | 不增加 Harness 专属页面 |

上述链路采集运行时事件。未发现它通过读取 transcript 文件导入全部历史聊天，因此不以“与 Claude 一致”为由加入该行为。

### 2.2 已证实的差异

| 事实 | 源码位置 | 能推出什么 |
| --- | --- | --- |
| Harness 插件已订阅 session/created、session/event | [index.js](../../agent/plugins/deepseek-harness/index.js) | 已有会话事件接线，不是完全不支持 |
| adapter 已提取 session_id，Backend 已有 Harness TraceProfile | [event.go](../../agent/internal/adapter/deepseekharness/event.go)、traceprofile.go | 带有效 ID 的事件具备入库和展示路径 |
| 配置样例 enabled=false、profile=web | [agent.yaml](../../configs/agent.yaml) | 沿用样例时不会采集；不能推出实际部署也关闭 |
| currentRun 只识别 SessionStart、PreCompact、TaskStart，键仅为原生 Session ID | Agent events.go | Harness 缺少 run；共享 map 有跨产品/实例混用风险 |
| Backend 只用 SessionEnd 结束 Session/run | Backend runtime.go | Harness 结束状态没有完整适配 |
| tool/result 的 message.toolCallId 未填入 NativeToolID | Harness event.go | 工具结果不能可靠按 ID 闭合 |
| 工具结束 Span 状态来自静态 EndStatus | [spans.go](../../backend/internal/runtime/spans.go) | Harness 的实际 error 可能显示成 ok |
| 列表/终端页仅在挂载时读取，详情 SSE 只对 active 启用 | [会话列表](../../frontend/src/pages/runtime/sessions/index.tsx)、[终端页](../../frontend/src/pages/runtime/sessions/terminal-detail/index.tsx)、SessionObservability.tsx | 已入库的新会话可能要刷新才能看到；resumed 不持续订阅 |
| SSE 以 observed_at/sequence 做增量游标，结束判断使用建连时的 Session | [HTTP runtime.go](../../backend/internal/transport/http/runtime.go) | 迟到且源时间更早的事件可能不通知；建连后发生的结束可能不能及时关闭流 |
| Session 状态更新发生在事件 ID 去重前 | Backend runtime.go | 重复事件仍可能影响会话时间或状态 |
| Harness 原生 seq/time 未用于重试身份；接收时重新生成随机 ID | Harness event.go | helper/CLI 重投可能重复，接收次序不能当作原生次序 |

### 2.3 未知项

- 当前部署的 Agent/Backend 版本、实际配置、Harness home/profile、bundle 加载结果。
- 当前用户看到的是没有列表项、没有消息、空图，还是已结束会话一直 active。
- 当前真实 Harness 是否已产生事件、用户 spool 是否被 daemon 读取、事件是否入库。
- Desktop、SDK、headless 等运行表面的真实事件时序与退出清理时间。
- 当前 Go 环境能否运行测试。上一轮 PATH 未找到 Go；不能据此断言机器没有任何 Go 安装。

这些未知项通过下述分层诊断和 VM 测试确认，不写成已知根因。

## 3. 核心论证

### 3.1 引理一：列表可见不要求伪造生命周期

现有 Backend 对任一带有效原生 Session ID 的事件创建会话。故第一条 user/message 或工具事件即可使会话出现；缺少 session/created 不能单独证明列表必为空。

诊断顺序固定：

| 层 | 检查对象 | 失败时结论 |
| --- | --- | --- |
| 配置 | 实际用户配置中的 enabled/home/profile/binary_path | 配置未开启或指向其他运行环境 |
| 安装 | 选定 profile 中自有 bundle、bridge 文件和加载结果 | 只发现资产，或安装/激活未完成 |
| 原生事件 | VM 内触发一轮输入与工具调用，记录事件名与 Session ID | 原生订阅/版本/加载问题 |
| 本地接收 | helper 认证结果、spool 中的脱敏事件标识 | 传输、门控或本地记录问题 |
| 上传 | daemon 的 spool 路径、注册状态、ACK | 用户 spool 未纳入或上传失败 |
| 入库/API | 组织范围内的事件、会话树和 trace API | 关联、租户权限或存储问题 |
| 页面 | API 已有记录但页面未更新 | 刷新、过滤或展示问题 |

检查日志只记录配置路径、产品、profile、状态和事件标识；不输出完整配置、capability、密钥或会话正文。

### 3.2 引理二：Session 与 Run 必须分别建模

保留现有 session/created；新增原生 `agent/created`、`agent/disposed`、`agent/status`、`session/disposed` 的观察接线。签名以核对过的上游固定提交为准：Session 事件直接接收 Session，Agent 事件接收 `{agent,...}`。

| 原生事件 | 语义 | 展示角色 |
| --- | --- | --- |
| session/created | Session 进入本进程 store，可能早于 Agent 发布 | point，不与 agent/created 重复开区间 |
| agent/created | live Agent 已注册；source 区分 startup/resume/clear/compact | 当前 run 开始，Session 可恢复 |
| agent/status | 当前驱动 idle/running | point，不结束 run |
| turn/start、turn/end | 一轮工作开始/结束 | turn 区间 |
| tool/call、tool/result | 模型直接工具调用开始/结束 | tool 区间 |
| agent/disposed | 对应 live Agent 已释放 | 当前 run 结束，不表示持久记录被删除 |
| session/disposed | 对应 Session 离开本进程 store | 关闭同一挂载上下文尚未闭合的 run，标记 reason=store_detached；不删除会话 |

插件维护 `WeakMap<Agent, RunContext>` 和 `WeakMap<Session, RunContext>`。session/created 可先建立 pending context；agent/created 采用它。若已有 context 已关闭，则下一次注册创建新 run。不得仅用 Session ID 作为进程内 map 键。

Agent 上下文与 Session 上下文分别投影：前者读取 `agent.session.id/header`，后者读取 `session.id/header`；不依赖 Agent.id 恰好等于 Session.id，也不把 Agent 当作 Session 读取 cwd。

HMR 中途加载时若没有开始事件，第一条事件可建立 partial run，但必须标 `lifecycle_incomplete=true`、`start_observed=false`；不得合成原生 agent/created。一个 Session 对应多个同时未释放 Agent 时不猜归属，报告 `ambiguous_live_agents`，保留会话列表可见性。

### 3.3 引理三：幂等身份必须在第一次发送前确定

新增桥接 v2，保留 v1 读取兼容；本地 bridge 配置文件版本不因新增事件字段自动改变。

```json
{
  "schema": "axivow.deepseek-harness.bridge/v2",
  "event_id": "一次生成并随原信封重试的UUID",
  "event_name": "agent/created",
  "harness_version": "0.2.2-alpha.2",
  "plugin_version": "0.2.0",
  "profile": "web",
  "received_at_ms": 0,
  "event": {"source": "resume"},
  "ctx": {
    "session_id": "原生值",
    "agent_id": "原生值",
    "harness_home": "安装时受控路径",
    "profile": "web",
    "runtime_id": "每次插件加载生成的UUID",
    "run_id": "本次live Agent的UUID",
    "source_seq": 1,
    "lifecycle_incomplete": false
  }
}
```

- event_id、run_id 在入队前生成。helper 失败后的 CLI 回退、观察批次重试必须保留整份原信封。
- source_seq 是同一插件运行实例的单调序号；Harness 原生 SessionEvent.seq 另存 native_seq，二者不得替代 gRPC sequence。
- 原生 seq/time、桥接原始观察时间写入标准化附加字段；无效时间标 coverage，不用接收重试的时间伪造原始发生时间。
- v2 observation.EventID 采用信封 ID；策略记录 ID 对 `(event_id,policy_version,action)` 做确定性哈希。
- 传输失败后 helper 与 CLI 可能先后完成评估。可保留不同策略版本的记录，但 UI 不能把未被插件采用的结果作为执行确认。本次不增加阻断承诺。
- v1 保持可读，缺少稳定 ID/run/源序号的事件标 legacy/unknown，不承诺跨重投去重或精确运行分段。

### 3.4 引理四：已有 wire 字段足以传递 run

本次不新增 Protobuf 字段或 HTTP endpoint：

| 层 | 改动 |
| --- | --- |
| runtime.EventRecord | 追加 `SessionRunID string`，JSON 为 `session_run_id,omitempty` |
| adapter.RuntimeEvent | 追加可选 SessionRunID，避免用 Fields 隐式搬运主关联键 |
| Harness normalize/record | 从 v2 ctx.run_id 提取并保留；source_seq/native_seq/runtime_id 进入附加字段 |
| app.toProtoEvent | 显式 SessionRunID 优先；缺失才走旧产品 fallback |
| app.appendLocalEvent | 保留显式 run，避免离线往返丢失 |
| currentRun fallback | 键改为产品、OS 用户、实例、原生 Session ID；旧事件名触发规则保持，不添加伪 SessionStart |
| Backend | 使用已有 Event.SessionRunID、runtime_events.session_run_id、session_runs |
| REST/前端 | 复用现有 SessionTrace.runs；事件附加字段保持可选 |

### 3.5 引理五：工具 ID 和错误状态必须由实际事件决定

Harness normalize 使用一个局部 `toolID`：tool/call 取 event.callId；tool/result 取 event.message.toolCallId；工具门禁和 AxivowToolOutcome 取 event.call_id。Fields.tool_call_id 与 NativeToolID 必须相同。

Backend 工具配对键为 `(session_run_id,native_tool_id)`。新事件有 run 时精确配对；旧记录缺 run 时保留旧配对方式并标低置信度。只有两端都没有 ID 才允许既有同名回退，不能把不同 ID 的工具闭合。

新版 Harness Trace 必须先按 run 分组，各组独立维护 turn/tool 的打开状态，再合并到一个逻辑 Session 根。不能继续用一个可变的 session/turn 指针承载所有 run。run 分组节点复用现有 `kind=session`，以 Attributes 的 `scope=run`、`session_run_id` 区分，页面标为 Run；逻辑根为 `scope=session`。不新增 wire kind。所有节点 ID 包含 run 身份，工具聚合也不能跨 run。

上述严格配对升级仅作用于 Harness 新版路径；其他产品不借本次修改改变历史配对语义。

DeepSeek tool/result 的 `tool_status=error` 决定 error；已知 interrupted 决定 interrupted。协议只声明事件角色，不能把所有 result 固定标为 ok。其余产品无明确结果字段时继续使用既有 EndStatus。

tools/pre-execute、AxivowToolOutcome 是检查/决策点，不另开第二个工具区间。同名调用并行、不同 Session 重复 callId 都必须分别关联。插件现有规则决策 map 也必须以执行 token 或 `(run_id,call_id)` 分隔，禁止全局裸 callId。

### 3.6 引理六：状态投影必须在事件去重后执行

Backend 按以下顺序在事务中处理：

1. 校验组织与端点绑定，按 `(installation_id,event_id)` 固定顺序插入事件，暂不关联 session_id；冲突事件不再推进 Session/run/策略状态。
2. 收集本次新事件涉及的复合 Session 键，排序后创建或取得会话行，再以同样顺序加行锁，避免并发批次以相反顺序锁定多个 Session。
3. 为新事件关联 Session。对受影响的 Harness Session，根据已存唯一事件重算 run 与摘要；旧产品保持原有生命周期解释，只有去重前置共用。
4. 同 run 内按 source_seq 还原因果次序。跨 run 不以到达次序推断“旧 run 已正常结束”。事件正文后到不回滚已观察的同 run 结束。
5. 提交后才发送 ACK。失败回滚不发送成功 ACK。

run 投影规则：

- agent/created 是开始事实；agent/disposed 是结束事实；同挂载上下文的 session/disposed 是释放兜底事实。
- 结束先到、开始后到时最终仍结束；重复开始不重新打开已结束的同 run。
- 缺开始或结束保持 incomplete 证据；新 run 不替旧 run 伪造结束。
- 同一 Session 的多个 run 独立保留；旧 run 的迟到结束只更新旧 run。

Session 摘要规则：

- started_at 取已收事实的最早时间，last_event_at 取最晚时间，ended_at 使用源结束事实，禁止写入库时的 now() 冒充源结束。
- 只有所有已知 v2 run 都有结束事实，且没有未归属生命周期证据时，才显示 ended。
- 存在未闭合 run 时可保持 active/resumed，但 UI 文案为“未观测到结束”，不得据此证明进程存活；存在冲突或 incomplete 证据时明确标识。
- 正常恢复产生不同 run；多个同时未闭合 run 不按时间猜测 superseded，显示生命周期不完整。
- cwd 仅从已授权、已脱敏且非空的字段补齐；不把空值覆盖已有值。父子 Session 树本次不扩展。
- 本次不新增定时 stale 推导。端点离线显示“端点离线，结束状态未知”；正常 idle 不标 stale。

重算基于该 Session 的生命周期和运行关联字段，不读取消息正文。使用事务行锁和既有 session/run 索引；会话长历史的查询只投影需要的字段，不反序列化全部正文。

### 3.7 引理七：已入库不推出已在当前页面显示

保留现有 API：`GET /api/v1/sessions`、`/sessions/tree`、`/sessions/{id}/trace`、事件详情与 SSE。

- 列表和终端页新增显式刷新，并在页面可见时每 10 秒刷新一次；10 秒是本次会话出现时延的验收阈值，不是运行存活阈值。
- 列表筛选、Backend 树统计和前端旧接口回退统计一致地将 active/resumed 视为未结束；不能只修 SSE 而让恢复会话不计入统计。
- 使用请求完成后再安排下一次的定时方式，禁止请求重叠。隐藏页暂停自动请求；卸载取消请求或忽略旧响应。
- 刷新后保留当前 Session 选择；只有目标已不存在时采用已有选中策略，不强制跳到最新 Session。
- SessionObservability 对 active/resumed 启用 SSE，同时使用一个统一刷新调度器：可见页每 10 秒重新验证 trace，SSE 通知可提前触发并重置周期。不得形成两个并发请求通道。这样即使源时间早于 SSE 游标，迟到事件也会被重查发现。
- Backend SSE 每轮重新读取 Session 状态后判断结束，不继续使用建连时的快照。客户端收到 end 必须关闭该 EventSource，但定时重查保留，以发现之后的恢复。
- 端点元信息不随每次 trace 更新重复加载；请求失败保留上次数据并显示错误，不把失败渲染成零会话。
- 图继续由 Backend profile 驱动；Verified=false 显示“未实机验证”，不隐藏合法会话。
- 过程展示保留脱敏后的用户输入、模型回复、工具参数/结果和缺口提示。默认不展开原始正文，正文仍走现有鉴权详情接口。
- 只有 session/created 或一条 point 时显示“已收到会话事件，尚无可绘制执行过程”；不能显示为“不支持”。

## 4. 奇点与反例

| 反例 | 错误推断 | 正确处理及检测 |
| --- | --- | --- |
| 发现 .dsh，但 enabled=false | 产品已受保护，应有会话 | 显示发现/未开启；不生成假会话 |
| 安装到 web，实际运行 sdk | Harness 不支持会话 | 对照运行 home/profile 与 bundle，不改其他 profile |
| 列表打开后才开始会话 | 没采到事件 | API 有会话则在刷新阈值内出现 |
| 第一条事件是 user/message | 没有 SessionStart 就不能显示 | 建立 Session 和 partial run，标缺开始 |
| Agent 变 idle | 会话结束 | 只记录驱动状态 |
| run A 结束迟于 run B 的开始到达 | B 也结束 | 按 run ID 分别投影 |
| 同一个工具结果重复发送 | 多次工具执行 | 原事件 ID 去重，不新增业务计数 |
| 两个 run 都使用 call-1 | 同一次工具调用 | 按 run+tool ID 配对 |
| 结果 isError=true | profile 写 ok，所以成功 | 实际结果优先，显示 error |
| 时间倒退或原生时间无效 | 耗时取绝对值后正常 | source_seq 保持因果；耗时标未知/异常，不伪造正常数值 |
| 进程被强杀，未发结束 | 自动补正常 SessionEnd | 保留未观测结束，端点离线作为独立证据 |
| 插件 HMR 在会话中途加载 | 补出开始前的聊天历史 | partial run；不读取历史文件补造事实 |
| 旧 v1 插件继续运行 | 拒收全部事件或假装具备 v2 能力 | v1 可读，精度与能力降级可见 |

最小正例：同一实例收到 agent/created、turn/start、tool/call、tool/result、turn/end、agent/disposed，具有一致 Session/run/工具 ID；列表只有一个 Session、一个 run、一个工具区间，结束状态正确。

最小反例：A、B 两个 run 使用相同 Session ID 和 call-1；A 的结果在 B 启动后到达。A 的结果不得闭合 B 的工具，A 的结束不得结束 B。

## 5. 最小实施方案

### 5.1 责任边界与交付顺序

| 阶段 | 责任边界 | 交付 |
| --- | --- | --- |
| 先定位 | 仅 VM/测试环境配置与事件标识 | 记录是采集、上传、存储还是页面问题 |
| 冻结契约 | Harness bridge、通用 EventRecord 可选字段 | v1/v2 兼容、身份与生命周期夹具 |
| 插件与 Go | 原生事件采集、稳定身份、normalize、spool | 新会话事件和 run 正确上传 |
| Backend | 去重、run 投影、Trace 工具关联 | API 中可核对的会话过程 |
| Frontend | 现有列表、终端页和详情 | 刷新、恢复、缺口及消息展示 |
| 验收 | 专用 VM；合成数据 | 原生事件→API→页面的逐层证据 |

共享文件由一个实施者顺序修改。不覆盖现有工作区改动；不自动提交、推送或部署。

### 5.2 接口和存储限制

- 新增 JSON 字段均为附加字段，Protobuf 字段编号不变，现有 REST endpoint 不变。
- 使用现有 session_runs、runtime_events 和 agent_sessions；本次不新增业务表、后台服务或 schema migration。
- 新增 ESM 会话模块时必须同时更新 npm files、Go embed 列表和临时测试包复制清单；缺任何一个都会造成实际安装缺文件。
- 老插件→新 Agent、新插件→老 Agent/Backend 的降级必须可测试。新插件遇到旧 Agent 不接受 v2 时，不静默改发 v1来重复执行同步检查；报告需要匹配版本并保留缺口。
- Backend 先部署可读新事件的支持，再发布 Agent/bundle。关闭安装开关不会自动清除历史会话；卸载只清理自有接入。

### 5.3 验收命题

| 编号 | 条件 | 必须观察到的结果 |
| --- | --- | --- |
| A1 | 已启用、正确 profile、首条有效事件已入库，页面可见 | 一个刷新周期内出现 Session |
| A2 | 同一逻辑事件 helper/CLI 重试 | 唯一业务事件和不变的状态/计数 |
| A3 | 同 Session 恢复 | 两个不同 run，历史 run 结束事实不改变新 run |
| A4 | 同名工具并发、同 callId 跨 run | 区间各自正确闭合，error 不显示 ok |
| A5 | idle 后继续输入 | 同一 run；不是先 ended 再新建 |
| A6 | 结束先到、开始后到或重复投递 | 最终同 run 仍 ended |
| A7 | 开始缺失、强杀或丢观察事件 | 明确缺口，不能显示完整正常过程 |
| A8 | 旧 v1 数据和其他 adapter | 仍能查询，不新增 Claude 专用解释污染 |
| A9 | API 错误、页面隐藏/卸载 | 保留上次数据、无重叠请求、无错误覆盖 |
| A10 | 未授权角色或其他组织访问正文 | 与现有接口相同的拒绝结果 |

### 5.4 明确不做

不修改默认 enabled=false，不自动安装真实 Agent，不导入压缩历史会话，不上传二进制附件，不重写模型请求，不扩大阻断范围，不修复无关 adapter，不为了会话图改写已有用户配置。

## 6. 承认与限度

结构来自仓库现有 Claude/通用运行时管线。本文新增的是 Harness Session/run 语义、稳定事件身份、去重后的状态投影与工具精确配对设计；它们仍需实施与测试。

上游核对基线为 `deepseek-ai/deepseek-harness` 提交 `ce7073d51254c26cd63b22a60835b8f948deb447`：

- [Session 事件签名](https://github.com/deepseek-ai/deepseek-harness/blob/ce7073d51254c26cd63b22a60835b8f948deb447/packages/core/session/src/index.ts)
- [Agent 生命周期签名](https://github.com/deepseek-ai/deepseek-harness/blob/ce7073d51254c26cd63b22a60835b8f948deb447/packages/core/agent/src/runtime-types.ts)
- [原生持久事件字段](https://github.com/deepseek-ai/deepseek-harness/blob/ce7073d51254c26cd63b22a60835b8f948deb447/packages/core/session/src/types.ts)

本次撰写只证明源码中的接线、缺口及设计依赖；未证明当前部署为空的具体根因。此前通过的插件模拟测试不能替代真实 Harness 验证。缺失的历史、进程强杀前尚未交付的事件和无证据的运行表面，不在本方案的保证范围内。

## 7. 实施状态（2026-11-02）

> 2026-12-05 注：下表是 2026-11-02 的代码状态。后续 [E3 报告](../superpowers/reports/2026-11-03-dsh-capability-completion.md) 记录 Linux、Windows、macOS 托管 runner 已完成真实 Harness 安装、bundle 注册、真实会话与卸载；其中规则级验证部分已随提交 `bce2394` 退役，安装、会话与自保护结论仍有效。逐项能力以代码、测试和实机记录为准。

状态：**代码与合成测试完成；下表“未验证”项以 E3 报告为准。**

| 项 | 状态 | 证据 |
| --- | --- | --- |
| bridge/v2 身份与 run | 已实现 | `agent/plugins/deepseek-harness/session.js`、`index.js`；`node --test` 21 项通过 |
| Go 解析 / 工具 ID / 源时间 | 已实现 | `bridge.go`、`event.go`；适配器包测试通过 |
| run 贯穿 spool / gRPC | 已实现 | `RuntimeEvent`/`EventRecord.SessionRunID`、`app/session_runs.go` |
| Backend 先去重再投影 | 已实现 | `runtime_ingest.go`、`lifecycle_deepseekharness.go`；本地测试库通过 |
| Trace run 分组与工具精确配对 | 已实现 | `spans_deepseekharness.go`；单元测试通过 |
| 页面刷新 / SSE | 已实现 | `use-session-refresh.ts`；假时钟测试 6 项通过 |
| A1–A10 验收 | 未验证 | 需要真实 Harness + VM；见 [分层诊断记录](../superpowers/plans/details/2026-11-01-deepseek-session-verification.md) |
| Windows / Linux / macOS | 构建可交叉编译，运行时未实机验证 | 见交付报告 |
