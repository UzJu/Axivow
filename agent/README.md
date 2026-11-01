# Axivow Endpoint Agent

此目录承载部署到 macOS、Windows、Linux 端点上的 Go Agent/Probe。它独立构建和发布，不作为 Backend Docker 容器的一部分。

目标能力包括本机 AI 资产发现、Claude Code Settings/command Hook 与 Mods 双适配、Hook 外 OS 可视识别、可见字段的尽力 DLP、已下发策略执行、事件有界缓冲及与 Backend 的认证通信。Mods JS/TS adapter 随 Agent 安装和升级，使用 Claude Code 自带的受限 runtime，不要求端点安装 Node.js；两种适配器汇入 Go Agent 统一事件/策略管线。Go 默认负责经典 Settings Hooks；`classic.<Event>` 仅逐项作为 Go Hook 不可用时的回退，避免重复采集。OS 专属探针与通用 Agent 生命周期逻辑分开维护。按 Claude Code 版本和 CLI/Desktop/VS Code 表面逐个事件协商能力，不支持项单独报告，其他可用事件继续工作。上述是目标设计，当前脚手架尚未实现这些采集/控制能力。

- `cmd/axivow-agent/`：Agent 主程序入口。
- `internal/`：Agent 私有实现；按职责拆分发现、运行时、传输、缓冲和平台适配。
- `internal/platform/darwin/`、`windows/`、`linux/`：平台系统 API 与能力实现。
- `CLAUDE.md`：Agent 专属开发和安全约定。

Go 依赖从仓库根目录 `go.mod` 管理，工具链固定为 Go 1.26.10。跨进程协议使用根目录 `api/` 定义的版本化契约；Agent 不得导入 `backend/internal/`。

目前入口和 adapter 注册模型以可运行脚手架为基础：运行 `go run ./agent/cmd/axivow-agent --version` 可查看版本；在仓库根目录运行 `go run ./agent/cmd/axivow-agent --config configs/agent.yaml` 可验证 YAML 配置、启动与信号退出。内置 adapter 为 Claude Code、Codex 与 Cline：前两者分别接入 Settings/Mods Hook 与 `hooks.json` command handler；Cline 接入 VS Code 系扩展的文件式 Hook，adapter 生命周期为 `preview`。Cline 的 Hook 安装、运行时事件记录与逐项能力上报可用；JetBrains/Desktop 是否执行文件式 Hook 未实机确认，能力表标 `unknown`，不宣称支持。Axivow Agent 配置禁止环境变量注入。
