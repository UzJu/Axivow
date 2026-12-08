# Task 7 详细设计：Frontend 控制台实现

> 2026-12-05 注记：本文为 2026-10-31 首阶段历史设计；`frontend/apps/console`、`frontend/packages/*` 与 pnpm 方案未落地，当前前端为 `frontend/` 单应用（Umi Max + npm），以 `frontend/CLAUDE.md` 为准。

- 总体计划：[Axivow 首阶段产品闭环实施计划](../2026-10-31-axivow-phase-1-implementation-plan.md)
- 共享设计索引：[首阶段功能实现细节](../../../architecture/phase-1-implementation-details.md)
- 范围依据：[首阶段开发设计](../../../product/phase-1-development-design.md)
- 前置关系：依赖 Task 1 OpenAPI；按 Task 2–6 的 API 状态实现全流程管理和安全运营页面。
- 本文是 Task 7 的功能实现细化；通用配置、组织、Agent 无关性、Docker/安全约束以全局文档为准。

## Task 7: Frontend 首阶段管理与安全工作流

**Files:**
- Modify: `frontend/apps/console/src/App.tsx`, `main.tsx`, `styles.css`
- Create: route/page modules under `frontend/apps/console/src/pages/{login,users,endpoints,assets,skills,runtime,policies,audit}/`
- Create: `frontend/packages/api-client/src/{auth,users,endpoints,assets,assessments,runtime,policies,audit}.ts`
- Create: `frontend/apps/console/public/runtime-config.yaml` and runtime config loader/schema
- Modify: `frontend/package.json`, workspace packages as needed
- Create: Frontend component/API tests in owning packages

**Interfaces:**
- Frontend consumes only Task 1 OpenAPI and generated/typed API Client. API root is same-origin; login uses HttpOnly session cookie and CSRF token; no access token in localStorage.
- Pages: login/forced password change; users and roles; Agent release/download and endpoint lifecycle; asset/BOM and relationships; Skill content authorization and assessment findings; multi-Session Trace investigation; endpoint coverage/model-address evidence; policy Observe/Block; Kill Switch; audit.
- Runtime configuration is public YAML served with static assets; no `process.env`, `import.meta.env`, dotenv, build substitution or secret in browser bundle.

- [ ] Write page/API tests for `loginRequiresPasswordChange`, `viewerCannotPublishPolicy`, `endpointShowsUnsupportedOSAction`, `skillPageShowsUploadAndAssessmentState`, and `parallelSessionFilterKeepsSessionIdentity`.
- [ ] Implement typed API client, session lifecycle, forced password change flow, permission-aware navigation and server-side authorization error handling.
- [ ] Implement endpoint/asset/Skill/assessment/runtime/policy/response/audit views with server pagination, filters, loading/empty/error/forbidden/unknown states.
- [ ] Implement OS-specific Agent download/install instructions and release digest/signature metadata; do not expose enrollment secrets in navigable URL or persistent client storage.
- [ ] Verify desktop and narrow-screen layouts, keyboard access, token-free browser storage and all states above; run `pnpm install --frozen-lockfile` after `pnpm-lock.yaml` exists, then frontend tests and `pnpm build`.

## 功能实现设计

### 8. Console 页面实际流程

| 路由 | 页面实现 | 主要动作与空/异常状态 |
| --- | --- | --- |
| `/login`、`/force-password-change` | username/password 表单；强制改密页不可通过导航绕开 | 会话过期跳回登录；失败统一错误但 rate-limit 显示稍后重试 |
| `/users`、`/users/:id` | 用户分页、角色标签、启用状态、最近登录/审计 | 新用户显示一次性初始化密码，离开后不再可见；最后一个管理员禁止禁用 |
| `/endpoints`、`/endpoints/:id` | 在线/离线、版本/OS、最后心跳、资产扫描、Hook/Mods/Probe 能力矩阵、spool backlog | 创建短期 enrollment code、下载包、升级组、撤销设备令牌、查看失败原因 |
| `/assets`、`/assets/:id` | AI Agent、Skill、MCP、Plugin、Prompt、ModelEndpoint 分类；Observed/Approved、来源/版本/关系 | 快照部分失败显示覆盖度；不显示 credential value；查看 Skill 原文需要 `assets:content_read` |
| `/skills/:id` | 文件清单、hash、上传状态、AssessmentRun 和多个 detector findings | `too_large/pending/failed/inconclusive` 显示原因及重试入口；报告证据精确到文件/行 |
| `/runtime/sessions`、`/runtime/sessions/:id` | Session list + Trace timeline；按端点/用户/产品/风险/时间筛选 | 展示并发 Session 独立视图、字段脱敏、采集缺口；原文正文只对 `runtime:read_sensitive` 展示 |
| `/policies`、`/policies/:id` | YAML 编辑器 + schema validation + Observe 模拟命中 + 发布审批/版本回滚 | UI 用表单生成 YAML，Backend 再解析；显示不支持 Block 的事件/OS/客户端版本 |
| `/actions` | Kill Switch 状态、目标 OS 能力、命令送达/确认/完成/恢复审计 | 离线、能力缺失显示 pending/unsupported，不提供假成功 toast |
| `/audit` | 管理员/Agent/策略/内容访问审计过滤导出 | 数据量分页；导出动作本身审计 |

Frontend 使用 same-origin REST、HttpOnly session Cookie 与 CSRF header；不存 JWT/API token 到 localStorage。所有 table/detail 都从 Backend 分页 API 获取数据；页面上的按钮显隐是 UX，不是授权边界。
