# 真实 AI 客户端 VM 阻断矩阵

本目录提供 `scripts/vm-real-client-matrix.sh` 的 hook 模板与说明。脚本在专用 macOS VM 上使用**真实安装的 AI 客户端**验证 Axivow ToolGrant 拒绝策略是否在客户端工具执行前生效，并把“真实 CLI 验证”“真实 CLI 最小命令”“仅静态配置证据”“未验证”分开报告。

## 覆盖范围

| 客户端 | 验证方式 | 判定 |
|---|---|---|
| Claude Code | 真实 CLI、临时 HOME、真实 Agent daemon/helper、allow/deny ToolGrant | 基线 sentinel 创建；deny 后 sentinel 不存在 |
| Codex CLI | 真实 CLI、临时 HOME/CODEX_HOME、复制现有 provider 配置 | 基线 sentinel 创建；deny 后 sentinel 不存在 |
| Cursor | GUI 无头不可行；临时 HOME 写入 21 个事件的 `hooks.json` schema | 仅静态证据，不声称执行 |
| WorkBuddy | Electron GUI 无无头入口；临时 HOME 写入 12 个事件的 `settings.json` | 仅静态证据，不声称执行 |
| Qoder CLI | 临时 HOME 写入 18 个事件的 exec-form hooks；尝试最小真实命令 | 未登录，记录认证 blocker；spool 事件证明 hook 被加载 |
| Kilo Code | 临时 HOME 安装全局 JS 插件；尝试最小真实命令 | 无 provider 认证/超时；spool 事件证明插件被加载 |
| OpenClaw | 临时 HOME 安装 bridge 插件并运行 `agent exec`；allow/deny `read` 对照 | 最小命令成功；deny 后 spool `after_tool_call.error` 为 `explicit_deny` |
| Hermes Agent | 临时 HOME 写入 11 个 shell hook；尝试最小真实命令 | 最小命令可完成，但本次未加载 Axivow hook，未完成 deny 对照；部分运行因准备运行时超时 |
| Cline | VM 未安装 CLI/扩展 | 未验证 |
| DeepSeek Harness | VM 未安装 `dsh`/`~/.dsh` | 未验证 |

说明：

- Claude Code 与 Codex 使用 sentinel 文件作为真实执行证据；deny grant 后 sentinel 不存在，同时 hook 输出 deny JSON。
- OpenClaw 的 mock 模型会调用 `read` 工具。allow grant 下 `after_tool_call.error` 是 OpenClaw 自身的 sandbox 路径错误；deny grant 下变为 `Axivow Security blocked: tool authorization denied: explicit_deny`。这不是 sentinel 执行证据，脚本把它标记为 `deny_observed`，不并入 `deny_verified`。
- Qoder/Kilo 的 spool 事件（如 `qoder/SessionEnd`、`kilocode/plugin.loaded`、`kilocode/chat.message`）只能证明 hook/plugin 被真实 CLI 加载，不能证明工具调用被阻断。
- Cursor/WorkBuddy 只校验临时 HOME 中的配置 schema 与 marker，不声称真实客户端执行。

## 前置条件

- 本机与 VM 已配置 SSH key（默认 VM `10.211.55.9`）。
- VM 已安装目标客户端和 Axivow Agent 所需环境；脚本会在 VM 上探测路径与版本，缺失时记录 blocker。
- VM 能通过反向隧道访问 Backend：HTTP `127.0.0.1:28080`、gRPC `127.0.0.1:29443`。
- 平台管理员会话 cookie 与 CSRF token（默认 `/tmp/axivow-e2e/cookies1`、`/tmp/axivow-e2e/csrf1.txt`）。
- 注册码文件作为回退（默认 `/tmp/axivow-e2e/enroll4.json`）。脚本会优先通过 `POST /api/v1/enrollment-tokens` 生成新的一次性注册码，避免复用已消费的码。
- 本机具备 Go、python3 + PyYAML、ssh/scp/curl。

## 用法

```bash
bash -n scripts/vm-real-client-matrix.sh

scripts/vm-real-client-matrix.sh \
  --vm-host 10.211.55.9 \
  --backend-http http://127.0.0.1:28080 \
  --backend-grpc 127.0.0.1:29443 \
  --enroll-code-file /tmp/axivow-e2e/enroll4.json \
  --output-dir /tmp
```

可选参数：

- `--cookie-file`、`--csrf-file`：管理员会话与 CSRF。
- `--claude-bin`、`--codex-bin`：VM 上的客户端路径，`~` 按 VM 用户 home 展开。
- `--agent-binary`：复用已构建的 darwin/arm64 Agent。
- `--client-timeout`：Claude/Codex 单次真实运行上限，默认 180 秒。
- `--optional-timeout`：Qoder/Kilo/OpenClaw/Hermes 最小命令上限，默认 90 秒。
- `--skip-claude`、`--skip-codex`：跳过对应真实对照。
- `--no-optional`：不尝试 Qoder/Kilo/OpenClaw/Hermes 的最小命令。
- `--keep`：保留 VM 临时目录与本机 staging。

## 脚本流程

1. 预检 SSH、Backend HTTP/gRPC、CSRF；解析 VM 路径。
2. 本机构建 darwin/arm64 `axivow-agent`，生成临时 `agent.yaml`：Backend 指向 VM 可见入口，identity/spool/policy cache 在临时目录，所有 `integrations.*.enabled=false`。
3. 渲染模板到本机 staging：Claude settings、Codex hooks、Cursor/WorkBuddy/Qoder/Hermes 配置、Kilo 插件、OpenClaw bridge 与插件目录。
4. 复制到 VM 唯一临时目录；通过 Backend API 生成一次性注册码并执行 `enroll`；启动临时 `run` 与 `helper`。
5. Claude Code：复制真实认证材料到临时 HOME（只复制、不打印），合并真实 settings 的非 hooks 字段；创建 allow grant，运行真实 CLI 创建 sentinel；创建 deny grant，运行同一 prompt，断言 sentinel 不存在、输出含 deny/block、手工 hook 输出 deny JSON。
6. Codex：复制 `~/.codex/config.toml`、model catalog 与可选 `auth.json` 到临时 CODEX_HOME；写入 12 个事件的 `hooks.json`；创建 allow/deny grant，运行 `codex exec` 对照 sentinel。临时 CODEX_HOME 的 hook 未持久化信任，真实运行显式使用 `--dangerously-bypass-hook-trust`；该参数只用于本测试 harness，不写入配置。
7. 收集其他客户端版本、安装路径、真实配置文件是否存在，以及临时 HOME 中 hook/plugin 的 schema、事件数、marker 数。
8. 可选最小真实命令：Qoder、Kilo、OpenClaw、Hermes；独立临时 HOME，避免覆盖静态证据。
9. 收集 spool，生成 JSON 报告；`trap` 只清理本次启动的 Agent/客户端进程和临时目录，不停止 Backend/隧道。

## 模板

| 文件 | 用途 |
|---|---|
| `claude.settings.json.tmpl` | Claude Code `PreToolUse`/`Bash` command hook |
| `codex.hooks.json.tmpl` | Codex 12 个官方事件 command handler |
| `cursor.hooks.json.tmpl` | Cursor 21 个官方事件，`version: 1` |
| `workbuddy.settings.json.tmpl` | WorkBuddy 12 个事件，`AXIVOW_MANAGED_HOOK=1` |
| `qoder.settings.json.tmpl` | Qoder 18 个事件，exec-form `command` + `args` |
| `hermes.config.yaml.tmpl` | Hermes 11 个 shell hook，`pre_tool_call` 带 `fail_closed` |

模板中的 `__AGENT_BIN__`、`__AGENT_CONFIG__` 会被脚本替换为 VM 临时目录的绝对路径；渲染后会校验 JSON/YAML 合法性。

## 报告与判定

报告写入 `--output-dir`，文件名 `axivow-real-client-matrix-<UTC>.json`，schema 为 `axivow.real-client-matrix/v1`。主要字段：

- `environment`：VM、Backend、Agent installation/organization/endpoint ID、临时 HOME、注册码来源（`backend_api`/`file`）。
- `clients[]`：每个客户端的版本、安装方式、认证材料布尔标志、hook 配置路径/事件数/marker 数/是否被客户端加载、基线/阻断命令、exit code、sentinel、输出摘要、状态与原因。
- `summary`：`real_cli_tested`、`deny_verified`、`deny_observed`、`static_only`、`unverified`、`failed`。
- `spool`：事件计数、产品列表、工具事件、OpenClaw before/after tool call 记录。
- 报告不包含注册码、Agent token、客户端认证材料或模型请求内容；客户端输出按行脱敏并截断。

状态含义：

- `passed`：真实 CLI + sentinel 对照通过（Claude/Codex）。
- `deny_observed`：真实 CLI 运行成功，spool 中观察到 `explicit_deny`（OpenClaw）。
- `static_only`：仅临时 HOME hook 配置 schema 证据（Cursor/WorkBuddy）。
- `unverified`：客户端未安装、认证阻塞、超时或未完成 deny 对照。
- `failed`：基线或阻断验证不通过。

退出码：`0` 矩阵完成（Claude/Codex 通过或按参数跳过）；`1` 本地错误；`2` 用法错误；`3` 预检/上传失败；`4` enroll 失败；`5` Claude 验证失败；`6` Codex 验证失败。

## 安全边界

- 所有 Agent/AI 客户端进程只在 VM 上运行，只使用 `/tmp/axivow-real-client-matrix-*`；不修改真实用户配置。
- 认证材料只复制到临时 HOME，不打印；`.env`、`auth.json`、`config.toml` 等敏感文件内容不进入报告。
- 注册码只经 stdin 传给 `enroll`；优先通过 API 生成新码。
- 不停止已有 Backend 和 SSH 反向隧道；`trap` 只清理本次启动的进程和临时目录。
- 无法无头执行或无法认证时如实报告 blocker，不伪造执行结果。

## 已观察到的环境与限制（2026-11-06，VM 10.211.55.9）

- Node `v26.13.0`、Codex `0.166.0`、Qoder `1.1.81`、Kilo `7.8.18`、OpenClaw `2026.10.9`、Hermes `0.22.5` 均已存在；Cursor.app `3.27.22`、WorkBuddy `5.9.3`。
- Cursor `cursor-agent` 因 macOS 登录 keychain 锁定无法启动；GUI 无头不可行，因此只做静态证据。
- WorkBuddy 是 Electron GUI，没有可用的无头 CLI 入口。
- Qoder 未登录（`Not logged in`）；Kilo 无 provider 登录（`You need to sign in`）或等待登录超时。
- Hermes 最小命令有时可在超时内完成；但临时 HOME 使用真实 config 时不会加载本矩阵写入的 Axivow shell hook，且部分运行在准备隔离 Python 运行时超时，因此未完成工具调用 deny 对照。
- Cline 与 DeepSeek Harness 在 VM 上未安装。
- Codex 0.166 的 `codex exec` 支持 `--dangerously-bypass-hook-trust`；测试使用它是为了让临时 CODEX_HOME 的 hook 在自动化中运行，不代表生产配置应使用该参数。
- OpenClaw 的真实配置使用 `mock/mock-tool` 模型；最小命令成功，deny 证据来自 spool 的 `after_tool_call.error`，不是 sentinel 文件。
