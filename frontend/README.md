# Axivow Console

Axivow 统一 AI 安全平台的 Web 控制台。本目录基于 Ant Design Pro 模板改造而来，用于展示和管理评估（Assessment）、访问控制、威胁检测、AI 安全网关与审计治理等能力。

> 本仓库是 Axivow 的正式控制台源码，不是 Ant Design Pro 上游模板的分发副本。请勿通过 clone `ant-design/ant-design-pro` 的方式获取本项目。

## 当前状态

控制台页面位于 `src/pages`，主要页面已接真实 Backend API；浏览器 E2E（`e2e/`）当前无 checked-in spec。技术栈与命令见下文，逐页能力与接口以代码和 `api/openapi/axivow.yaml` 为准。

## 技术栈

- **框架**：Umi Max v4（`@umijs/max`）
- **UI**：Ant Design 6（`antd`）、ProComponents 3（`@ant-design/pro-components`）、Ant Design X
- **数据层**：TanStack Query（复杂服务端状态）
- **运行时**：React 19
- **样式**：Tailwind CSS v4 + antd-style
- **包管理**：npm（提交并使用 `package-lock.json`，不使用 yarn / pnpm）
- **Node.js**：≥ 22
- **Lint / 类型**：Biome + TypeScript（严格模式）
- **测试**：Vitest（单元）/ Playwright（e2e）；`frontend/e2e/` 当前无 checked-in spec

## 环境要求

- Node.js ≥ 22
- npm

## 安装

```bash
npm ci
```

## 开发命令

```bash
# 连接真实 Backend 开发（MOCK=none），固定端口 8000
npm run dev

# 带 mock 数据开发（使用上游 Pro mock，不连真实后端）
npm start
```

- 开发端口固定为 `8000`（脚本中通过 `PORT=8000` 指定）。若 8000 被占用，请先停止已有进程，不要让 Umi 自动回退到 8001——端点探针与控制台都按固定地址访问，改端口会导致联调失败。
- 同一 checkout 只允许运行一个 dev server（utoopack 持有 `frontend/.turbopack/lock`，并发实例会破坏缓存）。出现 `Unexpected token '<'`、页面卡在“正在加载资源”时，先用 `curl -sI http://localhost:8000/umi.js` 确认返回 `text/javascript`；异常时停止所有 `utoopack-dev-server`，删除 `.turbopack src/.umi node_modules/@utoo/pack/cjs/.turbopack` 后再启动一个实例。

## API 与 OpenAPI

- `npm run openapi`：读取 `config/oneapi.json`，重新生成 `src/services/ant-design-pro/` 下的 Pro 生成文件（如 `index.ts`、`login.ts`）。
- **手写例外**：`src/services/ant-design-pro/api.ts` 是 Axivow 的手写 API 客户端（`/api/v1/*` 请求、内存 CSRF token），**不是生成物**，不得让 `npm run openapi` 覆盖。
- 跨页面/领域 API 放在 `src/services/axivow/`；仅页面私有的一次性请求可放在该页面的 `service.ts`。
- 认证：`getInitialState()` 经 `fetchCurrentUser` 调用 `GET /api/v1/auth/me`；登录提交到 `POST /api/v1/auth/login`；写请求携带 `X-CSRF-Token`。权限由后端返回的 `permissions` 派生（`src/access.ts`），前端隐藏菜单仅为 UX，真正的授权由 Backend 强制执行。

## 构建与校验

```bash
npm run build          # 生产构建（max build / utoopack）
npm run lint           # Biome lint + tsc 类型检查
npx antd lint ./src    # antd 组件用法检查，提交前必须通过
npm run test           # Vitest 单元测试
npm run e2e            # Playwright 端到端测试
```

涉及 Ant Design 组件时，编写前先用 `npx antd info <Component>`（或会话内 antd MCP）确认 props/API，不要凭记忆编写。

## 注意：不要随意执行 `npm run simple`

`npm run simple` 是上游 Ant Design Pro 模板的**不可逆裁剪脚本**，会删除页面目录、mock 文件、路由并修改 `package.json` 依赖。本仓库是其改造后的 Axivow 控制台，执行该脚本会破坏现有业务代码。除非明确要裁掉模板内容并已提交备份，否则禁止运行。

## 上游参考

本项目的脚手架约定来自 Ant Design Pro，组件与框架文档以官方为准：

- Ant Design Pro：https://pro.ant.design/
- Umi Max：https://umijs.org/
- Ant Design：https://ant.design/
