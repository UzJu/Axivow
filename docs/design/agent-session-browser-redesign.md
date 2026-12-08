# Agent 会话页重构设计

> 状态：方案 v1，待评审。
> 关联原型：[`docs/prototypes/agent-sessions/index.html`](../prototypes/agent-sessions/index.html)
> 关联现状：[`docs/design/agent-session-workspace.md`](./agent-session-workspace.md)
>
> 实现注记（2026-12-05）：全局会话列表与「按会话 / 按终端」切换已落地，
> `/runtime/sessions/terminals/:endpointId` 现为重定向；会话详情当前是 4 个一级视图
> （会话回放 / 执行链路 / 安全研判 / 采集详情），本文提出的 8 视图分组与上下文面板仍是提案。

## 0. 结论摘要

1. **定位**：Agent 会话是“会话浏览与可观测”入口，不是告警研判入口。告警、响应动作留在各自页面（审批中心已从产品移除）。
2. **入口**：`/runtime/sessions` 直接列会话；终端降为视图切换与筛选条件，不再要求“先选终端”。
3. **默认内容**：打开会话先看“概览”——这是什么会话、做了什么、看到了多少；之后是对话、执行图、瀑布、时间线、事件、策略、覆盖 7 个一级视图。
4. **规模**：列表是有界查询。默认不按时间筛选（全部时间，查询窗口最多 30 天）、页码分页、每页 20/50/100、最多前 200 页、固定查询快照、近似计数；不在客户端加载或重排全量数据。
5. **可观测模型不降级**：保留 Trace Profile、保真度、Hook 信任、配对置信度、7 类节点、点事件/未知泳道和覆盖矩阵。
6. **风险只做上下文**：头部给风险/阻断/缺口摘要，AI 建议明确标注“建议”，不提供研判与处置动作。

## 1. 目标与非目标

### 1.1 目标

- 按终端、OS 用户、Agent 产品、状态、时间和关键词定位会话。
- 在不加载全量数据的前提下，浏览几十万会话并保持筛选、排序、分页行为可预期。
- 看清一个会话的活动、对话、执行链路、策略决定与采集边界。
- 在无画像、未采集、未观测、未信任时如实表达，不用空值代替“安全”。
- 保留多产品、多入口、多 Profile 的可观测语义。

### 1.2 非目标

- 不在本页做告警研判、阻断或响应动作。
- 不做 Gateway 请求链路的可视化。
- 不建立跨会话、跨产品的全局因果图。
- 不承诺完整可观测：模型正文、文件内容、网络流量由其他能力覆盖。
- 不把“会话列表”做成实时日志流；实时性通过新会话提示与手动刷新表达。

## 2. 用户与核心任务

| 用户 | 核心任务 | 成功标准 |
| --- | --- | --- |
| 安全工程师 | 查看某台终端、某个用户最近在 Agent 里做了什么 | 30 秒内定位会话并看到关键工具调用与策略决定 |
| 平台管理员 | 巡检 Agent 使用情况、发现异常终端或产品 | 能按终端/产品/状态筛选，看到覆盖缺口与风险摘要 |
| 审计人员 | 按用户、时间范围回看会话并导出证据 | 查询范围、结果上限、保留期与覆盖边界清楚 |
| 开发者/运维 | 排查 Agent 执行失败或工具调用异常 | 从对话跳到执行图，看到节点状态与配对置信度 |

核心问题不是“这个会话危险吗”，而是**“这个会话发生了什么、我能看到多少、下一步去哪里看”**。

## 3. 信息架构与路由

| 路由 | 内容 | 说明 |
| --- | --- | --- |
| `/runtime/sessions` | 会话浏览器 | 主入口；左侧会话列表，右侧会话工作区，宽屏右侧上下文面板 |
| `/runtime/sessions/:id` | 会话深链 | 同一工作区，按 `id` 直接加载，不依赖列表分页 |
| `/runtime/sessions/terminals/:endpointId` | 兼容旧链接 | 302/前端重定向到 `/runtime/sessions?endpoint=:endpointId` |
| `/runtime/sessions?view=terminals` | 终端视图 | 终端表格；点击行回到按终端筛选的会话列表 |

查询参数：

| 参数 | 默认 | 说明 |
| --- | --- | --- |
| `range` | `24h` | `1h` / `24h` / `7d` / `30d`；受保留期限制 |
| `endpoint` | 空 | 终端 ID |
| `product` | 空 | Agent 产品 ID |
| `user` | 空 | OS 用户 |
| `status` | `all` | `active` / `resumed` / `ended` |
| `risk` | 空 | `has_risk` / `has_gap` / `blocked` |
| `q` | 空 | 服务端搜索：标题、会话 ID、终端、用户、产品 |
| `order` | `recent` | `recent` / `oldest` |
| `page` | `1` | 页码；超过 `max_page` 时回到最后一页并提示 |
| `page_size` | `20` | 20 / 50 / 100 |
| `as_of` | 首次查询时间 | 查询快照；翻页必须原样带回，刷新时重新生成 |
| `session` | 空 | 当前选中会话；与 `/sessions/:id` 等价 |
| `view` | `sessions` | `sessions` / `terminals` |

## 4. 页面布局

### 4.1 桌面（≥1560px）

```text
┌ 运行时安全 / Agent 会话 ────────────────────────────────────────────────────────┐
│ 会话约 12.5 万  进行中约 3,120  命中策略约 860  采集缺口约 4,200  在线终端 48/1,204 │
│ [搜索] [Agent 产品]                         [会话|终端] [近24小时] [刷新] [导出]  │
├ 会话列表 344px ──────────┬ 会话工作区 minmax(0,1fr) ─────────┬ 上下文 336px ──────┤
│ [全部][进行中][已结束]   │ 标题 / Agent / 终端 / 用户         │ 上下文             │
│ [有风险][有缺口]         │ Profile 保真度 信任 配对 Run        │ 风险               │
│ 近24h · 命中约12.5万     │ 风险摘要                            │ 检测               │
│ 第 1/6 页 · 新会话 12    │ 概览｜对话｜执行图 瀑布｜时间线 事件 策略 覆盖 │ 记忆               │
│ 进行中 / 今天 / 昨天     │                                    │                    │
│ 共 120 示例 / 页码 1..6  │                                    │                    │
└──────────────────────────┴────────────────────────────────────┴────────────────────┘
```

- 列表与上下文面板吸顶；工作区随页面滚动，避免嵌套滚动。
- 宽度预算：列表 344px，上下文 336px；三栏时工作区约 590px+。
- 上下文面板在 ≥1560px 常驻；点击图节点时切换为节点详情，返回后回到会话上下文。

### 4.2 平板（900–1559px）

- 两栏：列表 + 工作区；上下文收为右侧抽屉，顶部提供“会话信息”按钮。
- 图节点详情仍在抽屉中打开，避免挤压画布。

### 4.3 手机（<900px）

- 单栏：页面头 → 查询范围 → 会话列表（限高滚动）→ 工作区 → 上下文抽屉。
- 列表默认限高 300px，避免把工作区推到很远；用户可点击展开。
- 表格类内容（覆盖矩阵、事件）各自 `overflow-x: auto`，页面本身不横向滚动。

## 5. 会话列表：规模与查询模型

### 5.1 查询边界

| 项 | 规则 |
| --- | --- |
| 默认时间范围 | 全部时间（不按时间筛选）；查询窗口上界取服务端当前时间，刷新即可看到最新会话 |
| 最大时间范围 | 30 天；超过保留期只返回聚合，不返回逐会话 |
| 分页方式 | 页码分页：`page` + `page_size` |
| 每页大小 | 20 / 50 / 100；默认 20 |
| 最大页码 | 前 200 页；超过提示缩小时间范围或增加筛选 |
| 查询快照 | 首次查询固定 `as_of`；翻页不重新排序，新会话不顶动页码 |
| 排序 | 服务端 `last_event_at desc`（默认）或 `asc`；切换排序会重置到第 1 页并生成新快照 |
| 搜索 | 服务端执行，范围为当前筛选 + 时间范围；不做全库模糊搜索 |
| 计数 | 近似值；返回 `approx_total` 与 `count_precision: 'approx'` |
| 深分页 | 服务端把页码映射为快照内的 keyset token；不直接做大 OFFSET |

**不做的事**：不做无限滚动、不做“加载更多”、不返回全量总数、不在客户端对当前页做全局重排、不支持超过 200 页的深分页。

### 5.2 响应契约

```ts
type SessionListResponse = {
  items: SessionListItem[];
  page: number;                 // 从 1 开始
  page_size: number;            // 20 / 50 / 100
  approx_total?: number;        // 近似命中数
  page_count?: number;          // 近似总页数，最多 max_page
  max_page: number;             // 当前租户允许的最大页码，默认 200
  truncated: boolean;           // 命中超过可浏览范围
  count_precision: 'approx' | 'exact';
  as_of: string;                // 本次查询快照时间；翻页必须原样带回
  has_newer: boolean;           // as_of 之后有新会话
  query_id: string;
  server_time: string;          // 用于时间分组与相对时间
  range: { from: string; to: string };
  retention: { from: string; to: string };
};

type SessionListItem = {
  id: string;
  title?: string;
  agent_product: string;
  agent_instance_id?: string;
  surface?: string;
  product_version?: string;
  endpoint_id: string;
  hostname: string;
  os_user_id: string;
  status: 'active' | 'resumed' | 'ended';
  started_at: string;
  last_event_at?: string;
  duration_ms?: number;
  cwd?: string;
  risk_count: number;
  blocked_count: number;
  coverage_gap_count: number;
  profile_id?: string;
  fidelity?: 'L1' | 'L2' | 'L3';
  trust?: 'trusted' | 'untrusted' | 'unknown' | 'not-required';
};
```

### 5.3 列表状态

| 状态 | 展示 |
| --- | --- |
| 首次加载 | 列表骨架 8 行，保留筛选与查询范围 |
| 翻页 | 顶部细进度条；保留当前页直到新页返回；分页器显示 `第 N / M 页` |
| 页码越界 | 回到最后一页并提示“页码超出范围” |
| 超过最大页 | “最多浏览前 200 页”，提供缩小时间范围/增加筛选 |
| 有新会话 | 顶部提示“有 N 个新会话 · 刷新”；不自动插入、不顶动页码 |
| 快照失效 | 提示“查询窗口已变化”，从第 1 页重新查询并保留筛选 |
| 结果为空 | 明确当前范围与筛选；提供“清除筛选”“扩大时间范围” |
| 查询过大/超时 | “查询范围过大”，建议缩短时间或增加终端/产品筛选 |
| 无权限 | 说明缺少的权限；不渲染为空列表 |

### 5.4 排序与分组

- 排序由服务端决定；切换“最近/最早”会重置到第 1 页并生成新的 `as_of`。
- 时间分组只在**当前页**按 `server_time` 计算：进行中 / 今天 / 昨天 / 更早。
- 翻页不改变排序，不重新计算全局分组。
- 新会话不改变 `as_of`，只提示数量；用户刷新后才以新快照重新从第 1 页开始。

### 5.5 渲染

- 每页 20/50/100 个，普通列表渲染即可，不需要虚拟滚动。
- 分页器固定在列表底部：页码、上一页/下一页、每页条数、跳页输入。
- 列表宽度 344px 时使用紧凑分页；页数多时用省略号，避免按钮铺满。
- 每行必须可键盘聚焦；`aria-pressed` 表示当前选中；分页器有 `aria-current="page"`。

### 5.6 终端视图

- `view=terminals` 使用全宽表格：终端、状态、系统、Agent 产品、会话数、风险/缺口、最近活动。
- 点击终端行 → 返回 `view=sessions&endpoint=...`，列表只显示该终端会话。
- 终端详情不做独立页面；需要时用抽屉展示终端身份、Agent 版本、能力快照与覆盖摘要。

## 6. 会话工作区

### 6.1 会话头部

必须包含：

- 标题或首个 prompt 摘要；无标题时显示会话 ID 短码。
- Agent 产品、版本、surface。
- 终端、OS 用户、工作目录、开始时间、时长。
- Profile ID、保真度、Hook 信任、配对策略、Run 数量。
- 风险/阻断/缺口摘要与相关告警入口。
- 操作：复制链接、打开终端（筛选）、更多。

头部不提供“研判”“阻断”等动作。

### 6.2 一级视图

| 一级视图 | 分组 | 内容 | 默认 |
| --- | --- | --- | --- |
| 概览 | 总览 | 会话摘要、活动摘要、最近活动、可观测画像、覆盖边界、风险上下文、相关入口 | 是 |
| 对话 | 阅读 | 采集到的用户输入、助手正文、工具调用、策略提示；未采集内容明确占位 | 否 |
| 执行图 | 链路 | 节点、子 Agent、策略决定、点事件、未知泳道；节点详情进上下文面板 | 否 |
| 瀑布 | 链路 | 按时间比例的执行区间与状态；策略零长度、点事件按时间归属 | 否 |
| 时间线 | 证据 | 按时间排序的事件摘要 | 否 |
| 事件 | 证据 | 原生事件名、产品、surface、时间、normalized_fields；未知字段保留 | 否 |
| 策略 | 证据 | 动作、规则、控制点、执行状态、时间 | 否 |
| 覆盖 | 证据 | 事件矩阵、端点能力与信任、字段覆盖 | 否 |

分组用竖向分隔线表达：概览 ｜ 对话 ｜ 执行图 瀑布 ｜ 时间线 事件 策略 覆盖。所有视图一次点击直达；窄屏溢出时使用 antd Tabs 的 `more` 折叠菜单，不做横向滚动。

### 6.3 概览

- **会话摘要**：产品、surface、状态、一句话目的；按钮“查看对话”“查看执行图”。
- **活动摘要**：轮次、工具调用、文件读取、策略决定、相关告警、采集缺口。
- **最近活动**：基于事件的可读时间线；不编造未采集的正文。
- **可观测画像**：Profile、保真度、信任、轮次/工具/子 Agent 配对、未识别事件数。
- **覆盖边界**：用户输入/助手正文/工具调用/工具结果四态；链接到完整覆盖矩阵。
- **风险上下文**：AI 评分标注“建议”；同时列出运行时风险、实际阻断、敏感数据；不是策略决定。
- **相关入口**：相关告警、策略决定、采集覆盖、导出证据。

### 6.4 对话

- 按实际采集状态展示：
  - 用户输入已采集 → 显示 prompt；未采集 → “用户输入未采集”。
  - 助手正文已采集 → 显示正文；未采集 → “助手正文未采集”，只展示工具调用与事件。
  - 工具结果未观测 → 工具卡片标注“结果未观测”，不推断成功/失败。
- 每条工具调用显示工具名、参数摘要、状态、配对置信度，并可跳转到执行图节点。
- 策略决定用醒目但不误导的标注：动作、规则、控制点、**端点确认的执行状态**。
- 顶部覆盖条：覆盖描述采集能力，不代表安全通过。

### 6.5 执行图与瀑布

**节点类型（固定 7 类）**

| kind | 来源 | 展示 |
| --- | --- | --- |
| `session` | session_start/end | 生命周期根节点 |
| `turn` | turn_start/end | 轮次容器 |
| `tool` | tool_start/end | 工具调用，区间节点 |
| `subagent` | subagent_start/end | 子 Agent，可嵌套工具 |
| `policy` | policy_decisions | 零长度节点 |
| `event` | role=point | 点事件，虚线，按时间归属到最近开放 Span |
| `unknown` | 不在事件目录 | 未知泳道，不参与主图 |

**图交互**

- 图 / 瀑布切换，读取同一份派生数据，不重复请求。
- 节点点击 → 上下文面板显示节点详情：类型、原生事件、状态、配对置信度、Profile、保真度、信任、字段覆盖、关联策略。
- 聚合：默认展开；聚合为显式开关；含 deny/redact 的节点永不聚合；单个工具不聚合；聚合节点保留 members。
- Run 切换；迟到事件不重排已读内容，只提示。
- 跨产品提示：同终端、同用户、时间重叠时提示“另有 Codex 会话同时活跃”，可跳转，但不连边。
- 无 Profile：不生成图，显示“该产品尚未接入执行链路画像”，只保留事件时间线。
- 图例必须包含 7 类节点、状态、虚线与配对口径。

**状态机**

`running / ok / error / interrupted / incomplete / unknown`：

- 有 start 有 end → ok/error/interrupted。
- 有 start 无 end，会话 active → running。
- 有 start 无 end，会话结束 → incomplete。
- 完全没观测到 → 只进覆盖矩阵。
- Profile 版本不匹配 → unknown。

### 6.6 时间线、事件、策略、覆盖

- **时间线**：按时间排序的事件摘要，标注已观测/未知。
- **事件**：原生事件名、产品、surface、时间、normalized_fields；未知字段原样保留。
- **策略**：动作、规则、控制点、执行状态、时间；区分策略判定与实际执行。
- **覆盖**：
  - 事件覆盖矩阵：事件、角色/节点、观测次数、能力状态、原因。
  - 端点能力与信任：install / trust / integrity / enforce / subagent。
  - 字段覆盖：session_id、turn 配对键、tool 配对键、agent_id、product_version、native_schema_version。
  - 明确 unknown / unsupported / missing / not_applicable，不按安全处理。

### 6.7 上下文面板

| 页签 | 内容 |
| --- | --- |
| 上下文 | 身份、版本/入口、Profile、保真度、信任、配对、Run/迟到事件、终端、用户、工作区 |
| 风险 | AI 建议、策略判定、相关告警；明确“建议”与“事实” |
| 检测 | AI 语义检测结论、置信度、处置入口（跳转，不在本页执行） |
| 记忆 | 轮次、片段、构建状态、摘要、重建入口 |

窄屏下为右侧抽屉；打开抽屉时焦点移入，关闭后回到触发按钮。

## 7. 可观测语义约束

1. 产品决定语义：事件名只做索引，匹配键是 `(agent_product, family, surface)`。
2. 保真度不可隐藏：L1/L2/L3 必须在会话头部、节点详情与覆盖面板可见。
3. 信任不可省略：未信任不能被解释为“没有动作”。
4. 配对置信度不可省略：`exact` / `inferred` / `none` 必须与节点一起展示。
5. 未知事件不可丢弃：保留原始字段，进入 unknown 泳道与事件表。
6. 未观测不可当作失败或成功：只显示 `not_observed` / `incomplete` / `unknown`。
7. 跨产品不建因果边：只做同机、同用户、时间重叠提示。
8. 策略判定、Hook 运行状态、实际执行结果三层分开。
9. 覆盖缺口与运行时风险分开计数。
10. 无 Profile 的产品只展示事件，不生成执行图。

## 8. 状态与空态

| 场景 | 展示 |
| --- | --- |
| 无会话 | “近 24 小时没有会话”，提供扩大时间范围/清除筛选 |
| 页码超过上限 | “最多浏览前 200 页”，提供缩小范围 |
| 有新会话 | 顶部提示，不自动插入 |
| 无 Profile | 只展示事件时间线；不生成图 |
| Hook 未安装/未信任/被禁用 | 覆盖面板区分 install/trust/policy，不用“无事件”代替 |
| 能力不支持某事件 | unsupported + 原因 |
| 事件版本与画像不匹配 | 顶部提示 + unknown |
| 无权限 | 权限提示，不渲染为空 |
| 采集缺口 | `AxivowCoverageGap` + 原因 |
| 迟到事件 | “迟到插入”提示，不重排已读 |
| 深链无权限 | 无权访问页 |

## 9. 关键流程

**A. 定位一个会话**

1. 进入 `/runtime/sessions`，默认全部时间、最近活动；可显式选择时间范围。
2. 输入终端/用户/产品/关键词，或切换到终端视图下钻。
3. 结果超过 200 页时提示缩小范围；通过页码翻页浏览，翻页保持同一 `as_of` 快照。
4. 点击会话 → 概览；列表选中状态与 URL `session` 同步。

**B. 看 Agent 做了什么**

1. 概览看活动摘要与最近活动。
2. 进入对话看已采集的输入/工具调用；未采集内容明确占位。
3. 进入执行图或瀑布看节点、子 Agent、策略决定；点击节点看详情。
4. 进入时间线/事件/策略/覆盖看原始事件、执行状态与覆盖矩阵。

**C. 深链/审计**

1. 打开 `/runtime/sessions/:id`，直接读取会话，不依赖列表分页。
2. 记录查询范围、当前页码/每页条数、`as_of`、保留期与覆盖边界。
3. 导出证据时携带 query_id、`as_of` 与会话 ID。

**D. 无画像产品**

1. 会话仍可浏览，显示事件时间线与覆盖矩阵。
2. 执行图页显示“未接入画像”，不生成空图。

## 10. 数据与 API 契约

### 10.1 列表

`GET /api/v1/sessions`（当前列表路径；不要写成 `/runtime/sessions` API）

参数：`range, endpoint_id, agent_product, os_user_id, status, risk, q, order, page, page_size, as_of`

返回：`SessionListResponse`（见 5.2）。

### 10.2 摘要

`GET /api/v1/sessions/summary`

参数：与列表相同的筛选 + `range`。

返回：

```ts
type SessionSummary = {
  approx_total: number;
  approx_active: number;
  approx_risky: number;
  approx_coverage_gaps: number;
  online_endpoints: number;
  total_endpoints: number;
  count_precision: 'approx';
  server_time: string;
  query_id: string;
};
```

### 10.3 新会话计数

`GET /api/v1/sessions/new-count?since=<as_of>&filters=...`

- 只返回 `as_of` 之后的新会话数量与 `latest_as_of`，不返回行。
- 前端每隔 30–60 秒或用户手动刷新时读取；不做自动插入。
- 若已有 SSE 通道，可复用，但只更新计数。

### 10.4 会话详情

当前已实现的读取接口：

- `GET /api/v1/sessions/{id}/trace`
- `GET /api/v1/sessions/{id}/conversation?cursor=...`（消息流内部分页，与会话列表页码无关）
- `GET /api/v1/sessions/{id}/events/{eventID}`、`GET /api/v1/sessions/{id}/stream`

方案中的 `GET /api/v1/sessions/{id}`（单会话摘要）与 `GET /api/v1/sessions/{id}/coverage` 尚未实现；覆盖信息当前由 Trace 事件、会话树与端点能力组合表达。

要求：

- 详情接口按 `id` 直接读取，不依赖列表。
- Trace 返回 `trace_profiles`、`interval_profile_id`、`runs`、`spans`、`events`、`policy_decisions`。
- 覆盖接口（实现后）返回事件矩阵、端点能力、字段覆盖；无 Profile 时返回空矩阵 + 原因。
- 权限：会话读取、对话读取、原始事件读取分开授权。

### 10.5 保留与性能

- 会话列表只查询保留期内数据；超期返回 `retention` 边界与聚合。
- 搜索在服务端执行，必须有超时与最大扫描量；超限返回 `query_too_broad`，由前端提示缩小范围。
- 当前实现使用有界 `LIMIT/OFFSET`（最多 200 页）；接口保持页码语义，后续可替换为快照内 keyset token，客户端不变。
- 深分页最多 200 页；超过返回 `page_out_of_range`，由前端提示缩小范围。
- 计数为近似；需要精确值时单独查询，并接受更高延迟。

## 11. 组件与实现建议

### 11.1 前端拆分

```text
pages/runtime/sessions/
├── index.tsx                 # 路由入口、视图切换
├── SessionBrowser.tsx        # 列表 + 查询范围 + 分页
├── SessionWorkspace.tsx      # 头部 + 页签 + 内容
├── SessionInspector.tsx      # 上下文/风险/检测/记忆
├── use-session-query.ts      # 页码查询、as_of 快照、取消、keepPreviousData
├── use-session-summary.ts    # 近似计数
├── use-new-sessions.ts       # 新会话计数
└── model.ts                  # 分组、格式化、URL 状态
```

复用现有：

- `components/SessionTrace/SessionTraceWorkspace.tsx` 的页签内容拆分后复用。
- `Conversation/`、`Waterfall.tsx`、`CoveragePanel.tsx`、`graph/` 保留。
- `TraceDetailDrawer` 改为上下文面板的节点详情视图，保留 `inline` 模式。

### 11.2 antd 组件清单

> 版本以仓库 `antd ^6.6.7` 为准；API 已用 `@ant-design/cli` 的 `antd info` / `antd doc` 核对。

| 区域 | 组件 | 用途 | antd 6 注意点 |
| --- | --- | --- | --- |
| 页面骨架 | `Flex`、`Card`、`Typography`、`Divider` | 页面纵向布局、面板、标题与说明、分组线 | 纵向布局优先 `Flex vertical gap`；`Card` 用 `variant="outlined"` |
| 顶部操作 | `Segmented`、`Select`、`Button`、`Dropdown`、`Tooltip` | 会话/终端切换、时间范围、刷新/导出、更多操作、解释性提示 | `Segmented` 用 `options/value/onChange` |
| 摘要 | `Statistic`、`Tag`、`Badge` | 会话总数/进行中/风险/缺口、状态徽标 | 近似值在 `title` 旁标“近似”，不要把 Tag 当唯一状态表达 |
| 筛选 | `Input.Search`、`Select`、`Segmented`、`Tag` | 关键词、产品/状态/终端、快捷筛选、已选筛选 chip | 搜索防抖 300ms；`Input.Search` 的 `onSearch` 与 `allowClear` |
| 会话列表 | `List`、`Pagination`、`Skeleton`、`Empty`、`Typography`、`Tooltip` | 富文本行、页码分页、首屏骨架、空态、上限/新会话提示（辅助文字）、截断说明 | `List` 的 `pagination` 可关掉，底部单独放 `Pagination` |
| 分页 | `Pagination` | 页码、上一页/下一页、每页条数、跳页 | `showTotal(total, range)`、`showSizeChanger`、`showQuickJumper`；窄屏用 `simple` |
| 工作区 | `Tabs`、`Flex`、`Card` | 8 个一级视图、内容布局、内容面板 | `Tabs` 用 `items`；溢出默认收进 `more` 折叠菜单；分组分隔线需自定义 `renderTabBar` 或 tab 前置样式 |
| 概览 | `Descriptions`、`Timeline`、`Statistic`、`Typography`、`Button`、`Tag` | 会话/画像字段、最近活动、风险分数、覆盖提示（辅助文字）、跳转入口 | `Descriptions` 用 `items` + 响应式 `column` |
| 对话 | `Typography`、`Collapse`、`Empty`、`Spin`、`Tag` | 消息正文、工具详情折叠、未采集/策略提示、空态、加载、状态 | 未采集正文用占位块或辅助文字，不伪造内容 |
| 执行图 | 现有 React Flow `TraceCanvas`；`Button`、`Switch`、`Select`、`Dropdown`、`Tooltip`、`Tag`、`Empty` | 画布、适应画布、聚合开关、Run 选择、节点操作、状态、无画像降级 | 不新增图形库；沿用 `graph/` |
| 瀑布 | 现有 `Waterfall`；`Tooltip`、`Tag` | 时间比例条、状态提示 | 保持现有派生数据与配色 |
| 时间线 | `Timeline`、`Tag` | 事件摘要与状态 | `Timeline` 用 `items` |
| 事件 | `Table`、`Tag`、`Typography`、`Tooltip` | 原始事件、字段、未知字段保留 | `Table` 用 `size="small"`、`scroll={{ x: ... }}`；不需要 `virtual` |
| 策略 | `Table`、`Tag` | 动作、规则、控制点、执行状态 | 策略判定与实际执行分列表达 |
| 覆盖 | `Table`、`Tag`、`Descriptions` | 事件矩阵、能力与信任、字段覆盖 | 表格放 `overflow-x:auto`；用 `Tag` 表达 supported/unknown/missing |
| 上下文面板 | `Drawer`、`Tabs`、`Descriptions`、`Tag`、`Collapse`、`Empty`、`Button` | 窄屏抽屉、上下文/风险/检测/记忆、字段、空态 | `Drawer` 用 `destroyOnHidden`（`destroyOnClose` 已不推荐） |
| 反馈 | `App.useApp()`、`Result`、`Skeleton`、`Spin` | message/modal、无权限/404、骨架、局部加载 | 用 `App` 上下文，避免静态 `message` 脱离主题/上下文 |
| 空态/错误 | `Empty`、`Alert`、`Result` | 无会话、查询超限、快照失效、无权限 | `Alert` 用 `title`（`message` 已废弃） |

**不建议使用**：

- 用 `Table` 直接承担 10 万级列表：分页仍由服务端负责，`Table` 只渲染当前页。
- 用 `Tabs` 承载 7 个以上重内容视图而不拆分：每个视图独立组件，必要时对重视图使用 `destroyOnHidden`。
- 用前端 `Select` 一次加载全部终端/产品选项：选项也应由服务端搜索或按权限裁剪。

### 11.3 性能

- 会话列表按页渲染，每页最多 100 个；普通渲染即可，不需要虚拟滚动。
- TanStack Query 使用稳定的 query key：`[range, filters, order]`；`keepPreviousData` 保留旧结果。
- 搜索、筛选、翻页请求可取消；快速切换时丢弃过期响应。翻回已访问页可命中同一 `as_of` 的缓存。
- 新会话计数与列表查询分离；SSE 只更新计数，不触发列表重排。
- 会话详情按 `id` 缓存；列表刷新不重建详情。
- 图数据按 `sessionId + run` 缓存；切换页签不重复请求。

### 11.4 无障碍

- 状态不能只靠颜色：风险/阻断/缺口/未知都有文字或图标。
- 列表行使用 `aria-pressed`；页签使用 `role=tablist` / `aria-selected`。
- 抽屉打开时焦点移入，关闭后回到触发按钮；`Esc` 关闭。
- 图节点可键盘聚焦与打开；画布提供“适应画布”“放大/缩小”按钮。
- 尊重 `prefers-reduced-motion`；不使用持续动画表达状态。
- 表格有 caption 或 `aria-label`；覆盖矩阵的原因列不截断关键信息。

## 12. 验收标准

### 12.1 功能

- 可从列表、终端筛选、深链三种方式打开会话。
- 筛选/排序/搜索均触发服务端查询；URL 可分享并恢复状态。
- 页码超过 200 页时显示上限提示与缩小范围入口。
- 新会话只提示，不自动插入。
- 会话头部显示 Profile、保真度、信任、配对、Run。
- 执行图包含 7 类节点；无 Profile 时降级为事件时间线。
- 覆盖矩阵包含事件、能力、字段三层，并区分 supported/unsupported/unknown/missing。
- 对话对未采集正文/结果明确占位。

### 12.2 规模

- 近 24 小时 10 万+ 会话下，首屏只请求当前页（默认 20 条），P95 响应时间符合后端预算。
- 单页最多 100 条，最多 200 页；不因翻页或筛选在客户端加载全量数据。
- 切换筛选时取消过期请求，旧结果保留到新结果返回。
- 新会话提示不导致列表跳动。

### 12.3 可观测诚实性

- 未观测、未采集、不支持、未信任、权限不足不合并成“无风险”。
- 策略判定、Hook 运行状态、实际执行结果分开表达。
- AI 建议不描述为策略决定。
- 未知事件保留原始字段。

## 13. 待确认决策

1. 默认时间范围是否就是 24 小时？是否需要“最近 1 小时”作为默认？
2. 每页 20/50/100 与最多 200 页是否合适？是否需要按租户配置？
3. 近似计数是否可接受？哪些数字必须精确（例如当前筛选命中数）？
4. 会话列表是否需要按终端/项目/Agent 实例分组，还是保持时间分组？
5. 默认页签是否保持“概览”，还是直接进入“对话”？
6. 新会话提示是否需要“自动追加”开关，还是永远手动刷新？
7. 终端是否需要独立详情页，还是抽屉 + 筛选足够？

## 14. 与现有设计文档的关系

本方案**取代** `agent-session-workspace.md` 中：

- 5.1 路由与入口模型（终端列表作为主入口）。
- 5.2 终端列表布局与终端会话页布局。
- 5.3 终端列表与会话选择。
- 6.1 终端列表与终端会话页交互。

本方案**保留并强化**：

- 4.x 的 Profile、保真度、信任、配对、节点类型与状态机。
- 6.2 图交互、6.3 节点详情、6.4 状态与空态。
- 7 的视觉规范（主色、语义色、产品图标与徽章）。
- 覆盖矩阵与“未观测不等于未发生”的表达。
