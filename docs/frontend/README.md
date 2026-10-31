# 前端设计与技术方案

本目录存放 Axivow Web 控制台的交互流程、页面方案、API 集成说明和前端技术资料，不存放前端源码。

## 后续迭代入口

- [全产品交互与前后端逻辑规范](../design/interaction-and-data-contracts.md)：覆盖产品路线图、对象层级、双向资产视图、统计、状态、权限、API、异常、跨页联动与迭代设计卡。新增和修改功能时先引用对应规则，再同步实现与契约。
- [AI 资产双向视图说明](ai-inventory-hierarchy.md)：资产模块的专项说明；若旧描述落后于实际接口，按主规范记录差异并同步修订。
- [首阶段前端工作流计划](../superpowers/plans/details/2026-10-31-task-07-frontend-console-workflows.md)：首阶段实施计划，计划中的路径和完成描述需对照当前代码。

- [全产品 Mermaid 图解](../design/interaction-diagrams.md)：从全局菜单到各页面下钻流程与前后端交互时序。

## 当前源码基线

截至 2026-10-31，前端源码位于 `frontend/src/`，使用 React、TypeScript、Umi Max、Ant Design 和 ProComponents；路由位于 `frontend/config/routes.ts`，通过 npm scripts 开发和构建。TanStack Query 已列入依赖，是否使用以各模块源码为准。

旧版资料中的 `frontend/apps/console`、`frontend/packages/api-client`、`frontend/packages/ui`、Vite / React Router / pnpm workspace 属于早期方案，不能作为当前已实现的目录与框架。未来若实施技术迁移，必须单独更新决策及迁移计划。

- [原前端技术栈决策及现状说明](../architecture/frontend-stack.md)
- [部署架构](../architecture/deployment.md)
