# DeepSeek Harness 会话可观测性：Claude 实施计划

## 0. 一句话命题

修复 DeepSeek Harness 的事件身份、run 关联、生命周期、工具配对和页面刷新，使已成功采集的运行时会话在现有控制台中可核对；不把尚未定位的部署问题写成源码根因。

状态：方案已撰写，全部实施任务未开始。本文任务勾选不代表业务代码已修改。

> 2026-12-05 核对：本计划已于 2026-11-02 完成代码实施（合成测试通过），见[交付记录](details/2026-11-02-deepseek-session-delivery.md)与设计契约 §7；2026-11-03 的 E3 报告记录三平台托管 runner 已完成真实 Harness 安装、会话、自保护门禁与卸载，规则级验证部分已随提交 `bce2394` 退役。上文“全部实施任务未开始”仅描述撰写时状态。

设计契约：[DeepSeek Harness 会话可观测性修复设计](../../architecture/deepseek-harness-session-observability.md)。该设计定义语义；本文定义文件、步骤和验证。若与旧接入契约有差异，实施 Task 1 时同步更新旧契约，不让两份文档保留冲突定义。

## 1. 定义与记号

- 范围：现有 DeepSeek adapter 的运行时会话，包括列表、消息证据、工具 Trace、run 与结束/恢复状态。
- Session 是持久对话，Run 是 live Agent 一次注册到释放；idle/turn/end 都不表示 Run 结束。
- 输入：已开启的目标 profile 产生的原生事件及当前 v1 历史事件。
- 输出：现有 Session/tree/trace API、正确的事件与 run、及时更新的现有页面。
- 不变量：实例隔离、run 隔离、幂等、未观测不冒充正常结束、不改变 Observe/Block 决策。
- 失败条件：插件未加载、配置未开启、传输/认证失败、缺原生标识、事件丢失、协议不兼容。必须按层报告。
- 非目标：历史会话导入、全部 profile 自动安装、模型网关、PTC 专用图、会话 Kill Switch、参数/结果改写。

## 2. 已知与未知

### 2.1 实施前基线

撰写时 HEAD 为 `8110ab9`，但 Harness 接入和多个共享文件有未提交修改。HEAD 不能代表当前审查代码。实施者必须先重新执行 `git status --short` 和目标文件差异检查，保留用户修改。

已有实现：插件 session/created/session/event、Go 事件处理、Backend Harness TraceProfile、通用 Session UI。新增代码不是重新实现整个 adapter。

已确认缺口：

1. v1 观察重试没有源事件幂等身份，run 信息未贯通。
2. currentRun 只识别 Claude/Cline 部分事件，且共享 map 的键不含产品/实例。
3. Backend Session/run 结束只判断 SessionEnd，去重在状态更新之后。
4. tool/result 的嵌套工具 ID 未进入 NativeToolID；实际 error 不决定工具区间状态。
5. 列表不持续刷新；详情不订阅 resumed；SSE 结束判断读取旧状态。

未知：实际部署配置、插件加载、真实原生事件、spool/上传/入库状态。先诊断，不替用户开启安装或读取生产正文。

### 2.2 运行约束

- 阅读根及目标模块 CLAUDE.md；前端实际构建使用 npm/Umi，按当前 package.json 执行。
- 当前没有可用 codegraph 工具，采用 rg 和源码阅读；后续如工具可用再用，不虚构调用记录。
- 所有真实 Harness/Axivow 安装和启动在专用 VM；纯 normalizer、投影、fakeContext/假时钟测试可在开发机运行。
- 配置仍从 YAML 加载；不加入环境变量业务配置，不改默认 enabled=false。
- 不执行全仓自动格式化、不覆盖现有工作区改动、不自动提交或部署。
- 共享文件顺序修改。新实现按职责拆分，通常不超过 500 行；不继续向现有超长文件堆新职责。

## 3. 核心论证

执行顺序固定：

```text
Task 0 分层诊断记录
  → Task 1 契约/夹具
  → Task 2 插件生命周期与源身份
  → Task 3 Go 解析/标准化
  → Task 4 通用 run 透传
  → Task 5 Backend 幂等/状态
  → Task 6 Trace 精确配对
  → Task 7 页面刷新与展示
  → Task 8 合成集成、VM 和交付
```

先确定 Session/run/工具身份，再写状态；先有真实状态，再做展示。每个 Task 先写能暴露相应缺陷的测试，确认旧实现失败，再实施最小修复。只增加验证行为的测试，不测试私有函数名或实现细节。

## 4. 奇点与反例

以下场景必须进入测试，不接受仅有单 Session 顺序成功样例：

- 同 Session 的 run A 已结束，run B 恢复；A 的重复结束在 B 开始后到达。
- 两个 Session 或两个 run 都使用 call-1，且结果逆序返回。
- 重复事件到达时 changed payload 带不同结束时间，既有状态不得被重复 ID 改写。
- plugin 在会话中途加载，缺少开始；进程强杀，缺少结束。
- tool/result 没有顶层 callId，只有 message.toolCallId，且 isError=true。
- 新事件已入库，但 observed_at 早于 SSE 当前游标；页面仍须在刷新阈值内看到。
- 请求 A 晚于请求 B 返回、切换 Session 后旧请求返回、页面隐藏/卸载。
- bundle 的新 ESM 模块在源码存在，但 npm files 或 Go embed 缺文件。
- 旧 v1、无 run 的历史事件、其他 adapter 与新版本混用。

## 5. 最小实施方案

### Task 0：定位“看不到”的层，不改业务代码

**文件：** 新建本计划相邻的 `details/2026-11-01-deepseek-session-verification.md`，实施时写入脱敏记录；不在本任务中写生产配置。

**检查：**

- [ ] 区分用户使用的是 Harness，还是其他 Agent 调用 DeepSeek 模型。
- [ ] 在授权测试环境记录实际配置文件路径及 enabled/home/profile/binary_path 的非秘密值。
- [ ] 核对对应 profile 已选择自有 bundle，实际 Host 加载成功；不只看安装目录。
- [ ] 触发一条合成用户输入和一个无害工具调用，只记录事件名、Session ID、事件 ID、时间与计数。
- [ ] 依次检查 helper、用户 spool、daemon spool glob、上传 ACK、Backend event/Session、tree/trace API、页面。
- [ ] 输出“首个断点＋证据＋尚未验证层”。VM 不可用时该项标未验证；继续合成测试与代码任务，不改到开发机安装。

**完成条件：** 不再将“没有会话列表”“没有聊天内容”“图不完整”当作同一个症状。若部署未开启，明确记录，但不取消已确认源码缺陷的修复。

### Task 1：冻结 v2、生命周期和夹具

**修改：** `docs/architecture/deepseek-harness-adapter-hooks.md`。

**新增夹具：** `agent/internal/adapter/deepseekharness/testdata/sessions/`；名称包括 `created`、`agent_created`、`resumed`、`idle`、`user_message`、`assistant_message`、`tool_call`、`tool_result_error`、`agent_disposed`、`session_disposed`、`v1_legacy`。

- [ ] 使用设计定义的 bridge/v2 附加字段：event_id、runtime_id、run_id、source_seq 和生命周期证据。
- [ ] 固定原生回调签名、run 建立/复用规则、缺开始与缺结束语义。
- [ ] 观察目录增加 agent/created、agent/disposed、agent/status、session/disposed，均为 observe；不扩展同步控制点。
- [ ] 更新 Agent runtime/catalog.go、runtime/dlp.go 与 Backend dlp/policy.go 中必须一致的目录/字段，增加精确集合回归测试。
- [ ] 夹具写明 synthetic 或 vm_capture；只允许合成文本与无害路径。真实捕获需先脱敏。
- [ ] 明确 v1 可读、v2 增强；不修改原生事件名、Protobuf 编号或已有 HTTP endpoint。

**测试：** `TestDeepSeekSessionEventCatalogParity`、`TestBridgeV1Readable`、`TestBridgeV2MetadataValidation`、`TestUnknownNativeFieldsPreserved`。

**完成条件：** 各消费方引用同一契约；没有“之后再决定”的生命周期和配对语义。

### Task 2：插件采集生命周期并保留稳定身份

**新增：** `agent/plugins/deepseek-harness/session.js`、`test/session.test.mjs`。

**修改：** 同目录 `index.js`、`package.json`、`embed.go`、`test/plugin.test.mjs`；adapter 的嵌入文件完整性检查。

- [ ] 从超长 index.js 中提取本次会话投影和身份处理；不重写无关 gate/安装逻辑。
- [ ] 按设计建立 Agent/Session WeakMap；pending、active、closed、partial context 分清。
- [ ] 订阅四项新增原生事件；把 `source`、Session ID、cwd、状态及证据标志投影为有界 JSON。
- [ ] 在第一次入队前生成 event_id；helper、CLI、批量重试均复用原信封，不在投递层重新编码出新 ID。
- [ ] 同一 live Agent 各事件使用同一 run_id；恢复/新注册产生新 run；idle 不更换 run。
- [ ] 分开 Agent/Session 上下文投影，均从真实 Session 取得原生 ID 与 cwd，不依赖 Agent.id 的偶然一致。
- [ ] 保留原生 seq/time；source_seq 进程内单调。上下文缺失时记录缺口，不从进程名或旧会话猜 ID。
- [ ] 规则决策关联改用执行 token 或 run+call ID，防止裸 callId 跨会话覆盖；保留现有资源上限与故障策略。
- [ ] 正常 dispose 时清理 timer/listener，并在现有超时预算内尽力 flush 尾部事件。强杀/网络中断时不承诺尾部交付。
- [ ] package.files、Go embed 和安装完整性检查都加入 session.js；测试临时包也复制全部真实依赖。
- [ ] bundle 版本升级为 0.2.0，原生 Harness 兼容基线保持不变。

**测试：**

- `session creation and agent publication share a run`
- `idle preserves run and resume creates a new run`
- `helper to CLI retry preserves event id`
- `same call id in different runs stays isolated`
- `partial attach does not fabricate native start`
- `dispose flush is bounded and closes only its context`
- `installed package contains every imported module`

**完成条件：** fakeContext 可复现完整正常序列与最小反例；这不是实机验证结论。

### Task 3：Go adapter 解析、事件/工具标识和脱敏

**修改：** `agent/internal/adapter/deepseekharness/{bridge,event,hook}.go` 及对应测试。

- [ ] v1/v2 分支显式解析，v2 校验非空 event_id/run 上下文、有效源序号及标志；兼容缺会话的端点级覆盖事件。
- [ ] v2 normalize 保留信封 EventID、SessionRunID 和原始原生 ID；v1 使用旧规则并标 legacy 精度。
- [ ] NativeSchemaVersion 标明实际 bridge 版本，写 spool、上传及离线往返均不丢失；不得继续把 v2 来源显示成无版本。
- [ ] 单个局部 toolID 统一填入 Fields.tool_call_id 和 NativeToolID；结果必须读取 message.toolCallId。
- [ ] 保留 prompt、output、tool_input、tool_result、tool_status、source、runtime/源序号与缺口标志。未知 JSON 继续经过 DLP 后保留。
- [ ] 源时间有效时保留原始观察时间，接收重试不改变；无效/倒退标 coverage，不能补造正常耗时。
- [ ] 策略事件采用确定性 decision ID；不改变裁决函数、阻断动作或 fail-open 默认。
- [ ] 记录没有 Session ID 的缺口，但不归到其他 Session。
- [ ] 更新 observe 事件列表和字段白名单；不得将生命周期观察注册为可阻断。

**测试：** `TestV2EventIDStableAcrossDeliveries`、`TestNormalizeToolResultNativeID`、`TestV2RunIDPreserved`、`TestLifecycleMetadataScrubbedAndRecorded`、`TestV1LegacyRemainsReadable`、`TestMissingSessionNotGuessed`。

**完成条件：** 同一原信封经过 helper 与 CLI 得到相同业务事件身份，工具结果携带可配对 ID。

### Task 4：run 贯穿 spool、离线保存和 gRPC

**修改：** `agent/internal/adapter/types.go`、`agent/internal/runtime/eventlog.go`、`agent/internal/app/events.go`。

**新增：** `agent/internal/app/session_runs.go` 及测试，将新增职责移出 events.go。

- [ ] RuntimeEvent 和 EventRecord 增加可选 SessionRunID；写入、读取、离线 append、上传全部保留。
- [ ] toProtoEvent 显式 run 优先，绝不被通用 currentRun 覆盖。
- [ ] fallback map 改用产品、OS 用户、实例、Session 复合键；没有显式 run 的旧产品沿用原有开始事件规则。
- [ ] 原生 Seq/source_seq 只在标准化附加字段传递；现有传输 sequence 仍由上传层负责。
- [ ] Agent 重启后从 spool 重放 v2 事件，其 run/event ID 必须与重启前相同。
- [ ] 保持既有字段 JSON 名和 Protobuf 字段编号；不重新生成无变更的协议文件。

**测试：** `TestSessionRunIDSpoolRoundTrip`、`TestExplicitRunWinsOverFallback`、`TestRunFallbackSeparatedByProductUserAndInstance`、`TestLegacyClaudeRunBoundariesUnchanged`。

**完成条件：** 从插件到 Backend 接收的关联键不发生替换、丢失或跨实例混用。

### Task 5：Backend 先去重，再投影生命周期

**新增：** `backend/internal/runtime/lifecycle_deepseekharness.go`、`backend/internal/storage/postgres/runtime_ingest.go` 及对应测试。

**修改：** `backend/internal/storage/postgres/runtime.go`、必要的 Store/app 映射。

- [ ] 提取当前待修改的 IngestEvents/upsertSessionRun 相关职责到聚焦文件，保留对外方法签名。
- [ ] 依设计以稳定顺序先插入唯一事件。重复 ID 不更新 Session/run/策略计数；新事件随后关联 Session。
- [ ] Session 创建/行锁按复合键排序，处理两个并发批次逆序涉及多个 Session 的情况。
- [ ] 实现无副作用的 Harness 生命周期投影函数；输入已有脱敏事件元数据，输出 run 记录及 Session 摘要。
- [ ] 同 run 的 source_seq 决定因果；结束先到或重复开始不能重开该 run；旧 run 的迟到结束不结束新 run。
- [ ] 多个未闭合 run 不自动补 superseded/正常结束；缺口通过 run.reason、事件证据和 Session 展示表达。
- [ ] ended_at 取源结束事实，last_event_at 使用最大值，cwd 只做非空补齐。
- [ ] v1 无 run 记录继续查询；混合数据不推造 v2 开始/结束。其他产品生命周期保持原规则。
- [ ] Session/runs 用既有表与索引更新；不加 migration、不重写历史事件。
- [ ] SessionTree 的未结束统计同时包含 active/resumed，与 API 过滤和前端统计一致。
- [ ] HTTP SSE 每轮重新读 Session，再决定发 end；不继续使用建连快照。迟到事件依赖前端周期性重查保证发现，不把源时间游标当作完整性保证。

**测试：**

- `TestDuplicateLifecycleEventHasNoSideEffects`
- `TestEndBeforeStartRemainsEnded`
- `TestLateOldRunEndDoesNotEndResumedRun`
- `TestMultipleOpenRunsRemainUncertain`
- `TestSessionCreatedFromFirstMessageWithoutStart`
- `TestIngestConcurrentBatchesDoNotDeadlockOrCrossSessions`
- `TestSourceEndTimePreserved`
- `TestSessionStreamReadsLatestEndState`

**完成条件：** 纯投影测试和测试库集成测试均通过，重复、乱序和恢复不破坏现有数据。

### Task 6：Trace 工具精确配对与结果状态

**修改：** `backend/internal/runtime/traceprofile.go`、`spans.go`；新增聚焦 `spans_deepseekharness.go` 和测试。

- [ ] 新版 profile 将 agent/created/disposed 解释为 run 的会话区间；session/created 为 point，防止双开；session/disposed 只兜底同一 run。
- [ ] 对只有旧 v1 事件的 trace 保留 session/created 开始解释；有新版事件时不再重复开。新版 profile 版本与旧版可区分。
- [ ] 工具区间使用 run+NativeToolID；已提供 ID 的结果不得回退闭合其他 ID。
- [ ] Harness v2 先按 run 独立构建，再合并到一个逻辑 Session 根；run 节点复用 kind=session，Attributes 写 scope=run/session_run_id，逻辑根写 scope=session。节点 ID 和工具聚合键包含 run，不借本次修改其他产品语义。
- [ ] 只在两端都缺 ID 的历史记录保留原同名回退，并保留低置信度。
- [ ] Harness tool_status=error/interrupted 决定最终状态；字段缺失才使用旧 profile 的默认。
- [ ] turn 编号在 run 内解释，不把多个 run 的 turn=1 合并；step 与 pre-execute 为 point。
- [ ] 未配对开始/结束显示 incomplete 或孤立证据；不补造成功工具区间。
- [ ] 保持 Claude、Codex 等既有 Profile 测试结果。

**测试：** `TestHarnessToolResultPairsByRunAndNativeID`、`TestKnownDifferentIDsNeverPairByName`、`TestHarnessErrorResultIsNotOK`、`TestHarnessResumeTurnNumbersStaySeparate`、`TestHarnessV1AndV2ProfilesDoNotDuplicateIntervals`。

**完成条件：** 反例中的 A/B run 和 call-1 不串线，失败不显示成功，无重复工具区间。

### Task 7：页面刷新、恢复、消息和缺口展示

**新增：** `frontend/src/pages/runtime/sessions/use-session-refresh.ts` 与假时钟测试。

**修改：** 会话列表、终端会话页、SessionObservability、必要的 SessionTrace 组件与现有 API wrapper。

- [ ] 列表/终端页复用一个刷新调度器：立即读取、显式刷新、页面可见时每 10 秒重新读取；请求完成后再排下次。
- [ ] 详情对 active/resumed 开 SSE；SSE 事件通过同一调度器提前刷新并重置周期，不并发发第二个 trace 请求。
- [ ] ended、SSE 不可用、迟到事件仍由可见页周期重查发现；收到 end 总是关闭 EventSource。
- [ ] 隐藏页暂停自动工作，恢复可见立即刷新；卸载中止请求或用 generation token 丢弃旧响应。
- [ ] 切换 Session 后旧响应不得覆盖新 Session，失败保留最后成功数据。
- [ ] 元信息单独加载；不随每条 SSE 重复请求全部端点。
- [ ] 当前选中 Session 在刷新后仍存在则保持，不跳到最新记录。
- [ ] Backend 树结果和旧 list 接口回退的 active/resumed 统计一致；run 分组节点按 scope=run 显示 Run，不与持久 Session 混淆。
- [ ] 覆盖 empty、partial、legacy、unverified、离线结束未知等文案；active/resumed 对无存活证据者显示“未观测到结束”。
- [ ] 输入、回复、参数和结果使用脱敏字段；原始正文继续按需请求并使用现有权限。
- [ ] 不添加产品白名单、不按 Verified=false 隐藏数据，不新增专属页面。

**测试：** 假时钟验证首次出现、active/resumed/ended 恢复、请求串行、隐藏/卸载、旧响应丢弃、选中保持、SSE 游标之外迟到数据被周期重查发现；图夹具覆盖 DeepSeek 用户/模型消息和 incomplete 工具。

**完成条件：** API 已有新会话时，页面可见且请求成功的条件下，一个刷新周期内出现；网络错误不能被显示成空结果。

### Task 8：合成集成、VM 和交付

**新增：** `test/integration/deepseekharness/session_observability_test.go`；Task 0 验证记录。

- [ ] fake plugin → helper → spool → gRPC → 测试 Backend 跑合成正常序列，核对树、runs、trace 和事件标识。
- [ ] 注入回退、重复、逆序、缺开始、缺结束、并发同名工具、同 Session 恢复和旧 v1 数据。
- [ ] 验证一次用户输入/回复和一次失败工具在 API、图和详情上的对应内容；秘密夹具在 spool、API 普通投影和日志中不存在。
- [ ] 验证无敏感正文权限及跨组织访问仍被现有权限拒绝。
- [ ] 专用 VM 先跑实际使用的 profile，再覆盖 Web、headless、ACP、TS/Python SDK、Desktop 的独立路径；不以 Web 通过宣称其他表面通过。
- [ ] VM 正常退出检查 dispose 尾部交付；强杀记录缺口，不能补正常结束。宿主未等待 dispose 时该表面结束能力保持未验证/不完整。
- [ ] 发布次序为 Backend → Agent/bundle → Frontend；先 Observe。测试通过后也不自动发布 Block 策略。
- [ ] 回滚仅恢复对应程序/自有 bundle，不删除已入库 v2 记录或回滚用户整个 profile；旧 Backend 对新事件的能力降低要明确记录。
- [ ] 更新设计证据状态与相关模块文档；未实测的格子继续 unknown。

**完成条件：** 设计 A1–A10 逐项给出证据或未完成原因。代码完成、合成测试通过、VM 通过是三个独立状态。

### 5.1 验证命令

本轮是文档撰写；以下是实施者需要运行的命令，不是本轮已运行记录。

```text
go test ./agent/internal/adapter/deepseekharness -count=1
go test ./agent/internal/runtime ./agent/internal/app ./agent/internal/integration ./agent/internal/helper -count=1
go test ./backend/internal/runtime ./backend/internal/transport/http -count=1
go test ./backend/internal/storage/postgres -run 'Session|Run|Runtime|Ingest' -count=1
go test ./test/integration/deepseekharness/... -count=1
node --test agent/plugins/deepseek-harness/test/plugin.test.mjs agent/plugins/deepseek-harness/test/session.test.mjs
go test ./...
go vet ./...
go build ./agent/cmd/axivow-agent
go build ./backend/cmd/axivow-backend
```

数据库测试按模块约定使用测试库，不能连生产库。纯 Go reducer 和假上下文测试可本机执行，真实 Agent 启动必须在 VM。前端在 frontend 目录运行：

```text
npm run test
npm run lint
npm run build
npx antd lint ./src
```

若涉及新 antd 组件用法，先执行项目规定的 `npx antd info <Component>`。没有 Go 或 VM 时分别报告，不以源码检查代替测试，不在开发机安装真实 Agent。

### 5.2 完成报告格式

实施者交付：修改文件、v1/v2 兼容结果、实际运行的检查、合成证据、VM 表面矩阵、A1–A10 状态、未解决项。不得只报“支持 DeepSeek 会话”。

## 6. 承认与限度

本计划复用现有 Claude 建立的 Settings/Mods→spool→gRPC→Session/Trace→页面结构。Harness 原生事件来自 Cordis/Session/Agent；本文没有重新发明这些机制。

当前“列表为空”的实际根因尚未证明。方案中的代码缺陷有源码依据，修复效果仍需按测试证明。进程强杀前未交付的事件、插件加载前历史和未核对版本的字段，不能通过本次修复恢复。
