# 前端交互与 UX 审查报告

> 日期：2026-11-17 ｜ 范围：32 个菜单页面、5 类详情路由、关键弹窗/抽屉 ｜ 方法见 [交互测试方案](frontend-interaction-test-plan.md)

## 1. 结论摘要

- 32 个菜单页面全部可加载，初始请求无 5xx，页面标题与主体正常；此前发现的产品汇总 500 已单独修复。
- 5 类详情路由全部可达并渲染（会话/终端 7 个 Tab、检测任务 4 个 Tab、策略详情、Skill 重定向）。
- 发现 7 个问题：**2 个数据语义问题（1 高 1 中）、1 个交互效率问题（中）、2 个告警/展示问题（低）、2 个环境/数据说明项**。已修复 5 个并复测通过；其余记录为已知限制或建议。

## 2. 问题与处理

### P1（高）过期审批仍显示“待审批”

- **现象**：审批中心 4 条请求的过期时间已是“3 小时前 / 3 天前”，列表仍显示“待审批”，详情页仍给出审批入口；顶部统计“待审批请求 0 条”，与列表自相矛盾。后端在 `pending` 过期后不会自动迁移状态（统计口径已把这类请求计入 expired）。
- **影响**：审批人误以为仍可处理，且无法从列表分辨真实待办。
- **修复**：新增 `effectiveApprovalStatus(status, expiresAt)`，`pending` 且已过期时按 `expired` 展示；列表、详情标签与“不能再次审批”的判断统一使用该派生状态（`frontend/src/pages/approvals/service.ts`、`index.tsx`）。
- **配套后端修复**：`GET /api/v1/approval-requests` 的 `status` 筛选改为按时间派生——`pending` 仅返回未过期，`expired` 返回已过期的 pending 行（`backend/internal/storage/postgres/approval.go`），避免前端显示“已过期”但筛选为空。
- **复测**：4 条全部显示“已过期”；详情标签为“已过期”，展示“该请求已处理（已过期），不能再次审批”，审批按钮消失；接口 `all=4 / expired=4 / pending=0`，UI 选择“已过期”返回 4 行。
- **证据**：[审批列表](screenshots/runtime-approvals.jpg)、[过期详情](screenshots/interaction-approval-expired.jpg)、[已过期筛选](screenshots/interaction-approvals-filter-expired.jpg)。

> 注：本文为 2026-11-17 历史审查记录。文中引用的 `frontend/src/pages/approvals/service.ts`、`backend/internal/storage/postgres/approval.go` 等相关文件后续已调整/删除，审批中心与工具/数据授权也已于 2026-12-05 从产品移除；当前实现以代码为准。文中「32 个菜单页面」是当时的页面集合；此后菜单新增「AI BOM → Agent 发布」「系统管理 → 组织目录」「系统管理 → OpenAPI 密钥」，Agent 会话页也已改为全局会话浏览器，结论不覆盖这些新页面。

### P2（中）审批页 `useForm` 未连接 Form 的运行时告警

- **现象**：打开审批中心 console 报 `Warning: Instance created by useForm is not connected to any Form element`；原因是决定表单与撤销表单只在抽屉/弹窗打开时渲染，而 `Form.useForm` 在页面加载即创建。
- **修复**：Drawer 增加 `forceRender` 并在未选中时渲染占位 `<Form form={decisionForm} />`；撤销 Modal 改为 `forceRender`（去掉 `destroyOnHidden`），保证表单实例始终连接到 Form。
- **复测**：打开/关闭抽屉与弹窗，console 0 error / 0 warning。

### P3（中）终端升级只能手动输入版本号

- **现象**：端点列表“升级”弹窗只有一个必填文本框，管理员必须记住精确版本串；后端已有 `GET /api/v1/agent-releases` 发布索引。
- **修复**：弹窗加载发布索引，按端点 `os/arch` 过滤为下拉选择（可搜索），无匹配时回退为手动输入（`frontend/src/pages/endpoints/index.tsx`）。
- **复测**：下拉列出 `0.4.6/0.4.5/…（darwin/arm64）` 共 10 个版本。
- **证据**：[升级版本下拉](screenshots/interaction-upgrade-options.jpg)。

### P4（低）资产版本列换行截断

- **现象**：AI 资产抽屉的版本哈希在 110px 列宽内换行，出现单字符悬挂（如 `018b21ad211` + `a`）。
- **修复**：`.inventory-version` 增加 `max-width/overflow/text-overflow/white-space: nowrap`，保持单行省略（`frontend/src/components/AIInventory/style.less`）。
- **复测**：`scrollWidth 99 / clientWidth 94`，单行省略号，无换行。

### P5（低，预期）检测任务详情的沙箱 404

- **现象**：打开 `/detection/skills/tasks/:id` 时浏览器网络日志出现 `404 /api/v1/skill-assessments/{id}/sandbox`。后端语义为“未执行沙箱”，前端已用 `isHttpNotFound` 映射为“未执行沙箱”空态，页面无错误提示。
- **处理**：确认为预期语义，不改接口；在测试记录中标注为可解释的网络日志。

### P6（环境说明）检测任务长期“排队中”

- **现象**：多条 Skill 检测任务显示“排队中 · 等待检测资源”，最早 4–5 天前创建。
- **原因**：本地只运行了 Backend，没有启动 `axivow-worker`；任务没有消费者。页面状态展示正确。
- **建议**：本地联调时同时启动 Worker；生产部署按 Compose 独立进程运行。

### P7（建议）策略详情展示旧版内联规则

- **现象**：`/governance/policies/:id` 的策略 YAML 仍显示 `RuntimePolicy` 内的 `rules`（旧格式）；运行时策略的规则字段已退役，Bundle 组装会忽略它们，但页面没有提示“这些规则不会执行”。
- **建议**：在策略详情对含退役字段的历史策略加一条只读说明，或在迁移任务中清理旧规则。本次不改页面行为，避免误改历史数据语义。

## 3. 页面级观察

- 空态与权限提示完整：Gateway 请求/可观测/用量均给出明确空态与下一步入口。
- 危险操作有二次确认：终端升级/卸载/撤销、用户禁用、策略发布均走 ModalForm 或确认弹窗，测试中未提交写操作。
- 详情可返回：会话/终端/检测任务/策略/资产抽屉均可关闭或返回列表；告警详情提供“打开完整 Agent 会话”。
- 数据口径基本自洽：统计卡与列表在本轮数据下吻合；仅审批过期状态存在上述 P1。
- `/governance/policies|deployments|exceptions` 是 `hideInMenu` 的旧别名，按设计重定向到敏感信息防护，不是断链。

## 4. 复测记录

| 页面 | 修复后复测 | 结果 |
|---|---|---|
| 审批中心（列表/详情/筛选） | 状态、按钮、提示文案、已过期筛选 | 通过，0 console error；筛选返回 4 行 |
| 终端资产（升级弹窗） | 版本下拉、搜索、取消 | 通过 |
| AI Agent 资产（抽屉） | 版本列省略、滚动 | 通过 |
| 其余 29 页 | 初始加载与错误扫描 | 无 5xx、无未处理 console error |

截图目录：[docs/ux/screenshots](screenshots/)（32 张页面全屏截图 + 6 张关键交互截图，均为 1920×1080 视口）。

## 5. 后续建议

1. 审批过期状态由后端在读取/统计时统一派生，或在迁移任务中批量置为 `expired`，避免前后端两套口径。
2. 检测详情在“未执行沙箱”时跳过 sandbox 请求，减少一次可预期的 404。
3. 策略详情对退役字段给出只读提示并安排历史策略清理。
4. 把本方案中的交互脚本固化为可重复执行的 Playwright 用例，纳入前端 CI 的冒烟环节。
