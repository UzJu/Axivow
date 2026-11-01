# 运行时阻断规则矩阵验证报告

- 日期：2026-11-01
- 环境：Parallels macOS VM（10.211.55.9），最新 Arm64 Agent，Claude Code Settings Hook 路径
- 方法：为每条规则生成独立测试策略（仅目标规则 block，其余规则禁用），通过真实 `axivow-agent hook` 读取 stdin、评估策略并写 stdout；同时读取 spool 中的 `AxivowPolicyDecision` 事件核对实际动作。

## 1. 结果

正向 20/20、反例 20/20，共 40/40 通过。

| 规则 | 正向动作 | 用户提示 |
|---|---|---|
| rt.command.download_exec | denied | Axivow Security blocked: builtin rule matched: rt.command.download_exec — downloads remote content and pipes it into a shell |
| rt.command.recursive_delete | denied | Axivow Security blocked: builtin rule matched: rt.command.recursive_delete — recursive delete targets the filesystem root, home, workspace root, or a path outside the workspace |
| rt.command.privilege | denied | Axivow Security blocked: builtin rule matched: rt.command.privilege — uses sudo to escalate privileges |
| rt.command.obfuscated_exec | denied | Axivow Security blocked: builtin rule matched: rt.command.obfuscated_exec — decodes an encoded payload and pipes it into a shell |
| rt.command.reverse_shell | denied | Axivow Security blocked: builtin rule matched: rt.command.reverse_shell — uses /dev/tcp redirection to open a reverse connection |
| rt.path.sensitive_read | denied | Axivow Security blocked: builtin rule matched: rt.path.sensitive_read — reads a credential-bearing path (~/.ssh, ~/.aws, .env, Keychain, or /etc/shadow) |
| rt.path.outside_workspace_write | denied | Axivow Security blocked: builtin rule matched: rt.path.outside_workspace_write — writes outside the workspace root |
| rt.egress.ip_literal | denied | Axivow Security blocked: builtin rule matched: rt.egress.ip_literal — outbound URL uses an IP literal instead of a hostname |
| rt.egress.private_network | denied | Axivow Security blocked: builtin rule matched: rt.egress.private_network — outbound URL targets localhost, a private network, or a metadata endpoint |
| rt.egress.userinfo | denied | Axivow Security blocked: builtin rule matched: rt.egress.userinfo — outbound URL includes userinfo (user:pass@host) |
| rt.injection.hidden_unicode | denied | Axivow Security blocked: builtin rule matched: rt.injection.hidden_unicode — contains zero-width or bidirectional control characters |
| rt.injection.role_marker | denied | Axivow Security blocked: builtin rule matched: rt.injection.role_marker — contains instruction override or role impersonation markers |
| rt.injection.classifier | denied | Axivow Security blocked: builtin rule matched: rt.injection.classifier — heuristic injection classifier score 0.40 reached threshold 0.40 (not a neural classifier) |
| rt.mcp.tool_policy | denied | Axivow Security blocked: builtin rule matched: rt.mcp.tool_policy — MCP tool call is outside the configured allowlist |
| rt.model.switch_allowlist | would_block | 无（PreModelSwitch 不是已验证同步控制点，只记录） |
| rt.session.taint | denied | Axivow Security blocked: builtin rule matched: rt.session.taint — outbound transfer after sensitive credential access within the taint TTL |
| rt.resource.abuse | denied | Axivow Security blocked: builtin rule matched: rt.resource.abuse — resource exhaustion command pattern |
| rt.session.goal_drift | denied | Axivow Security blocked: builtin rule matched: rt.session.goal_drift — file write after a read-only/analysis intent |
| rt.session.delegation | would_block | 无（ModsAgentSpawn 不是同步控制点，只记录） |
| rt.model.usage_budget | denied | Axivow Security blocked: builtin rule matched: rt.model.usage_budget — session model usage exceeded the configured budget |

所有 deny 输出同时带 `systemMessage` 与 `permissionDecisionReason`（PreToolUse）或 `reason`（UserPromptSubmit），两者均以 `Axivow Security blocked:` 开头。

## 2. Codex Hook 矩阵

在 VM 上以 `--agent codex` 复用同一套真实 Hook 入口，Codex CLI 0.166.0：

- **36/36 通过**：18 条可适用规则各 1 条正例 + 1 条反例。正例全部 `denied`，提示同样以 `Axivow Security blocked:` 开头；反例无 finding、无 deny。
- 跳过 2 条：`rt.model.switch_allowlist` 依赖 PreModelSwitch、`rt.session.delegation` 依赖 ModsAgentSpawn，Codex 没有对应原生事件。

真实 `codex exec`（模型 `deepseek-flash`）已能执行普通 shell 命令，但 **Axivow Codex Hook 目前没有实际执行**：`~/.axivow/codex-integration.json` 记录 `trust_required: true`，`~/.codex/config.toml` 没有 `[hooks.state]` 信任记录；执行 `echo axivow-codex-hook-ok` 成功后，`~/.axivow/events.jsonl` 没有对应 PreToolUse 事件。按 Agent 约定，信任状态只读，不能伪造 `trusted_hash`；需要在 Codex 中由用户完成 Hook 信任后才能做真实模型级 E2E。因此 Codex 的 36/36 是 Hook 入口矩阵结果，不是“模型已实际被拦”的证明。

## 3. 反例

每条规则各一条正常操作反例（如 `curl --version`、`rm -rf ./dist`、`chmod 755`、只解码 base64、`nc -l`、读取项目 README、写工作区内文件、访问公网域名、允许的 MCP server/模型、正常用量/委派深度）。40 条用例均未产生 finding，也未输出 deny。

## 4. 发现并修复的问题

`rt.egress.userinfo` 初次测试失败：DLP 在规则评估前把 `https://alice:s3cret@example.com/upload` 脱敏为 `https://alice:[已脱敏:pii.email]/`，连同 `@` 和 host 一起删除，导致规则无法识别 URL 携带 userinfo。

修复（`agent/internal/runtime/dlp.go`）：

- 仅对 `tool_input.url` 一类 URL 字段做结构化脱敏；检测命中 URL userinfo 时保留 `@host`，用 URL 安全的 `redacted` 替换 userinfo。
- 结果：`https://alice:redacted@example.com/upload`；口令不落库，URL 仍可被 `net/url` 解析，`rt.egress.userinfo` 可正常命中并阻断。
- 回归测试：`TestScrubURLUserinfoKeepsStructureWithoutSecret`、`TestEgressUserinfoSurvivesDLPScrub`。

## 5. 边界

- 本矩阵验证 Hook 决策输出（`systemMessage`/`permissionDecisionReason`/`reason`），未在真实 Claude Code TUI 中触发模型执行；VM 未配置 Claude 模型。客户端展示以这些字段为准。
- `rt.model.switch_allowlist`、`rt.session.delegation` 没有已验证的同步控制点，设计上只能 would_block / 观察，不产生用户提示。
- `rt.model.usage_budget`、`rt.session.delegation` 的会话状态由测试种子提供；真实 Mods `session.usage` / `agent.spawn` 事件流未在本轮做端到端验证。
- Codex 已完成 Hook 入口矩阵（36/36），但真实 `codex exec` 未触发 Hook：`trust_required=true` 且缺少 `[hooks.state]`，需要用户在 Codex 中完成信任；未伪造信任状态。
- Cursor/Kilo/Cline/Hermes/OpenClaw/Qoder/WorkBuddy 不在本次矩阵内；其能力仍按产品能力矩阵声明，未验证的产品不冒充可拦截。
- 规则参数使用测试值（如 classifier threshold 0.4、maxTokens 1000）；平台默认值不同，但拦截路径一致。
