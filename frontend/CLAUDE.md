# Axivow Frontend 开发约定

本目录实现面向企业安全团队的 Axivow Web Console。通用产品目标与代码边界继承根目录 [`CLAUDE.md`](../CLAUDE.md)；前端技术栈见 [`docs/architecture/frontend-stack.md`](../docs/architecture/frontend-stack.md)，Backend API 以根目录 `api/openapi/` 为契约来源。

## 配置与协作约束

- Axivow Console 的运行时配置必须来自 YAML，不得从 `process.env`、`import.meta.env`、dotenv、HTML 注入的环境变量或 `${VAR}` 占位读取/覆盖配置；构建期与浏览器运行时均适用。
- Console 部署配置由 Web 服务提供受版本管理的 YAML 运行时配置文件；Frontend 通过明确的加载/校验流程读取。新增配置项同步更新 YAML schema/类型、样例、加载校验、部署说明和本文档。
- 浏览器 YAML 只放可公开的非秘密配置（例如同源 API 前缀）；任何 API 密钥、签名密钥、身份凭证都不得进入前端构建物或 YAML。
- 生产前端只构建静态资源，使用部署架构选定的 NGINX Unprivileged 容器，不在生产镜像运行 Node.js SSR 服务；反向代理/TLS 路径按 [`docs/architecture/deployment.md`](../docs/architecture/deployment.md)。
- Frontend 开发者仅修改分配的 `frontend/` 文件；API 契约、根配置、Go module 和跨模块类型先由契约/集成负责人确认。不要与其他 Agent 并发编辑相同路由、共享类型或配置文件。
- 多 Agent 开发遵循 [`docs/architecture/development-workflow.md`](../docs/architecture/development-workflow.md)；API 调整先更新 OpenAPI 并获得 Backend 消费方确认，再更新客户端和页面。

## 产品范围与 Agent 通用性

- Axivow 是通用 AI Agent 安全平台，不是 Claude Code 专用控制台。首批实现聚焦 Claude Code，后续应可管理 Hermes、OpenClaw 等 adapter 接入的 Agent。
- 通用页面围绕 Agent 产品类型、Agent 实例、端点、Skill、MCP、Plugin、模型端点、Session/Trace、策略、风险和审计建模。Claude Code 专属 Settings Hooks、Mods、工具名和事件名作为 adapter 详情呈现，不得成为通用页面/表单的必填字段。
- 列表筛选、详情、事件检索和覆盖度视图使用 Backend 返回的 Agent 产品/版本/adapter/运行表面/能力元数据；不要在前端写死 Claude Code 产品枚举或固定 Hook 事件清单。
- 每个 Agent 产品可暴露不同的资产类型、事件 schema、Observe/Rewrite/Block 能力。UI 按能力元数据展示支持状态和证据；不能把缺失字段显示成安全通过，也不能把一种 Agent 的能力套用到其他 Agent。
- 支持目录能力标注“支持、部分支持、不支持、未知、未检测”；首批只实际接入 Claude Code 时，其他 Agent 显示未接入/未检测，不伪造已支持状态。

## 安全与职责

- 前端只展示后端授权返回的数据并发起用户操作；身份校验、租户隔离、RBAC、策略决策、DLP 与资产批准均由 Backend 执行。
- 不用隐藏按钮、客户端路由守卫或浏览器本地状态替代服务端授权；收到未授权响应时清理敏感视图并显示适当状态。
- Skill 原文、Prompt、工具参数和运行时事件正文属于敏感不可信内容。按后端返回的授权和脱敏状态展示；默认不写入 `localStorage`、URL、普通日志或错误上报，不直接执行 HTML/脚本。
- 区分事件已观察、策略已判定、命令已下发、端点已确认和效果已验证。Observe 不显示为 Block；不支持和未检查显示为明确状态。

## 代码约定

- 控制台放在 `apps/console/`；OpenAPI 类型客户端放在 `packages/api-client/`；跨页面的通用 UI 组件放在 `packages/ui/`。
- 使用 React、TypeScript、Vite、Ant Design、React Router、TanStack Query 和 pnpm workspace；Node.js 采用 26 LTS，pnpm 版本遵循 `package.json` 与 `.node-version`。当前未提交 `pnpm-lock.yaml`；生成并提交后，CI 和正式构建必须使用 frozen lockfile。
- `apps/console/src/` 是中文控制台壳，当前包含总览、资产、运行时、组件的占位路由，不表示已有业务 API 集成。
- `packages/api-client/` 维护统一 HTTP 通信入口；`packages/ui/` 提供跨页面通用组件。两者均由 workspace 的 `workspace:*` 依赖引用。
- API 请求/响应类型来自 `api/openapi/`；不得为方便 UI 而绕过契约自行复制服务端领域模型。
- 通用组件接收明确的领域数据和能力属性，不在共享组件中写入 Claude Code 专属策略。
- 页面默认中文；Agent 产品名、原始事件名、工具名、协议字段等专有标识保留原文，必要时同时提供中文说明。
- Agent/Skill/MCP/Plugin、事件、策略等列表统一处理服务端分页、排序、筛选、稳定 `rowKey`、加载、空状态和错误状态。

## 验证

- 修改页面时至少验证桌面与窄屏布局、加载/空/错误/无权限状态，以及部分 Agent 能力缺失时的呈现。
- 核对 API 调用、表单字段和动作权限与 OpenAPI/Backend 契约一致；不得因 Claude Code 样例字段而回归通用对象。
- 全仓验证命令见根目录 `CLAUDE.md`；新增或运行测试遵循用户任务和仓库验证要求。
- 本地启动：Node.js 26 LTS、pnpm 12 安装后在 `frontend/` 执行 `pnpm install`，再执行 `pnpm dev`；锁文件提交后安装使用 `pnpm install --frozen-lockfile`。生产构建执行 `pnpm build`，产物由 NGINX Unprivileged 容器提供。
