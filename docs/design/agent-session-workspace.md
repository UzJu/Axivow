# Agent 会话工作台设计与开发方案

> 状态：方案 v1.3（多产品修订与交互入口修正；入口部分已被下方重构方案取代）。目标读者：前端、Backend、Agent adapter 负责人。
> 关联规范：[交互与数据契约](./interaction-and-data-contracts.md) FLOW-06 / FLOW-06a / FLOW-06b，NAV-01a。
> 修订记录见附录 B。
>
> 现状注记（2026-12-05）：本文 5.1–5.3、6.1 的「终端列表作为唯一入口」已被
> [`agent-session-browser-redesign.md`](./agent-session-browser-redesign.md) 取代。当前实现为全局会话浏览器：
> `/runtime/sessions` 支持「按会话 / 按终端」切换，`/runtime/sessions/terminals/:endpointId` 仅保留为重定向。
> 4.x 的 Profile、保真度、信任、配对、7 类节点与覆盖语义仍然有效。

## 0. 结论摘要

1. **交互形态**：Agent 会话以**终端为入口**。`/runtime/sessions` 是终端列表（状态、Agent 产品、进行中/总会话、运行时风险、覆盖缺口）；点击终端进入终端会话页，先选择 Agent 产品/会话，再查看执行图、瀑布与覆盖。会话深链仍可直接打开。
2. **多产品不推翻节点体系，但推翻"单 Profile"假设**：React Flow 仍固定 7 种结构节点（session / turn / tool / subagent / policy / point event / unknown）。差别在于：**节点语义由 `(agent_product, event_family)` 的 Trace Profile 决定，绝不能只按事件名匹配**——Codex 与 Claude 同名事件（`SessionStart`、`Stop`、`PermissionRequest`）的字段和阻断语义不同。
3. **三层归一化**：L1 共享事件目录（`api/events/v1`）→ L2 每个产品声明自己的 Trace Profile（配对策略、状态映射、保真度）→ L3 产品呈现（图标、版本、surface、信任）。前端只消费归一化结果，不解析产品前缀。
4. **多产品新增两个一等公民**：**信任状态**（Hook 已安装但未信任，不能被解释为"没有动作"）与**配对置信度**（`native_id` 精确配对 vs 名称推断）。二者必须进入覆盖面板。
5. **跨产品不建因果边**：同一终端、同一 OS 用户下多个产品并行时，只做"同机、同用户、时间重叠"的非因果提示；一个 Agent 通过 Shell 调起另一个 Agent 也没有原生因果证据。
6. **先做两个 Profile，其余降级**：主分支只有 Claude Code 与 Codex 已合入；Qoder/OpenClaw/WorkBuddy 在 worktree，Hermes 部分实现，Cursor/Cline/Kilo Code/Pi Agent 仍在计划。本期实现注册表 + Claude/Codex 两个完整 Profile，其余产品在 adapter 落地时补声明，未声明前只出事件时间线与覆盖缺口。

---

## 1. 目标与范围

### 1.1 目标

- 以**终端**为第一视角浏览所有已接入 AI Agent 的会话，并下钻到 OS 用户、产品实例和具体 Session。
- 单次会话内提供**有边界的执行链路可观测**：生命周期、轮次、工具/MCP 调用、子 Agent、策略决定、字段覆盖、信任与数据缺口。
- 用 **React Flow** 呈现执行链路，且节点集合与该会话所属产品实际具备的 Hook 能力严格一致。
- 同一套 UI 同时支持 PascalCase / camelCase / snake_case / 点分命名的事件族，不把任何产品的事件名写进前端常量。

### 1.2 非目标

- 不新增独立"终端"领域实体；终端仍是 `Endpoint`。
- 不做 Gateway 请求链路可视化。
- 不建立跨会话/跨产品的全局因果图。
- 不在本期实机验证 Mods、Cursor、Cline 等未合入 adapter。
- **不承诺"完整可观测"**：Hook 看不到模型请求正文、文件内容、网络流量；这些分别由 OS Probe 与 Gateway 负责，界面按覆盖矩阵如实表达边界。

---

## 2. 多产品现状（已核对代码与计划）

### 2.1 产品矩阵

| product_id | 主分支状态 | 接入方式 | 官方事件 | 同步控制点 | 关联键 |
| --- | --- | --- | --- | --- | --- |
| `claude-code` | 已合入 | Settings JSON hooks + Mods | 33（PascalCase） | UserPromptSubmit、PreToolUse | session_id；prompt_id/tool_use_id 仅在 Fields，未写原生 ID |
| `codex` | 已合入 | `~/.codex/hooks.json` | 12 + 2 experimental（PascalCase） | UserPromptSubmit、PreToolUse、PermissionRequest | session_id、turn_id、tool_use_id、agent_id |
| `qoder` / `qoder-cn` | worktree 有实现 | Settings JSON hooks | 27（注册 18，PascalCase） | 3 个 | tool_use_id、agent_id |
| `openclaw` | worktree 有实现 | TS 插件 hooks | 13（P0，snake_case） | before_agent_run、before_tool_call | 原生 session/run/tool 三类 ID |
| `workbuddy` | worktree 有实现 | Settings JSON hooks | 27（注册 12，PascalCase） | PreToolUse、UserPromptSubmit | session_id；无 tool_use_id |
| `hermes` | worktree 部分实现 | `config.yaml` shell hooks | 37（注册 11，snake_case） | pre_tool_call | session_id、extra.turn_id、extra.tool_call_id |
| `cursor` | 计划 + testdata | `hooks.json` | 21（camelCase） | 7 个 | conversation_id、tool_use_id、subagent_id |
| `cline` | 计划 + testdata | 目录脚本 | 9 声明 / 6 接线（PascalCase） | 3 个 | taskId；无 tool id |
| `kilocode` | 计划 + testdata | 进程内 JS 插件 | 15 个键（点分命名） | tool.execute.before | session_id、call_id |
| `pi-agent` | 计划 | extension + loopback | 41（注册 11，snake_case） | tool_call、user_bash | session_id、toolCallId、parentToolCallId |

### 2.2 五类必须处理的差异

1. **四套命名**：PascalCase（Claude/Codex/Qoder/WorkBuddy/Cline）、camelCase（Cursor）、snake_case（Hermes/OpenClaw/Pi）、点分（Kilo Code）。同名异义，不能按名字全局匹配。
2. **关联键不齐**：只有 `session_id` 全产品都有；`prompt_id` 仅 Claude；`turn_id` 仅 Codex/Hermes；`tool_use_id` 在 Cline/WorkBuddy 缺失；Cursor 的 `generation_id` 明确不能用于配对。
3. **能力命名五套**：`hook:<Event>`、`hook:sync:/observe:/experimental:`、`hook:enforce:`、`hook:control:`、裸事件名。前端禁止字符串前缀解析。
4. **阻断与执行语义不同**：Claude 只有 2 个控制点；Codex/Qoder 3 个；Cursor 只认 deny；Cline 只能取消；Pi 抛错阻断；WorkBuddy 超时可能阻断整轮；Hermes/Kilo 默认 fail-open。执行状态词汇目前也不一致（`enforced` / `emitted_deny` / `emitted_redact` / `not_applied`）。
5. **信任模型不同**：Codex `trust_required`、Cursor workspace trust、Hermes consent、Kilo 插件加载、Pi 默认禁用。**没有事件 ≠ 没有发生**，覆盖面板必须区分"未信任/未安装/被禁用/未观测"。

### 2.3 后端现状

- 会话唯一键已含 `agent_product` 和 `agent_instance_id`（`migrations/00005`），同一终端多产品不会串会话。
- 但 gRPC 摄入丢弃 `product_version / adapter_version / native_agent_id / native_tool_id / field_coverage`；`runtime_events` 也没有这些列。
- `BuildSpans` 只认 10 个 Claude 事件名；工具配对用同名 LIFO，完全忽略 `NativeToolID`；Codex 的 `turn_id`、`Interrupt`、`PermissionRequest` 未使用。
- 相邻硬编码：DLP `knownEvents`、策略同步控制点、`productDisplayName`、决策执行状态、DLP 字段表与 surface 分支都只覆盖 Claude/Codex。
- Agent 侧已有按产品注册的事件目录（`agent/internal/runtime/catalog.go`），包含 Claude、Codex、OpenClaw 的事件与同步控制点，可作为共享目录的种子。

---

## 3. 设计原则

1. **图是派生视图，不是真相源。** 唯一真相是事件流；Span 由后端按产品 Profile 派生；前端只做布局与渲染。
2. **结构稳定、语义数据化。** `nodeTypes` 固定 7 种；产品、事件名、能力、版本、信任、置信度都是节点 `data`。
3. **产品决定语义，事件名只做索引。** Profile 键是 `(agent_product, event_family)`；同名事件在不同产品下可以有不同的配对与状态规则。
4. **缺失必须显式。** 未观测、未采集、不支持、未信任、权限不足是五种不同状态，都必须可见。
5. **跨产品不猜因果。** 没有原生 ID 或明确证据时，只显示并列与会话边界，不连边。
6. **终端是上下文，会话是主体。** 树用于定位，URL 承载全部选中状态。

---

## 4. 多产品归一化契约

### 4.1 L1：共享事件目录（`api/events/v1`）

新增版本化事件目录 `event-catalog.json`（或等价的生成文件），每个产品一条：

```json
{
  "product": "codex",
  "family": "hook",
  "events": [
    {
      "name": "PreToolUse",
      "role": "tool_start",
      "pair_with": "PostToolUse",
      "node_kind": "tool",
      "end_status": "ok",
      "blockable": true,
      "redactable": true,
      "surfaces": ["cli"],
      "since": "0.0.0"
    }
  ],
  "pairing": {
    "turn_boundary": "turn_id",
    "tool_pairing": "native_id",
    "subagent_pairing": "agent_id"
  },
  "fidelity": "L3",
  "trust_required": true
}
```

- 数据来源：把 `agent/internal/runtime/catalog.go` 与各 adapter 的 `managedEvents` 收敛为唯一目录，Agent 与 Backend 各自消费（不跨模块 import）。
- 目录同时供 DLP、策略控制点、能力展示使用，替代现有硬编码。
- 未知产品/未知事件：目录中没有 → 不生成 Span，只保留事件。

### 4.2 L2：Trace Profile（后端持有）

```go
type TraceProfile struct {
    ID             string   // codex/cli/hook/v1
    AgentProduct   string
    HookSurface    string   // cli | desktop | vs-code | gui | headless | plugin
    Family         string   // hook | mods | plugin
    ProfileVersion string   // v1；adapter/事件契约变化时递增
    Verified       bool
    Fidelity       string   // L1 | L2 | L3
    Pairing        PairingStrategy
    Events         map[string]EventSemantics
}

type PairingStrategy struct {
    TurnBoundary  string // turn_id | prompt_id | event_sequence
    ToolPairing   string // native_id | name_lifo | none
    SubagentPairing string // agent_id | lifo | none
}

type EventSemantics struct {
    Role        string // session_start | session_end | turn_start | turn_end |
                       // tool_start | tool_end | subagent_start | subagent_end |
                       // point | decision
    PairWith    string
    NodeKind    string // session | turn | tool | subagent | policy | event
    EndStatus   string // ok | error | interrupted
}
```

- **Profile 在首个事件摄入时固化**：`profile_id / family / adapter_version / native_schema_version` 写入 session/run；后续 `/trace` 使用固化值。
- 一个会话可以挂多个 Profile（例如 Claude Hooks + Mods），按事件名分派；但同一事件名在同一 `(product, surface, family, profile_version)` 内只能有一个语义。本期 Claude/Codex 都是 `cli / hook / v1`；后续产品接入时用四元组区分 CLI、IDE、插件等不同表面。
- 无 Profile 的产品：不生成 Span，图区显示"该产品尚未接入执行链路画像"，只展示事件时间线。
- Profile 随 `SessionTrace` 返回，前端据此渲染图例、判断点事件与 unknown。

### 4.3 L3：产品呈现层

每个节点与每个覆盖单元携带：

```ts
type ProductContext = {
  product: string;          // codex
  productVersion?: string;
  adapterVersion?: string;
  surface: string;          // cli | desktop | vs-code | os-probe | gui | headless
  profileId: string;
  fidelity: 'L1' | 'L2' | 'L3';
  pairingConfidence: 'exact' | 'inferred' | 'none';
  capability?: 'supported' | 'unsupported' | 'unknown';
  trust?: 'trusted' | 'untrusted' | 'unknown' | 'not-required';
};
```

图标与产品名复用 `components/AIInventory/icons.ts`、`model.ts`；未知产品回退机器人图标 + 原始 ID，不冒认 Claude。

### 4.4 节点类型（固定 7 种）

| kind | 来源 | 说明 |
| --- | --- | --- |
| `session` | Profile session_start/end | 生命周期根节点 |
| `turn` | turn_start/end | 轮次 |
| `tool` | tool_start/end | 工具调用 |
| `subagent` | subagent_start/end | 子 Agent |
| `policy` | policy_decisions | 策略决定，零长度 |
| `event` | role=point | Notification、PermissionRequest、PreCompact 等 |
| `unknown` | 不在目录中的事件 | 独立泳道，不参与主图 |

`nodeTypes` 必须是模块级常量（或 `useMemo`）；未知 `span.kind` 渲染 `unknown`。

### 4.5 映射规则（与产品无关）

| 事件情形 | 图上表现 |
| --- | --- |
| 配对两端都观测到 | 区间节点，状态 ok/error/interrupted |
| 只有 start，会话仍 active | `running` |
| 只有 start，会话已结束 | `incomplete` |
| Profile 中 role=point | 点事件节点，挂到当时开放的最近 Span，虚线标"按时间归属" |
| 不在目录中 | unknown 泳道，不进主图 |
| 能力 unsupported / 未信任 | 不生成节点；覆盖面板说明原因 |
| `AxivowPolicyDecision` 原始事件 | 不作为事件节点重复渲染，由 policy 节点代表 |
| OS Probe / CoverageGap | 不进会话主图，进覆盖面板 |

### 4.6 状态机

`pending → running → (succeeded | failed | interrupted | incomplete | unknown)`

- 收到配对结束事件 → `succeeded/failed/interrupted`。
- 有 start 无 end，会话 active → `running`。
- 有 start 无 end，会话结束 → `incomplete`。
- 完全没观测到 → `not_observed`，只进覆盖面板。
- 版本/画像不匹配 → `unknown`。

### 4.7 保真度（Fidelity）

| 等级 | 含义 | 示例 |
| --- | --- | --- |
| L1 | 只有生命周期 | 某些只有 SessionStart/End 的插件 |
| L2 | 生命周期 + 轮次 + 工具 | Cline、Kilo Code |
| L3 | + 子 Agent / 权限控制点 | Claude Code、Codex、Qoder |

会话头部与图例显示保真度；不同产品的图不能按同一"完整度"解读。

### 4.8 版本、信任与演进

- `product_version` 目前 Hook 事件未设置；Phase 0 补采。Profile 选择不依赖请求时版本，使用摄入时固化值。
- 会话中途 adapter 升级：保留原 Profile，顶部提示"会话期间版本变化"，新事件无法匹配则降级 unknown。
- 信任状态来自端点能力快照（`hook:trust`、`hook:install`、`hook:integrity`、workspace trust、consent）；覆盖面板必须展示。
- 新增产品：只加目录条目与 Profile，`nodeTypes` 不变。

### 4.9 一致性测试

- 目录与各 adapter 的 `managedEvents` 差集为空（CI）。
- 每个 Profile 的每个事件都能被 `BuildSpans` 消费，且未知事件不生成 Span。
- 前端 `buildGraph` 快照：固定 fixture（Claude + Codex 各一套）→ 固定 nodes/edges。
- 集成断言：主图节点 + 泳道节点 = 已识别事件派生数 + 点事件数 + unknown 数。

### 4.10 厂商语义差异（已核对，直接影响映射）

| 产品 | 必须特殊处理的语义 |
| --- | --- |
| Codex | `PermissionRequest` 没有 `tool_use_id`；`Interrupt` 不可阻断；hook run 状态（completed/failed/blocked）、审批决定（allow/deny）与实际执行结果是三层，不能合并成一个状态 |
| Cursor | `generation_id` 是轮次标识；`preCompact` 只能观察不能阻止；命令 hook 默认 fail-open，`failClosed` 才是阻断 |
| Qoder | `PermissionRequest` 没有 `tool_use_id`；`PostToolUse` 只能改写输出，不能阻断已执行的工具 |
| Hermes | `on_session_end` 在每次 turn finalization 触发，不是会话真正结束；真正结束用 `on_session_finalize` |
| Pi | 被阻断/中止的工具调用跳过 `tool_result`，但仍触发 `tool_execution_end`；不能用"没有 result"判断失败 |
| Cline | 当前 hooks 已迁到 SDK 插件（`beforeTool`/`afterTool`），仓库计划里的脚本事件属于历史契约 |
| WorkBuddy | 没有 `tool_use_id`；`generation_id` 可用时同一 turn 的 UserPromptSubmit 与 Stop 共享 |

结论：状态机必须区分 **hook 运行状态 / 策略决定 / 实际执行结果**；不能把"没收到结束事件"直接映射成失败或阻断。

---

## 5. 信息架构与页面布局

### 5.1 路由

| 路由 | 页面 | 说明 |
| --- | --- | --- |
| `/runtime/sessions` | 终端列表 | 主入口：状态、Agent 产品、会话数、运行时风险、覆盖缺口 |
| `/runtime/sessions/terminals/:endpointId` | 终端会话页 | 先选 Agent 产品/会话，再查看可观测；`?session=` 深链 |
| `/runtime/sessions/:id` | 会话可观测深链 | 带"返回终端会话"入口 |
| 查询参数 | `session`、`product`、`instance`、`run`、`view`、`node`、`expand` | 全部可深链 |

### 5.2 布局与宽度预算

**终端列表（主入口）**

```text
┌──────────────────────────────────────────────────────────────────────────────┐
│ 运行时安全 / Agent 会话                                                       │
│ [终端 12] [在线 9] [存在风险或缺口 3] [进行中会话 7]                          │
├──────────────────────────────────────────────────────────────────────────────┤
│ [搜索终端/系统/产品] [全部状态 ▾] [全部风险 ▾]                                │
│ 终端            状态   系统       Agent 产品      会话      风险   缺口  活动 │
│ macbook-kye     ●在线  macOS     Claude/Codex    3/12     2/1    0    12:04  │
│ win-dev         ○离线  Windows   Claude          0/4      0/0    1    11:20  │
└──────────────────────────────────────────────────────────────────────────────┘
```

**终端会话页（选择会话 + 可观测）**

```text
┌──────────────────────────────────────────────────────────────────────────────┐
│ [返回终端列表]  macbook-kye  ●在线                                            │
│ 系统 · Agent 版本 · 最近在线 · 会话 · 运行时风险 · 采集缺口                   │
├───────────────────┬──────────────────────────────────────────────────────────┤
│ 选择会话           │ [执行图] [瀑布] [时间线] [事件] [策略] [覆盖]            │
│ 用户 kye           │ ┌──────────────────────────────────────────────────────┐ │
│  Claude 2.1.3 ●风险│ │              React Flow 画布                         │ │
│    a1b2 ●active    │ │                                                      │ │
│    c3d4 ○ended     │ └──────────────────────────────────────────────────────┘ │
│  Codex 0.9         │                                                          │
└───────────────────┴──────────────────────────────────────────────────────────┘
```

宽度预算：终端列表为全宽表格；终端会话页左栏 320px + 右侧画布。≥1536px 右侧详情用固定 Inspector，<1536px 用 Drawer；最小承诺 1280。

### 5.3 终端列表与会话选择

- **终端列表字段**：主机名、状态、系统、Axivow Agent 版本、Agent 产品、进行中/总会话、运行时风险、阻断数、覆盖缺口、最近活动。
- **运行时风险**：策略决定中 `denied / would_block / redacted / would_redact` 的数量；通过触发事件关联到 Session 与终端。阻断数单列。
- **覆盖缺口**：`AxivowCoverageGap` 事件数；与风险分开计数，不合并成"问题数"。
- 点击终端进入终端会话页；会话按 OS 用户 → Agent 产品/实例分组，默认选中第一个进行中会话（否则第一个会话），选择写入 `?session=`。
- 同一终端多产品并列，产品用图标 + 名称 + 版本 + surface 区分；不合并。
- 每个实例默认加载最近 20 个会话 + 全量计数。
- 子会话 `parent_session_id` 本期不采集，统一平铺并标"未关联父会话"。

---

## 6. 交互设计

### 6.1 终端列表与终端会话页

- 终端列表是唯一入口：默认全宽表格，支持按状态、风险/缺口、关键词筛选；风险与缺口分开显示。
- 终端会话页上半部是终端身份与风险摘要，下半部左侧选择会话、右侧展示可观测；切换会话不离开终端上下文。
- 会话可观测深链打开时提供"返回终端会话"，避免用户丢失终端上下文。

**会话工作台页签**：执行图、瀑布、时间线、事件、策略、覆盖。

- **默认展开，聚合为显式开关**；含 deny/redact、非 ok、跨子 Agent 的节点永不聚合。
- 聚合节点 id `agg:<turn_span_id>:<tool_name>`，members 保留具体 span/event；展开状态进 URL。
- 默认页签只计算一次并写回 URL/localStorage，不随节点数翻转。
- 会话头部增加：产品、版本、surface、Profile ID、保真度、信任状态。

- **默认展开，聚合为显式开关**；含 deny/redact、非 ok、跨子 Agent 的节点永不聚合。
- 聚合节点 id `agg:<turn_span_id>:<tool_name>`，members 保留具体 span/event；展开状态进 URL。
- 默认页签只计算一次并写回 URL/localStorage，不随节点数翻转。
- 会话头部增加：产品、版本、surface、Profile ID、保真度、信任状态。

### 6.2 图交互

- 缩放/平移/fitView/MiniMap；turn 子节点默认展开前 8 个。
- 悬停高亮祖先路径；点击打开详情；双击聚焦子树。
- 搜索按工具名/事件名过滤。
- Run 切换；迟到事件局部重排并提示。
- **跨产品提示**：同终端/同用户存在时间重叠的其他产品会话时，顶部显示"另有 Codex 会话同时活跃"，可跳转，但不连边。

### 6.3 节点详情

1. 概览：产品、事件名（原生）、kind、状态、起止/耗时、能力、信任、profile、配对置信度。
2. 输入/输出：后端按权限投影后的 `normalized_fields`。
3. 策略：关联 decision（动作、规则、控制点、执行状态）。
4. 字段覆盖：`field_coverage`。
5. 原始事件：`native_payload`（仅敏感权限，查看是否审计待确认）。

### 6.4 状态与空态

| 场景 | 展示 |
| --- | --- |
| 产品无 Profile | "该 Agent 产品尚未接入执行链路画像，仅展示事件" |
| Hook 未安装/未信任/被禁用 | 覆盖面板区分 install/trust/policy 三态，不用"无事件"代替 |
| 能力不支持某事件 | unsupported + 原因 |
| 事件版本与画像不匹配 | 顶部横幅 + unknown |
| 无敏感权限 | 权限提示 |
| 采集缺口 | `AxivowCoverageGap` + `received_at`，不用 sequence 判断 |
| 迟到事件 | "迟到插入"提示 |
| 深链无权限 | 无权访问页 |

---

## 7. 视觉规范

- 沿用 light 主题、主色 `#0e7c7b`、AlibabaSans。
- 语义色从 antd token 派生；新建 `components/SessionTrace/tokens.ts`。
- 与 `AIInventory/model.ts` 的 `typeColors` 分开：资产类型色只用于产品图标/资产徽章；执行链路色是另一套语义。
- 产品图标沿用 `icons.ts`（当前覆盖 claude-code、codex、cursor、gemini-cli、hermes、openclaw）；Qoder/Kilo/Cline/Pi/WorkBuddy 回退机器人图标 + 原始 ID。
- 节点卡片：宽 180–220px，左侧 3px 色条，状态图标 + 文字，不单靠颜色。
- 保真度徽章：L1 灰、L2 蓝、L3 绿；信任徽章：已信任/未信任/未知。
- 动效与无障碍同 v1.1；i18n 本期只做 zh-CN / en-US。

---

## 8. 数据契约与后端改造

### 8.1 P0：多产品数据不丢失

| # | 变更 | 位置 |
| --- | --- | --- |
| 1 | 共享事件目录 `api/events/v1/event-catalog.json` + 生成 Go/TS 类型 | `api/events/v1/`、`api/gen/` |
| 2 | 摄入透传 `product_version / adapter_version / native_agent_id / native_tool_id / native_schema_version / field_coverage` | `agentgrpc/events.go`、`runtime.Event`、迁移、`storage/postgres/runtime.go` |
| 3 | Session 落 `product_version / surface`；Run 落 `reason/parent_run_id` | 迁移、`storage/postgres/runtime.go` |
| 4 | `StoredEvent` 返回原生 ID、`session_run_id`、`received_at` | `runtime.go`、OpenAPI |
| 5 | 冻结 `Span / Session / SessionTrace / RuntimeEvent` 契约 | `api/openapi/axivow.yaml` |
| 6 | 权限投影：无 `runtime:read_sensitive` 时移除 `prompt/tool_input/tool_response`，跳过 `native_payload` | `http/runtime.go`、`runtime/sensitive.go` |
| 7 | Trace Profile 注册表 + `BuildSpans` 消费 Profile + 会话状态 + `running/interrupted` | `runtime/traceprofile.go`、`spans.go` |
| 8 | 工具配对优先 `native_tool_id`，缺失退回同名 LIFO，输出置信度 | `spans.go` |
| 9 | `AxivowPolicyDecision` 去重 | `spans.go`、前端 `buildGraph` |
| 10 | 摄入时固化 `profile_id/family/version` | `storage/postgres/runtime.go` |
| 11 | 相邻硬编码改由目录驱动：DLP knownEvents、策略同步控制点、`productDisplayName`、决策执行状态 | `dlp/policy.go`、`http/policies.go`、`agentgrpc/assets.go`、`agent/internal/runtime/decision.go` |
| 12 | trace 与事件正文拆分、payload 上限 | `http/runtime.go`、OpenAPI |

### 8.2 P1

| # | 变更 | 说明 |
| --- | --- | --- |
| 13 | `GET /api/v1/sessions/tree` | 终端 → 用户 → 产品实例 → 会话；按 `endpoints:read` 过滤；懒加载 |
| 14 | `/sessions/{id}/trace?run_id=&include=meta` | 默认 spans + 事件元数据 |
| 15 | `/sessions/{id}/events/{eventID}` | 正文独立鉴权 |
| 16 | `/sessions/{id}/stream` 或 ETag/delta | 先 delta 再 SSE |
| 17 | `SessionFilter` 增加 `agent_instance_id/os_user_id/product_version/surface/q/sort` | 多产品排障 |
| 18 | 结构化能力对象 + 信任状态 | 替代字符串前缀解析 |
| 19 | 服务端会话摘要 | 树/列表计数 |

### 8.3 不要做的事

- 不要把 Run 当作 Trace；`trace_id = session_id` 保持现状。
- 不要按事件名跨产品套用配对规则。
- 不要把 `agent_installations.installation_id` 与 `sessions.agent_instance_id` 混用。
- 不要在未验证控制点上声称 `enforced`；执行状态统一为 `not_applied / would_apply / applied_verified / applied_unverified`，保留原生状态到 attributes。

---

## 9. 前端实现

依赖与目录同 v1.1，新增产品上下文与 Profile 消费：

```text
frontend/src/components/SessionTrace/
├── graph/buildGraph.ts       # (trace, profiles, capabilities) → nodes/edges
├── graph/profiles.ts         # Profile → 图例/点事件分类
├── graph/aggregate.ts        # 聚合节点与 members
├── graph/layout.ts           # dagre
├── graph/nodes/*.tsx         # 7 种固定节点
├── product.ts                # 产品上下文、图标、保真度、信任徽章
└── ...
frontend/src/services/axivow/runtime.ts  # 类型化 trace/tree/list 请求，避免改生成目录
```

- 前端不解析 `hook:sync:` 等前缀；能力由后端结构化返回。
- 产品未知时：图标回退、图例显示原生事件名、主图仅显示有 Profile 的事件。
- 跨产品会话只做跳转提示，不合并数据。

---

## 10. 分阶段计划

| 阶段 | 内容 | 工期 |
| --- | --- | --- |
| 0a | 事件目录契约、OpenAPI 冻结、proto 字段评审 | 3–4 天 |
| 0b | Agent 采集六字段 + 后端透传/持久化/权限投影 | 6–8 天 |
| 0c | Profile 引擎（Claude + Codex）、状态机、工具配对 | 3–4 天 |
| 1 | 终端树 + 产品筛选 + 会话列表 | 3–4 天 |
| 2 | React Flow 执行图 + 聚合/展开 + 详情 | 5–7 天 |
| 3 | 瀑布 + 覆盖/信任矩阵 + 迟到/缺口 | 3–4 天 |
| 4 | 增量/实时、无障碍、i18n、压测 | 2–3 天 |

合计约 25–34 人日。本期先交付 0c + 1 + 2 的最小闭环（Claude/Codex），0a/0b 的契约与持久化按评审窗口推进。

---

## 11. 风险与取舍

| 风险 | 应对 |
| --- | --- |
| 同名事件串规则 | Profile 键含 product+family；纯事件名匹配禁止 |
| 十个产品过早铺开 | 只实现两个完整 Profile，其余降级 |
| 信任状态误判 | 覆盖面板区分 install/trust/policy；不用无事件推断 |
| 工具配对精度 | 优先原生 ID，缺失标 inferred |
| 跨产品伪造因果 | 不连边，只做时间重叠提示 |
| worktree 与主分支漂移 | 开发避让未提交文件；契约以主分支为准 |
| 大会话体积 | trace/正文拆分、分页、payload 上限 |
| 敏感正文越权 | 后端投影 + 测试 |

---

## 12. 待确认问题

1. 事件目录放在 `api/events/v1` 还是由 `api/gen` 生成 Go 常量？需要契约负责人确认。
2. 多产品的执行状态统一词汇是否采纳 `not_applied / would_apply / applied_verified / applied_unverified`？
3. Cursor/Cline 等未合入 adapter 是否进入本期验收？本方案按"不进入"处理。
4. 敏感正文查看是否写审计日志？
5. 目标 Claude Code 版本是否支持 `prompt_id` / `PostToolBatch` / `SessionStart.source`？

---

## 附录 A：外部实践参考

（同 v1.1，保留 React Flow、Langfuse/LangSmith/Weave/Jaeger、Claude Code Hooks、Termius/Lens/Warp/sesh 的来源与结论。）
（多厂商官方文档的联网核对在实施期按 adapter 逐个完成；仓库内 `docs/architecture/*-adapter-hooks.md` 为当前契约来源。）

---

## 附录 B：修订记录

### v1.3（交互入口修正）

Agent 会话改为**终端列表 → 终端会话页选会话 → 可观测**：`/runtime/sessions` 展示终端及运行时风险/覆盖缺口；新增 `/runtime/sessions/terminals/:endpointId`；会话深链保留并带返回终端入口。会话树接口补充终端/实例级风险与缺口计数。

### v1.2（多产品修订）

1. 明确当前产品矩阵：主分支 Claude Code + Codex，其余在 worktree/计划。
2. 将单一 Trace Profile 升级为三层归一化：事件目录 → Profile → 产品呈现。
3. Profile 键改为 `(agent_product, event_family)`，禁止按事件名跨产品匹配。
4. 新增信任状态、保真度、配对置信度三项产品上下文。
5. 明确跨产品不建因果边，只做同机/同用户/时间重叠提示。
6. 后端 P0 增加事件目录、字段透传、工具原生 ID 配对、相邻硬编码目录化。
7. 前端节点与图例改为产品感知，未知产品降级为事件时间线。
8. 阶段调整为 0a/0b/0c + 1–4，工期 25–34 人日。

### v1.1（评审后修订）

权限投影、契约冻结、聚合默认展开、trace/正文拆分、profile_id 固化、状态机落点、迟到事件、实例 ID 空间、Phase 0 拆分。

### v1.0（初稿）

终端三栏、Trace Profile、节点一致性、图/瀑布/覆盖三层、五阶段计划。

---

## 附录 C：实施进度（2026-11-01）

已落地并通过测试：

- 后端：`runtime/traceprofile.go`（Claude/Codex + Qoder/OpenClaw/WorkBuddy/Hermes/Cursor/Cline/Kilo Code/Pi 共 11 个产品 Profile；未合入产品标 `Verified=false`）与 `traceprofile_mods.go`（Mods 点事件 Profile，避免与 Hook 重复开启 session/turn）、`BuildSpansFor`（状态机、Interrupt、原生工具 ID 配对、未知事件不生成 Span、策略决定去重）、`ProjectEvents` 敏感字段投影、`/sessions/{id}/trace` 返回 `trace_profiles` 与事件窗口。
- 存储：新增迁移 `00018_runtime_event_product_context.sql`，事件保留 `product_version/adapter_version/native_agent_id/native_tool_id/native_schema_version/session_run_id`；gRPC 摄入与查询完整透传，并有存储往返测试。
- 接口：`GET /sessions/tree`（服务端终端→用户→实例→会话聚合，实例内按 limit 截断但计数完整）、`GET /sessions/{id}/events/{eventID}`（正文独立鉴权）、`GET /sessions/{id}/stream`（SSE 增量）。
- 契约：OpenAPI 冻结 `Span`、`Session.last_event_at`、`SessionTrace.runs/trace_profiles/event_total`、`TraceProfile`、`SessionRun`、`SessionTree`、`RuntimeEvent` 原生字段。
- Agent：Claude Code Hook 采集并上报 `prompt_id/tool_use_id/agent_id/agent_type/duration_ms/SessionStart.source`；`NativeToolID`/`NativeAgentID` 不再误用 transcript_path。
- 前端：**终端列表（含运行时风险/阻断/覆盖缺口）→ 终端会话页（按用户/产品选会话）→ 可观测**；会话深链带返回入口、执行图/瀑布/时间线/事件/策略/覆盖、React Flow 7 类节点、dagre 布局、聚合开关、节点详情、原始事件按需加载、活动会话 SSE 自动刷新、同终端/同用户并发会话的非因果提示、端点能力与信任矩阵。
- 测试：Go 全量 `go test ./...`（含存储、HTTP、gRPC、集成）通过；运行时含 8000 事件大会话测试；前端 34 个测试通过（含 1000 个工具 span 的图模型测试）；`tsc`、Biome、antd lint、生产构建通过。

尚未落地：

- 其余产品的实机验证与字段 schema 冻结（实现与 Profile 已完成，验证依赖真实安装）。
- 事件保留期过期态（依赖保留策略实现）。
