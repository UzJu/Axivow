# Axivow 前端工作区

Frontend 是独立的 React/TypeScript 单页控制台，通过 HTTP API 与 Go Backend 通信。技术栈为 Node.js 26 LTS、pnpm 12.16.0、React 19.3.1、Vite 8.3.5、Ant Design 6.6.8、React Router 和 TanStack Query。部署时构建静态产物，由 NGINX Unprivileged 镜像以非 root 用户提供服务，详细容器拓扑见[自托管容器部署架构](../docs/architecture/deployment.md)。技术选型见[前端技术栈决策](../docs/architecture/frontend-stack.md)。

控制台面向通用 AI Agent 安全治理：首批接入 Claude Code，后续扩展 Hermes、OpenClaw 等。通用资产、风险、Session/Trace、策略和覆盖度页面不能硬编码成 Claude Code 专用界面。安全策略、身份授权和数据访问的最终判定由 Backend 执行；API 类型以 `api/openapi/` 契约为准。开发约定见 [`CLAUDE.md`](CLAUDE.md)。

- `apps/console/`：企业安全团队 Web 控制台。
- `packages/api-client/`：Control Plane 类型化 API 客户端，依据根目录 `api/openapi/` 契约生成或维护。
- `packages/ui/`：多个页面共享的 UI 组件。

## 本地开发

```sh
pnpm install
pnpm dev
```

当前仓库还没有提交 `pnpm-lock.yaml`，首次安装使用 `pnpm install`；锁文件生成并提交后，CI/正式构建统一改用 `pnpm install --frozen-lockfile`。`pnpm build` 生成生产静态文件。当前页面是 UI 占位路由，尚未连接业务 API。
