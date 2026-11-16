# 前端全页面交互测试方案

> 版本：2026-11-17 ｜ 适用：Axivow Web Console（`frontend/apps/console`，Ant Design Pro / Umi Max）

## 1. 目标

对控制台每一个可达页面做深度交互测试并留存截图，验证：页面能加载真实数据、交互路径可达、状态文案自洽、错误/空态/加载态完整；同时找出设计不合理或 UI/UX 问题，修复后重新测试。测试不代替后端契约测试，也不把界面上的按钮当作后端已实现的能力。

## 2. 范围

- **32 个菜单页面**：安全概览、AI BOM（终端/AI Agent/Skill/MCP/AI 模型）、运行时（告警/会话/敏感数据事件/可观测/审批/响应动作）、安全检测（Skill/MCP）、安全防护（敏感信息/运行时/工具授权/委派/模型访问）、AI Gateway（应用/路由/请求/可观测/用量）、系统管理（用户/角色/配置/留存/审计）。
- **5 类详情路由**：`/runtime/sessions/:id`、`/runtime/sessions/terminals/:endpointId`、`/detection/skills/tasks/:taskId`、`/skills/:id`、`/governance/policies/:id`。
- **关键弹窗/抽屉**：审批详情与决定、端点详情与升级、资产详情、告警详情、Skill/MCP 详情、新建用户、新增 DLP 类别。
- 不计入页面：`/governance/*` 的旧别名重定向（`hideInMenu`，按设计跳到对应防护页）。

## 3. 环境与工具

| 项目 | 值 |
|---|---|
| 前端 | `npm run dev`，http://localhost:8000 |
| 后端 | `./backend/cmd/axivow-backend --config configs/backend.yaml` |
| 浏览器 | Playwright（Chromium），视口 1920×1080 |
| 账号 | 本地管理员（凭据见 CLAUDE.local.md，不写入文档） |
| 数据 | 本地开发库真实数据（含测试端点/测试用户） |

## 4. 测试方法

每个页面执行同一套基础动作，并按页面结构追加动作：

1. **加载**：打开页面，等待数据请求结束；记录页面标题、表格行数、统计卡文本。
2. **错误面**：捕获 console error、pageerror、`/api/` 下 ≥400 响应；区分“预期 404”（如沙箱未执行）与真实失败。
3. **交互**：依次点击全部 Tab（≤4 个）、在搜索框输入关键词并清空、翻到第 2 页再返回、打开首行详情（抽屉/详情页）并关闭。
4. **弹窗**：打开新建类弹窗并截图后按 Esc 关闭；**不提交**任何写操作（不点击确定/保存/发布/删除/卸载）。
5. **详情页**：通过列表点击或已知 ID 直达，验证标题、Tab、空态与返回路径。
6. **截图**：每页至少一张全屏截图（1920×1080，JPEG），关键交互额外留存。

### 判定标准

- 页面必须渲染标题与主体，不能停留在骨架屏或空白页。
- 不得出现未处理的 5xx；4xx 必须是有明确语义的预期响应。
- 状态标签、统计数字、空态文案与数据事实一致（例如过期审批不能显示为待审批）。
- 可点击元素有反馈；抽屉/详情页可关闭并返回；危险操作有二次确认。
- 无 console error（可解释的浏览器网络日志除外）。

## 5. 页面与交互覆盖清单

| # | 路由 | 页面 | 已执行交互 | 截图 |
|---|---|---|---|---|
| 1 | `/overview` | 安全概览 | 加载、统计卡 | `overview.jpg` |
| 2 | `/inventory/endpoints` | 终端资产 | 搜索、详情抽屉、升级弹窗（选择发布版本） | `endpoints.jpg`、`interaction-endpoint-drawer.jpg`、`interaction-upgrade-options.jpg` |
| 3 | `/inventory/assets` | AI Agent 资产 | 搜索、详情抽屉（观测终端/资产/版本） | `assets.jpg` |
| 4 | `/inventory/skills` | Skill 资产 | 搜索、详情抽屉 | `skills.jpg` |
| 5 | `/inventory/mcp` | MCP 资产 | 搜索、使用明细抽屉 | `mcp.jpg` |
| 6 | `/inventory/models` | AI 模型 | 搜索、详情抽屉 | `models.jpg` |
| 7 | `/runtime/alerts` | 运行时告警 | 搜索、翻页、告警详情抽屉 | `runtime-alerts.jpg`、`interaction-alert-detail.jpg` |
| 8 | `/runtime/sessions` | Agent 会话 | 搜索、进入终端会话、会话详情 7 个 Tab | `runtime-sessions.jpg` |
| 9 | `/runtime/data-events` | 敏感数据事件 | 搜索、翻页 | `runtime-data-events.jpg` |
| 10 | `/runtime/observability` | 可观测性 | 翻页 | `runtime-observability.jpg` |
| 11 | `/runtime/approvals` | 审批中心 | 搜索、状态筛选（已过期）、详情抽屉（过期状态） | `runtime-approvals.jpg`、`interaction-approval-expired.jpg`、`interaction-approvals-filter-expired.jpg` |
| 12 | `/runtime/actions` | 响应动作 | 详情抽屉（事件时间线） | `runtime-actions.jpg` |
| 13 | `/detection/skills` | Skill 检测 | 搜索、进入检测任务详情 | `detection-skills.jpg` |
| 14 | `/detection/mcp` | MCP 检测 | 搜索 | `detection-mcp.jpg` |
| 15 | `/protection/sensitive-data` | 敏感信息防护 | 搜索、新增类别弹窗 | `protection-sensitive-data.jpg`、`interaction-dlp-category.jpg` |
| 16 | `/protection/runtime` | 运行时安全 | 4 个 Tab | `protection-runtime.jpg` |
| 17 | `/protection/tool-grants` | 工具与数据授权 | 搜索、空态 | `protection-tool-grants.jpg` |
| 18 | `/protection/delegations` | Agent 委派 | 搜索、空态 | `protection-delegations.jpg` |
| 19 | `/protection/model-access` | 模型访问控制 | 搜索、配置策略抽屉 | `protection-model-access.jpg` |
| 20 | `/gateway/apps` | 应用与接入 | Tab（虚拟 Key / 透传接入） | `gateway-apps.jpg` |
| 21 | `/gateway/routes` | 模型与路由 | 编辑弹窗 | `gateway-routes.jpg` |
| 22 | `/gateway/requests` | 请求记录 | 搜索、空态 | `gateway-requests.jpg` |
| 23 | `/gateway/observability` | 可观测 | 搜索、空态 | `gateway-observability.jpg` |
| 24 | `/gateway/usage` | 用量与健康 | 空态 | `gateway-usage.jpg` |
| 25 | `/governance/policies` | （别名） | 重定向到敏感信息防护 | `governance-policies.jpg` |
| 26 | `/governance/deployments` | （别名） | 重定向 | `governance-deployments.jpg` |
| 27 | `/governance/exceptions` | （别名） | 重定向 | `governance-exceptions.jpg` |
| 28 | `/system/users` | 用户与角色 | 搜索、新建用户弹窗 | `system-users.jpg`、`interaction-user-create.jpg` |
| 29 | `/system/roles` | 角色管理 | 加载、角色卡片选择、权限矩阵 | `system-roles.jpg` |
| 30 | `/system/settings` | 系统配置 | Tab（AI 模型/技能评估） | `system-settings.jpg` |
| 31 | `/system/retention` | 数据与留存 | 规划中占位 | `system-retention.jpg` |
| 32 | `/system/audit` | 审计日志 | 搜索、详情抽屉 | `system-audit.jpg` |
| 33 | `/user/login` | 登录 | 无会话上下文加载 | `login.jpg` |
| 34 | `/user/force-change-password` | 首次登录改密 | 已登录加载（未提交） | `force-change-password.jpg` |

详情路由：`/runtime/sessions/:id`（会话详情 7 个 Tab）、`/runtime/sessions/terminals/:endpointId`（终端会话 7 个 Tab）、`/detection/skills/tasks/:taskId`（检测报告/风险发现/结构/处置记录）、`/skills/:id`（重定向到对应检测任务）、`/governance/policies/:id`（策略 YAML、发布/回滚按钮）均已实际打开并截图：`session-detail.jpg`、`terminal-detail.jpg`（7 Tab）、`detection-task-detail.jpg`（4 Tab）、`policy-detail.jpg`；Skill 详情重定向到对应检测任务，另有 `skills-detail.jpg`、`mcp-detail.jpg`。

## 6. 执行与分工

- 自动化：Playwright 批量脚本负责加载、错误采集、Tab/搜索/翻页/详情/弹窗与截图。
- 人工复核：逐张查看截图，核对状态语义与数据一致性；对可疑交互做定点重放。
- 修复复测：修复后在相同视口重跑受影响页面，保留修复前后截图。

## 7. 限制

- 本地库包含测试数据（redteam 用户、临时路径资产、大量覆盖缺口），截图中的数值不代表生产规模。
- Worker 未在本地启动，检测任务长期“排队中（等待检测资源）”；这是运行环境状态，不是页面缺陷。
- 沙箱证据接口在未执行沙箱时返回 404，浏览器网络日志会出现一条 404，属于预期语义。
- 危险操作只验证弹窗与确认路径，不提交写操作。
