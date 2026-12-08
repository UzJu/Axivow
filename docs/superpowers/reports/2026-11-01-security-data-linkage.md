# 安全数据关联与调查链路优化报告

> **历史注记（2026-12-05）**：文中“Vite/Umi 控制台”为当时环境（现为 Umi Max 单应用）；运行时内置规则与规则告警已随规则引擎删除，相关“规则反馈”内容仅作历史记录，其余数据关联结论仍有效。

- 日期：2026-11-01
- 范围：运行时告警、运行时防护、Agent 会话/可观测性、终端资产、Skill、MCP
- 实际浏览器环境：本地 Backend（真实 PostgreSQL + VM 上报事件）与 Vite/Umi 控制台

## 1. 实际发现的问题与根因

| 问题 | 根因 | 处理 |
|---|---|---|
| 告警详情只能看到规则和告警证据，看不到工具实际返回 | Agent 已采集 PostToolUse/tool_response，告警抽屉只读取 PreToolUse 证据，未按 tool_use_id 关联工具结果 | 告警概览新增“实际执行结果”，按 `tool_use_id` 在会话事件中匹配 PostToolUse/PostToolUseFailure；区分“未读取”“未采集”“已采集返回” |
| 终端详情看不到关联 Skill 风险和运行时告警 | `/findings` 只支持 asset_id，没有 endpoint 维度；终端页没有风险数据源 | 新增 `/findings?endpoint_id=`（通过 endpoint_asset_observations 关联，不伪造 finding.endpoint_id）；终端抽屉新增“风险”Tab |
| Skill 详情只显示最近一台终端，无法看到全部受影响终端 | Task 查询只带最近一次 observation；资产观测已有 endpoint_id，但详情没有 hostname | 观测查询补 endpoint hostname；Skill 详情新增“受影响终端”面板，逐台列出并深链终端 |
| 从终端无法回到 Skill 检测任务 | Finding 有 assessment_run_id，但终端风险表没有展示 | 终端风险发现提供“查看检测”，跳转 `/detection/skills/tasks/:id` |
| 从会话无法定位相关告警 | 会话页只展示执行图与策略，没有按原生 session_id 查询告警 | 会话页新增“相关告警”入口；告警页支持 `?session_id=` 过滤 |
| `/detection/mcp` 是“尚未开放”空页面，但 MCP 资产/使用关系已经存在 | 路由指向空占位组件 | 复用真实 MCP Server 资产页，展示 Server、版本、终端分布、使用明细 |
| `/runtime/observability` 是“规划中”占位页 | 路由指向 `./planned` | 基于真实 Session Tree + 终端心跳实现会话/风险/覆盖缺口总览 |
| 同一 Skill 的多次检测在终端风险里重复计数（196 条） | 每次 assessment run 都产出相同规则/位置的 finding | 端点风险视图按资产+规则+文件/行+列合并；完整历史仍在任务详情 |
| Ant Design 控制台警告：Descriptions span 不匹配 | 终端抽屉一行 `span: 2` 导致列数不齐 | 改为普通单元格，浏览器 Console 0 error |
| 会话执行图把工具调用标为 inferred、无法配对 | 手工替换 Agent 二进制后只重启了 LaunchDaemon，旧 helper 进程仍持有旧代码，未写入 native_tool_id | 重启 user helper 后事件写入 `native_tool_id`，执行图由 inferred 变为 exact；升级流程本身已有 helper 重启逻辑，手工测试部署需同时重启 |

## 2. 已补齐的关联能力

### 告警 → 会话 → 工具执行结果

- 告警详情保留“事件研判 / 证据与字段 / 关联调查 / 检测规则 / 处置”。
- 告警列表新增“命中对象”列（优先展示 finding evidence，例如被删除路径），让列表不只剩规则名和状态。
- “事件研判”新增第 02 段“实际执行结果”：
  - 有 `tool_use_id` 且用户点击“读取执行结果”时读取会话 trace；
  - 匹配 PostToolUse/PostToolUseFailure，展示返回内容和耗时；
  - 没有返回事件时明确显示“未采集到工具返回”，并区分：
    - 观察模式未阻断；
    - 策略判定阻断但无工具回执；
    - 未读取 vs 未采集 vs 已采集；
  - 明确说明“阻断决定、工具未执行、执行成功”是不同事实。
- 会话页显示“相关告警 N”，点击进入按原生 session_id 过滤的告警列表。

### Skill → 终端 → 风险 → 检测任务

- `GET /api/v1/assets/{id}` 的 observations 新增 `endpoint_hostname`（join endpoints）。
- Skill 任务详情新增“受影响终端”，展示每台终端的 hostname、Agent 产品、路径、最近观测，并深链 `/inventory/endpoints?endpoint=`。
- 终端抽屉新增“风险”Tab：
  - 关联风险发现（按 endpoint 过滤，去重展示）；
  - 端点运行时告警；
  - 风险发现可跳回 Skill 检测任务；告警可跳转到端点过滤的告警列表。
- 终端列表/资产观测支持 `?endpoint=` 自动打开对应终端抽屉。

### 运行时规则反馈

- 内置规则详情新增“最近告警”，按 `protection_id` 拉取最近 5 条告警，显示严重度、执行结论、时间、原因，并可跳转到该规则的全部告警。
- 告警列表新增 `protection_id` 过滤标签。

### MCP 与可观测性

- `/detection/mcp` 现在复用真实 MCP 资产视图，不再是空占位。
- `/runtime/observability` 展示终端、会话总数、活跃会话、风险会话、覆盖缺口、AI Agent、最近心跳；数据来自 Session Tree 与终端心跳，不推断未上报字段。

## 3. 代码与接口变更

- 后端：
  - `backend/internal/inventory/asset.go`：`EndpointAssetObservation.EndpointHostname`
  - `backend/internal/storage/postgres/assets.go`：观测查询 join endpoints
  - `backend/internal/assessment/assessment.go`：`FindingFilter.EndpointID`
  - `backend/internal/storage/postgres/assessment.go`：endpoint 过滤（EXISTS 观测关联）
  - `backend/internal/transport/http/assessments.go`：解析 `endpoint_id`
  - `api/openapi/axivow.yaml`：`/findings` endpoint_id、observation endpoint_hostname
- 前端：
  - `src/pages/runtime/alerts/overview.tsx`：工具返回关联与执行结果语义
  - `src/pages/runtime/alerts/index.tsx`：endpoint/session/protection 过滤
  - `src/pages/runtime/alerts/detail-drawer.tsx`：端点深链
  - `src/pages/endpoints/index.tsx`、`service.ts`、`risk-panel.tsx`：风险 Tab、findings endpoint 查询、深链
  - `src/pages/skills/detail/affected-endpoints.tsx`、`index.tsx`、`style.less`：受影响终端
  - `src/pages/protection/runtime/index.tsx`：规则最近告警
  - `src/pages/runtime/observability/index.tsx`：真实可观测性总览
  - `src/pages/detection/index.tsx`：MCP 页面复用
  - `src/pages/assets/index.tsx`：资产观测终端深链
  - `src/components/SessionTrace/SessionObservability.tsx`：相关告警入口
  - `tests/__mocks__/umi-max.tsx`、告警测试：useSearchParams mock 与结果语义断言

## 4. Playwright 真实浏览器验收记录

使用 Playwright MCP 在 `http://127.0.0.1:8000` 登录真实控制台，连接真实 Backend/PostgreSQL/VM 事件。

| 页面/操作 | 预期 | 实际 | 结果 |
|---|---|---|---|
| Skill 检测 → release-notes-helper 任务 | 显示风险发现与受影响终端 | 显示 2 台受影响终端，含 hostname/path/最近观测 | 通过 |
| Skill 受影响终端 → 查看终端 | 打开对应终端抽屉 | `/inventory/endpoints?endpoint=76a...` 自动打开“kye的虚拟机”抽屉 | 通过 |
| 终端抽屉 → 风险 Tab | 展示关联资产风险与端点告警 | 40 条去重风险发现、6 条端点告警 | 通过 |
| 终端风险 → 查看检测 | 跳转 Skill 检测任务 | 打开 `c539488e...` 检测详情 | 通过 |
| 终端风险 → 查看告警 | 告警列表按 endpoint 过滤 | 显示“终端：kye的虚拟机”，列表为该端点告警 | 通过 |
| 运行时告警 → 高危递归删除详情 | 展示命令与实际执行结果 | 显示 `rm -rf ...`；点击“读取执行结果”后显示 PostToolUse 返回 `ok`、23ms、tool_use_id | 通过 |
| 告警 → 关联调查 | 显示会话事件、PostToolUse、tool ID | 显示 PostToolUse 与 `call_axivow_result_e2e_c` | 通过 |
| 告警 → 检测规则 Tab | 展示检测逻辑 | 显示检测逻辑与局限 | 通过 |
| 告警 → 处置 Tab | 分诊表单可用 | 显示备注与“保存分诊” | 通过 |
| 会话详情 → 相关告警 | 跳转按 session 过滤的告警 | 显示“相关告警 1”，跳转后显示“会话：axivow-result-e2e-20261101c” | 通过 |
| 会话执行图 | 工具 Pre/Post 事件配对 | 工具区间由 `inferred` 变为 `exact`，显示 26ms | 通过（重启旧 helper 后） |
| 运行时防护 → 危险递归删除详情 | 显示最近告警 | 显示 6 条最近告警及跳转入口 | 通过 |
| `/detection/mcp` | 展示真实 MCP 资产，不再空白 | 4 个 MCP Server；打开使用明细 | 通过 |
| `/runtime/observability` | 展示真实会话/覆盖数据，不再“规划中” | 终端、会话、风险会话、覆盖缺口统计及终端表格 | 通过 |
| 告警空数据 | 明确空态 | 不存在的 session_id 显示“没有符合条件的告警” | 通过 |
| Console 检查 | 无前端错误 | 告警/终端/会话/可观测性/MCP/Skill 页面 0 error | 通过 |

## 5. 验证命令

- `go test ./backend/internal/storage/postgres -run 'TestSkillStaticAssessmentEndToEnd|TestAssetSnapshotIdempotencyAndTombstone'`：通过（含 endpoint findings 过滤、hostname）。
- `go test ./backend/internal/transport/http -run TestRuntimeAlertsHTTPListAndTriage`：通过。
- `go build ./backend/...`：通过。
- `npm run tsc`：通过。
- `npx vitest run src/pages/runtime/alerts src/services/axivow/alerts.test.ts`：35 个用例通过。
- `npx biome check`：通过。
- `npm run build`：exit 0。

## 6. 尚未解决 / 真实限制

- Skill 到运行时告警还没有可靠关联键：运行时事件没有 Skill asset_id，不能仅凭名称或路径推断；当前只展示可确认的终端的、会话的关联，不伪造 Skill-告警因果。
- MCP 风险发现：当前没有 MCP 静态检测任务；终端风险页只展示已有 Skill findings，MCP 只展示资产与使用关系。
- 观测覆盖缺口来自 Session Tree/Agent 上报；终端资产覆盖仍需进入终端“发现覆盖”查看，未合并成全局覆盖率。
- 告警执行结果依赖 Agent 实际上报 PostToolUse；没有回执时明确显示未知，不推断执行成功或未执行。
- Codex/Cursor/Kilo/Cline/Hermes/OpenClaw/Qoder/WorkBuddy 的本轮浏览器验证未逐一执行；产品能力仍按已验证控制点声明。
- 会话执行图“N 条事件”与工具区间计数可能含义不同；本次只确认工具 Pre/Post 配对与 native_tool_id 写入，不修改该计数语义。
- 手工升级测试 Agent 后必须同时重启 user helper；产品升级路径已有 helper 重启代码，但测试部署脚本未自动覆盖。
