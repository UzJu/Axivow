# OS Matrix 探针测试

`test/osmatrix` 在真实操作系统上运行 `axivow-agent` 二进制，验证跨平台的探针行为：

- `TestAgentVersion`：二进制可执行、版本输出正确。
- `TestAgentClaudeCodeHookObserve`：PreToolUse Hook 的 stdin → 解析 → DLP → spool 路径。
- `TestAgentClaudeCodeInstallUninstall`：安装/卸载 Claude Code 接入，保留用户自有 hook。
- `TestAgentServiceLifecycle`：launchd（macOS）、systemd（Linux）、Windows SCM 的服务注册、启动、停止与卸载。

## 本地运行

```bash
go test ./test/osmatrix -v
```

服务测试会写系统服务，只允许在一次性 runner 或专用 VM 上运行：

```bash
AXIVOW_OSMATRIX_SERVICE=1 go test ./test/osmatrix -run TestAgentServiceLifecycle -v
```

不要在开发机或真实用户环境执行服务测试；测试结束会用 `sudo rm -rf` 清理自己创建的临时目录。

## CI 矩阵

见 [.github/workflows/os-matrix.yml](../../.github/workflows/os-matrix.yml)：

| Runner | 单元测试 | 构建/Vet | 真实二进制 smoke | 服务测试 |
| --- | --- | --- | --- | --- |
| ubuntu-22.04 / 24.04 | 是 | 是 | 是 | systemd |
| windows-2022 / 2025 | 信息性（已知缺口） | 是 | 是 | SCM |
| macos-15 | 是 | 是 | 是 | launchd |
| macos-15-intel | 是 | 是 | 是 | launchd |

交叉编译矩阵覆盖 `linux/amd64`、`linux/arm64`、`windows/amd64`、`windows/arm64`、`darwin/amd64`、`darwin/arm64`。

## 已知缺口

- **Windows 单元测试**：现有测试大量断言 Unix mode（0600/0644）；Windows 上 `Mode().Perm()` 返回 666/777。`windows-unit-known-gaps` job 只暴露问题，不阻塞矩阵；真实二进制 smoke 已覆盖 Windows 的 Hook、安装/卸载和 SCM 服务。
- **Windows 客户端系统**：托管 runner 只提供 Windows Server，没有 Windows 10/11 客户端。
- **旧 macOS**：托管 runner 不提供 macOS 12/13；如需覆盖，使用 Intel Mac 或 AWS mac1。
- **重启持久化、TCC/Full Disk Access、Gatekeeper 首次运行、系统扩展**：托管 runner 无法验证，仍需一台可复位的真 Mac。
- **真实 AI 产品**：本包不安装 Claude Code/Codex 等产品；L3 产品版本测试在 `test/e2e`。
