# Axivow Endpoint Agent

此目录承载部署到 macOS、Windows、Linux 端点上的 Go Agent/Probe。它独立构建和发布，不作为 Backend Docker 容器的一部分。

目标能力包括本机 AI 资产发现、Claude Code Settings/command Hook 与 Mods 双适配、Hook 外 OS 可视识别、可见字段的尽力 DLP、已下发策略执行、事件有界缓冲及与 Backend 的认证通信。Mods JS/TS adapter 随 Agent 安装和升级，使用 Claude Code 自带的受限 runtime，不要求端点安装 Node.js；两种适配器汇入 Go Agent 统一事件/策略管线。Go 默认负责经典 Settings Hooks；`classic.<Event>` 仅逐项作为 Go Hook 不可用时的回退，避免重复采集。OS 专属探针与通用 Agent 生命周期逻辑分开维护。按 Claude Code 版本和 CLI/Desktop/VS Code 表面逐个事件协商能力，不支持项单独报告，其他可用事件继续工作。上述架构已落地为主链路实现：资产发现、Hook/Mods 事件采集、本地 DLP、策略执行、有界 spool 与 Backend gRPC 通信均已接入。逐产品与逐事件能力、Mods 运行时和 Windows 相关路径以各 adapter 实现、测试和代码为准；`docs/architecture/phase-1-implementation-status.md` 为 2026-10-31 历史快照，仅作参考，当前状态以代码和本模块 `CLAUDE.md` 为准。未实机验证的能力不宣称已生效。

- `cmd/axivow-agent/`：Agent 主程序入口，提供 `hook`、`install`、`uninstall`、`enroll`、`verify`、`run`、`helper`、`control`、`purge`、`version` 与 `__apply-update` 子命令。
- `internal/`：Agent 私有实现；按职责拆分发现、运行时、传输、缓冲和平台适配。
- `internal/modsbridge/`：Mods loopback 桥接，绑定系统分配端口并用 0600 state 文件轮换 capability。
- `mods/claude-code/`：可安装的 observe-only Claude Code Mods 插件源（manifest、hooks module、类型入口与嵌入资源）。
- `internal/platform/darwin/`、`windows/`、`linux/`：平台系统 API 与能力实现。
- `CLAUDE.md`：Agent 专属开发和安全约定。

Go 依赖从仓库根目录 `go.mod` 管理，工具链固定为 Go 1.26.10。跨进程协议使用根目录 `api/` 定义的版本化契约；Agent 不得导入 `backend/internal/`。

`cmd/axivow-agent` 已提供完整生命周期子命令：在仓库根目录运行 `go run ./agent/cmd/axivow-agent --version` 可查看版本，`go run ./agent/cmd/axivow-agent --config configs/agent.yaml` 启动守护进程；`install`/`uninstall`、`enroll`、`verify`、`helper`、`control` 与 `purge` 分别负责接入安装、注册、自检、用户级 helper、控制通道和本机卸载。`internal/app/` 已装配发现、事件、策略、OS 探针、Mods 桥接、远程升级、卸载与 Kill Switch 主链路，事件经有界 spool 通过 gRPC 上报 Backend。内置 adapter 为 Claude Code、Codex、Cline、Cursor、Kilo Code、OpenClaw、Qoder（国际版/国内版）、WorkBuddy、Hermes 与 DeepSeek Harness：Claude Code 同时接入 Settings/Mods 双入口，Codex 接入 `hooks.json` command handler，Cline 接入文件式 Hook（生命周期 `preview`），其余产品按各自 adapter 契约接入。逐产品能力以测试和实现为准；未在专用 VM 实机验证的路径（如 Mods sandbox、Windows 服务与升级、部分产品 Hook 表面）不得宣称已验证；`docs/architecture/phase-1-implementation-status.md` 为 2026-10-31 历史快照，仅作参考，当前状态以代码和本模块 `CLAUDE.md` 为准。Axivow Agent 配置禁止环境变量注入。
