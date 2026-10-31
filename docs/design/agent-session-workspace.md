# Agent 会话工作台设计与开发方案

> 状态：方案 v1.1（评审后修订，未实施）。目标读者：前端、Backend、Agent adapter 负责人。
> 关联规范：[交互与数据契约](./interaction-and-data-contracts.md) FLOW-06 / FLOW-06a / FLOW-06b，NAV-01a。
> 修订记录见附录 B。

## 0. 结论摘要

1. **交互形态**：把 `/runtime/sessions` 从"一张扁平表"改造成**终端视角的三栏工作台**——左侧「终端 → Agent 实例 → 会话」树，中间会话工作区（执行图 / 瀑布 / 时间线 / 事件 / 策略 / 覆盖），右侧节点详情抽屉。全局"全部会话"仍是树的首项，满足 FLOW-06a"不强制先展开某台电脑"。
2. **图的正确性靠契约，不靠前端约定**：React Flow 的节点类型固定为 7 种结构类型（session / turn / tool / subagent / policy / point event / unknown），**每种 Hook 事件只是节点数据，不是节点类型**。主图节点集合由后端 `BuildSpans` + **按产品声明的 Trace Profile** 决定；Profile 外的事件只进入独立的"未归入执行链"泳道，不参与主图拓扑，Profile 支持但本机未观察到的事件显示为覆盖缺口而不是假节点。
3. **执行链路可观测 = 图 + 瀑布 + 覆盖三层**，不是单一 DAG。图回答因果结构，瀑布回答时间与耗时，覆盖回答"什么看不到"。三者共享同一份 Span/Event 数据。
4. **必须先补的契约与安全缺口**：`tool_use_id/prompt_id/agent_id/duration_ms` 未采集导致并发同名工具配对错误；`trace_id/span_id` 是空契约；Session 元数据不落库；OpenAPI 的 Span 与实现已经分叉；**`normalized_fields` 里包含 prompt/tool_input/tool_response，且 `/trace` 不做敏感权限投影**。这些不补，图只是"看起来对"，正文字段还会越权暴露。
5. **分五阶段交付**：契约冻结与数据补齐（拆 0a/0b）→ 终端工作台骨架 → React Flow 执行图 → 可观测性面板 → 实时与打磨。

---

## 1. 目标与范围

### 1.1 目标

- 以**终端**为第一视角浏览 Agent 会话，并能在同一页面内下钻到 Agent 实例和具体 Session。
- 单次会话内提供**有边界的执行链路可观测**：生命周期、轮次、工具/MCP 调用、子 Agent、策略决定、字段覆盖与数据缺口。
- 用 **React Flow** 呈现执行链路，且图的节点集合与当前 Agent 实际具备的 Hook 能力严格一致。

### 1.2 非目标（本方案不做）

- 不新增独立"终端"领域实体；终端仍是 `Endpoint`。
- 不做 Gateway 请求链路可视化。
- 不做跨会话/跨端点的全局因果图（证据不足，且违背"不推断因果"原则）。
- 不在本方案内实现 Mods 实机验证；Mods 事件先以实验性 Profile 接入。
- **不承诺"完整可观测"**：Hook 只能看到 Agent 暴露的生命周期与工具事件，看不到模型请求正文、文件内容、网络流量；这些分别由 OS Probe 与 Gateway 负责。界面必须按覆盖矩阵如实表达边界（见 §6.5、§7）。

---

## 2. 现状事实（已核对代码）

| 项目 | 现状 | 证据 |
| --- | --- | --- |
| 前端形态 | 单包 Umi Max + Ant Design Pro（antd 6 / React 19 / ProComponents 3），无多包 workspace | `frontend/package.json`、`docs/frontend/README.md` |
| 图可视化 | 无 `@xyflow/react`、dagre、elkjs、G6 等任何图库 | `frontend/package.json` |
| 会话列表 | ProTable 扁平列表，`listSessions()` 不传任何筛选参数 | `frontend/src/pages/runtime/sessions/index.tsx` |
| 会话详情 | 会话卡 + 事件 Timeline + 策略表；**完全不渲染 spans** | `frontend/src/pages/runtime/session-detail/index.tsx` |
| 后端 Trace | 已返回 `session/runs/spans/events/policy_decisions` | `backend/internal/transport/http/runtime.go:65` |
| Span 派生 | 已按同 Session 事件配对生成 session/turn/tool/subagent/policy span，未闭合标 `incomplete` | `backend/internal/runtime/spans.go` |
| Hook 事件面 | Claude Code adapter 注册 **33 个** Hook 事件 | `agent/internal/adapter/claudecode/settings.go:24` |
| Span 识别面 | `BuildSpans` 只识别 **10 个**事件名 | `backend/internal/runtime/spans.go:44-56` |
| Tool 配对 | 依据 `tool_name` + **同名** LIFO；未采集 `tool_use_id` | `spans.go:264-273`、`hook.go:30-39` |
| trace/span 字段 | Proto/Schema 有，Agent 不赋值，DB 无列 | `agent/internal/app/events.go:142-158` |
| 事件版本字段 | `product_version` 在 Hook 事件中从不设置，`adapter_version` 为常量 | `hook.go:94-124`、`app/events.go:142-158` |
| Session 元数据 | `cwd/transcript_path/parent_session_id` 列存在但 Ingest 从不写入；`session_runs.reason/parent_run_id` 也不写 | `storage/postgres/runtime.go:92-190` |
| Agent 实例 ID | `sessions.agent_instance_id` 是 adapter 实例 ID（`claude-<hash(home|binary)>`），与 `agent_installations.installation_id`（Axivow Agent 安装）是两套 ID 空间，不能直接 join | `claudecode/capabilities.go:41-53`、`migrations/00001:133-143` |
| 策略决定重复 | `AxivowPolicyDecision` 既写入 `runtime_events`，又解析进 `policy_decisions`，时间线上出现两次语义 | `hook.go:141-163`、`storage/postgres/runtime.go:119-147` |
| 敏感正文 | `/trace` 只校验 `runtime:read`；`normalized_fields` 含 `prompt/tool_input/tool_response/cwd`，`native_payload` 也原样返回 | `hook.go:217-233`、`http/runtime.go:28-72`、`storage/postgres/runtime.go:290` |
| OpenAPI 契约 | `Span` 声明的字段与实现不符；`Session` 缺 `last_event_at`；`SessionTrace` 缺 `runs` | `api/openapi/axivow.yaml:2261-2374` |
| 实时更新 | 详情页 mount 时 GET 一次，无 SSE/轮询 | `session-detail/index.tsx:32-45` |
| 工作区状态 | 存在 20+ 未提交改动（含 `api/proto`、`api/openapi`、`api/gen`），且 overview 页有 `tsc` 错误 | `git status` |

> 关于 `sequence`：它是**每 installation** 单调递增的 ACK 游标，不是每会话序号。按会话判断"序列缺口"会系统性误报，缺口信号应使用 `AxivowCoverageGap` 事件与 `received_at`。

---

## 3. 设计原则

1. **图是派生视图，不是真相源。** 唯一真相是事件流；Span 是后端按声明规则派生的；前端只做布局和渲染，不推断因果。
2. **结构稳定、语义数据化。** React Flow 的 `nodeTypes` 是固定的 7 种；Hook 身份、图标、颜色、能力状态都是节点 `data`。
3. **能力决定节点。** 节点能否存在，由该会话**摄入时固化**的 Trace Profile 与端点能力上报共同决定，而不是按当前请求重新猜测。
4. **缺失必须显式。** 未观测、未采集、不支持、权限不足是四种不同状态，都必须在图上或覆盖面板中可见，不能用"空白"或"0"代替。
5. **终端是上下文，会话是主体。** 树用于定位和切换，不占用会话工作区的主要空间；URL 承载全部选中状态，可深链、可分享。

---

## 4. 核心约束：节点与 Hook 的一致性契约

这是本方案的关键设计。用户提出的"React Flow 节点一定要跟当前 Agent 的 hook 对得上"，在实现上拆成四层约束。

### 4.1 Trace Profile（新增，后端持有）

在 `backend/internal/runtime` 新增按产品声明的执行链路画像：

```go
type TraceProfile struct {
    ID             string   // claude-code/hooks/v1
    AgentProduct   string   // claude-code
    EventFamily    string   // hook | mods；同一产品的两套命名靠它区分
    AdapterVersion string   // 仅作记录与展示，不用于请求时选择
    Verified       bool     // Mods 等未实机验证的画像为 false
    Events         []ProfileEvent
}

type ProfileEvent struct {
    NativeEventName string   // PreToolUse
    Role            string   // start | end | point | decision
    PairWith        string   // 对应 start 时声明结束事件
    SpanKind        string   // session | turn | tool | subagent | policy
    Blockable       bool
}
```

- `BuildSpans(profile, events, decisions, sessionStatus)` 改为消费 Profile，**不再在通用包内硬编码 Claude 事件名**（当前 `spans.go` 直接写死 `PreToolUse` 等，属于通用领域包泄漏产品细节）。
- **Profile 在首个事件摄入时固化**：把 `profile_id`、`adapter_version`、`native_schema_version` 写入 session/run；后续 `/trace` 使用固化值，不按"当前安装版本"重选。这样会话中途升级 adapter 不会换掉已发生的图。
- Mods 与 Go Hook 共用 `agent_product=claude-code` 和同一 `surface`，但事件族不同（`turn.start` vs `UserPromptSubmit`）。Profile 用 `EventFamily` 区分，一个会话可以同时挂载两个 Profile 实例。
- 无 Profile 的产品（如 Codex 只做只读发现）→ 不生成任何 Span，图区显示"该产品暂无可观测执行链路"，而不是一棵空树。
- Profile 随 `SessionTrace` 响应返回（约几 KB），前端据此渲染图例、判断点事件归属，不维护第二份事件表。

### 4.2 节点类型（前端固定 7 种）

| kind | 来源 | 视觉 | 说明 |
| --- | --- | --- | --- |
| `session` | Span kind=session | 大卡片，左侧粗边 | 生命周期根节点 |
| `turn` | Span kind=turn | 中卡片 | UserPromptSubmit → Stop |
| `tool` | Span kind=tool | 小卡片 + 工具名 | PreToolUse → PostToolUse |
| `subagent` | Span kind=subagent | 小卡片，紫色 | SubagentStart → SubagentStop |
| `policy` | Span kind=policy | 徽标节点，红色系 | 策略决定，零长度 |
| `event` | Profile role=point | 小圆点/胶囊 | Notification、PreCompact、PermissionRequest 等 |
| `unknown` | 不在 Profile 中的事件 | 虚线灰框 | 原始事件名 + "未识别" |

`nodeTypes` 必须是模块级常量（或 `useMemo`），不得在渲染函数内重建——这是 React Flow 的硬性要求，否则每次渲染都会重挂节点。前端遇到未知 `span.kind` 也渲染 `unknown`，不崩溃、不静默丢弃。

### 4.3 事件 → 节点的映射规则

| 事件情形 | 图上的表现 |
| --- | --- |
| Profile 中 role=start/end，且两端都观测到 | 区间节点，状态 ok/error，边来自 `parent_span_id` |
| 只观测到 start | 区间节点，状态取决于会话是否仍在进行：`running` 或 `incomplete` |
| Profile 中 role=point | 点事件节点，挂在**当时开放的最近 Span**下，边为虚线并标注"按时间归属" |
| 不在 Profile 中 | `unknown` 节点，进入**独立的"未归入执行链"泳道**，默认不参与主图拓扑；用户可显式叠加 |
| Profile 支持但本机能力=unsupported | 不生成节点；覆盖面板显示"该事件在本机未启用/不支持" |
| 能力=supported 但本会话未观测到 | 不生成"幽灵节点"；只在覆盖面板提示"未观测到（可能未触发）" |
| 策略决定（`policy_decisions`） | `policy` 节点，父边指向触发事件的 Span（`target_event_id`） |
| `AxivowPolicyDecision` 原始事件 | **不作为事件节点重复渲染**；由对应 `policy` 节点代表，时间线中折叠显示 |
| OS Probe / CoverageGap 事件 | 不进入会话主图；进入覆盖面板或"其他证据"区 |

#### 4.3.1 关联三把钥匙（官方 Hook 字段，当前未采集）

Claude Code Hooks 官方文档提供了比现有实现更可靠的关联字段，但 adapter 目前只解析 8 个字段（`hook.go:30-39`），完全丢弃了它们：

| 字段 | 作用 | 当前状态 |
| --- | --- | --- |
| `prompt_id` | 一次用户 prompt 的 UUID，贯穿该轮所有事件 | 未采集 |
| `tool_use_id` | PreToolUse / PostToolUse / PostToolUseFailure / PermissionDenied 之间配对同一次调用 | 未采集（Proto 有 `native_tool_id`） |
| `agent_id` + `agent_type` | 子代理身份；`SubagentStart/Stop` 精确配对 | 未采集（`hook.go:240` 误用 transcript_path 填 `NativeAgentID`） |
| `duration_ms` | PostToolUse / PostToolUseFailure 自带耗时（不含权限提示与 PreToolUse Hook 时间） | 未采集 |
| `SessionStart.source` | `startup/resume/clear/compact/fork`，天然是 Run 边界与原因 | 未采集 |
| `PostToolBatch.tool_calls[]` | 一批并行工具调用的原子视图 | 未采集 |

**结论**：先补这六个字段，图才有可靠的父子关系。在此之前，现有 `tool_name + 同名 LIFO` 配对必须在 UI 上标注"配对基于工具名，可能不精确"。

> 这些字段以目标 Claude Code 版本为准。Phase 0 必须在真实安装版本上实测确认字段存在，不能只依据文档；`native_schema_version` 目前从未赋值，需要一并采集。

#### 4.3.2 节点状态机（不能把"没看到"当成"成功"）

官方文档明确列出多种 Hook 不触发的情况：用户中断不触发 `Stop`（只触发 `StopFailure` 的是 API 错误）；校验失败、未知工具、权限拒绝不触发 `PostToolUseFailure`；取消运行中的工具也不触发；`EndConversation` 同时跳过 Pre/PostToolUse。因此节点状态必须是：

`pending → running → (succeeded | failed | interrupted | incomplete | unknown)`

- 只有收到配对的结束事件才是 `succeeded/failed`。
- 只有 start、没有 end，且会话已结束 → `incomplete`。
- start 之后会话仍在进行 → `running`（不能显示为成功）。
- 事件在同一位置本应存在但完全没观测到 → `not-observed`，只出现在覆盖面板。
- `unknown` 用于事件版本/画像不匹配或 adapter 无法判定。

**实现落点**：`Span.Status` 目前只有 `ok/error/incomplete`，且 `BuildSpans` 不知道会话状态。Phase 0 需要给它增加会话状态入参，并补充 `running`；`not-observed` 不进 Span，属于覆盖面板数据。

### 4.4 版本演进与降级

- `product_version` 当前在 Hook 事件中为空，无法按版本选 Profile。方案改为**摄入时固化 `profile_id`**；版本字段只用于展示与诊断。
- 会话中途 adapter 升级：保留固化 Profile，图顶部提示"该会话期间 adapter 版本发生变化"，已知事件继续渲染，新事件若无法匹配则降级为 `unknown`。
- 只记录非敏感的结构化字段，不放 prompt/tool_input 原文。

### 4.5 一致性测试（防止图"跑偏"）

- **共同基准不能跨模块 import**：`managedEvents` 在 `agent/internal`，Profile 在 `backend/internal`，根 CLAUDE.md 禁止互相导入。改为在 `api/events/v1/` 新增版本化事件目录（`event-catalog.json`），由 adapter 维护、Agent 与 Backend 各自消费；CI 校验两侧与目录的差集为空。
- 后端：Profile 单元测试断言每个 `ProfileEvent` 都能被 `BuildSpans` 正确消费；未知事件不生成 Span。
- 前端：`buildTraceGraph()` 纯函数快照测试，输入固定 Span/Event fixture，输出固定 nodes/edges；Profile 变更时快照必须显式更新。
- 集成：用真实会话 fixture 校验"主图节点数 + 泳道节点数 = 已识别事件派生数 + 点事件数 + unknown 数"，不允许出现无来源节点。

---

## 5. 信息架构与页面布局

### 5.1 路由

| 路由 | 页面 | 说明 |
| --- | --- | --- |
| `/runtime/sessions` | 队列视图（树 + 列表） | 默认选中"全部会话"或首个有会话的终端 |
| `/runtime/sessions/:id` | 会话工作台 | 树保持展开，中间切换为会话内容 |
| 查询参数 | `endpoint`、`user`、`instance`、`product`、`run`、`view`、`node`、`expand` | 全部状态可深链 |

### 5.2 布局与宽度预算

```text
┌──────────────────────────────────────────────────────────────────────────────┐
│ 运行时安全 / Agent 会话            [全部会话 ▾] [时间 ▾] [状态 ▾]  刷新 自动 │
├───────────────────┬──────────────────────────────────────────────────────────┤
│ 终端               │ 会话标题 / 终端 / Agent 实例 / 用户 / 工作区 / 状态      │
│ ┌───────────────┐ │ 采集覆盖条：生命周期 工具 模型 系统证据 策略 数据健康    │
│ │ 全部会话  1,284│ ├──────────────────────────────────────────────────────────┤
│ │ ● macbook-kye │ │ [执行图] [瀑布] [时间线] [事件] [策略] [覆盖]            │
│ │   kye  ●在线  │ │ ┌──────────────────────────────────────────────────────┐ │
│ │     Claude    │ │ │ Run 切换  筛选  搜索  ⤢适应  ▦小地图  ⊞聚合开关     │ │
│ │       ● a1b2  │ │ │                                                      │ │
│ │   ○ win-dev   │ │ │        React Flow 画布                               │ │
│ └───────────────┘ │ └──────────────────────────────────────────────────────┘ │
└───────────────────┴──────────────────────────────────────────────────────────┘
```

ProLayout 的 side 布局默认侧栏约 208px，内容区 padding 约 48px。扣除左树 288px 后，画布可用宽度约为：

| 视口宽度 | 画布宽度 | 策略 |
| --- | --- | --- |
| 1920 | 约 1376px | 树常驻 + 右侧固定 Inspector（360px） |
| 1440 | 约 896px | 树常驻 + Drawer 覆盖 |
| 1280 | 约 736px | 树默认折叠为图标栏 + Drawer |
| 1024 | 约 480px | 树改为抽屉入口，画布全宽 |

- 右详情在 ≥1536px 用固定 Inspector（可推挤画布），<1536px 用 Drawer 覆盖；Drawer 打开时显示"暂时隐藏画布"提示，避免误以为画布消失。
- **最小支持宽度 1280**；1024 仅提供降级浏览（列表 + 详情），不承诺图编辑体验。

### 5.3 树的层级与计数

```text
全部会话                       1,284
终端 · macbook-kye   ●在线       37
  └ 用户 · kye                    37
      └ Claude Code 2.1.3 (cli)   12   ← 3 进行中
          ├ 会话 a1b2… 12:04  ●active  6 事件
          └ 会话 c3d4… 11:20  ○ended
      └ Codex 0.9 (cli)            2
终端 · win-dev       ○离线         0
```

- 层级固定为：全部会话 → 终端 → OS 用户 → Agent 产品/实例 → 会话。多用户机器必须显示用户名，否则两个用户的 Claude 会显示成同名实例。
- **Agent 实例 = adapter 实例 ID**（`claude-<hash>`），产品版本来自端点最近一次能力快照（`hook:*` 能力项带 `product_version/adapter_version/surface`）。不要把它和 `agent_installations`（Axivow Agent 安装）混为一谈，二者不能 join。
- 子会话（`parent_session_id`）缩进挂在父会话下；该字段本期不采集，一律平铺并标"未关联父会话"。
- 每个实例默认加载最近 20 个会话 + 全量计数；"查看全部"跳转到带筛选的列表页，不在树里无限展开。
- 每层显示计数与"进行中"数量；`0` 与"未关联/未知"分开显示。

---

## 6. 交互设计

### 6.1 会话队列视图

- 树选中"全部会话"时，中栏为会话表：会话、终端、Agent 产品/实例、OS 用户、工作区、状态、开始/最近活动、事件数、风险数、采集覆盖。
- 选中某个终端/用户/实例时，列表自动带上 `endpoint_id`/`os_user_id`/`agent_instance_id` 筛选，面包屑同步更新。
- 从终端详情页进入时携带筛选并保留返回位置。
- 列表默认按 `last_event_at` 倒序，而不是 id；排序、筛选、搜索都写入 URL。

### 6.2 会话工作台

页签分工：

| 页签 | 回答的问题 | 主要内容 |
| --- | --- | --- |
| 执行图 | 发生了什么、谁包含谁 | React Flow DAG + 图例 + Run 分隔 |
| 瀑布 | 何时发生、耗时多少、是否重叠 | 按 Span 层级缩进的甘特条，横轴时间 |
| 时间线 | 原始事件顺序 | 事件流，标注覆盖缺口与迟到事件 |
| 事件 | 可查询的事件表 | 表格 + 字段覆盖 + 原始载荷（权限） |
| 策略 | 哪些决定、是否执行 | 决策表，区分 detected/would_/denied/redacted |
| 覆盖 | 什么看不到、为什么 | 能力 × 实际证据矩阵（会话范围） |

**执行图双档，但默认必须是展开态**（FLOW-06 要求工具执行前/后、策略决定、执行结果作为不同节点可审计）：

- **展开模式（默认）**：逐次调用一个节点，策略节点永远单独存在并指向具体 Span。
- **聚合模式（显式开关）**：同一 turn 下重复且**无策略决定、状态为 ok** 的工具调用合并为 `tool:Bash × 12`。聚合节点使用稳定 id `agg:<turn_span_id>:<tool_name>`，`data.members` 保留被合并的 span/event id；展开状态写入 URL（`expand=`），深链可还原。
- 含 deny/redact/would_* 决策、状态非 ok、或属于不同子 Agent 的节点**永不聚合**。
- 可见节点超过 300 个时提示"建议启用聚合或切换时间线"，但不自动改变视图。

**默认页签**：默认"执行图"。仅在 URL 没有 `view` 参数且 localStorage 无记录时计算一次并写回；**不随节点数动态翻转**，避免同一链接两次打开看到不同视图。大会话由顶部提示引导切换，而不是替用户决定。

### 6.3 图交互

- **缩放/平移**：滚轮缩放、拖拽平移、`fitView`、MiniMap 可选。
- **层级展开**：turn 默认展开前 8 个子节点，其余折叠为 `+N`；只影响渲染，不改变数据。
- **悬停**：高亮祖先路径，其余节点降透明度；tooltip 显示事件名、状态、耗时、能力状态。
- **点击**：选中节点 + 打开右侧详情；再次点击取消。
- **双击**：聚焦该子树（fitView 到子树边界）。
- **搜索**：按工具名/事件名过滤，命中高亮并在画布内跳转。
- **Run 切换**：默认最新 Run；切"全部 Run"时以横向色带分隔。
- **迟到事件**：收到 `observed_at` 早于当前水位的事件时，插入后做一次局部重排，并显示"已插入迟到事件"提示；不承诺"位置永不变"。
- **实时**：会话 `active` 时使用增量接口（先 ETag/delta，后 SSE），新事件合并到当前开放 turn。

### 6.4 节点详情抽屉

分区显示：

1. **概览**：事件名、kind、状态、开始/结束/耗时、能力状态（supported/unsupported/unknown）、来源（observed-pair / derived-containment / sequence-only）。
2. **输入/输出**：由**后端按权限投影后**的 `normalized_fields`；无 `runtime:read_sensitive` 时，`prompt/tool_input/tool_response` 根本不在响应里，前端显示权限提示。
3. **策略**：关联 decision（动作、规则、控制点、执行状态）。
4. **字段覆盖**：`field_coverage` 逐字段状态与原因。
5. **原始事件**：`native_payload`（仅敏感权限）。

> `normalized_fields` 目前并不"安全"：`hook.go:217-233` 明确把 prompt、tool_input、tool_response 放进去。前端不能假设这些字段已被裁剪；权限投影必须在后端完成。

> 查看敏感正文是否写入审计日志需要在 Phase 0 确认。如果写，界面文案应说明"该查看已记录"；如果不写，这是需要单独修复的安全缺口，不能仅靠提示语掩盖。

### 6.5 状态与空态（必须区分）

| 场景 | 展示 |
| --- | --- |
| 首次加载 | 骨架屏 |
| 会话无事件 | "尚未收到该会话的运行时事件；空列表不代表安全通过" |
| 产品无执行链路能力 | "该 Agent 产品当前只做资产发现，未接入运行时事件"（Codex 等） |
| 能力不支持某事件 | 覆盖面板显示 unsupported + 原因，图上不出现该类节点 |
| 事件版本与画像不匹配 | 顶部横幅 + unknown 节点 |
| 无敏感权限 | 节点详情显示权限说明，不显示空 JSON |
| 局部失败 | 该面板错误态，不影响其他面板 |
| 采集缺口 | 依据 `AxivowCoverageGap` 与 `received_at` 显示"采集缺口/上报异常"，不用 `sequence` 判断 |
| 迟到事件 | 时间线/瀑布显示"迟到插入"，并标注观测时间与接收时间差异 |
| 事件已过保留期 | 显示"已过期，仅保留摘要"（FLOW-06a 要求独立展示） |
| 深链无权限 | 显示无权访问页，不跳转到其他会话顶替 |

---

## 7. 视觉规范

沿用现有控制台语言，不另起一套设计系统：

- **主题**：保持 `navTheme: light`、主色 `#0e7c7b`、字体 AlibabaSans；不引入暗色主题（后续单独评估）。
- **画布**：`#F7F8FA` 背景 + 极浅点阵网格（`#E8EAED`），避免纯白刺眼。
- **语义色必须从 antd token 派生**，不硬编码十六进制（现有 `colorWeak` 配置下硬编码色不会跟随）。新建 `frontend/src/components/SessionTrace/tokens.ts`（新建目录，不是"补充"），用 `theme.useToken()` 取基础色，再按语义映射：

| 语义 | 建议来源 | 用途 |
| --- | --- | --- |
| session | `colorPrimary` | 生命周期 |
| turn | `colorInfo` | 轮次 |
| tool | `colorWarning` | 工具调用 |
| subagent | `colorPurple`（antd 预设） | 子 Agent |
| policy-detected | `colorWarning` | 检测 |
| policy-blocked | `colorError` | 实际阻断 |
| policy-would | `colorWarning` + 虚线 | 预计阻断 |
| incomplete | `colorTextTertiary` + 虚线边框 | 未闭合 |
| unknown | `colorBorder` + 虚线 | 未识别 |

- **与资产色区分**：`components/AIInventory/model.ts:34-42` 的 `typeColors` 是"资产类型"语义（skill/mcp/plugin…），只用于产品图标和资产徽章；执行链路的节点色是另一套语义，不能混用。图例必须同时有颜色和图标/文字，避免两套紫色被误解为同一含义。
- **节点卡片**：宽 180–220px，左侧 3px 语义色条，标题 12px/600，副标题 11px/常规，状态用"图标 + 文字"，不单靠颜色。
- **边**：默认 1px 实线 + 箭头；`derived-containment` 用 1px 虚线；`sequence-only` 用点线；选中路径加粗至 2px。
- **动效**：新节点 200ms 淡入；运行中节点使用呼吸边框；`prefers-reduced-motion` 下全部改为静态。
- **无障碍**：节点可 Tab 聚焦、Enter 打开详情、方向键在树中移动；对比度 ≥ 4.5:1；图标按钮必须有 `aria-label`。
- **i18n**：项目有 8 个 locale，但现有 runtime 页面文案基本是硬编码中文。本期只承诺 zh-CN 与 en-US；其余语言随现有页面统一治理，不把 100+ 条新文案的翻译塞进 Phase 4。

---

## 8. 数据契约与后端改造

以下为**方案要求**，实施时按 `docs/architecture/development-workflow.md` 由契约负责人统一修改 `api/`。

### 8.1 必须补（P0，图正确性与权限边界的前提）

| # | 变更 | 位置 | 原因 |
| --- | --- | --- | --- |
| 1 | Agent 采集 `prompt_id`、`tool_use_id`、`agent_id`、`agent_type`、`duration_ms`、`SessionStart.source`、`PostToolBatch.tool_calls[]`；同步新增 proto 字段、`api/events/v1` schema、Buf 生成物 | `hook.go`、`eventlog.go`、`agent.proto`、`api/events/v1/`、`api/gen/` | 并发同名工具错配；子代理无法配对；Run 原因不可知 |
| 2 | 后端存储 `native_tool_id`、`native_agent_id`、`product_version`、`adapter_version`、`field_coverage` | 迁移 + `storage/postgres/runtime.go` | 图与覆盖面板需要 |
| 3 | `StoredEvent` 返回 `session_run_id`、`native_tool_id`、`received_at`；`runtime_events` 增加 `session_run_id` 列 | `runtime.go`、OpenAPI `RuntimeEvent` | 当前事件无法按 Run 过滤，也无法展示延迟 |
| 4 | 冻结 `Span` / `Session` / `SessionTrace` 契约 | `api/openapi/axivow.yaml` | 现状：`Span` 缺 `kind/status/name/attributes/incomplete`，却声明实现不返回的 `event_id/agent_product/surface/native_event_name`；`Session` 缺 `last_event_at`；`SessionTrace` 缺 `runs/profile` |
| 5 | Session upsert 写入 `cwd/transcript_path`；`session_runs.reason/parent_run_id` 落库 | `storage/postgres/runtime.go` | `parent_session_id` 本期无数据来源，明确不采集，树中显示"未关联父会话" |
| 6 | **权限投影**：无 `runtime:read_sensitive` 时，移除 `normalized_fields` 中的 `prompt/tool_input/tool_response`，跳过 `native_payload`；`Span.attributes` 断言不含正文 | `http/runtime.go`、`storage/postgres/runtime.go` | 当前任何 `runtime:read` 都能拿到正文与原始载荷 |
| 7 | Trace Profile 注册表 + `BuildSpans` 消费 Profile + 会话状态入参（`running`）；`Span.Status` 扩展 | `backend/internal/runtime/traceprofile.go`、`spans.go` | 去掉通用包中的 Claude 硬编码；状态机无落点 |
| 8 | 首个事件摄入时固化 `profile_id/adapter_version/native_schema_version` 到 session/run | `storage/postgres/runtime.go` | 版本无法在请求时选择，且会话中途升级会换图 |
| 9 | `AxivowPolicyDecision` 事件与 `policy_decisions` 去重规则 | `spans.go`、前端 `buildGraph` | 同一决定当前会出现两次语义 |
| 10 | trace 与事件正文拆分，`native_payload` 设全局上限 | `http/runtime.go`、OpenAPI | 单事件上限 1 MiB，长会话 `/trace` 可能达到数百 MB |

### 8.2 应该补（P1，Phase 2 开工前至少完成前两项）

| # | 变更 | 说明 |
| --- | --- | --- |
| 11 | `GET /api/v1/sessions/tree` | 终端 → OS 用户 → Agent 实例 → 会话的聚合树，含计数与"进行中"；按 `endpoints:read` 过滤可见终端；支持懒加载 |
| 12 | `GET /api/v1/sessions/{id}/trace?after=&limit=&run_id=&include=meta` | 默认只返回 spans + 事件元数据；分页按 span 游标由服务端派生 |
| 13 | `GET /api/v1/sessions/{id}/events/{eventID}` | 单事件正文（含 `native_payload`），独立鉴权，便于审计与按需加载 |
| 14 | `GET /api/v1/sessions/{id}/stream`（SSE）或 ETag/If-None-Match | 先做 ETag/delta，再考虑 SSE；3s 轮询全量 trace 会重复传输正文 |
| 15 | `SessionFilter` 增加 `agent_instance_id`、`os_user_id`、`cwd`、`q`、`sort` | 列表当前只支持 endpoint/product/status，且按 id 排序 |
| 16 | `GET /api/v1/agents/{product}/trace-profile` | 可选；若 Profile 随 trace 返回则可省略 |
| 17 | 服务端会话摘要（span 数、工具分布、策略计数） | 树和列表需要计数，不能靠前端拉全量后统计 |

### 8.3 模型修正（不要做的事）

- **不要把 Run 当作 Trace**：产品规范明确 Run、Turn、Trace 三者不等同。删除"中期 `trace_id = run_id`"的建议；当前 `trace_id = session_id` 保持不变，Trace 独立边界另立设计。
- `currentRun` 把 `PreCompact` 当作新 run 起点（`agent/internal/app/events.go:169`），语义上压缩不是运行边界。建议改为只在 `SessionStart` 新开 run，用 `session_runs.reason` 记录 `startup/resume/clear/compact/fork`。
- Subagent 目前只按 LIFO 配对；采集到 `agent_id` 后可精确配对，并支持并行子 Agent。
- `agent_installations`（Axivow Agent 安装）与 `sessions.agent_instance_id`（adapter 实例）是两套 ID 空间，不要在产品文案或接口里混用。

### 8.4 前端 API 客户端的现实风险

`frontend/src/services/ant-design-pro/api.ts` 是手写文件，却位于 `npm run openapi` 的生成目录，且 `config/config.ts` 的 openapi 插件指向 `config/oneapi.json`（Ant Design Pro 示例契约）。**一旦有人执行 `npm run openapi`，手写客户端会被覆盖。** 建议在 Phase 0 一并处理：要么把 openapi 插件指向 `api/openapi/axivow.yaml` 并迁移到生成代码，要么把手写客户端移出生成目录并关闭该插件。

---

## 9. 前端实现方案

### 9.1 新增依赖

| 包 | 版本 | 用途 | 备注 |
| --- | --- | --- | --- |
| `@xyflow/react` | `^12.12.0` | 画布、节点、边 | peer 支持 React ≥17，兼容 React 19 |
| `@dagrejs/dagre` | `^3.1.3` | 默认分层布局 | 同步、轻量，`rankdir: 'LR'` |
| `elkjs` | `^0.12.1` | 可选增强布局 | 按需动态 import + Web Worker，仅在复杂图启用 |

选择依据（React Flow 官方布局文档）：dagre 是开箱即用、偏速度的方案；ELK 可配置性最强但体积大、异步、复杂度高。执行链路以树形为主，dagre `LR` 足够；**不要为默认视图引入 ELK**，否则首屏体积和复杂度都不划算。

> 注：React Flow 官方性能文档与维护者 issue 均指出单图约 1000 节点是上限，且 `onlyRenderVisibleElements` 会增加额外开销、不一定变快。因此应**默认关闭**该选项，靠聚合/折叠控制可见节点预算，按实测再开启。

### 9.2 目录结构（建议）

```text
frontend/src/pages/runtime/sessions/
├── index.tsx                 # 队列视图：树 + 列表
├── components/
│   ├── TerminalTree.tsx      # 左栏树（含用户分组）
│   ├── SessionTable.tsx      # 中栏列表
│   └── SessionHeader.tsx     # 身份 + 覆盖摘要
├── service.ts                # tree/list/filters
frontend/src/pages/runtime/session-detail/
├── index.tsx                 # 工作台容器
├── tabs/{Graph,Waterfall,Timeline,Events,Policies,Coverage}.tsx
frontend/src/components/SessionTrace/     # 新建目录
├── graph/TraceCanvas.tsx
├── graph/nodes/{SessionNode,TurnNode,ToolNode,SubagentNode,PolicyNode,EventNode,UnknownNode}.tsx
├── graph/edgeTypes.ts
├── graph/buildGraph.ts       # 纯函数：Span/Event → nodes/edges
├── graph/aggregate.ts        # 聚合节点与 members 映射
├── graph/layout.ts           # dagre 布局 + 增量定位（ELK 可选）
├── graph/registry.ts         # 固定 nodeTypes + Profile→图例
├── waterfall/Waterfall.tsx
├── detail/TraceNodePanel.tsx
├── tokens.ts                 # 语义色（从 antd token 派生）
└── types.ts
```

### 9.3 数据流

```text
TanStack Query
  ├── useQuery(['session-tree', filters])        → TerminalTree
  ├── useQuery(['session-trace', id, run])       → 各页签共享
  ├── useQuery(['endpoint-capabilities', ep])    → 能力态与图例
  └── useQuery(['session-events', id, after])    → 增量合并
                    │
                    ▼
        buildGraph(trace, profile, capabilities, permissions)
                    │  { nodes, edges, stats }
                    ▼
        layout(nodes, edges)  ── dagre（默认）/ ELK（可选）──▶ positioned nodes
                    ▼
              <ReactFlow nodeTypes={NODE_TYPES} />
```

- `trace_profile` 与 `capabilities` 只影响节点数据与覆盖面板，不参与布局拓扑。
- 时间线、瀑布、图共享同一 `trace` 缓存，避免三次请求。
- 会话 `active` 时优先用 delta 接口，5 秒轮询作为兜底；页面隐藏时暂停。
- **权限投影在前端无感知**：前端只渲染后端返回的字段；不根据"字段为空"推断权限。

### 9.4 图构建算法（`buildGraph` 要点）

1. 按 `span.parent_span_id` 建邻接表；孤儿 Span 挂到根并标记 `origin=orphan`。
2. 点事件按 `attributes.event_id` 与 Span 关联；无关联的按时间落入"最近开放 Span"，边标 `derived-containment`。
3. 未识别事件放入独立泳道，主图不布局；泳道内按 `observed_at` + 安装级 `sequence` 排序，但**不用 sequence 判断缺口**。
4. 计算每个节点的 `capabilityState`：取该端点同产品/同 surface 的 `hook:<event>` 能力快照。
5. 输出稳定 id：区间节点用 `span_id`，点事件用 `event_id`，聚合节点用 `agg:<turn_span_id>:<tool_name>`；增量更新时 React Flow 复用节点。
6. 迟到事件：按 `observed_at` 重新插入，触发一次局部布局；提示用户，不静默移动。

### 9.4.1 增量与快照分离

- **快照**（TanStack Query）：会话元数据、树、历史 trace 首屏；`staleTime` 显式设置，避免默认"永远 stale"导致的频繁重取。
- **增量**（ETag/delta 或 SSE）：只做 merge，按 `event_id`/`span_id` 去重追加；**不得用 Query 的 refetch 结果整体覆盖已合并的 live 图**。
- **重连/可见性恢复**：必须做一次全量 resync，否则增量流会产生永久不一致。
- 运行中状态用 `updateNodeData` 更新，不重建 nodes 数组的拓扑。

### 9.5 性能策略

- 默认只渲染当前 Run；`Run` 超过 1 个时提供切换。
- **节点预算按节点总数封顶**，覆盖 tool/turn/policy/event 全部类型；超过 300 时提示聚合或切换"仅显示拒绝/错误"。
- `onlyRenderVisibleElements` **默认关闭**（官方文档说明它同时带来开销，维护者称其在部分版本上反而更慢），按真实会话实测后再决定。
- 节点组件 `memo`；`nodeTypes`/`edgeTypes` 模块级常量；回调 `useCallback`；`defaultEdgeOptions` 等对象 `useMemo`。
- 布局只在节点/边增删时执行；状态更新只改 `data`。节点保持固定宽高，避免数值变化引起布局跳动。
- ELK（如启用）在 Worker 中执行，结果缓存到 `Map<layoutKey, positions>`。
- 实时更新只追加节点，不做全量重排；迟到事件例外（局部重排并提示）。

---

## 10. 分阶段实施计划

### Phase 0a：契约冻结（1–2 天评审窗口，不含等待）

- [ ] 新增 proto 字段：`prompt_id`、`agent_type`、`duration_ms`、`session_start_source`、`native_schema_version`；Buf 重新生成。
- [ ] `api/events/v1/` 增加版本化事件目录与字段 schema。
- [ ] OpenAPI 冻结 `Span`、`Session`、`SessionTrace`、`RuntimeEvent`，修正现状分叉。
- [ ] 明确 `parent_session_id` 本期不采集。
- **验收**：契约评审通过，生成物可编译，前端类型可从契约生成或手工对齐。

### Phase 0b：Agent 与后端实现（6–8 天）

- [ ] Agent 采集六个关联字段与 `PostToolBatch`，在目标 Claude Code 版本实测字段存在。
- [ ] 迁移与摄入：`native_tool_id`、`native_agent_id`、`session_run_id`、版本字段、`received_at`、`field_coverage`。
- [ ] Session/Run 元数据补写；Run 原因来自 `SessionStart.source`。
- [ ] Trace Profile 注册表 + `BuildSpans` 重构（含会话状态与 `running`）。
- [ ] 摄入时固化 `profile_id/adapter_version/native_schema_version`。
- [ ] 权限投影：`normalized_fields` 与 `native_payload` 统一按 `runtime:read_sensitive` 裁剪。
- [ ] 策略决定去重规则；trace/事件正文拆分与 payload 上限。
- [ ] 修复前端客户端生成方式（§8.4）。
- **验收**：同一 turn 内两个同名并发工具能被正确配对；两个并行子代理能被 `agent_id` 区分；无敏感权限时响应既不含正文也不含 `native_payload`；`go test ./backend/internal/runtime/...` 通过。

**Phase 0 合计 8–12 人日**（含评审等待）。不要把 0a 和 0b 算在同一周。

### Phase 1：终端工作台骨架（前端，3–4 天）

- [ ] `GET /api/v1/sessions/tree` + 左栏树（含 OS 用户层、懒加载）+ URL 状态。
- [ ] 会话列表接筛选与排序，终端/用户/实例下钻，面包屑。
- [ ] 会话工作台头部（身份 + 覆盖摘要）与页签骨架。
- **验收**：从终端详情进入会话列表自动带筛选；刷新页面状态不丢；多用户机器两个用户的实例可区分；空态/错误态齐全。

### Phase 2：React Flow 执行图（前端，5–7 天）

- [ ] `@xyflow/react` + dagre 接入，7 种节点组件；ELK 作为可选。
- [ ] `buildGraph` + 快照测试；未知事件泳道；点事件虚线归属；策略节点去重。
- [ ] 展开/聚合双档；聚合节点稳定 id 与 members；深链还原展开状态。
- [ ] 折叠、搜索、悬停路径、MiniMap、fitView。
- [ ] 节点详情抽屉（含权限态）。
- **验收**：固定 fixture 生成的图与设计一致；Profile 缺失的产品不出现假节点；聚合节点可展开到具体 span；300 节点会话交互可用。

### Phase 3：可观测性面板（前端 + 后端，3–4 天）

- [ ] 瀑布视图（与图共享选中态）。
- [ ] 覆盖面板（能力 × 实际证据 × 缺口原因）。
- [ ] 覆盖缺口（`AxivowCoverageGap` + `received_at`）、事件版本不匹配、迟到事件提示、已过期会话态。
- **验收**：不支持/未观测/未采集三种状态在 UI 上可区分；覆盖结论有字段依据；不把 sequence 不连续误报为缺口。

### Phase 4：实时与打磨（2–3 天）

- [ ] delta/SSE 增量更新；新节点追加动画；迟到事件局部重排提示。
- [ ] 键盘导航、对比度、reduced-motion。
- [ ] i18n：本期只做 zh-CN / en-US。
- [ ] 大规模会话压测与降级策略（>300 节点提示、按 Run 加载）。
- **验收**：活动会话 5 秒内出现新节点；键盘可完成"选树→切页签→选节点→看详情"全流程。

**总工期**：约 21–30 个工作日（单人全职，不含评审等待与跨模块协调）。

---

## 11. 风险与取舍

| 风险 | 影响 | 应对 |
| --- | --- | --- |
| 敏感正文越权 | 合规/安全事故 | Phase 0 同时裁剪 `normalized_fields` 与 `native_payload`；补权限测试 |
| 并发同名工具配对错误 | 图结构错误 | Phase 0 补 `tool_use_id`；在此之前明确标注配对精度 |
| 聚合模式吞掉审计细节 | 与 FLOW-06 冲突 | 默认展开；策略/错误节点永不聚合；聚合节点保留 members |
| trace 体积过大 | 首屏慢、内存高 | trace 与正文拆分；payload 上限；按 Run 加载；Phase 2 前完成分页 |
| Profile 与事件目录漂移 | 新增 Hook 不出图 | `api/events/v1` 共同基准 + CI 差集 + unknown 泳道 |
| 会话中途 adapter 升级 | 图前后不一致 | 摄入时固化 profile_id；顶部提示版本变化 |
| 迟到事件改变布局 | 体验差 | 局部重排 + 明确提示，不承诺位置永不变 |
| Phase 0 跨模块改动多 | 排期风险 | 拆 0a/0b；契约先行；前端可先用 mock trace 开发 |
| 工作区已有未提交改动与 `tsc` 失败 | 无法验证新代码 | 开工前先确认文件所有权并修复 `tsc`，否则 `npm run lint` 不通过 |

---

## 12. 待确认问题

1. "终端"文案是否等同"端点"？OS 用户层是默认展开还是按需展开？（本方案默认按需展开，避免默认三层展开）
2. 敏感正文的查看是否需要写审计日志？这决定 §6.4 的文案与后端实现。
3. Phase 0a 涉及 proto、events schema 与 OpenAPI，需要契约负责人排期；是否接受 1–2 天的冻结窗口？
4. 执行图是否接受"默认展开、聚合为显式开关"？如果更看重首屏性能，可反过来，但必须保留逐次调用的可审计入口。
5. 目标 Claude Code 版本是否支持 `prompt_id`/`PostToolBatch`/`SessionStart.source`？需要在 Phase 0 用真实版本实测。
6. 是否需要支持 1024 宽度下的图视图？本方案只承诺 1280+。

---

## 附录 A：外部实践参考

调研时间：2026-10-31。以下均来自实际抓取的官方文档或工程文章。

### A.1 React Flow（@xyflow/react v12）

- `nodeTypes`/`edgeTypes` 必须是模块级常量或 `useMemo`，否则 React Flow 会重建节点渲染器、节点重挂载。官方错误文档与 Custom Nodes 文档都明确要求。— <https://reactflow.dev/learn/troubleshooting/common-errors>
- 性能建议：节点/边组件 `memo`、回调 `useCallback`、对象 `useMemo`、不在节点内读全量 `nodes`/`edges`；折叠大树、用 `hidden` 动态隐藏。— <https://reactflow.dev/learn/advanced-use/performance>
- 维护者在 issue 中给出约 1000 节点的经验上限；`onlyRenderVisibleElements` 会增加开销，默认 `false`。— <https://github.com/xyflow/xyflow/issues/967>
- 官方不自带布局：dagre 轻量、开箱即用；ELK 可配置性最强但更重、异步。— <https://reactflow.dev/learn/layouting/layouting>
- 折叠/展开示例用 `useExpandCollapse`，展开状态存在 `node.data`；Subflow 用 `parentId` 相对定位。— <https://reactflow.dev/examples/layout/expand-collapse>
- 未知 `type` 会回退到内置 default 节点并告警；应显式注册 `unknown` 节点。— <https://reactflow.dev/learn/troubleshooting/common-errors>

### A.2 Trace 平台如何呈现执行链路

- **Langfuse**：Graph 与 Tree、Timeline 并列；Agent Graph 分 Aggregated（同名步骤合并计数）与 Expanded（逐次调用展开为 DAG）两档。— <https://langfuse.com/docs/observability/features/agent-graphs>
- **LangSmith**：Trajectory（对话层）与 Details（调试层）分离；并行/重复工具调用合并为一组；从消息可跳到产生它的 run。— <https://docs.langchain.com/langsmith/view-traces>
- **W&B Weave**：三栏（列表 / 层级树 / 详情），树上方正则过滤，下方多种 scrubber。— <https://docs.coreweave.com/weave/guides/tracking/trace-tree>
- **Jaeger**：同一份 trace 提供 timeline、graph、flamegraph、statistics、span table 多视图。— <https://www.jaegertracing.io/docs/2.22/features/>
- **反例**：New Relic 指出"所有节点同时渲染会让 trace map 不可读"，解法是按影响排序并聚合低重要性节点。— <https://docs.newrelic.com/kr/whats-new/2026/09/whats-new-09-28-trace-map-clustering/>
- **结论**：树/时间线回答"何时发生"，图回答"结构"，两者共享选中态；纯 DAG 不适合做大会话首屏。

### A.3 Claude Code Hooks 官方事件模型

来源：<https://code.claude.com/docs/en/hooks>

- 通用字段包含 `session_id`、`prompt_id`、`transcript_path`、`cwd`、`permission_mode`、`agent_id`、`agent_type`。
- `PreToolUse` / `PostToolUse` / `PostToolUseFailure` / `PermissionDenied` 都带 `tool_use_id`；`PostToolUse` 还带 `duration_ms`。
- `SubagentStart` / `SubagentStop` 带 `agent_id`、`agent_type`；`SubagentStop` 带 `agent_transcript_path`。
- `SessionStart.source` 取 `startup/resume/clear/compact/fork`。
- `PostToolUse` 对并行工具调用并发触发，同批次完成顺序无保证；`PostToolBatch` 在整批完成后触发一次。
- **不触发场景**：校验失败/未知工具/权限拒绝不触发 `PostToolUseFailure`；取消运行中的工具不触发；`EndConversation` 跳过 Pre/PostToolUse；用户中断不触发 `Stop`。

### A.4 终端/实例/会话导航参考

- **Termius**：把"数据"和"活动终端"分离，数据统一收进 Vaults，主区用横向 tabs，并提供命令面板。— <https://termius.com/blog/termius-x>
- **Lens**：左侧 Navigator 做集群树，下钻时触发 Contextual Tab Filtering；区分预览 tab 与固定 tab。— <https://docs.lenshq.io/k8slens/using-lens/navigator/>
- **Warp**：命令与输出合成 block，非零退出码有独立视觉；长输出滚动时保留 Sticky Command Header。— <https://docs.warp.dev/terminal/blocks/block-basics/>
- **sesh**：多来源统一到一个可搜索 picker，带右侧预览面板。— <https://github.com/joshmedeski/sesh>

### A.5 已据此调整的设计点

1. 执行图默认展开，聚合为显式开关，并保留聚合节点 members（§6.2）。
2. 节点状态机补充 `running/interrupted/unknown/not-observed`（§4.3.2）。
3. Phase 0 增加 `prompt_id`/`tool_use_id`/`agent_id`/`duration_ms`/`SessionStart.source` 与 proto 改动（§8.1、§10）。
4. 布局默认 dagre LR，ELK 仅按需启用（§9.1）。
5. 增量流与 Query 快照分离，重连必须全量 resync（§9.4.1）。
6. 面板/树 i18n 只承诺 zh-CN 与 en-US（§7）。

---

## 附录 B：修订记录

### v1.1（评审后修订）

针对对抗性评审的 B1–B10 与建议项做了以下修改：

1. 权限边界：从只裁 `native_payload` 扩展到同时投影 `normalized_fields`（prompt/tool_input/tool_response），并断言 `Span.attributes` 不含正文（§6.4、§8.1 #6）。
2. 契约：补充 proto/events schema/Buf 生成物改动；冻结 `Span`/`Session`/`SessionTrace`，修正已有分叉（§8.1 #1、#4）。
3. 聚合：由"默认聚合"改为"默认展开、聚合显式开关"，策略/错误节点永不聚合，定义聚合节点稳定 id 与 members（§6.2）。
4. 体积：trace 与事件正文拆分，payload 设上限，分页按 span 游标服务端派生（§8.1 #10、§8.2 #12/#13）。
5. Profile：摄入时固化 `profile_id`，不按请求时版本选择；一致性检查改用 `api/events/v1` 共同基准（§4.1、§4.5、§8.1 #8）。
6. 状态机：`BuildSpans` 增加会话状态入参，补 `running`；`not-observed` 归覆盖面板（§4.3.2、§8.1 #7）。
7. 迟到事件：允许局部重排并提示；默认页签不再按节点数动态翻转（§6.2、§6.3、§9.4）。
8. Agent 实例：明确 adapter 实例与 Axivow Agent 安装是两套 ID 空间，树用前者 + 端点能力快照（§5.3、§8.3）。
9. 删除"中期 `trace_id = run_id`"的错误建议（§8.3）。
10. 补充 OS 用户层、树懒加载、宽度预算、token 派生、i18n 范围、`sequence` 误报、列表筛选/排序、ETag/delta 等建议项（§5.2、§5.3、§7、§8.2、§9.3）。
11. Phase 0 拆为 0a 契约冻结与 0b 实现，总工期调整为 21–30 人日（§10）。

### v1.0（初稿）

完成现状调研、终端三栏信息架构、Trace Profile 与节点一致性契约、图/瀑布/覆盖三层设计、五阶段计划。
