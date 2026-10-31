# 前端设计与技术方案

本目录存放 Axivow Web 控制台的信息架构、交互流程、技术选型、路由、组件边界、API 集成和部署设计，不存放前端源码。

前端源码工作区位于仓库根目录 `frontend/`：

- `frontend/apps/console/`：面向企业安全团队的 Web 管理控制台。
- `frontend/packages/api-client/`：由 `api/openapi/` 契约生成或封装的类型化 API 客户端。
- `frontend/packages/ui/`：跨页面复用的界面组件。

前端技术栈已确定为 React、TypeScript、Vite、Ant Design、React Router、TanStack Query 和 pnpm workspace。静态资源生产容器统一使用 NGINX Unprivileged，完整入口/API 代理和 TLS 方案见[自托管容器部署架构](../architecture/deployment.md)。详细依据及开发约定见 [前端技术栈决策](../architecture/frontend-stack.md)。
