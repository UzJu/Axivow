Language : [English](./README.md) | 简体中文

# Axivow Web Console

Axivow 统一 AI 安全平台的控制台，基于 Ant Design Pro 6 模板改造，不是可直接复用的上游模板。请勿按上游 Ant Design Pro 文档 clone 模板，也不要执行 `npm run simple`。

## 当前状态

页面位于 `src/pages`，主要页面已接真实 Backend API；浏览器 E2E（`e2e/`）当前无 checked-in spec。技术栈与命令见下文，逐页能力与接口以代码和 `api/openapi/axivow.yaml` 为准。

## 技术栈

- React 19 + TypeScript（strict）
- Umi Max 4（路由与构建）、utoopack
- Ant Design 6 + ProComponents 3 + Ant Design X
- TanStack Query
- npm + `package-lock.json`；Node.js ≥ 22
- Biome（lint/format）+ Vitest；提交前通过 `npx antd lint ./src`

## 开发

```bash
npm ci
npm run dev   # 连接真实 Backend，MOCK=none
npm start     # 启用 Pro mock，仅用于纯前端调试
```

开发端口固定 8000，不要回退到 8001。`/api/` 由 Umi dev proxy 转发到 `http://localhost:8080`。

## API 与 OpenAPI

- 跨页面/领域 API 放在 `src/services/axivow/`，语义以 `api/openapi/axivow.yaml` 为准。
- `npm run openapi` 只按 `config/oneapi.json`（Ant Design Pro 演示契约）重建 `src/services/ant-design-pro/` 中的 `login.ts`、`index.ts` 等生成文件。
- `src/services/ant-design-pro/api.ts` 是手写的 Axivow API 客户端（CSRF、`/api/v1/auth/me` 等），不是生成物，不得被 `npm run openapi` 覆盖。

## 构建与校验

```bash
npm run build
npm run lint          # Biome + tsc
npx antd lint ./src
npm run test          # Vitest
npm run e2e           # Playwright；当前无 checked-in spec
```

## 目录

- `config/`：Umi 配置、路由（`routes.ts`）、dev 代理、openapi 插件配置
- `src/pages/`：业务页面
- `src/services/axivow/`：手写业务服务层
- `src/components/`：共享组件
- `src/locales/`：8 个语言包

## 注意

- `npm run simple` 会删除页面、替换路由并移除依赖，不可逆；不要在本项目执行。
- 页面、组件、认证和 antd 使用约定见 [CLAUDE.md](./CLAUDE.md)。
- 构建产物、`node_modules`、`dist` 不提交。

更多仓库级约定见根 `CLAUDE.md`。
