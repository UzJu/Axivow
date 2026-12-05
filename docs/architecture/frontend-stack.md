# 前端技术栈决策

> 现状说明（2026-10-31）：本文保留早期技术选型方案。当前工作区实际为 `frontend/src` + Umi Max/React/TypeScript/antd/ProComponents + npm scripts，未按本文 Vite/React Router/pnpm 多包结构落地。本文后续涉及该方案的“当前基线”“已确认”表述不代表现有代码事实；未单独确认迁移前按实际源码实现。后续交互和前后端逻辑统一参照[全产品规范](../design/interaction-and-data-contracts.md)，本次不执行框架迁移。


- 状态：历史方案（未落地）
- 日期：2026-10-31
- 范围：Axivow 企业安全控制台
- 说明：当前实现以 `frontend/README.md`、`frontend/src` 和 `frontend/CLAUDE.md`（开发约定）为准；本文保留早期选型记录。

## 决策

| 层次 | 选择 |
| --- | --- |
| 应用框架 | React |
| 语言 | TypeScript |
| 构建工具 | Vite |
| Node.js | Node.js 26 LTS；以 26.x 最新安全补丁为准 |
| UI 组件库 | Ant Design（antd） |
| 路由 | React Router |
| 服务端数据请求与缓存 | TanStack Query |
| 工作区/包管理 | pnpm workspace；当时计划基线 pnpm 12.16.0（方案未落地，当前实际为 npm + `package-lock.json` 的单应用结构） |
| API 契约 | `api/openapi/`；前端 API Client 根据契约生成或封装类型 |
| 渲染与部署 | 登录后的单页管理控制台；构建为静态资源，随自托管 Docker 部署 |

## 背景与依据

Axivow 控制台服务企业安全团队，核心界面包括 AI 资产和 Agent BOM、端点状态、Skill 检测、Session/Trace 调查、运行时事件、策略配置、DLP 覆盖和安全响应。它以登录后的管理与调查流程为主，不需要为公开内容做搜索引擎优化，因此采用客户端单页应用和静态资源部署，避免额外引入前端服务端渲染运行时。

控制台面向通用 AI Agent 安全治理：首批数据来自 Claude Code，后续会纳入 Hermes、OpenClaw 等 adapter。除产品专属详情区外，资产、事件、Session/Trace、策略和覆盖视图必须消费产品类型与能力元数据，不得依赖固定 Claude Code 字段或 Hook 清单。

腾讯开源 AI 安全项目 [AI-Infra-Guard](https://github.com/Tencent/AI-Infra-Guard/tree/main/frontend) 公开采用 React、TypeScript、Vite、Tailwind CSS、shadcn/ui、Radix UI 和 React Router。该项目的安全检测控制台与 Axivow 有领域相似性，说明 React + TypeScript + Vite 是可行的同类项目路线；Axivow 选择 Ant Design 作为组件库，是基于本项目已确认的企业后台形态和团队决策，不代表竞品采用 Ant Design。

React 官方文档提供 TypeScript 使用说明；Vite 官方提供 React/TypeScript 模板和生产构建；Ant Design 官方组件库面向 React。见 [React TypeScript 文档](https://react.dev/learn/typescript)、[Vite 指南](https://vite.dev/guide/) 和 [Ant Design React 文档](https://ant.design/docs/react/introduce/?locale=en)。

Node.js 采用 LTS 线，不采用 Current/Alpha 作为项目基线。决策时 Node.js 26 已于 2026-10-28 转入 LTS，官方标注支持至 2029 年 4 月；截至 2026-10-31 最新补丁为 26.13.0。当时依据的工作区 manifest 设定的依赖基线为 React 19.3.1、Ant Design 6.6.8、Vite 8.3.5 和 pnpm 12.16.0（该方案未落地；当前实际 manifest 为 React 19.3.1、antd 6.6.x、Umi Max 4.7.x，使用 npm 与 `package-lock.json`）；Node.js 26 满足当时拟采用的 Vite 8 和 pnpm 12 的兼容要求。精确依赖树当时尚未通过 pnpm lockfile 固定，lockfile 提交前这些版本是 manifest 基线，不是可复现的 release bill。版本更新时继续使用 Node 26 LTS 最新安全补丁，并在 CI 验证依赖兼容性。见 [Node.js 26.13.0 LTS 发布说明](https://nodejs.org/en/blog/release/v26.13.0)、[Node.js 下载页](https://nodejs.org/en/download/)、[Vite 8 发布说明](https://v8.vite.dev/blog/announcing-vite8)、[Ant Design npm 版本](https://www.npmjs.com/package/antd)、[React npm 版本](https://www.npmjs.com/package/react) 和 [pnpm npm 版本](https://www.npmjs.com/package/pnpm)。

## 选择理由

- **React + TypeScript**：用于组织多模块控制台、共享领域类型和复杂交互；与 Go 后端通过 HTTP API 解耦。
- **Vite**：开发期提供快速迭代，生产构建输出静态文件，适合 Docker 自托管。
- **Node.js 26 LTS**：选用当前最新 LTS 主版本，并跟进该维护线的安全补丁；其已满足当前 Vite 8 要求，pnpm 12 官方也列明支持 Node 26。依赖或构建链升级时在 CI 验证兼容性。
- **Ant Design**：提供表格、筛选、表单、抽屉、树、日期范围和反馈等后台常用组件，适合资产管理、策略治理和调查工作流。
- **React Router + TanStack Query**：分别承担页面路由与服务端数据获取、缓存、失效和重取，不将安全决策放到浏览器。
- **pnpm workspace**：与当时规划的 `frontend/apps/`、`frontend/packages/` 结构一致，支持控制台、API Client 和共享 UI 包共存（方案未落地，当前实际结构为 `frontend/src` 与 `frontend/config` 单应用）。
- **OpenAPI 驱动的类型化 API Client**：以后端契约作为请求/响应类型来源，避免前后端重复定义协议。

## 部署与安全边界

前端使用 Vite 构建为静态资源，由自托管 Docker 部署中的 NGINX Unprivileged 镜像提供，并将 `/api/v1/` 请求转发到 Go Control Plane。NGINX 以非 root 身份运行；完整网络、TLS、镜像和服务拓扑见[自托管容器部署架构](deployment.md)。

浏览器界面只负责呈现状态和发起操作。身份认证、RBAC、策略评估、DLP 检测、Block 决策及资产授权均由 Go 后端重新验证和执行；前端隐藏按钮或本地校验不是安全边界。敏感事件正文按后端授权返回，并避免写入浏览器持久存储或普通日志。

Console 运行时配置必须由部署提供可公开读取的 YAML 文件并经版本化 schema/type 校验。不得用 Vite 环境变量、`process.env`、dotenv、HTML 全局变量或 `${VAR}` 插值注入配置；浏览器侧 YAML 只可包含非秘密设置，如同源 API 前缀。凭证留在 Backend/受控 Secret 文件或凭证服务中。

## UI 与代码约定

- 使用一个根级 `ConfigProvider` 配置中文语言、主题 token 和组件默认行为。
- 优先通过 Ant Design token、组件 token、`classNames`/`styles` 定制；避免全局覆盖 `.ant-*` 内部样式。
- 资产、事件、策略、响应动作使用明确的领域组件；不要把所有页面堆入一个通用 CRUD 配置。
- 表格统一处理服务端分页、排序、筛选、稳定 `rowKey`、加载和空状态。
- 菜单和按钮可以根据权限隐藏或禁用，但后端 API 必须再次验证权限。
- Agent 名称、Skill 内容、Prompt、工具参数、事件正文等均视为不可信数据；默认安全渲染，不直接执行 HTML/脚本。
- 对 Hook、Probe、Gateway 的可见性和策略执行状态分别展示，不以界面状态替代后端确认结果。

## 仍需细化

- OpenAPI 客户端生成器及生成代码的检查方式。
- 图表库、端到端测试工具、监控埋点和发布流水线。
- NGINX 路由、缓存、安全头和 Web TLS 参数；按部署架构文档实现并进行安全审查。

这些选择在前端应用脚手架与部署方案启动时结合兼容性和实际页面需求确定。
