# Axivow Endpoint Agent

此目录承载部署到 macOS、Windows、Linux 端点上的 Go Agent/Probe。它独立构建和发布，不作为 Backend Docker 容器的一部分。

## 结构

- `cmd/axivow-agent/`：入口，提供 `about`、`help`、`hook`、`install`、`uninstall`、`enroll`、`verify`、`run`、`helper`、`control`、`purge`、`version` 与 `__apply-update` 子命令。
- `internal/`：Agent 私有实现；按职责拆分发现、运行时、传输、缓冲和平台适配。
- `internal/modsbridge/`：Mods loopback 桥接，绑定系统分配端口并用 0600 state 文件轮换 capability。
- `mods/claude-code/`：可安装的 observe-only Claude Code Mods 插件源；`mods/kilocode/` 是 Kilo Code 薄插件源。
- `plugins/{openclaw,deepseek-harness}/`：随 Agent 嵌入的桥接插件与 bundle 资源。
- `internal/platform/{darwin,windows,linux}/`：平台系统 API 与能力实现。
- `CLAUDE.md`：Agent 专属开发和安全约定。

## 当前状态

本节只给概览；逐产品、逐事件和逐路径能力以代码、测试和实机记录为准。

- 主链路已接入：资产发现、Hook/Mods 事件采集、本地 DLP、策略执行、有界 spool 与 Backend gRPC 通信。
- 模型端点发现会只读解析 CC Switch 的本机代理路由，把 Claude Code 与 Claude Desktop 配置里的回环地址还原为真实上游，并上报 CC Switch 中所有应用（Claude、Codex、Gemini、Grok、Hermes 等）的全部已配置供应商（当前在用项标记 `in_use=true`）；未安装或未启用代理时行为不变。契约见 [`docs/architecture/model-endpoint-local-proxy.md`](../docs/architecture/model-endpoint-local-proxy.md)。
- 内置 adapter：Claude Code（Settings/command Hook 与 Mods 双入口）、Codex（`hooks.json` command handler）、Cline（文件式 Hook，生命周期 `preview`）、Cursor、Kilo Code、OpenClaw、Qoder（国际版/国内版）、WorkBuddy、Hermes、DeepSeek Harness；后续产品按各自 adapter 契约接入。
- 未在专用 VM 实机验证的路径（如 Mods sandbox、Windows 服务与升级、部分产品 Hook 表面）不得宣称已验证。`docs/architecture/phase-1-implementation-status.md` 仅为 2026-10-31 历史快照，不作状态依据。
- Go 依赖由仓库根 `go.mod` 管理，工具链 Go 1.26.10；跨进程协议使用根 `api/` 的版本化契约；Agent 不得导入 `backend/internal/`。

## 约束

- Claude Code 由 Go 负责经典 Settings Hooks；`classic.<Event>` 仅逐项作为 Go Hook 不可用时的回退，避免重复采集。Mods 使用 Claude Code 自带的受限 runtime，不要求端点安装 Node.js。
- 按 Claude Code 版本和 CLI/Desktop/VS Code 表面逐个事件协商能力；不支持项单独报告，其他可用事件继续工作。Desktop 会读取内置 Claude Code 引擎版本并采集 `claude_desktop_config.json` 的 MCP，应用 bundle 版本只作为 `app_version` 记录。
- 配置只从 `--config` 指定的 YAML 读取，禁止环境变量注入。开发与安全约定见 [`CLAUDE.md`](CLAUDE.md)。
