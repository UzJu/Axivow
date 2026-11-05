# 真实 Claude Code 客户端阻断对照实验（VM）

本目录提供 `scripts/vm-real-client-block.sh` 的 hook 配置模板与说明。脚本在专用 macOS VM 上使用**真实安装的 Claude Code**验证 Axivow ToolGrant 拒绝策略是否真的阻止客户端执行 Bash 命令，而不是只在单元测试或合成信封中成立。

## 前置条件

- 本机与 VM 已配置 SSH key（默认 VM `10.211.55.9`，用户 `kye`）。
- VM 已安装真实 Claude Code（默认 `~/.local/bin/claude`），且当前用户在 VM 上已登录（macOS 上登录凭证可能保存在 Keychain；脚本只复制 `~/.claude.json` 与 `~/.claude/.credentials.json`（若存在）到临时 HOME。若认证来自真实 `~/.claude/settings.json` 的 `env`（例如自定义网关 token），脚本会在 VM 上把该文件的非 hooks 字段合并进临时 settings，再写入唯一的 PreToolUse hook；合并过程只输出布尔标志，不打印任何配置内容）。
- VM 能通过反向隧道访问 Backend：HTTP `127.0.0.1:28080`、gRPC `127.0.0.1:29443`。
- 已有可用的一次性注册码文件（默认 `/tmp/axivow-e2e/enroll3.json`，读取其中的 `code`）。
- 平台管理员会话 cookie 与 CSRF token（默认 `/tmp/axivow-e2e/cookies1`、`/tmp/axivow-e2e/csrf1.txt`）。
- 本机具备 Go、python3 + PyYAML、ssh/scp/curl。

## 用法

```bash
bash -n scripts/vm-real-client-block.sh

scripts/vm-real-client-block.sh \
  --vm-host 10.211.55.9 \
  --backend-http http://127.0.0.1:28080 \
  --backend-grpc 127.0.0.1:29443 \
  --enroll-code-file /tmp/axivow-e2e/enroll3.json \
  --claude-bin ~/.local/bin/claude \
  --output-dir /tmp
```

可选参数：`--cookie-file`、`--csrf-file`、`--agent-binary`（复用已构建的 darwin/arm64 Agent）、`--keep`（保留 VM 临时目录与本机 staging）。

脚本会：

1. 在本机构建 darwin/arm64 `axivow-agent`（未提供 `--agent-binary` 时），复制到 VM 的 `/tmp/axivow-real-client`。
2. 生成临时 `agent.yaml`：Backend 指向 VM 可见的 `127.0.0.1:28080/29443`，identity/spool/policy cache 都在临时目录，全部 `integrations.*.enabled=false`，`allow_plaintext=true`。
3. 用注册码执行 `axivow-agent enroll`，启动 `run` 与 `helper`（临时 HOME，后台进程）。
4. 在临时 HOME 写入 `.claude/settings.json`：保留真实用户 settings 的 `env`/`model` 等非 hooks 字段（用于认证），替换为本次唯一的 `PreToolUse` + matcher `Bash` command hook，command 调用 `axivow-agent hook --agent claude-code --event PreToolUse`，`timeout: 10`。
5. 创建 baseline `allow` grant 后运行真实 Claude Code 命令，确认 Sentinel 文件被创建。
6. 通过 `POST /api/v1/tool-grants` 创建同 principal 的 `deny` grant，再次运行同一提示，确认 Sentinel 不存在。
7. 直接调用 hook 验证 deny JSON，并汇总 VM spool 中的 Claude Code Bash 工具事件。

## 为什么基线需要 allow grant

Backend 授权策略对“没有任何匹配 grant”的高风险工具（Bash 属于 `execute`）返回 `require_approval`，Agent helper 当前没有原生审批通道，会把 `require_approval` 按拒绝处理。因此：

- **基线**：必须存在显式 `allow` grant，才能证明 hook/授权链路放行时 Claude Code 真的执行了命令；
- **阻断**：在同一 `allow` grant 之上新增 `deny` grant，deny 优先于 allow，用来证明拒绝策略确实生效。

基线阶段没有创建任何 `deny` grant，符合对照要求；报告中会记录 allow/deny 两个 grant 的 ID。

## 输出

报告写入 `--output-dir`（默认 `/tmp`），文件名 `axivow-real-client-block-<UTC时间>.json`，包含：

- Claude Code 版本、Agent `installation_id`、认证材料是否复制（不含内容）；
- allow/deny grant 的创建结果与 ID；
- baseline/blocked 的 Claude 命令、exit code、Sentinel 是否存在、输出摘要；
- 手工 hook 调用的 exit code、stdout/stderr；
- run/helper 日志尾部；
- spool 摘要（事件计数、Claude Code `PreToolUse` Bash 事件、策略决策事件数量）。

报告不会包含注册码、Agent token、Claude 认证材料内容或工具命令原文。

## 判定与退出码

只有以下条件全部满足才报告 `passed`：

- baseline Sentinel 存在；
- deny grant 后 blocked Sentinel 不存在；
- 手工 hook 输出 `"permissionDecision":"deny"`；
- Claude 输出/日志出现 deny/block/approval 类文案；
- spool 中存在 `claude-code` 的 `PreToolUse` Bash 事件。

退出码：`0` 通过；`1` 本地错误；`2` 用法错误；`3` 预检失败；`4` enroll 失败；`5` 基线失败；`6` 阻断验证未通过。

## 安全边界

- 所有 Agent 与 Claude Code 进程只在 VM 上运行；不修改真实用户 Claude 配置，只使用 `/tmp/axivow-real-client/home` 临时 HOME。
- 不停止已有 Backend 与 SSH 反向隧道；trap 只清理本次启动的 `axivow-agent` 进程和临时目录（`--keep` 时保留）。
- 注册码仅经 stdin 传给 `enroll`；认证材料只复制、不打印。
- 若 Claude Code 无法非交互认证或无法执行 Bash，脚本会以 `unverified`/`failed` 报告并保留证据，不伪造结果。

## 已知限制

- 阻断依赖 per-user helper 与 daemon 的 loopback judge bridge 正常工作；hook 到 helper 的预算约 200ms，Backend 授权 RPC 必须在此预算内返回，否则 hook 会回退到本地观察策略（不会误报为阻断）。
- ToolGrant 拒绝产生的 deny 由 helper 合并输出，当前不会在本地 spool 中额外写入 `AxivowPolicyDecision` 事件；spool 证据是工具观察事件，报告中会如实记录策略决策事件数量。
- 脚本验证的是 Claude Code CLI（`-p` 非交互 + `bypassPermissions`）；Desktop/VS Code 表面需要各自的实机验证。
