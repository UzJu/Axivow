# 运行时告警语义与可观测性修正报告

> **历史注记（2026-12-05）**：文中的运行时防护规则目录、规则中文说明与 `GET/PUT /api/v1/runtime-protection` 接口已随规则引擎删除；告警现由 AI 语义检测结论投影与 always-on 自保护联锁产生（见 `backend/CLAUDE.md`），本报告的本地化、执行图与执行结果语义修正其余部分仍有效。

- 日期：2026-11-02
- 范围：运行时告警详情、运行时防护规则、Agent 会话执行图、终端风险面板、可观测性、MCP 页面
- 环境：本地 Backend（真实 PostgreSQL + VM 上报事件）、Umi 控制台 `http://127.0.0.1:8000`
- 基线：`docs/superpowers/reports/2026-11-01-security-data-linkage.md` 中已完成的数据关联能力保持不变

## 1. Skills 可用性确认

| Skill | 是否可用 | 实际使用 |
|---|---|---|
| `goal` | 不存在 | 未调用，未假装调用 |
| `ui-ux-pro-max` | 可用 | 已调用；检索状态语义、紧凑标签与渐进披露规则 |
| `ant-design` | 可用 | 已调用；按规范查询组件 API |
| `antd` | 可用（另含 `frontend:antd` 作用域版本） | 已调用；`antd info`、`antd lint` 校验 Alert/Tooltip/Tag/Descriptions |

## 2. 本轮发现的问题与根因

| 问题 | 根因 | 影响 |
|---|---|---|
| 告警“证据与字段”显示“端点执行状态：未执行”，但同一条告警读取工具返回为 `ok` | 前端把 `execution_status=not_applied` 直接映射为“未执行”。该字段表示“策略决定未应用”，不表示工具未执行 | 直接违反“观察模式未阻断 ≠ 未执行”，会把已执行的危险操作误读为未发生 |
| Agent 会话执行图触发 React Flow `Parent node ... not found` 警告 | 父子区间开始时间相同，`sortedSpans` 按 `span_id` 排序把 `policy` 子节点排在 `tool` 父节点前；`parentId` 无条件写入 | 执行图父子关系可能渲染异常，并污染 Console |
| 会话头部“3 条事件”与执行图“0 条事件”冲突 | 前者是原始事件总数，后者是点事件数量；工具调用以 Pre/Post 区间呈现 | 用户会误以为事件未进入执行图 |
| “关联策略决策”表直接显示 `would_block`、`not_applied`，判定依据为英文原句 | 前端直接渲染后端枚举和检测器原文 | 中文页面英文堆叠，状态难以理解 |
| 规则详情“严重度”显示 `high`；默认模式显示 `Observe`/`Block`；发布提示为“已发布 Observe 策略” | 状态枚举未本地化 | 同一状态在告警页与规则页表达不一致 |
| 告警“命中依据”只有英文检测器原因 | 规则中文说明未进入告警目录（catalog），前端只能展示 `alert.reason` | 用户需要自行翻译才能理解命中原因 |
| 终端风险面板只显示 `path.traversal`、状态 `open`、类型 `skill` | 未复用已有的 `categoryName`、`findingStateLabels` 映射 | 终端风险难以快速理解 |
| 可观测性页状态显示 `offline`；“覆盖缺口”无定义 | 状态只映射了 `online`，缺口无解释 | 同一状态中英混用，指标易被误读为已确认风险 |
| MCP 页面标题为“MCP 检测”，但平台没有 MCP 静态检测任务；“覆盖完整”易被理解为安全覆盖完整 | 页面复用资产视图，未声明能力边界 | 用户可能把资产清单误认为安全检测结论 |
| 终端抽屉显示 `Installation ID`、`Spool` | 技术字段未提供中文名称 | 中文页面可读性不足 |
| 运行时防护页测试无法运行（0 test） | 测试 mock 缺少 `getCsrfToken`/`request` 导出 | 该页长期没有实际回归测试 |

## 3. 已修复内容

### 3.1 检测结论与执行结果分离

- `alertEffectMeta.not_applied` 从“未执行”改为“策略未应用”，并补充说明：规则已命中，但策略决定未应用到运行时；工具是否执行必须依据工具返回。
- 告警详情字段名从“端点执行状态”改为“策略落地状态”，与 `execution_status` 的真实语义一致。
- “事件研判”中“读取执行结果”逻辑保持不变：有 `tool_use_id` 时读取 PostToolUse/PostToolUseFailure；未读取、未采集、已采集分别表达。

### 3.2 执行图父子顺序与计数语义

- `buildGraph` 返回前执行稳定的“父先于子”排序；不删除 `parentId`，保留真实层级。
- 新增单测：父子区间同刻且子节点 `span_id` 字典序靠前时，父节点仍排在子节点之前。
- 执行图计数改为“N 个点事件”，并新增说明：事件都用于构成执行区间时，点事件为 0 不代表没有事件。
- 会话头部“N 条事件”改为“N 条原始事件”。

### 3.3 中文表达与状态一致性

- 告警“关联策略决策”：`would_block` → 建议阻断（未应用）、`not_applied` → 策略未应用；原始枚举保留在 `title`；“判定依据”改为“检测器判定原文”。
- 规则详情：严重度使用中文标签；默认/当前模式统一为“观察/拦截”；发布提示改为“已发布观察策略/已发布拦截策略”。
- 规则“最近告警”增加说明：列表中的原因是检测器上报的原始英文依据，规则中文说明见抽屉底部。
- 告警“命中依据”优先显示规则中文说明，英文原因明确标注为“检测器上报的原始原因（英文）”。
- 终端风险面板复用 `categoryName`、`findingStateLabels`：如 `path.traversal` → 敏感路径访问、`open` → 待处理；资产类型显示 Skill。
- 可观测性页 `offline` → 离线；“覆盖缺口”增加 Tooltip，说明它是 Agent 上报的未观测项，不等于已确认风险。
- 终端抽屉 `Installation ID` → 安装 ID；`Spool` → 待发送队列（Spool），列表列头增加解释。
- MCP 页面新增能力边界提示；列名改为“工具清单”“观测 / 审批”，状态改为“清单已采集 / N 个采集缺口”，避免把资产覆盖误读为安全覆盖。

### 3.4 测试修复

- `protection/runtime/index.test.tsx` 补齐 `@umijs/max` 与 API mock 的 `request`、`getCsrfToken`、`setCsrfToken`，并更新中文模式断言。该测试由“无法加载、0 test”恢复为 36 个用例全部通过。

## 4. 涉及文件

本轮实际修改：

- `frontend/src/components/SessionTrace/graph/buildGraph.ts`
- `frontend/src/components/SessionTrace/graph/buildGraph.test.ts`
- `frontend/src/components/SessionTrace/graph/TraceCanvas.tsx`
- `frontend/src/components/SessionTrace/SessionTraceWorkspace.tsx`
- `frontend/src/pages/runtime/alerts/model.ts`
- `frontend/src/pages/runtime/alerts/model.test.ts`
- `frontend/src/pages/runtime/alerts/detail-drawer.tsx`
- `frontend/src/pages/runtime/alerts/investigation.tsx`
- `frontend/src/pages/endpoints/index.tsx`
- `frontend/src/pages/endpoints/risk-panel.tsx`
- `frontend/src/pages/runtime/observability/index.tsx`
- `frontend/src/pages/protection/runtime/index.tsx`
- `frontend/src/pages/protection/runtime/index.test.tsx`
- `frontend/src/pages/mcp/index.tsx`
- `frontend/src/services/axivow/alerts.ts`

未修改后端、数据库、API 契约与数据采集逻辑；上一轮的后端关联改动保持原状。

## 5. 真实浏览器验收记录

使用 Playwright MCP 在真实控制台逐项点击验证：

| 页面/操作 | 预期 | 实际 | 结果 |
|---|---|---|---|
| 会话详情执行图 | 不再出现 Parent node 警告 | Console 仅剩 React Flow attribution 提示，0 error | 通过 |
| 会话执行图计数 | 显示点事件口径并解释 | “2 个区间 · 0 个点事件”，附“点事件为 0 不代表没有事件” | 通过 |
| 告警 → 证据与字段 | 中文规则说明 + 原文标注 + 正确落地状态 | 显示“rm -rf 指向…”；“检测器上报的原始原因（英文）”；“策略落地状态：策略未应用” | 通过 |
| 告警 → 关联调查 | 枚举中文化且保留原值 | “建议阻断（未应用）”“策略未应用”“检测器判定原文” | 通过 |
| 规则详情 | 严重度中文、最近告警有说明 | “严重度：高危”；“原因为检测器上报的原始英文依据…” | 通过 |
| 终端抽屉 → 风险 | 风险类别与状态中文 | “敏感路径访问”“危险命令执行”“疑似 API Key 泄露”“待处理” | 通过 |
| 终端抽屉 → 概览 | 技术字段中文名 | “安装 ID”“待发送队列（Spool）” | 通过 |
| 可观测性 | 离线状态与缺口说明 | 显示“离线”；覆盖缺口列含解释 Tooltip | 通过 |
| MCP 检测 | 声明无静态检测能力 | 显示能力边界 Alert；“工具清单：清单已采集” | 通过 |
| Skill 检测 → 受影响终端 | 2 台终端及路径 | 显示 2 台、SKILL.md 路径、最近观测 | 通过 |
| 受影响终端 → 终端抽屉 | 自动打开并定位风险 | 打开“kye的虚拟机”，默认风险页签 | 通过 |
| 终端风险 → 查看检测 | 返回同一检测任务 | 回到 `01f29983…` 检测详情 | 通过 |
| 终端风险 → 查看告警 | 按端点过滤 | 显示“终端：kye的虚拟机”，共 6 条 | 通过 |
| 告警 → 打开完整会话 | 跳转到对应会话 | 打开 `dfbfd60b…` 会话详情 | 通过 |
| 会话 → 相关告警 | 按原生 session_id 过滤 | 显示“会话：axivow-result-e2e-20261101c”，共 1 条 | 通过 |
| Console 检查 | 无前端错误 | 告警、终端、可观测性、MCP、运行时防护、会话页面均 0 error | 通过 |

## 6. 静态与自动化验证

- `npx tsc --noEmit`：通过（exit 0）。
- `npx vitest run`：17 个测试文件、192 个用例全部通过。
- `npx biome check`（相关目录）：通过。
- `npm run build`：exit 0。
- `npx antd lint src/pages/runtime/alerts --format json`：0 issues。
- `npx antd lint ./src`：仅 5 项既有告警（`requestErrorConfig.ts`、`install-drawer.tsx`、`user/login`），均不在本轮修改文件内。
- `go build ./...`：通过。本轮未改后端；后端单测未在本次会话重跑。
- 环境事件：在 dev server 运行期间执行 `npm run build` 后，dev server 出现 utoopack 缓存冲突（`/umi.js` 返回 HTML）。已按 `frontend/CLAUDE.md` 停止进程、清理 `.turbopack`/`src/.umi`/utoopack 缓存并只启动一个 `npm run dev`；重启后会话页复查 0 error。

## 7. 尚未解决与真实限制

- **Skill → 运行时告警仍无可靠因果键**：运行时事件没有 Skill `asset_id`；`Skill` 工具调用只带有 `tool_input.skill` 名称。当前数据中唯一可确认的 Skill 调用为 `update-config`，它没有对应的已观测 Skill 资产。因此没有按名称强行关联，告警详情只展示可确认的端点与会话关联。
- **MCP 静态安全检测尚未实现**：页面已明确声明只展示资产与使用关系，不把“清单已采集”表述为安全通过。
- **工具执行结果依赖 Agent 回执**：没有 PostToolUse 时只能显示“未采集/未知”，不推断执行成功或未执行。
- **执行结果按需读取**：告警详情需要点击“读取执行结果”才查询会话 trace，避免打开抽屉即产生大请求；未读取状态已明确说明不代表未执行。
- **多 Agent 产品能力仍按已验证状态展示**：Cursor、Kilo Code、Cline、Hermes、OpenClaw、Qoder、WorkBuddy 等仍为“未验证”，本轮未做实机验证，也未提升其能力声明。
- **既有 antd lint 告警 5 项**：属于既有代码，未在本轮范围内修改。
