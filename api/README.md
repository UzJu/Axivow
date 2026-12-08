# 跨进程协议

本目录是 Axivow 跨进程、跨语言**协议源**的单一事实来源，不是 Go 的业务 API 包，也不放 HTTP handler、领域服务、数据库模型或手写业务 DTO。采用独立目录是为了让 Agent、Backend、Frontend 的消费者围绕同一版契约协作，并让 Buf 等工具以目录为单位 lint、检查兼容性和生成代码。Go 官方并未强制使用 `api/` 这个名称；本仓库选择它作为协议边界的清晰命名。Go 实现仍放在各自模块的 `internal/` 中。

Agent 接入协议面向多个产品 adapter，不与 Claude Code 事件 schema 绑定。共享事件信封保留 Agent 产品类型、客户端与 adapter 版本、运行表面、原生事件名/schema、原生关联 ID、标准字段及可选产品扩展字段；版本化兼容规则不得要求 Hermes、OpenClaw 等 Agent 提供 Claude 专属字段。首批 Claude Code 数据可通过扩展区保留 Settings Hook/Mods 原文及关联元数据。

- `proto/axivow/agent/v1/`：Agent 与 Backend 的 gRPC/Protobuf 长连接协议；目录层级与 `axivow.agent.v1` 包名一致。
- `openapi/`：Backend 面向浏览器和外部平台的 REST/JSON API 契约。
- `events/`：可跨传输协议使用的事件 Schema 与兼容规则。
- `gen/`：仅放跨 Agent/Backend 共享的 Protobuf wire types 等机器生成代码；禁止手工修改，按根目录 `buf.gen.yaml` 执行 `buf generate` 更新。OpenAPI 客户端不放在这里：控制台业务调用由手写服务层 `frontend/src/services/axivow/` 和手写客户端 `frontend/src/services/ant-design-pro/api.ts` 提供，当前没有从 `openapi/axivow.yaml` 生成的客户端代码（`frontend/packages/api-client/` 是早期方案，仓库中不存在）。生成代码不能替代服务端领域模型或授权校验。

契约变更需检查 Agent 与 Backend 不同版本之间的兼容性，并同步更新 Go 生成物和前端手写服务层/客户端。

## 已冻结的首阶段契约面（Task 1）

首阶段共享契约已冻结，后续任务按文件所有权实现，不得自行改变字段、ID 来源、幂等键、状态语义或权限边界。

| 契约 | 文件 | 内容 |
| --- | --- | --- |
| Agent gRPC 长连接 | `proto/axivow/agent/v1/agent.proto` | `AgentControlService.Connect` 双向流：`AgentHello`/`Heartbeat`/`CapabilityReport`/`AssetSnapshot`/`RuntimeEventBatch`/`ActionResult`/`UpgradeResult` 上行，`AgentWelcome`/`AgentAck`/`PolicySnapshot`(YAML)/`UpgradeOffer`/`ControlCommand` 下行；字段号冻结 |
| 管理 REST/JSON API | `openapi/axivow.yaml` | `/api/v1` 下 auth/users/roles/endpoints/endpoint-groups/enrollment-tokens/agent/assets/assessments/findings/sessions/policies/actions/audit 全路由；统一 `{code,message,request_id,details?}` 错误与 cursor 分页；`x-permission` 记录权限码 |
| Runtime 事件 Schema | `events/v1/runtime-event.schema.json` | 共享事件信封，统一 `agent_product`/`adapter_version`/`surface`/原生事件名与 `observed/not_observed/not_collected/unknown` 覆盖语义 |
| 资产快照 Schema | `events/v1/asset-snapshot.schema.json` | 资产清单信封，统一 `asset_type`/`permission_state`/`content_state` 与 tombstone 语义 |

生成物与实现状态：Protobuf Go 代码已生成（`api/gen/agent/v1/`）；Agent gRPC 服务与 Backend 领域实现已落地（见 `backend/README.md`）；未从 `openapi/axivow.yaml` 生成前端客户端，控制台使用手写服务层与客户端（见上文 `gen/` 说明）。下表为首阶段冻结时的契约范围，当前 `/api/v1` 路由已扩展（部门、运行时、AI Gateway 等），以 `api/openapi/axivow.yaml` 与代码为准。跨进程字段或接口变更必须先更新以上契约源，再按所有权更新生成物与各模块实现。

验证命令（首个版本建立对比基准）：

```bash
buf lint api/proto
buf build api/proto -o axivow-agent-v1.binpb   # 首个版本以该 image 作为后续 buf breaking 基准
buf breaking api/proto --against axivow-agent-v1.binpb
npx --yes @redocly/cli@latest lint api/openapi/axivow.yaml
npx --yes ajv-cli@latest compile --spec=draft2020 -s api/events/v1/runtime-event.schema.json -s api/events/v1/asset-snapshot.schema.json
```

目录命名并非行业强制标准：Go 官方项目布局指南不规定协议目录名，并建议服务端实现通常放在 `internal/`；Buf 则以包含 `.proto` 的目录树作为模块/工作区边界，并建议文件路径与 Protobuf package 层级对应。Axivow 保留 `api/` 是仓库级约定，目的是把协议定义与各进程实现隔开，而非宣称所有 Go 项目都必须采用此目录。参考 [Go 项目布局指南](https://go.dev/doc/modules/layout)、[Buf modules/workspaces](https://buf.build/docs/cli/modules-workspaces/) 和 [Buf Protobuf 文件布局建议](https://buf.build/docs/reference/protobuf-files-and-packages/)。
