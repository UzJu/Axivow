# 跨进程协议

本目录是 Axivow 跨进程、跨语言**协议源**的单一事实来源，不是 Go 的业务 API 包，也不放 HTTP handler、领域服务、数据库模型或手写业务 DTO。采用独立目录是为了让 Agent、Backend、Frontend 的消费者围绕同一版契约协作，并让 Buf 等工具以目录为单位 lint、检查兼容性和生成代码。Go 官方并未强制使用 `api/` 这个名称；本仓库选择它作为协议边界的清晰命名。Go 实现仍放在各自模块的 `internal/` 中。

Agent 接入协议面向多个产品 adapter，不与 Claude Code 事件 schema 绑定。共享事件信封保留 Agent 产品类型、客户端与 adapter 版本、运行表面、原生事件名/schema、原生关联 ID、标准字段及可选产品扩展字段；版本化兼容规则不得要求 Hermes、OpenClaw 等 Agent 提供 Claude 专属字段。首批 Claude Code 数据可通过扩展区保留 Settings Hook/Mods 原文及关联元数据。

- `proto/axivow/agent/v1/`：Agent 与 Backend 的 gRPC/Protobuf 长连接协议；目录层级与 `axivow.agent.v1` 包名一致。
- `openapi/`：Backend 面向浏览器和外部平台的 REST/JSON API 契约。
- `events/`：可跨传输协议使用的事件 Schema 与兼容规则。
- `gen/`：仅放跨 Agent/Backend 共享的 Protobuf wire types 等机器生成代码；禁止手工修改，使用仓库生成脚本更新。OpenAPI 客户端生成物归 `frontend/packages/api-client/`，不集中放在这里。生成代码不能替代服务端领域模型或授权校验。

契约变更需检查 Agent 与 Backend 不同版本之间的兼容性，并同步更新 Go 生成物和前端 API Client。

当前 `proto/axivow/agent/v1/agent.proto` 与 `openapi/axivow.yaml` 是初始契约骨架。尚未生成 Protobuf Go 代码或实现 gRPC 服务；OpenAPI 当前只定义健康检查。新增跨进程字段或接口前先更新契约，再由各模块在 `internal/` 或 Frontend 包内实现。

目录命名并非行业强制标准：Go 官方项目布局指南不规定协议目录名，并建议服务端实现通常放在 `internal/`；Buf 则以包含 `.proto` 的目录树作为模块/工作区边界，并建议文件路径与 Protobuf package 层级对应。Axivow 保留 `api/` 是仓库级约定，目的是把协议定义与各进程实现隔开，而非宣称所有 Go 项目都必须采用此目录。参考 [Go 项目布局指南](https://go.dev/doc/modules/layout)、[Buf modules/workspaces](https://buf.build/docs/cli/modules-workspaces/) 和 [Buf Protobuf 文件布局建议](https://buf.build/docs/reference/protobuf-files-and-packages/)。
