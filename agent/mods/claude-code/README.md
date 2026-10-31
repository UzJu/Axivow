# Claude Code Mods adapter 资源

此目录预留 Claude Code Mods 插件源文件。Mods 插件应由 Agent 安装器按所有权标记管理，并通过受限 IPC 调用 Go Agent；策略、设备身份、事件缓冲和 Backend 通信仍由 Go Agent 负责。

当前仅为脚手架：没有注册任何事件，不应作为已启用的安全 adapter 安装。实现时按 `docs/architecture/agent-distribution-and-hooks.md` 的能力协商、版本矩阵、`turn.step` generator 和安装/卸载要求补齐。
