# Axivow 项目指引

## 产品目标

Axivow is a unified AI security platform designed to protect agents, skills, MCP integrations, and prompts. It combines security assessment, access control, threat detection, and an AI security gateway to help teams identify unsafe components, prevent prompt injection and data leakage, and govern AI interactions from development through deployment.

平台围绕四类安全能力和统一治理展开：

- **安全评估（Assessment）**：识别 Agent、Skill、MCP 集成和 Prompt 中的安全风险。
- **访问控制（Access Control）**：管理 Agent 实例与端点接入的访问边界。
- **威胁检测（Threat Detection）**：发现 Prompt Injection、数据泄露和不安全交互。
- **AI 安全网关（AI Security Gateway）**：治理可接入网关的模型请求与响应。
- **审计与治理（Audit & Governance）**：记录事件、策略决策和交互过程，支持从开发到部署的治理。
- **沙箱执行**。单机 Skill 评估复用评估队列，由独立 Runner 执行一次性容器。通用 Sandbox Runtime 服务 Agent Session、用户工作区及其他消费者。通用对象、协议和配置保持领域独立，Skill、AssessmentRun、findings 和 canary 等字段由评估接口与消费者证据承载。

Axivow 面向通用 AI Agent 安全，不是 Claude Code 专用产品。首批交付适配 Claude Code；后续可扩展 Hermes、OpenClaw 等 Agent。资产、会话、事件、策略、DLP、审计和 Backend API 必须保持 Agent 无关；产品专属发现逻辑、Hook/插件接入、事件字段和能力差异封装在各自 adapter 中。任何 Claude Code 专属事件或 Mods 细节不得成为通用领域对象的必填条件。

## 仓库架构

Axivow 是一个 Monorepo，包含 Agent 端点探针、Backend Control Plane 和 Web Console。Agent 与 Backend 是独立运行、构建和发布的程序，但当前共用根目录单一 Go module；它们只能通过 `api/` 中有版本的跨进程协议协作，不能互相导入对方的内部业务包。

```text
Axivow/
├── CLAUDE.md                         # 全仓目标、边界和通用约定
├── go.mod                            # 单一 Go module
├── agent/
│   ├── CLAUDE.md                     # Agent 专属约定
│   ├── README.md
│   ├── cmd/axivow-agent/             # 端点 Agent 入口
│   ├── internal/
│   │   ├── app/                      # 生命周期与依赖装配
│   │   ├── adapter/                  # 通用 Agent adapter 契约、注册和能力模型
│   │   ├── adapter/claudecode/       # Claude Code 首批专属接入实现
│   │   ├── discovery/                # Agent/Skill/MCP/Plugin/端点发现
│   │   ├── runtime/                  # Session、事件、策略执行、本地 DLP
│   │   ├── transport/                # Backend 连接、ACK、重试、策略接收
│   │   ├── spool/                    # 本地有界事件缓冲
│   │   └── platform/                 # darwin、windows、linux 系统探针
│   └── mods/claude-code/             # Claude Code Mods JS/TS adapter 源码与打包资源
├── backend/
│   ├── CLAUDE.md                     # Backend 专属约定
│   ├── README.md
│   ├── cmd/axivow-backend/           # REST API 和 Agent gRPC 服务
│   ├── cmd/axivow-worker/            # 异步评估/扫描 Worker
│   ├── cmd/axivow-gateway/           # AI Gateway 数据面入口
│   └── internal/
│       ├── app/                      # 依赖装配和用例编排
│       ├── transport/http/           # 管理 API handlers
│       ├── transport/agentgrpc/      # Agent 控制/事件服务
│       ├── identity/                 # 本地账号认证、Agent 身份、RBAC
│       ├── inventory/                # 端点、AI BOM、组件治理
│       ├── assessment/               # Skill 检测与沙箱任务编排
│       ├── runtime/                  # Detection、Session/Trace 分析
│       ├── policy/                   # 策略生命周期和决策
│       ├── gateway/                  # AI 模型请求/响应安全代理
│       ├── audit/                    # 审计和安全响应状态
│       ├── storage/                  # PostgreSQL 元数据、事件和 Skill 内容实现
│       ├── jobs/                     # 异步评估/扫描/报告任务
│       └── config/                   # Backend 配置
├── api/
│   ├── proto/axivow/agent/v1/        # Agent gRPC/Protobuf 协议源
│   ├── openapi/                      # Backend 管理 API 契约（axivow.yaml）
│   ├── events/                       # 共享事件 Schema
│   └── gen/                          # 生成代码，不手工修改（含 api/gen/agent/v1）
├── frontend/                         # Ant Design Pro 6 Console（Umi Max + antd 6 + ProComponents）
│   ├── CLAUDE.md                     # Frontend 专属开发约定（技术细节以此为准）
│   ├── config/                       # Umi 配置、路由（routes.ts）、dev 代理与 openapi 插件配置
│   ├── src/                          # 页面（pages）、组件（components）、手写业务服务层（services/axivow）
│   └── package-lock.json             # npm 锁文件（包管理为 npm）
├── configs/                          # agent/backend/gateway/models/sandbox-runner 配置样例
├── deployments/docker/               # 自托管 Docker Compose 部署定义
├── docs/
│   ├── architecture/                 # 技术栈和架构决策
│   ├── design/                       # 产品与安全设计
│   ├── product/                      # 产品规划和用户流程
│   ├── frontend/                     # 前端方案
│   ├── ux/                           # 交互和视觉规范
│   └── prototypes/                   # 可评审原型
├── scripts/                          # 构建、生成、打包和开发脚本
└── test/integration/                 # Agent-Backend/Gateway/Assessment 集成验证
```

上述目录是代码边界。各模块逐项能力以代码、测试、实机记录和根 README 当前状态段及各模块 README 为准；模块 `CLAUDE.md` 只定义长期约束，不以目录存在或文档描述推断已实现。`docs/architecture/phase-1-implementation-status.md`、`docs/architecture/backend-stack.md`、`docs/architecture/frontend-stack.md` 属历史或参考材料，不作为当前状态依据。Backend 是 Go 模块化单体，API Server 和 Worker 可独立进程/容器部署；执行不可信 Skill 的沙箱必须进一步隔离。

技术决策：

- Agent 与 Backend：[`docs/architecture/backend-stack.md`](docs/architecture/backend-stack.md)（历史选型记录；当前后端约定以 `backend/CLAUDE.md` 为准，实现状态见 `backend/README.md`）
- Agent 分发、系统兼容与 Claude Code Hooks：[`docs/architecture/agent-distribution-and-hooks.md`](docs/architecture/agent-distribution-and-hooks.md)
- 前端：[`frontend/CLAUDE.md`](frontend/CLAUDE.md)（当前实现约定）；早期 Vite/pnpm 选型记录见 [`docs/architecture/frontend-stack.md`](docs/architecture/frontend-stack.md)（未落地）
- 产品规划：[`docs/product/product-roadmap.md`](docs/product/product-roadmap.md)
- 首阶段范围与开发计划：[`docs/product/phase-1-development-design.md`](docs/product/phase-1-development-design.md)、[`docs/superpowers/plans/2026-10-31-axivow-phase-1-implementation-plan.md`](docs/superpowers/plans/2026-10-31-axivow-phase-1-implementation-plan.md)
- 首阶段功能行为与实现基线：[`docs/architecture/phase-1-implementation-details.md`](docs/architecture/phase-1-implementation-details.md)
- 自托管容器部署：[`docs/architecture/deployment.md`](docs/architecture/deployment.md)

## Agent 与 Backend 职责

- `agent/cmd/axivow-agent` 负责启动探针；通用 Agent 核心经 `agent/internal/adapter/` 管理产品发现、能力协商和标准化事件，具体 AI Agent 的接入由独立 adapter 实现。首批 `adapter/claudecode/` 同时接入 Settings Hooks 和 Mods；Claude Code 的 `classic.<Event>` 只逐项作为 Go Hook 不可用时的回退。Mods JS/TS 运行时资源随 Agent 分发，不要求端点另装 Node.js。后续 Hermes、OpenClaw 等接入不得复制或改写通用策略、资产和事件核心。
- `agent/internal/platform/{darwin,windows,linux}` 负责操作系统专属采集/控制。分别声明权限要求、可观察字段和可阻断动作；不能以一个平台的能力代表其他平台。
- `backend/cmd/axivow-backend` 提供浏览器 REST API 和 Agent gRPC 服务；`backend/cmd/axivow-worker` 执行异步分析和扫描任务。
- `backend/internal/` 管理人类与 Agent 身份、资产/AI BOM、Skill 检测、运行时风险、Session/Trace、平台策略、Gateway DLP、审计、Kill Switch 和 PostgreSQL 数据。
- 不可信 Skill/Agent 测试必须交给独立沙箱运行边界；不在 API Server 或普通 Worker 进程中执行组件代码。
- `api/proto/axivow/agent/v1/` 管 Agent 与 Backend 之间的 Protobuf/gRPC 协议；`api/openapi/` 管浏览器和 Backend 的 REST 契约；`api/events/` 放协议间共享的稳定事件 Schema。
- `frontend/src/pages` 负责展示和发起操作，不做身份、授权、DLP 或策略决定。前端只能通过后端 API 访问数据；后端始终重新认证和授权。
- `frontend/src/services/axivow/` 是手写业务服务层，与 `api/openapi/axivow.yaml` 的语义契约对齐；`frontend/src/services/ant-design-pro/` 中 `login.ts`、`index.ts` 等 Pro 生成物由 `npm run openapi` 按 `frontend/config/oneapi.json` 生成，不得手改；但同目录的 `api.ts` 是手写的 Axivow 主 API 客户端（含 CSRF、`/api/v1/auth/me` 等逻辑），是例外，不得被 `npm run openapi` 覆盖，修改前先确认文件性质；`frontend/src/components/` 放不耦合领域策略的共享组件。

## 依赖方向与边界

1. Agent 只从 `agent/cmd` 进入 `agent/internal`；Backend 只从 `backend/cmd` 进入 `backend/internal`。
2. Agent 和 Backend 内部包不得互相 import；跨进程协议源放 `api/`，共享生成 wire types 可放 `api/gen/`；业务模型、handler 和逻辑分别放在所属模块的 `internal/`，不得把 `api/` 变成通用业务逻辑包。
3. Agent adapter 将各产品事件映射到版本化共享协议，同时保留来源 Agent、版本、原始事件类型和 schema；未知字段不得静默丢弃。
4. Agent 通过版本化 gRPC/Protobuf 通道上报事件并接收策略/控制；浏览器通过 OpenAPI 定义的 REST/JSON API 访问 Backend。
5. Backend 领域代码不依赖具体 Agent、数据库传输层或模型供应商实现；通过接口和外层装配注入。
6. OS 专属系统调用只放在 Agent 平台适配包，不能泄漏到通用领域逻辑。
7. 不因目录存在就拆微服务；API 与 Worker 分开部署是进程隔离，不等于把每个领域拆成服务。

## 通用开发约定

- 代码分析优先使用 codegraph：先通过 `codegraph_explore` 获取相关符号源码与调用关系，再决定是否需要直接读取文件。
- 优先使用会话提供的 MCP 获取权威信息，不凭记忆猜测：`codegraph` 用于代码分析（见上），`antd` 用于 Ant Design 组件信息（见前端约定），`context7` 用于第三方库/框架文档，`Playwright` 用于浏览器页面交互与验证，图标可用 `dashboard-icons` 查询。以会话实际可用的 MCP 为准；MCP 不可用时改用官方文档，并在交付说明中注明。
- 禁止使用 git worktree：不创建、不切换到 `git worktree`，也不使用 EnterWorktree/ExitWorktree。所有开发、测试和提交在当前工作目录完成，避免多工作树造成迁移版本、分支和构建状态不一致。
- Go 基线为 Go 1.26.11，根目录 `go.mod` 用 `go 1.26.0` 声明语言版本并以 `toolchain go1.26.11` 锁定工具链。Go 工具链下限为 macOS 12+、Windows 10/Server 2016+、Linux amd64 kernel 3.2+；这不是全功能 Probe 的产品支持承诺，平台采集/控制 API 需按 OS 单独验证。
- 优先使用 Go 标准库；新增依赖前检查维护状态、许可证、Go 版本和 macOS/Windows/Linux 支持矩阵，并记录用途。现有依赖包括 YAML/TOML 解析、PostgreSQL 驱动（pgx/v5）、迁移（goose）、tree-sitter 系列、gRPC/Protobuf 与 `golang.org/x/*` 等，详见根 `go.mod`；增加其他依赖仍需说明具体用途和跨平台兼容性。
- 包保持小而聚焦；错误包含必要上下文；避免全局可变状态、静默失败和隐式副作用。
- 单个代码文件不得超过 500 行；超过时必须按职责拆分为多个文件（必要时拆包），拆分后保持职责单一、导出面最小、无重复逻辑。禁止通过压缩代码、合并行等格式手段规避限制。已有超限文件在被改动时应一并拆分。
- Agent/Backend 单元测试与代码包同目录，OS 专属用例注明平台；跨进程流程放入 `test/integration/` 并使用合成数据。
- Go 代码使用 `gofmt`；常规验证包括 `go test ./...`、`go vet ./...` 和目标构建。
- 前端采用 React、TypeScript、Umi Max（`@umijs/max`）、antd 6、ProComponents 3 与 TanStack Query；包管理为 npm + 已提交的 `package-lock.json`，Node.js 基线为 ≥ 22。技术细节以 `frontend/CLAUDE.md` 为单一来源。
- 业务服务层 `frontend/src/services/axivow/` 手写 TypeScript 并与 `api/openapi/axivow.yaml` 对齐；`npm run openapi` 只按 `frontend/config/oneapi.json`（Ant Design Pro 演示契约）重建 `frontend/src/services/ant-design-pro/` 中的 `login.ts`、`index.ts` 等 Pro 生成物，不得手改；该目录下的 `api.ts` 是手写的 Axivow 主 API 客户端，属于例外，修改前先确认文件性质，禁止让 `npm run openapi` 覆盖。服务端必须重新验证身份、RBAC、策略和资源访问，不能信任前端传来的角色或判定。
- 前端涉及 Ant Design 组件时必须先查询 API 再写代码，查询顺序为 antd MCP → `frontend:antd` skill → `npx antd info <Component>`：有 antd MCP 时用 `antd_info`/`antd_doc` 确认 props、API 与版本差异，`antd_demo` 获取示例，`antd_semantic`/`antd_token` 确认语义化样式与设计 token；没有 MCP 时用 `frontend:antd` skill，再退到 `npx antd info <Component>`。禁止凭记忆编写组件属性，也禁止自造替代组件。提交前必须通过 `npx antd lint ./src`（详见 `frontend/CLAUDE.md`）。
- 面向用户的 CLI 和文档默认中文；协议字段、代码标识符及产品/框架专有名词保留原文。

## AI Agent 测试环境约束

- 所有涉及在端点安装或运行 AI Agent 的测试必须通过专用虚拟机执行：包括 Axivow Agent 安装、LaunchDaemon/systemd 注册、Claude Code Hook 与 Mods 接入、端点探针采集、事件上报和策略执行等端到端验证。
- 禁止在开发机本地安装、以系统服务运行或修改系统级 Agent 来测试；不要在本机使用真实用户环境验证 Agent 行为。
- 测试失败或无法验证时如实报告，不得改用本地安装作为替代验证方式。
- 纯单元测试（如 `go test ./...`、`go vet ./...`）和前端构建不在此限制内，可直接在开发机执行。
- 虚拟机连接方式、安装路径和排查命令维护在 `CLAUDE.local.md`（不入库）；凭据不得写入可提交文件。

### Agent Hook 兼容性测试标准

1. **先锁版本和场景。** 每次运行记录 Axivow 构建摘要、客户端精确版本、发行来源、OS、架构、运行表面和用例清单。接入或修改 Hook 时至少覆盖该事件最低支持版本、相邻旧版本及当前稳定版。全历史审计先导出官方版本清单，再在各平台分批跑同一份清单。平台、版本、运行表面和用例证据分别记录。
2. **在专用 VM 复现生产安装。** 每例使用独立临时 HOME、工作目录、配置、事件队列和隔离的后端或本地假模型。按精确版本下载并检查客户端实际 `--version`，用 `axivow-agent install` 生成真实 Hook 配置。回归安装、升级和卸载时检查自有条目幂等及用户条目保留。Worktree 行为只在 VM 内的独立临时 Git 仓库验证。
3. **为每个 Hook 建立可复现的触发用例。** 以该发行版的原生事件目录和支持的运行表面为基准，登记会话启动与退出、用户输入、工具成功与失败、权限请求、压缩、子代理及产品特有场景。真实客户端用例验证原生触发、Axivow 队列中的事件名和关联标识。同步控制点做放行与拒绝对照，至少校验原生决策、目标事件 ID，以及临时文件或其他副作用有无发生。观察点只校验实际交付的事件和字段。
4. **分别保留四层证据。** `real_client` 证明真实场景执行，`native_dispatch` 证明上游原生注册器能加载和派发指定事件，`integration_install` 证明实际安装、升级或卸载，`adapter_fixture` 证明载荷解析和队列输出。每个产品、版本、表面按 Hook 记录适用性、触发结果和验证层级。未触发、缺少认证、该表面不提供 Hook 和断言失败都保留各自原因。计划中应通过的用例若跳过或缺失，矩阵返回失败。发布说明仅声明对应层级已经验证的能力。
5. **保存回归证据并使用同一入口。** 本地 VM 和 GitHub Actions 的 `AI client compatibility` 都运行 `scripts/agent-version-matrix.py`。版本报告包含用例状态与 `hook_evidence`，原始测试日志与 `summary.json` 一并保留。验证缺口时保留触发命令、脱敏后的事件摘要和失败原因。Hook 修复必须新增原场景的回归断言，并附修复后的精确版本日志。完整运行参数见 [`test/README.md`](test/README.md)。

```bash
# 在能够访问官方发行源的环境解析一次版本，三台专用 VM 共用这份文件。
python3 scripts/agent-version-matrix.py --product claude-code --all --list > claude-versions.txt
# 在每台专用 VM 中运行。长历史可改用 --from 和 --to 分批。
python3 scripts/agent-version-matrix.py --product claude-code --versions-file claude-versions.txt --resume
python3 scripts/agent-version-matrix.py --product all --resume
python3 scripts/adapter-fixture-matrix.py
```

## 全局配置与多人协作约束

- Axivow 自身的 Agent、Backend/Worker、Frontend 运行时及安全策略配置统一使用 YAML 文件；禁止从任何环境变量读取或覆盖 Axivow 配置，不使用 dotenv、环境变量插值或容器 `environment:` 注入。Docker Compose 编排本身也是 YAML；NGINX、PostgreSQL 等第三方组件可使用其原生配置格式，但不得用环境变量覆盖 Axivow 服务配置。Console 当前使用 Umi 构建期 TS 配置，尚无运行时 YAML；未来引入时再适用本条。
- 命令行只允许选择配置文件路径或执行一次性操作；业务配置字段不得通过零散 CLI flags 提供。配置文件需严格校验未知字段、必填项和字段范围。
- YAML 不存放密钥原文；使用权限受控的 Secret 文件或凭证存储，并在 YAML 中配置引用。Agent 观察第三方软件环境变量名作为资产证据不属于 Axivow 配置读取，且禁止采集凭证值。
- 多人/多 Agent 开发必须遵守 [`docs/architecture/development-workflow.md`](docs/architecture/development-workflow.md)：先声明任务和文件所有权，不并发写同一文件，跨模块先定版本化契约，不修改未分配文件；根级文件、`go.mod`、共享 API/配置由指定负责人单写。
- 每个任务阅读根和模块 `CLAUDE.md`，只在分配的范围内修改；完成时逐项报告变更文件、接口/配置影响、验证结果及未完成项。

## 常用命令与运行约束

- 实现状态概览见根 [`README.md`](README.md) 的当前状态段与各模块 README；逐项能力以代码、测试和实机记录为准：Agent 见 [`agent/README.md`](agent/README.md)，Backend 见 [`backend/README.md`](backend/README.md)，Console 见 [`frontend/README.md`](frontend/README.md)；本文件不维护逐项实现状态。
- 本地命令：`make build-agent`、`make build-backend`、`make build-worker`；前端依赖安装用 `make frontend-install`（即 `cd frontend && npm ci`），开发运行 `cd frontend && npm run dev` 与 `npm run build`；`npm start` 会启用 Pro mock，联调真实 Backend 用 `npm run dev`。`make build` 会构建上述 Go 程序及前端（前端构建前需先运行 `make frontend-install`）。
- 本地固定端口：Backend HTTP `8080`、Agent gRPC `9444`、控制台 `8000`。所有本地配置和启动命令必须使用这三个端口；端口被占用时先停止旧进程，不要改端口另起实例（端点探针按固定地址连接，改端口会直接掉线）。例外：`make deploy-local` 启动的 Docker Compose 使用 web `80`、api HTTP `8080`（容器内，经 NGINX 反代）、api gRPC `9443`，见 `deployments/docker/compose.yaml` 与 `deployments/docker/README.md`。
- 安装前端依赖需 Node.js ≥ 22 与 npm；在 `frontend/` 使用 `npm ci` 按已提交的 `package-lock.json` 安装；不提交构建产物或 `node_modules`。
- 新增模块前先确认接口和依赖方向；已有占位或部分实现应随真实实现替换或扩展，不要把部分实现误报成完整产品能力。
- 部署以 `docs/architecture/deployment.md` 和 `deployments/docker/` 为准：Docker Engine + Compose v2，当前 Compose 含 web/api/worker/postgres，Gateway 为可选 `compose.gateway.yaml`；端点 Agent 为原生安装包；不可信评测使用独立 gVisor runner（不在 Compose 内）。`make deploy-local` 可本地拉起 Control Plane。

## 安全约定

- 凭证、API Key、令牌和敏感原文默认不进入普通日志、指标标签或未授权事件流。
- Agent 对 AI Agent 运行时 Hook/Probe 实际可见的运行时事件字段尽力检测和脱敏；无法观察的字段标记为未知/未检查。Skill 资产完整内容上传是独立的授权采集流程，不应用运行时事件 DLP 改写；凭证过滤规则须避免破坏 Skill 原文的检测证据。完整模型请求/响应 DLP 由 Backend Gateway 对实际经过它的流量执行。
- 区分检测结论、策略决定、策略下发确认和端点实际执行结果；观察不能标成阻断。
- Skill、Prompt、Agent 名称、工具参数、事件正文均视为不可信内容。执行不可信代码须使用有明确隔离、资源限制和清理机制的沙箱。
- 日志和运行时事件只采集完成安全目标需要的最少数据，并遵循组织配置的访问控制和保留期限；完整 Skill 内容属于独立受控资产，按 Skill 内容保留与删除策略管理。
- 对无法检查、未确认或不支持的状态明确表达，不静默当作安全通过。

## 文档与目录维护

- Agent、Backend、Frontend 特有约定分别维护在对应目录的 `CLAUDE.md`，与本文件边界保持一致。
- 技术和模块边界变化时更新 `docs/architecture/`；产品与安全要求维护在 `docs/product/`、`docs/design/`；前端方案、UX 和原型分别维护在对应目录。
- Endpoint Agent 源码放在 `agent/`；Control Plane 与 Worker 放在 `backend/`；共享协议放在 `api/`；控制台源码放在 `frontend/`；Docker 部署定义放在 `deployments/docker/`。
- 多人/多 Agent 的文件所有权、接口先行与集成流程以 [`docs/architecture/development-workflow.md`](docs/architecture/development-workflow.md) 为准。
