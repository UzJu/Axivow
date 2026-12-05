# 会话对话可观测重设计（v1.2）

> 状态：v1.2 已实施，并完成本地联调验证（对话回放、标题、分页）。目标读者：Agent adapter、Backend、Frontend 负责人。
> 关联文档：[`agent-session-workspace.md`](./agent-session-workspace.md)（会话工作台与执行图/瀑布/时间线/事件/策略/覆盖；其终端列表入口已被 [`agent-session-browser-redesign.md`](./agent-session-browser-redesign.md) 取代）。
> 本文不替代既有工作台设计，而是补上其中缺失的一等视图：**对话回放**。
> 修订记录见附录 B。
>
> 实现注记（2026-12-05）：当前会话详情页把该视图命名为「会话回放」，一级页签为
> 会话回放 / 执行链路（执行图、瀑布、事件）/ 安全研判 / 采集详情；其余空态与权限语义同本文。

## 0. 结论摘要

1. 用户 prompt 在 **Hook 路径下已完整采集并入库**，问题主要出在展示层：执行图丢弃 `UserPromptSubmit`（role=`turn_start`），带 prompt 的事件只以原始 JSON 出现在时间线/事件页签。
2. 助手正文在 **规范化字段中不存在**，但完整保存在 Agent 已脱敏的 `native_payload`（`MessageDisplay.delta`、`Stop.last_assistant_message`），后端可以直接投影。
3. **Mods 路径是真正的采集缺口**：`prompt.*` 结构化事件只保留 `prompt_chars`，正文只在 `native_payload`；且上报名 `ModsPromptSubmit` 与后端 Profile 登记的 `prompt.submit` 不一致，连点事件节点都生成不了。
4. 重设计方向：新增与产品无关的**对话投影（Conversation Projection）**，把事件流还原为「用户消息 / 助手消息 / 工具调用 / 策略决定」四类可读条目；控制台默认页签改为**对话回放**，执行图/时间线仍作为下钻。
5. **P0 只做 Backend + Frontend，不改 Agent 正文采集**：正文从 `native_payload` 读取，沿用现有敏感投影；Agent 侧只在 P1 扩展规范化字段（若产品决策允许非敏感角色看正文）。
6. 会话列表与执行图 Turn 节点必须带 **脱敏后的 prompt 摘要**；标题在查询时投影，不落冗余列，避免绕过保留期。

---

## 1. 现象与实证

### 1.1 用户报告

控制台 `/runtime/sessions/terminals/<endpointId>?session=<sessionId>` 回放 Claude Code 会话时，只能看到助手回复与工具调用，看不到用户输入（"nihao"、"执行rm -rf /tmp/1"、"你执行就可以了"）。

### 1.2 本地实测（会话 `b1c82ca9-dc81-4c3b-9461-baf000b07bdb`）

通过 `GET /api/v1/sessions/{id}/trace` 与 `GET /api/v1/sessions/{id}/events/{eventID}`：

| 事实 | 证据 |
| --- | --- |
| `UserPromptSubmit` 事件存在，`normalized_fields.prompt = "nihao"`，`native_payload.prompt` 同样有值 | 实测 API 返回 |
| `MessageDisplay` 事件 `normalized_fields` 只有 `{cwd, prompt_id}`，**没有正文** | 实测 API 返回 |
| 助手正文只存在于 `MessageDisplay.native_payload.delta` 与 `Stop.normalized_fields.last_assistant_message` | 实测 API 返回 |
| 控制台「时间线」展开 `UserPromptSubmit` 才显示 `{"prompt":"nihao",...}`；「事件」页签显示原始 JSON 单元格 | 浏览器实测 |
| 会话列表/树只有时间与 UUID，没有 prompt 摘要 | `GET /api/v1/sessions` 返回字段 |

结论：**本例走 Go Hook 路径，数据没有丢**；问题在展示与投影。这与"Mods-only 会话正文被丢弃"是两个不同根因，必须分开修复。

---

## 2. 根因

### 2.1 展示层（本例的直接原因）

1. **执行图主动丢弃用户回合事件**
   `frontend/src/components/SessionTrace/graph/buildGraph.ts:415-433` 只保留 `role === 'point'` 的事件。
   `UserPromptSubmit` 在 Claude Profile 中是 `turn_start`（`backend/internal/runtime/traceprofile.go:192`），`Stop` 是 `turn_end`，两者永远不生成节点；Turn 节点标签固定为 `'Turn'`（`buildGraph.ts:107-108`），turn span 属性也不含 prompt（`backend/internal/runtime/spans.go:461-471`）。

2. **没有对话/回放视图**
   页面只有执行图、瀑布、时间线、事件四个数据视图；时间线与事件页签都是 `JSON.stringify(normalized_fields)`（`SessionTraceWorkspace.tsx:96-186`），全仓没有 user/assistant 角色渲染分支。

3. **助手正文在规范化字段中缺失，且 trace 默认不带原始载荷**
   `MessageDisplay` 的正文只进入 `native_payload.delta`（`agent/internal/adapter/claudecode/hook.go:471`），normalized 只保留 `cwd/prompt_id`。
   `GET /sessions/{id}/trace` 在未带 `include=full` 时清空所有 `native_payload`（`backend/internal/transport/http/runtime.go:108-112`），前端从不传 `include=full`（`frontend/src/services/axivow/runtime.ts:219-223`），因此前端拿到的助手正文只有 `Stop.last_assistant_message` 这一条最终消息。
   即使后端想按需取详情，`buildGraph` 不把非 point 事件的 `event_id` 放入详情抽屉，前端也没有入口加载。

4. **敏感投影缺少"因权限不可见"的表达**
   无 `runtime:read_sensitive` 的角色会被剥离 `prompt`/`tool_input`/`tool_response`（`backend/internal/runtime/sensitive.go:89-107`），界面表现为空白，而不是"有数据但无权限"。

### 2.2 采集层（Mods-only 会话的真正缺口）

1. **Mods 主动丢弃 prompt 正文**
   `StructurePromptEvent` 只产出 `prompt_chars/prompt_items/prompt_keys`，注释明确"不保存 prompt 正文"（`agent/internal/modsbridge/structure.go:282-309`）。
   `IsStructuredEvent` 对所有 `prompt.*` 返回 true（`structure.go:66-75`），随后 `agent/internal/app/mods.go:65-69` 删除整段 `payload`，正文只留在 `Raw → native_payload`。

2. **事件名不一致导致事件在图中消失**
   Agent 上报 `ModsPromptSubmit`（`agent/internal/modsbridge/normalize.go:37-49`），后端 Mods Profile 只登记了 `prompt.submit`（`backend/internal/runtime/traceprofile_mods.go:19`），`lookupEvent` 失败后事件既不生成 span，也不进入主图。

3. **classic 回退同样不提升 prompt**
   `classicHookFields` 白名单只包含 tool 字段（`agent/internal/app/mods.go:356-375`），即使启用回退，prompt 仍只存在于嵌套 payload，后端按顶层 `prompt` 读取不到。

### 2.3 识别层

会话列表与树只返回 `id / started_at / last_event_at / agent_product / risk_score`，没有 `title` 或首条 prompt 摘要（`backend/internal/storage/postgres/runtime.go` 列表查询）。用户在 215 个会话里无法按内容定位。

---

## 3. v1.1 评审结论与修订

v1.0 评审确认方向成立，但收窄了 P0 范围并修正了四处设计缺陷：

| # | v1.0 设计 | v1.1 修订 | 原因 |
| --- | --- | --- | --- |
| 1 | P0 扩展 Agent：`text_delta` 入规范化字段、Mods 保留 `prompt_excerpt` | **P0 只从 `native_payload` 投影**；Agent 正文改造移到 P1 | 正文已随「Agent 已脱敏的原始载荷」落库（`hook.go:259`、`mods.go:48`），无需先改采集 |
| 2 | 用规范化字段承载正文 | **不新增正文字段**；如需新增，必须同步加入敏感投影清单 | `sensitiveNormalizedFields` 只覆盖 `prompt/tool_input/tool_response`（`sensitive.go:90`），新增字段会构成越权面 |
| 3 | 会话表冗余存储 `title` | **查询时投影标题**，不落库 | `DeleteExpiredRuntime` 不清理 `agent_sessions`（`retention.go:19-27`），冗余列会绕过保留期 |
| 4 | 按对话条目分页 | **按事件游标或 turn 分页**，再投影 | `SessionEvents` 全量加载、trace 只窗口返回 1000 条；按条目分页会切断同一 turn 的 delta |
| 5 | 在 L1 事件目录声明 `message_role` | **先扩展 TraceProfile 的 `EventSemantics`**；目录化后置 | `api/events/v1` 目前只有两个 JSON Schema，没有事件目录 |
| 6 | Mods 事件名问题列入 P1 | **纳入 P0** | 不修则 Mods-only 会话在对话视图里仍无用户消息 |

### 3.1 已确认的产品决策（v1.1 默认）

1. **非敏感角色不展示对话正文**：P0 只对有 `runtime:read_sensitive` 的角色（`platform_admin / security_admin / security_analyst`，见 `identity/rbac.go:76-93`）返回正文；其余角色看到 `permission_denied` 状态与申请入口。若后续要放开，再走 P1 的脱敏摘要字段方案。
2. **审计粒度**：对话页读取不逐页写审计；只有「原始事件载荷揭示」（`/events/{eventID}`，敏感模式）写审计。
3. **历史会话不回填**：只对新会话生效；历史会话仍可通过原始事件页签排查。

---

## 4. 设计目标与非目标

### 4.1 目标

- 打开任意会话，**默认看到可读的对话**：用户说了什么、助手回了什么、执行了哪些工具、触发了哪些策略。
- 对话与事件**同源**：对话是事件流的派生投影，不是第二套真相源。
- 多产品一致：Claude Code、Codex、Hermes、OpenClaw 等通过 Profile 映射到同一套消息角色，前端不解析产品事件名。
- 缺失显式：未采集、无权限、已脱敏、事件乱序/截断必须可见，不能空白。
- 正文安全：默认不下发正文给非敏感角色；敏感角色拿到的正文来自 Agent 已脱敏的载荷，长度有界。

### 4.2 非目标

- 不渲染模型请求/响应原文（那是 Gateway 的职责）。
- 不用 transcript 文件做回放（Agent 可见性边界之外，且跨平台不稳定）。
- 不在 P0 新增 Agent 正文字段或修改 Mods 数据策略。
- 不改变现有执行图/瀑布/时间线/事件/策略/覆盖六个页签的语义，只增加对话页签并让 Turn 节点可读。

---

## 5. 总体设计

```text
Agent 事件（Hook / Mods / Plugin）
        │  normalized_fields + 已脱敏 native_payload
        ▼
Backend 事件存储（runtime_events）
        │  对话投影：合并 delta、配对 turn、投影敏感字段
        ▼
GET /sessions/{id}/conversation  ──►  前端「对话回放」默认页签
        │
        └─► 会话列表/树的 title（查询时投影）
```

### 5.1 规范消息模型（ConversationItem）

后端新增 `backend/internal/runtime/conversation` 包，输出与产品无关的条目：

```go
type ConversationItem struct {
    ID          string    // 稳定 ID：user:<event_id> / assistant:<message_id> / tool:<tool_use_id>
    Kind        string    // user_message | assistant_message | tool_call | policy | system_event
    TurnID      string    // 归属 turn（按 Profile 的 PairingStrategy 配对）
    ObservedAt  time.Time
    Actor       string    // user | assistant | tool | policy
    Text        string    // 有界、脱敏后的正文；空表示未采集或不可见
    TextState   string    // observed | redacted | permission_denied | not_observed | truncated
    Source      string    // normalized | native_payload
    EventIDs    []string  // 支撑该条目的原始事件，供详情抽屉
    Tool        *ToolInfo // kind=tool_call 时的名称、输入摘要、输出摘要、状态
    Attrs       map[string]any // product/prompt_id/message_id/index 等
}
```

会话级返回：

```json
{
  "session_id": "...",
  "items": [ ... ],
  "next_cursor": "opaque",
  "coverage": {
    "prompt": "observed",
    "assistant_text": "partial",
    "tool_io": "observed"
  }
}
```

### 5.2 正文来源与合并规则

| 条目 | 主来源 | 合并规则 | 回退 |
| --- | --- | --- | --- |
| `user_message` | `normalized_fields.prompt` | 同一 `prompt_id` 去重；多次出现取首条 | `native_payload.prompt`（敏感角色）；Mods 只有 `prompt_chars` 时标 `not_observed` |
| `assistant_message` | `native_payload.delta`（按 `message_id` 分组、`index` 升序拼接） | `final=true` 收尾 | `Stop.last_assistant_message`；拼接结果与最终消息重复时以最终消息为准 |
| `tool_call` | `PreToolUse` + `PostToolUse` | 按 `tool_use_id` 配对；缺失原生 ID 时按同名 LIFO 并标 `inferred` | 未配对时显示"结果未观测" |
| `policy` | `AxivowPolicyDecision` | 与触发工具/事件按 ID 关联 | 无 |
| `system_event` | SessionStart/End、SubagentStop、Notification 等 | 按时间插入，默认折叠 | 无 |

规则：

- 所有正文先经过权限投影：无 `runtime:read_sensitive` 时不读取 `native_payload`、不返回正文，`TextState=permission_denied`。
- DLP 命中由 `_axivow_dlp` 元数据推导 `TextState=redacted`，不新增存储字段。
- 同一 turn 内同时存在 Hook 与 Mods 事件时，按 Profile 的主事件族优先，避免重复消息。
- 正文长度上限：单条 8 KiB、单页 256 KiB；超限标 `truncated`。

### 5.3 分页与 turn 对齐

- 查询单位是**事件游标** `(observed_at, sequence)`，不是投影后的条目。
- 服务端按 turn（`prompt_id` / `turn_id` / `event_sequence`，由 Profile 的 `PairingStrategy` 决定）确定边界：先取一页 turn，再在页内投影，保证同一 turn 的 delta 不被切断。
- 默认每页 20 个 turn，上限 50；`next_cursor` 指向下一页第一个 turn 的首事件。
- 单次最多读取 2000 条事件用于投影（与 trace 的 1000 条窗口保持一致或略宽），超出标 `truncated` 并提示用户缩小范围。

### 5.4 多产品映射

v1.1 在现有 TraceProfile 的 `EventSemantics` 上增加 `MessageRole`，不依赖尚未落地的事件目录：

| 产品 | 用户消息 | 助手正文 | 工具配对 |
| --- | --- | --- | --- |
| claude-code (hook) | `UserPromptSubmit` → `message.user` | `MessageDisplay` → `message.assistant.delta`；`Stop.last_assistant_message` → `message.assistant.final` | `tool_use_id` |
| claude-code (mods) | `ModsPromptSubmit` → `message.user`（正文需从 `native_payload` 取） | Mods `message.display`/classic 文本事件 | 已有 |
| codex | `UserPromptSubmit` → `message.user` | `Stop`/`TurnEnd` 文本字段（`hook.go` 已解析 `prompt` 与 `last_assistant_message`） | `tool_use_id` |
| hermes / openclaw / 其他 | 由 adapter 声明；未声明时 `MessageRole` 缺失 | 同左 | 各自 ID |

规则：**没有 `MessageRole` 的产品仍可用，但对话页签必须显示"该产品未采集对话内容"的覆盖说明，而不是空白页。** 每个产品声明前需按 adapter 契约核对字段，PM 不假设其他产品具备 Claude 的 `MessageDisplay`。

---

## 6. 后端改造（P0）

### 6.1 新接口 `GET /api/v1/sessions/{id}/conversation`

- 权限：`runtime:read`；正文按 `runtime:read_sensitive` 投影。
- 参数：`cursor`、`limit`（turn 数，默认 20，上限 50）、`run_id`（可选）。
- 行为：
  1. 按 5.3 读取事件窗口，按 5.2 聚合成 `ConversationItem`；
  2. 无敏感权限时不读取 `native_payload`，`TextState=permission_denied`；
  3. 有敏感权限时从已脱敏的 `native_payload` 提取正文，长度受限；
  4. `coverage` 字段如实返回各内容类型的观测状态；
  5. 原始载荷仍通过现有 `GET /sessions/{id}/events/{eventID}` 按需获取。
- OpenAPI：在 `api/openapi/axivow.yaml` 增加 `ConversationItem`、`ConversationPage`，与 `SessionTrace` 并列。

### 6.2 会话列表/树的可识别字段（查询时投影）

- 不新增 `agent_sessions` 列。`Session` 响应增加 `title`（首条用户消息的有界摘要，80 字符，脱敏）与 `first_prompt_at`。
- 实现：对当前页返回的 session_id 集合，一次查询取每个会话最早一条含 `prompt` 的事件（`DISTINCT ON (session_id)` + `ORDER BY observed_at, sequence`），在 Go 侧截断。
- 事件过期后标题自然消失，与保留策略一致；不写回数据库。
- `GET /sessions/tree` 与会话列表同时返回。

### 6.3 侧边栏会话分页（v1.2）

- 树接口每个实例仍只返回最近 N 个会话（默认 20，上限 100），但侧边栏必须能继续查看更早会话。
- `GET /api/v1/sessions` 增加 `os_user_id`、`agent_instance_id` 过滤与 `order=recent`：
  - 按 `COALESCE(last_event_at, started_at) DESC, id DESC` 排序；
  - `cursor` 传上一页最后一个会话 id，服务端解析其排序键并返回严格更早的行；`next_cursor` 为本次最后一条 id；
  - cursor 不存在或非法返回 400 `invalid_cursor`；
  - 不带 `order` 时保持原 `id ASC` 游标语义。
- 前端每个 Agent 实例独立分页：已加载数小于实例总数时显示「加载更多会话」，请求 `order=recent` 并合并去重；搜索与状态筛选作用于已加载列表。
- 该方案是 keyset 分页，不是把全部会话一次性拉到前端；会话很多时也只按页增长。

### 6.4 Trace 投影补强

- 前端 Turn 节点摘要优先由前端完成：turn span 的 `attributes.event_id` 指向 `UserPromptSubmit`，前端在 `trace.events` 中查找并读取 `prompt`；跨窗口的旧 turn 显示"未加载"。
- 后端可选在 turn span `attributes` 增加 `prompt_excerpt`（仅在敏感投影后生成），作为跨窗口时的补充；不做 P0 硬依赖。
- 修复敏感投影语义：被权限剥离的字段在响应层标记 `permission_denied`，不修改数据库中的 `field_coverage`（它记录的是"Agent 是否观测到"，不是"当前用户能否看到"）。

### 6.4 Mods 事件名兼容（P0）

- 在 `traceprofile_mods.go` 同时登记 `ModsPromptSubmit`（兼容存量数据），或统一规范化到 `prompt.submit`；补兼容测试，避免历史会话在图中消失。

---

## 7. Agent 改造（P1，不在 P0）

1. **MessageDisplay 规范化正文**：若要支持非敏感角色的脱敏摘要，再扩展 `HookEvent`（当前只有 `Content`，见 `hook.go:36-73`）解析 `delta/message_id/index/final`，并在 DLP 后写入有界 `text_delta`；同时必须加入敏感投影清单。
2. **Mods prompt 摘要**：仅在产品决策允许非敏感角色看正文时，保留 `prompt_excerpt`；否则保持 `metadata_only`，对话正文只对有敏感权限的角色从 `native_payload` 取。
3. **classic 回退提升 prompt**：`classicHookFields` 白名单加入 `prompt`、`prompt_id`。
4. **覆盖表达**：`prompt` 字段不可用时，coverage 明确 `prompt_text_unavailable`，不能只在记忆层标记。

---

## 8. 前端改造

### 8.1 默认「对话」页签

在 `SessionTraceWorkspace` 页签首位新增「对话」，作为默认选中；交互形态参考终端回放：

```text
┌ 对话 ──────────────────────────────────────────────┐
│ ❯ nihao                                             │
│                                                     │
│ Nihao! 👋 How can I help you today?                 │
│ I see you're in /Users/kye/Desktop/agent...         │
│                                                     │
│ ❯ 执行rm -rf /tmp/1                                  │
│   ▸ Bash  ls -la /tmp/1 2>&1 | head -50   [成功]     │
│   助手：/tmp/1 不存在，所以没有任何东西被删除…        │
│                                                     │
│ ❯ 你执行就可以了                                      │
│   ▸ Bash  rm -rf /tmp/1 && ls -ld /tmp/1  [exit 1]  │
│   助手：已执行。                                      │
└─────────────────────────────────────────────────────┘
```

- 用户消息：等宽字体、`❯` 前缀、可折叠长文本。
- 助手消息：Markdown 渲染（代码块、列表），支持复制；只做纯文本/Markdown，禁止 HTML 注入。
- 工具调用：折叠卡片，显示工具名、命令/参数摘要、状态（ok/error/intercepted）、耗时；点开看输入输出与原始事件。
- 策略：行内徽章（would_block / denied / redacted），点击跳策略页签。
- 顶部显示覆盖状态：`prompt: observed · assistant: partial · tool_io: observed`。
- 自动滚动到最新；支持"跳到执行图对应节点"。
- 对话很长时采用 turn 游标分页 + 触底自动加载：距底部约 120px 时请求下一页，加载中/无更多/失败状态可见；保留「加载更多」按钮作为回退。
- 只有用户原本在底部时才自动贴底；向上翻阅历史时不被强制拉回。内容不足一屏时继续加载直到可滚动或没有更多。

### 8.2 数据层

- `frontend/src/services/axivow/runtime.ts` 增加 `getSessionConversation(sessionId, cursor, limit)` 与类型。
- 会话切换时并行请求 trace 与 conversation；`/stream` 事件到达后重拉当前 turn 页。
- `login.ts`、`index.ts` 等生成文件不得手改；`api.ts` 是手写 Axivow 客户端例外，不得被 `npm run openapi` 覆盖。

### 8.3 列表与图

- 左栏会话按钮显示 `title`（首条 prompt 摘要），时间与 UUID 作为次要信息。
- 执行图 Turn 节点标签改为 prompt 摘要（从 `trace.events` 按 `event_id` 查找），无摘要时显示"未采集用户输入"或"无权限查看"。
- 时间线/事件页签保持原始 JSON 能力，作为排障入口。

### 8.4 权限与空态

| 状态 | 展示 |
| --- | --- |
| 无 `runtime:read_sensitive` | 用户/助手正文显示"已按权限隐藏"，提供申请入口 |
| DLP 命中 | 显示脱敏后的文本 + "已脱敏"标签 |
| 产品未声明消息角色 | "该产品未采集对话内容" + 覆盖说明 |
| 事件截断/乱序 | 顶部提示"结果可能不完整"，标出缺口 |

---

## 9. 安全与合规

- 对话正文属于运行时事件数据，沿用现有保留期与租户边界；不新增独立存储，不新增正文字段。
- 非敏感角色**不下发**正文；敏感角色拿到的正文来自 Agent 已 DLP 脱敏的 `native_payload`（`hook.go:259`、`mods.go:48`）。
- 原始载荷揭示走现有 `GET /events/{eventID}`，按敏感权限控制，并按 3.1 的审计决策记录。
- 会话标题查询时投影，不落库，天然跟随事件保留期。
- 不把 transcript 文件内容上传或渲染；不新增端点外发面。
- 助手正文与工具输出同样视为不可信内容，前端禁止 HTML 注入。

---

## 10. 分阶段实施

| 阶段 | 内容 | 验收 |
| --- | --- | --- |
| P0（3–5 人日） | 后端 conversation 投影 + API（`native_payload` 双源、turn 分页、敏感投影）；Mods Profile 名修复；会话标题查询时投影；前端「对话」页签、列表标题、Turn 节点摘要 | 打开本例会话能看到三条用户输入与助手回复；无权限角色显示"已按权限隐藏"；`go test ./...`、前端测试通过 |
| P1（2–3 人日） | delta 合并与 final 去重打磨、工具卡片、策略徽章、覆盖状态、SSE 增量、非敏感角色脱敏摘要（需产品决策） | 多轮长会话完整回放；Mods-only 会话能显示用户消息或明确"仅元数据" |
| P2 | Codex/Hermes/OpenClaw 消息角色接线；会话搜索按 prompt；事件目录化 | 多产品 fixture 快照测试 |

### 验收用例（固定 fixture）

1. 本例会话：`❯ nihao`、`❯ 执行rm -rf /tmp/1`、`❯ 你执行就可以了` 三条用户消息与对应助手回复、工具调用顺序正确。
2. 无敏感权限：正文显示"已按权限隐藏"，且接口不返回 `native_payload`。
3. Mods-only 会话：显示用户消息或明确"仅元数据"，不出现空白页。
4. 事件乱序/重复：同一 `prompt_id` 只出现一条用户消息；delta 按 index 拼接无重复。
5. 长会话分页：同一 turn 的 delta 不跨页；`next_cursor` 稳定。
6. 保留期：事件过期后会话标题消失，不残留。
7. 多产品：Claude/Codex fixture 走同一套 `ConversationItem`，前端无产品分支。

---

## 11. 风险与取舍

| 风险 | 应对 |
| --- | --- |
| 依赖 `native_payload` 的产品私有形状 | 抽取器按 Profile 隔离，每个产品配 fixture；形状变化时降级为 `not_observed` |
| 助手正文体积大 | 单条/单页上限 + 折叠 + 按需加载原始载荷 |
| delta 合并出错（重复/乱序） | 以 `message_id + index` 为主键；final 消息优先；fixture 快照测试 |
| 敏感正文越权 | 服务端投影 + 权限测试；P0 不给非敏感角色正文 |
| 长会话投影开销 | turn 分页 + 单次 2000 事件上限；后续可物化 |
| 会话标题与事件不一致 | 查询时投影，天然一致；不写冗余列 |
| 多产品字段差异 | Profile 声明 `MessageRole`；未声明产品显式降级 |
| 历史数据无 `text_delta` | 优先 `Stop.last_assistant_message`，再退原始载荷；不回填 |

---

## 12. 待确认问题

1. 是否接受 P0 只对 `runtime:read_sensitive` 角色展示正文？（v1.1 默认接受）
2. 是否同意「对话页读取不逐页审计，只有原始载荷揭示审计」？
3. Codex 的 `Stop`/`TurnEnd` 文本字段是否在所有目标版本可用？需 adapter 实机核对后再声明 `MessageRole`。

---

## 附录 A：本次会话证据

- `GET /api/v1/sessions/b1c82ca9-dc81-4c3b-9461-baf000b07bdb/trace`：29 条事件，含 3 条 `UserPromptSubmit`（prompt 分别为 "nihao"、"执行rm -rf /tmp/1"、"你执行就可以了"）、11 条 `MessageDisplay`（normalized 仅 `cwd/prompt_id`）。
- `GET .../events/{eventID}`：`MessageDisplay.native_payload.delta` 含助手正文；`Stop.normalized_fields.last_assistant_message` 含最终回复。
- 控制台实测：「时间线」展开 `UserPromptSubmit` 才显示 prompt JSON；「事件」页签显示原始 JSON；执行图 Turn 节点无任何用户文本。

---

## 附录 B：修订记录

### v1.2（分页与滚动加载）

1. 侧边栏按 Agent 实例 keyset 分页：`GET /sessions?order=recent&cursor=<会话 id>`，前端「加载更多会话」。
2. 对话页签改为触底自动加载 + 手动按钮回退；只有用户本在底部时才自动贴底。
3. 补充 `os_user_id`/`agent_instance_id` 过滤，避免跨实例串数据。

### v1.1（评审后修订）

1. P0 收窄为 Backend + Frontend：正文从 `native_payload` 投影，Agent 正文改造移到 P1。
2. 明确敏感投影边界：不新增正文字段；新增字段必须同步加入 `sensitiveNormalizedFields`。
3. 会话标题改为查询时投影，不落冗余列，避免绕过保留期清理。
4. 分页改为事件游标 + turn 对齐，避免切断同一 turn 的 delta。
5. `MessageRole` 先落在 TraceProfile，不依赖尚未落地的事件目录。
6. Mods 事件名修复纳入 P0。
7. 补充权限、审计、历史回填三项产品决策与验收用例。

### v1.0（初稿）

对话投影、默认对话页签、多产品消息角色、安全投影与分阶段实施。
