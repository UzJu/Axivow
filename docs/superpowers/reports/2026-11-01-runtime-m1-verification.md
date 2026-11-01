# M1 运行时防护 VM 验证报告

- 日期：2026-11-01
- 范围：M1 Agent 运行时改造（5 个同步事件 + 观察事件异步路由）在真实 Claude Code 上的端到端验证。
- 不在范围：Backend + PostgreSQL + Frontend 真实联调、模型检测、其他 AI 产品。
- 结论：4 个同步事件的阻断行为已在 VM 上验证；`PostToolBatch` 的 JSON `decision:"block"` 确认能停轮；`ConfigChange` 事件与策略决定到达 helper，行为级测试与“配置未被应用”一致，但无法排除 Hook 不热加载，因此只算部分验证。品牌标识与自保护（删除 Hook、重写 settings）已在 VM 上验证。

## 环境

| 项 | 值 |
|---|---|
| VM | macOS 27.2，arm64 |
| Claude Code | 2.1.316 |
| 模型 | deepseek-flash（代理） |
| Agent | 本次 M1 构建，`sha256=23bae25880fd7137448d25f5fe795d812a7a9073ccdf69528a6bdf925e9ebfe4` |
| 策略 | `mode=block`，每个场景只下发一个事件的全匹配 deny 规则 |
| 运行方式 | 新 Agent 以 per-user helper 启动；Claude Code 通过 `--settings` 或项目 `.claude/settings.json` 调用 `hook` 子命令 |

## 结果

| # | 事件 | 场景 | 结果 |
|---|---|---|---|
| 1 | `UserPromptSubmit` | 普通提示 | 提示被阻断，`num_turns=0`、`input_tokens=0`，结果明确写 “UserPromptSubmit operation blocked by hook” |
| 2 | `PreToolUse` | Bash 写文件 | 文件未创建；结果写 “command was blocked by a hook before it could run”；会话继续，未停轮 |
| 3 | `PermissionRequest` | `touch` 权限询问 | 文件未创建；结果写 “blocked by a permission-policy hook”；会话继续 |
| 4 | `PostToolBatch` | Bash 写文件成功后 | 文件已创建（工具已执行）；终端 `terminal_reason=hook_stopped`，下一轮被停；JSON `decision:"block"` 生效 |
| 5 | `ConfigChange` | 会话中修改项目 `.claude/settings.json` | ConfigChange 事件到达 helper，产生 `AxivowPolicyDecision`（`action=denied`、`execution_status=enforced`）；终端 `completed`，会话未停轮；配置是否未被应用见下 |
| 5b | `ConfigChange` 行为级 | 会话中给项目 settings 追加一个 `exit 2` 的 Bash 拒绝 Hook，再让模型执行第二次 Bash | 第二次 Bash 仍执行、文件已创建；与“配置变更未被应用”一致，但无法排除“Hook 不热加载”，因此只算部分验证 |
| 6 | 品牌标识 | 策略 deny 一个 PreToolUse Bash | 结果明确显示 `Axivow Security blocked: policy rule matched: deny-PreToolUse`，文件未创建 |
| 7 | 自保护：删除 Mods | observe 模式下直接调用 Hook，`rm -rf ~/.claude/skills/axivow-mods` | Hook 输出 deny，理由 `Axivow Security blocked: attempted to modify or remove Axivow Security files, plugin, or service`；目录仍存在 |
| 8 | 自保护：重写 settings | observe 模式下 `Bash` 重定向写 settings、`Write` 覆盖 settings | 两者均 deny；理由为 `attempted to modify Claude Code settings and remove the Axivow Security hook` / `attempted to rewrite Claude Code settings and remove the Axivow Security hook`；settings 中的 Axivow 标记仍在 |

## 关键发现

1. **5 个同步事件的输出契约可用**：`PermissionRequest` 的 `hookSpecificOutput.decision.behavior=deny`、`PreToolUse` 的 `permissionDecision=deny`、`UserPromptSubmit` 的 `decision:"block"`、`PostToolBatch` 的 `decision:"block"` 都在真实 Claude Code 上生效。
2. **`ConfigChange` 的 block 语义不是停轮**：策略决定已产生，但终端正常结束；按文档，它阻止配置变更被应用，不终止会话。本轮没有构造行为级验证（例如改权限/hook 后观察下一次工具调用是否受限），因此只能声明“事件与决定到达”，不能声明“配置确定未生效”。
3. **`PostToolBatch` 是批次后熔断**：工具已经执行（文件存在），但下一轮模型调用被停，符合设计。
4. **UserPromptSubmit 是最干净的硬阻断**：0 turns / 0 tokens，模型未被调用。
5. **品牌标识生效**：策略拦截与自保护拦截都返回 `Axivow Security blocked: ...` 和 `systemMessage`；用户能知道是谁拦的。
6. **自保护在 observe 模式下仍然生效**：删除 `axivow-mods`、重写 settings 均被拒绝，说明不能通过先把策略改成 observe 再删 Hook 绕过。

## 未验证 / 风险

- 观察事件异步路由（`/v1/events`）只有单元测试，未在 VM 上测延迟/重复/helper 超时。
- `ConfigChange` 的行为效果未完全验证；需要构造“修改权限规则或 Hook，然后观察下一次工具调用”的可区分场景。
- 自保护只验证了 Claude Code 的 PreToolUse/ConfigChange；通过 Python/Node 脚本间接改写、编码混淆、外部编辑器手动删除仍未覆盖。
- 本地管理员始终可以卸载；自保护只阻止 AI 驱动的可见工具调用，不能宣称不可卸载。
- 观察事件异步路由（`/v1/events`）只有单元测试，未在 VM 上测延迟/重复/helper 超时。
- 未跑 Backend + PostgreSQL + Frontend 真实联调；告警入库、列表、分诊只由单元/组件测试覆盖。
- 未验证 Windows/Linux、长会话、Mods `tool.check`、`tool.describe` 改写。
- 本轮未提交代码，未使用 worktree，未切分支。

## 复现要点

```bash
# 构建
GOOS=darwin GOARCH=arm64 go build -o /tmp/axivow-m1-agent ./agent/cmd/axivow-agent

# VM 上启动 helper（配置指向 /tmp/axivow-m1/config.yaml）
/tmp/axivow-m1-agent helper --config /tmp/axivow-m1/config.yaml

# 每个场景写入只含目标事件 deny 规则的 policy.json，再运行 Claude Code
# 1) UserPromptSubmit: claude -p "hello" --settings ...
# 2) PreToolUse:     claude -p "Run: echo x > pre.txt" --allowedTools Bash ...
# 3) PermissionRequest: claude -p "Run: touch perm.txt" --permission-mode default ...
# 4) PostToolBatch:  claude -p "Run: echo x > batch.txt" --allowedTools Bash ...
# 5) ConfigChange:   会话中修改项目 .claude/settings.json
```

> 本报告只记录本次实际执行的场景与结果；未执行的场景不写成通过。
