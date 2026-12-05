# 开发与协作约定

本文是 Axivow 多人及多 Agent 协作时的统一规则。仓库根目录和各模块 `CLAUDE.md` 必须遵守本文件；发生冲突时，根目录规则优先，模块规则只能补充不能放宽。

## 模块与文件所有权

| 范围 | 默认负责人 | 可修改内容 |
| --- | --- | --- |
| 根目录、Go module、Makefile、全局配置、根文档 | 集成负责人 | 跨模块规则、构建入口、依赖基线和全局文档 |
| `agent/` | Agent 负责人 | Agent 入口、adapter、平台探针、端点配置和 Agent 文档 |
| `backend/` | Backend 负责人 | API、Worker、领域逻辑、数据库、Backend 配置和文档 |
| `frontend/` | Frontend 负责人 | Console、前端服务层、构建期配置（`frontend/config/`）和前端文档 |
| `api/` | 契约负责人，经消费者确认 | Agent/Backend/Frontend 共同依赖的协议源与共享生成 wire types；不放业务实现 |
| `configs/` | 对应服务负责人；共享模板由集成负责人整合 | YAML 默认配置及经审查的样例 |

- 每个任务开始前，负责人先阅读根目录 `CLAUDE.md`、本文件和自己负责模块的 `CLAUDE.md`，并声明预期修改的目录/文件。
- 一个文件在同一工作时段只允许一个写入负责人。多 Agent 必须领取互不重叠的文件集合；共享工作区内不得并发编辑同一文件。
- 未分配的文件不得顺手修改。确需跨模块变更时，先让集成负责人调整文件所有权，再继续；不得覆盖、重排或回滚其他负责人的未提交工作。
- 根级文件、`go.mod`、共享配置、生成脚本及 `api/` 属于共享高冲突区域，默认由集成/契约负责人单写。其他负责人先提交变更建议或接口需求。
- 子任务启动时必须收到清晰的目标、允许修改路径、禁止修改路径、依赖接口和验证范围；汇报中列出实际变更文件、命令结果及未解决项。

## 跨模块接口先行

1. 先确定数据模型、调用方向、错误语义、认证/授权边界、版本兼容方式，再并行实现消费者和提供者。
2. 跨进程字段只能定义在 `api/` 契约源中；禁止为了短期方便从 Agent 导入 Backend 内部包，或从 Frontend 复制一份不受契约约束的 DTO。`api/` 命名与范围见 [`api/README.md`](../../api/README.md)。
3. API/事件 schema 变更先由契约负责人审查并更新版本化契约；消费者确认后，按文件所有权分别实现 Server、Agent、Client。破坏性变化需给出迁移兼容方案。
4. 数据库变化由 Backend 负责人提交迁移与领域/API 变更说明；前端显示和 Agent 采集都不能先自行假设字段语义。
5. 生成代码只能由生成命令更新；不得手改生成物，也不得把生成物和手写契约分叉。
6. 集成负责人负责合并所有权边界、解决冲突和最终集成检查；模块负责人不擅自重写其他模块方案。

## 契约生产者/消费者映射

首阶段契约源在 `api/`，由契约负责人单写。生成物由生成命令产出：Protobuf Go wire types 归 `api/gen/`，Pro 演示契约生成物归 `frontend/src/services/ant-design-pro/`；两者都不得手改。Pro 演示契约生成物包括 `login.ts`、`index.ts` 等按 `frontend/config/oneapi.json` 经 `npm run openapi` 生成的文件。Axivow 手写服务层与生成物分开维护：`frontend/src/services/axivow/` 是按 `api/openapi/axivow.yaml` 对齐的业务服务层；`frontend/src/services/ant-design-pro/api.ts`（约 576 行）是手写的 Axivow 类型化 API 客户端，被前端页面大量引用。两者都不是生成物，`api.ts` 不得被 `npm run openapi` 覆盖，字段契约仍以 `api/` 为准。下表是 Task 1 冻结的契约面到生产者/消费者的映射，消费者确认后不得自行改动字段语义、ID 来源或状态机。

| 契约源 | 生产者 | 消费者 |
| --- | --- | --- |
| `api/openapi/axivow.yaml`（auth/users/roles） | Backend `internal/identity` + `internal/transport/http` | Frontend `src/services/axivow`（auth、users；按 `api/openapi/axivow.yaml` 对齐） |
| `api/openapi/axivow.yaml`（endpoints/endpoint-groups/enrollment-tokens/agent-releases/agent） | Backend `internal/transport/http` + `internal/inventory` + `internal/identity` | Frontend（endpoints）；Agent `internal/enrollment`、`internal/transport` |
| `api/openapi/axivow.yaml`（assets/assessments/findings） | Backend `internal/inventory` + `internal/assessment` + `internal/storage/postgres` | Frontend（assets、assessments）；Agent `internal/inventory`（Skill 上传） |
| `api/openapi/axivow.yaml`（sessions/policies/actions/audit） | Backend `internal/runtime` + `internal/policy` + `internal/transport/http` + `internal/audit` | Frontend（runtime、policies、actions、audit） |
| `api/proto/axivow/agent/v1/agent.proto` | Agent `internal/transport`（上行消息）、Backend `internal/transport/agentgrpc`（下行消息） | Backend `internal/runtime`/`internal/policy`/`internal/inventory` 消费上行；Agent `internal/runtime`/`internal/enrollment`/`internal/update` 消费下行 |
| `api/events/v1/runtime-event.schema.json` | Agent `internal/runtime` + `internal/adapter/*` | Backend `internal/runtime` 入库；文档与校验 |
| `api/events/v1/asset-snapshot.schema.json` | Agent `internal/discovery` + `internal/inventory` | Backend `internal/inventory` 入库 |

任何一方需要新字段，先由契约负责人在 `api/` 更新版本化契约并说明兼容性，消费者确认后再按所有权实现。

## 配置统一约束

- Axivow 自身的运行时配置通过 YAML 文件表达并加载，包括 Backend、Worker、Agent 和 Docker 部署配置。Console 当前使用 Umi 构建期 TypeScript 配置（`frontend/config/`），尚未实现运行时 YAML；若未来引入 Console 运行时 YAML，再按本规则执行，不得先用环境变量或 `import.meta.env` 过渡。
- 禁止通过 `os.Getenv`、`LookupEnv`、`process.env`、`import.meta.env`、dotenv、容器 `environment:` 或 `${VAR}` 插值注入/覆盖 Axivow 配置。
- 本规则约束 Axivow 自有进程的应用配置。Docker Compose 编排文件本身使用 YAML；NGINX、PostgreSQL 等第三方组件可使用其原生配置文件，且应固定、只读维护，不得作为 Axivow 应用配置来源。
- 命令行参数可以选择 YAML 文件路径或执行一次性操作；禁止把业务配置拆成大量命令行 flag。
- YAML 加载必须校验格式、未知字段、必填字段和范围；不得静默回退到环境变量或内置配置。错误信息不包含秘密值。
- YAML 不保存密钥原文。使用受控凭证存储或权限受限的 Secret 文件，并在 YAML 中写明受控引用；Secret 引用不得被环境变量插值。
- 端点 Agent 为了安全盘点而观察第三方 Agent/系统的环境变量名或配置证据，与 Axivow 自身读取环境变量作为配置无关；不得采集或上传凭证值。
- 每项服务新增配置字段时，同一变更必须更新对应 YAML struct/schema、示例 YAML、默认值/校验逻辑、启动文档和模块 `CLAUDE.md`。

## 变更与集成纪律

- 保持单一 Go module；Agent、Backend 通过版本化 `api/` 契约协作；Frontend 通过 OpenAPI API Client 访问 Backend。
- 禁止使用 git worktree：不创建、不切换到 `git worktree`。执行 superpowers 计划技能时跳过 `using-git-worktrees`，在当前 checkout 运行，避免多工作树造成迁移版本、分支和构建状态不一致。
- 不把规划中的目录/接口描述成已完成功能；实现状态、兼容范围和不可用能力要明确标注。
- 不提交密钥、个人数据、运行事件或本地构建产物；YAML 示例必须使用安全的 loopback/占位值。
- 完成时报告文件清单、对外契约影响、配置迁移影响、实际执行的构建/检查命令和未执行原因。
