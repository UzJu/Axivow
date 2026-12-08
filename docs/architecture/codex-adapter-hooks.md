# Codex CLI Hook Adapter 契约

- 状态：契约基线，Task 1 冻结
- 日期：2026-10-31
- 范围：Axivow Endpoint Agent 的 `codex` adapter 接入 OpenAI Codex CLI hooks 的事件目录、stdin 字段、输出契约、失败语义、信任模型与版本门槛。
- 上游事实来源：[Codex hooks 官方文档](https://learn.chatgpt.com/docs/hooks)、`codex-rs/hooks` 源码、`codex-rs/config/src/hook_config.rs`。
- 测试夹具：`agent/internal/adapter/codex/testdata/hooks/`（字段表与 golden 输出见同目录 `README.md`）。

本文档是后续 Codex hook 实现（解析、normalize、决策输出、安装、能力上报、端到端验收）的共同契约。实现与本文档不一致时，先修改本文档并说明理由，不在代码中静默偏离。

## 1. 版本门槛与运行表面

| 项 | 结论 | 依据 |
| --- | --- | --- |
| hooks 内部实现首次出现 | `0.99.0`，仅内部实现，不作为可用门槛 | release `rust-v0.99.0`（release notes #9691） |
| experimental hooks engine | `0.114.0`，仅支持 `SessionStart`/`Stop` | release `rust-v0.114.0` |
| hooks 正式 stable | `0.124.0`，支持 `config.toml` 内联、`requirements.toml`、MCP、`apply_patch`、长时 Bash | release `rust-v0.124.0`（“Hooks are now stable”） |
| `codex exec` 的 hook trust/exec 修复 | `0.141.0` | release `rust-v0.141.0`（release notes #26434） |
| hooks 可用性 | Stable，默认开启；`[features].hooks=false` 可关闭，`codex_hooks` 为废弃别名 | 官方文档、`codex-rs/features/src/lib.rs` |
| 运行表面 | CLI 已核实；IDE/Desktop/VS Code 官方 hooks 文档未列出，标 `unknown`；Cloud/Work 编排禁用 command hook | 官方文档 |
| Unix 执行 | 通过 `SHELL`（默认 `/bin/sh`）执行 | `codex-rs/hooks/src/engine/command_runner.rs` |
| Windows 执行 | 通过 `COMSPEC`（默认 `cmd.exe`）以 `/C` 执行 | 同上 |

能力上报规则：

- 版本 `< 0.124.0` 或无法探测：`hook:runtime`、`hook:install` 均为 `unsupported` / `unknown`，不写 `hooks.json`。
- `0.124.0 ≤ 版本 < 0.141.0`：CLI 交互表面按逐事件能力表上报；`codex exec` 表面因 trust/exec 路径未修复，标 `unknown`，不宣称可阻断。
- 版本 `≥ 0.141.0`：CLI 交互与 `codex exec` 均可用，按逐事件能力表上报；收到首个 hook 事件前 `hook:runtime` 保持 `pending_review`。
- 表面无法区分 CLI/Desktop/IDE 时返回 `unknown`；不得以 CLI 能力代表其他表面。

## 2. 事件目录

只注册官方文档列出的 12 个事件。事件名使用官方 PascalCase，作为 `hooks.json` 的事件键和 `hook_event_name` 的取值。

| 事件 | matcher | Axivow 控制点 | 可阻断 | 可改写输入 | 说明 |
| --- | --- | --- | --- | --- | --- |
| `SessionStart` | `source` | Observe | 否 | 否 | 会话启动/恢复/清理/压缩/分叉 |
| `SessionEnd` | `reason` | Observe | 否 | 否 | 短超时（默认 1s，上限 3s） |
| `SubagentStart` | `agent_type` | Observe | 否 | 否 | 子 Agent 启动 |
| `SubagentStop` | `agent_type` | Observe | 否 | 否 | Codex 支持 `decision:"block"` 请求继续，Agent 不使用 |
| `PreToolUse` | `tool_name` | 同步 | 是 | 是 | `permissionDecision:"deny"` 或 `allow`+`updatedInput` |
| `PermissionRequest` | `tool_name` | 同步 | 是 | 否 | `decision.behavior:"deny"`；`allow` 会跳过 Codex 审批 |
| `PostToolUse` | `tool_name` | Observe | 否 | 否 | `decision:"block"` 只替换工具结果，不撤销副作用 |
| `PreCompact` | `trigger` | Observe | 否 | 否 | 压缩前 |
| `PostCompact` | `trigger` | Observe | 否 | 否 | 压缩后 |
| `UserPromptSubmit` | 无（忽略） | 同步 | 是 | 否 | `decision:"block"` |
| `Stop` | 无（忽略） | Observe | 否 | 否 | Codex 支持 `decision:"block"` 继续，Agent 不使用 |
| `Interrupt` | 无（忽略） | Observe | 否 | 否 | 短超时（默认 1s，上限 3s） |

源码另含但官方未文档化的两个事件：

| 事件 | 处理 |
| --- | --- |
| `PreModelRequest` | experimental、未文档化：不注册；只在能力表出现，能力状态使用现有枚举 `unknown`，reason 注明 experimental（未文档化） |
| `PostModelRequest` | experimental、未文档化：不注册；只在能力表出现，能力状态使用现有枚举 `unknown`，reason 注明 experimental（未文档化） |

这两个事件统一标注 `experimental`；“12 + 2”只描述能力表的可见性：事件目录、策略事件名校验、安装条目都只接受上表 12 个官方事件。策略引用 `PreModelRequest`/`PostModelRequest` 必须得到明确的“未支持事件”解析错误，不得被静默忽略。

## 3. matcher 语义

- 只有 9 个事件支持 matcher：`SessionStart`、`SessionEnd`、`SubagentStart`、`SubagentStop`、`PreToolUse`、`PermissionRequest`、`PostToolUse`、`PreCompact`、`PostCompact`。
- `UserPromptSubmit`、`Stop`、`Interrupt` 忽略 matcher；写入 matcher 不生效，也不报错。
- 省略 `matcher`、写 `"*"` 或写 `""` 都匹配该事件的全部发生。
- matcher 是正则表达式，按事件语义匹配对应字段：
  - 工具事件匹配 `tool_name`；`apply_patch` 可额外用 `Edit`/`Write` 别名匹配，但事件里的 `tool_name` 恒为 `apply_patch`。Axivow 的 Bash/`apply_patch` 判定必须看事件里的 `tool_name`，不能看 matcher 别名。
  - `SessionStart` 匹配 `source`；`SessionEnd` 匹配 `reason`（当前只有 `other`）；`SubagentStart`/`SubagentStop` 匹配 `agent_type`；`PreCompact`/`PostCompact` 匹配 `trigger`（`manual`/`auto`）。
- 同事件多个 hook 组并发启动，彼此无法阻止或排序；Axivow 只承诺自身输出的决策生效。

`hooks.json` 采用 `#[serde(deny_unknown_fields)]`，只允许顶层 `description` 与 `hooks`，组对象只允许 `matcher` 与 `hooks`，handler 只允许 `type`、`command`、`commandWindows`、`timeout`。Axivow 不得写入任何自定义元数据；所有权标记使用命令参数 `--managed-by axivow`。

## 4. stdin 字段

### 4.1 公共字段

Codex 向每个 command hook 的 stdin 写一个 JSON 对象。公共字段如下；`turn_id` 与 `permission_mode` 按官方文档只出现在部分事件中，解析端必须容忍缺失。

| 字段 | 类型 | 必填 | 进入 `RuntimeEvent.Fields` | 进入 `KnownFieldNamesFor("codex")` | 处理 |
| --- | --- | --- | --- | --- | --- |
| `session_id` | string | 必填 | 否 | 否 | 映射 `NativeSessionID` |
| `transcript_path` | string | 必填 | 否 | 否 | **不读取文件内容**；不作为字段上传 |
| `cwd` | string | 必填 | 是 | 是 | 当前工作目录 |
| `hook_event_name` | string | 必填 | 否 | 否 | 映射 `NativeEventName`，取值同事件目录 |
| `model` | string | 必填 | 是 | 是 | 当前模型标识 |
| `turn_id` | string | 可选 | 是 | 是 | 缺省时按事件序配对并标 `unknown` |
| `permission_mode` | string | 可选 | 是 | 是 | 官方只为 9 个事件列出；缺失时按“需要审批”处理，不默认 bypass |

`permission_mode` 的已知取值至少包括 `default`、`acceptEdits`、`bypassPermissions`。Axivow 只在 `acceptEdits`/`bypassPermissions` 下允许 `PreToolUse` 的 `redact` 走 `allow`；其他值或缺失一律降级为 `deny`。

### 4.2 事件附加字段

| 事件 | 字段 | 类型 | 必填 | 进入 `Fields` | 进入 `KnownFieldNamesFor` | 处理 |
| --- | --- | --- | --- | --- | --- | --- |
| `SessionStart` | `source` | string | 必填 | 是 | 是 | `startup`/`resume`/`clear`/`compact`/`fork` |
| `SessionEnd` | `reason` | string | 必填 | 是 | 是 | 当前只有 `other` |
| `SubagentStart` | `agent_id` | string | 必填 | 是 | 是 | 映射 `NativeAgentID` |
| `SubagentStart` | `agent_type` | string | 必填 | 是 | 是 | 子 Agent 类型 |
| `SubagentStop` | `agent_id` | string | 必填 | 是 | 是 | 映射 `NativeAgentID` |
| `SubagentStop` | `agent_type` | string | 必填 | 是 | 是 | 子 Agent 类型 |
| `SubagentStop` | `agent_transcript_path` | string | 必填 | 否 | 否 | **不读取文件内容**；不作为字段上传 |
| `SubagentStop` | `stop_hook_active` | bool | 必填 | 是 | 是 | 防止 Stop hook 递归 |
| `SubagentStop` | `last_assistant_message` | string | 必填 | 是 | 是 | 子 Agent 最后一条助手消息 |
| `PreToolUse` | `tool_name` | string | 必填 | 是 | 是 | Bash/`apply_patch`/MCP 工具名 |
| `PreToolUse` | `tool_use_id` | string | 必填 | 是 | 是 | 映射 `NativeToolID` |
| `PreToolUse` | `tool_input` | object | 必填 | 是 | 是 | 原始 JSON；Bash/`apply_patch` 的 `command` 必须为 string 才可改写 |
| `PermissionRequest` | `tool_name` | string | 必填 | 是 | 是 | 无 `tool_use_id` |
| `PermissionRequest` | `tool_input` | object | 必填 | 是 | 是 | 可含 `tool_input.description`，按可选处理 |
| `PostToolUse` | `tool_name` | string | 必填 | 是 | 是 | 工具名 |
| `PostToolUse` | `tool_use_id` | string | 必填 | 是 | 是 | 与 `PreToolUse` 配对 |
| `PostToolUse` | `tool_input` | object | 必填 | 是 | 是 | 原始输入 |
| `PostToolUse` | `tool_response` | object | 必填 | 是 | 是 | 工具结果；仅观察，不改写 |
| `PreCompact` | `trigger` | string | 必填 | 是 | 是 | `manual`/`auto` |
| `PostCompact` | `trigger` | string | 必填 | 是 | 是 | `manual`/`auto` |
| `UserPromptSubmit` | `prompt` | string | 必填 | 是 | 是 | 用户输入 |
| `Stop` | `stop_hook_active` | bool | 必填 | 是 | 是 | 防止 Stop hook 递归 |
| `Stop` | `last_assistant_message` | string | 必填 | 是 | 是 | 最后一条助手消息 |
| `Interrupt` | 无 | — | — | — | — | 只有公共字段 |

### 4.3 `KnownFieldNamesFor("codex")`

实现必须返回且仅返回 normalize 实际会产生的字段，避免出现永远 `not_observed` 的伪覆盖项：

```text
prompt, tool_name, tool_use_id, tool_input, tool_response, cwd, model,
permission_mode, turn_id, source, reason, trigger, agent_id, agent_type,
stop_hook_active, last_assistant_message
```

`session_id`、`hook_event_name` 映射到原生 ID/事件名；`transcript_path`、`agent_transcript_path` 不进入字段表、不读取内容、不承诺检查，覆盖状态不得标为 `observed`。未知字段不静默丢弃：原始 JSON 仍进入 `RuntimeEvent.Raw`（脱敏后），解析端对未知顶层字段保留原值。

## 5. 输出契约

Hook 进程向 stdout 写一个 JSON 对象；stdout 为空表示“无意见/放行”。只有显式 deny/block 或退出码 2 才阻断。Axivow adapter 统一使用退出码 0 + JSON，不使用退出码 2。

### 5.1 逐事件 golden

| 事件 | 策略结果 | stdout |
| --- | --- | --- |
| `PreToolUse` | allow / 无规则 | 空输出 |
| `PreToolUse` | deny | `hookSpecificOutput.permissionDecision:"deny"` + `permissionDecisionReason` |
| `PreToolUse` | redact，`permission_mode` 为 `acceptEdits`/`bypassPermissions`，且 `updatedInput` 合法 | `permissionDecision:"allow"` + `updatedInput` |
| `PreToolUse` | redact，但 `permission_mode` 需要审批 | `permissionDecision:"deny"`，reason“需要审批，无法自动改写” |
| `PreToolUse` | redact，但 Bash/`apply_patch` 缺 string `command`，或其他工具 `tool_input` 非对象 | `permissionDecision:"deny"`，reason 说明无法安全改写 |
| `PermissionRequest` | deny | `hookSpecificOutput.decision.behavior:"deny"` + 可选 `message` |
| `PermissionRequest` | 其他 | 空输出（走 Codex 正常审批） |
| `UserPromptSubmit` | deny | `decision:"block"` + `reason` |
| 其他事件 | 任意 | 空输出（Observe） |

精确结构：

```json
{
  "hookSpecificOutput": {
    "hookEventName": "PreToolUse",
    "permissionDecision": "deny",
    "permissionDecisionReason": "<policy reason>"
  }
}
```

```json
{
  "hookSpecificOutput": {
    "hookEventName": "PreToolUse",
    "permissionDecision": "allow",
    "updatedInput": {
      "command": "grep -rn 'sk-[已脱敏:api_key]' src/"
    }
  }
}
```

```json
{
  "hookSpecificOutput": {
    "hookEventName": "PermissionRequest",
    "decision": {
      "behavior": "deny",
      "message": "<policy reason>"
    }
  }
}
```

```json
{
  "decision": "block",
  "reason": "<policy reason>"
}
```

`updatedInput` 规则：

- `tool_name` 为 `Bash` 或 `apply_patch` 时，`updatedInput.command` 必须是 string；缺失或非 string 一律 deny，不输出部分改写。
- MCP 与其他本地函数工具，`updatedInput` 是替换后的参数对象；`tool_input` 非对象时 deny。
- `redact` 只有在能生成合法 `updatedInput` 时才输出 allow；序列化失败显式 deny，不静默放行。
- `PreToolUse` 的 `allow` 会跳过 Codex 正常审批；`redact` 仅在上表允许的模式下使用。
- 官方 allow 示例只包含 `permissionDecision` 与 `updatedInput`；`permissionDecisionReason` 对 allow 不是官方示例字段，也不是契约要求，实现可省略。

### 5.2 不使用的输出能力

以下“不支持”结论来自[官方 hooks 文档](https://learn.chatgpt.com/docs/hooks)（2026-10-31 查阅）：

- `PermissionRequest` 的 `decision.behavior:"allow"` 会绕过审批，Agent P0 不输出。
- `PostToolUse`、`Stop`、`SubagentStop` 的 `decision:"block"` 不用于 DLP 改写或阻断；Agent 对这三个事件输出空。
- `PreToolUse` 的 legacy `decision:"block"` 不输出，统一使用 `hookSpecificOutput.permissionDecision`。
- `PreToolUse` 的 `permissionDecision:"ask"`、`decision:"approve"`、`continue:false`、`stopReason`、`suppressOutput` 官方标为不支持且失败，Agent 不输出。
- `PermissionRequest` 的 `updatedInput`、`updatedPermissions`、`interrupt` 官方标为 fail closed，Agent 不输出。

### 5.3 执行状态

Codex 不返回“策略已生效”确认。spool 中的 `execution_status` 只能使用 `emitted_deny`、`emitted_redact`、`would_block`、`not_applied`，不得使用 `enforced`，平台层不得把它显示为“已确认阻断”。

## 6. 失败语义

- 超时、进程崩溃、stdout 非法 JSON、非 0 退出（除约定阻断的退出码 2）：Codex **fail-open**，继续原操作。
- 输入超过 1 MiB、JSON 无法解析：adapter 丢弃原载荷、写 coverage gap、stdout 为空并返回诊断错误；不得把未检查内容上报。
- 默认超时 600s；`SessionEnd`、`Interrupt` 默认 1s、上限 3s。Axivow 配置为 `hook_timeout_seconds`（1–120，默认 10）与 `hook_timeout_short_seconds`（1–3，默认 3）。
- 同事件多 hook 并发：Axivow 的 deny 与用户 hook 结果不可预期；只承诺自身输出生效。
- 未信任、被托管策略禁用、版本不足、hook 被跳过：记录 `not_applied`/coverage gap，不产生“已阻断”结论。

## 7. 信任模型

1. **安装载体**：`$CODEX_HOME/hooks.json`；与 `config.toml` 内联 `[hooks]`、仓库 `.codex/`、插件、`requirements.toml` managed hooks 多层合并，不是覆盖。
2. **严格 schema**：`hooks.json` 使用 `deny_unknown_fields`，只允许 `description` 与 `hooks`；Axivow 只增量管理带 `--managed-by axivow` 的 handler，保留用户条目、`description` 与顺序，不写入任何未知字段，写入加锁、备份、原子替换，卸载不删除整个文件。
3. **用户级信任**：信任状态在 `$CODEX_HOME/config.toml` 的 `[hooks.state."<hooks.json 路径>:<event_key>:<group>:<handler>"]`，含 `trusted_hash` 与 `enabled`。`event_key` 为 snake_case（如 `pre_tool_use`）。Axivow 只读该状态，绝不写 `trusted_hash`，也不自动执行 `/hooks` 信任。
4. **信任四态**：无 state 条目或 `trusted_hash` 为空 → `untrusted`；存在且命令指纹未变 → `trusted`；安装后命令或定义变化 → `modified`；`config.toml` 不可读 → `unknown`。安装或升级改变定义 hash 后必须回到 `pending_review`。
5. **托管策略**：读取 `requirements.toml`（Unix `/etc/codex/requirements.toml`；Windows `%ProgramData%\OpenAI\Codex\requirements.toml`；legacy `/etc/codex/managed_config.toml`；macOS 另支持 MDM managed preferences）。`allow_managed_hooks_only=true` 或 `[features].hooks=false` 时拒绝安装并报告原因。
6. **不使用的绕过**：`--dangerously-bypass-hook-trust` 不作为默认，不写入配置。

## 8. 已核实事实与仍需实机确认

已核实（2026-10-31）：

1. 官方事件 12 个，事件名与第 2 节一致；`PreModelRequest`/`PostModelRequest` 只存在于源码。
2. 公共 stdin 字段为 `session_id`、`transcript_path`、`cwd`、`hook_event_name`、`model`；`turn_id`、`permission_mode` 按事件出现。
3. 9 个事件支持 matcher；`UserPromptSubmit`、`Stop`、`Interrupt` 忽略 matcher。
4. `hooks.json` 为 `deny_unknown_fields`，只接受 `description` 与 `hooks`。
5. 用户级信任状态位于 `config.toml [hooks.state]`，key 为 `<hooks.json 路径>:<event_key>:<group>:<handler>`。
6. Unix 通过 `SHELL`（默认 `/bin/sh`）、Windows 通过 `COMSPEC`（默认 `cmd.exe`）以 `/C` 执行。
7. `Bash` 与 `apply_patch` 读取 `tool_input.command`。
8. `0.99.0` 只是内部 hooks 实现（#9691）；`0.114.0` 为仅支持 `SessionStart`/`Stop` 的 experimental engine；`0.124.0` 起 hooks 正式 stable；`codex exec` 的 trust/exec 修复在 `0.141.0`（#26434）。

仍需实机确认：

1. Codex Desktop/IDE/VS Code 实际触发的事件集合是否与 CLI 一致；不一致时逐事件标 `unknown`。
2. `PermissionRequest.tool_input.description` 是否在所有工具上存在；按可选字段处理。
3. 实机 stdin 是否始终携带 `turn_id`/`permission_mode`；夹具按契约全集写入，解析端必须容忍缺失。

## 9. 夹具约定

`agent/internal/adapter/codex/testdata/hooks/` 下每个官方事件一个 JSON 文件，文件名使用 snake_case。夹具是合成数据，用于 Task 4/5/10 的解析、决策与端到端测试；字段名保持官方原文，值为可读的虚构内容，不含真实凭据。字段必填/可选表与逐夹具 golden 输出见同目录 `README.md`。

## 10. 端到端验收记录

| 项 | 内容 |
| --- | --- |
| 日期 | 2026-11-01 |
| 环境 | macOS 测试虚拟机 10.211.55.9（Parallels），Go 1.26.10 darwin/arm64，Codex 0.166.0 |
| 测试 | `test/integration/codex_hook_e2e_test.go`，`TestCodexHookE2E` |
| 执行 | `go test ./test/integration -run TestCodexHookE2E -v -count=1`（连续 3 次 PASS）；全量 `go vet ./...` 与 `go test ./... -count=1` 均通过 |

覆盖范围：

- 测试内执行 `go build` 构建真实 `axivow-agent`，在 `t.TempDir()` 隔离的 `HOME`/`CODEX_HOME` 下运行安装、hook 与卸载，不读写真实 `~/.codex` 或用户配置。
- 安装：12 个官方事件各恰好 1 个命令含 `--managed-by axivow` 的 handler；Unix `command` 与 Windows `commandWindows` 均含 `--agent codex`、`--config` 与转义后的配置路径；`SessionEnd`/`Interrupt` 的 `timeout=3`，其余为 10；用户自有的 `PreToolUse` matcher 组、命令与 `timeout` 原样保留；Axivow 的 `PreToolUse` 组索引为 1（非 0），覆盖信任 state key 依赖真实组位置的情形。
- Observe：含 `sk-ant-` 测试密钥的 `tool_input.command` 命中 `secret.api_key`；stdout 为空；spool 事件 `agent_product=codex` 且含 `_axivow_dlp`；spool 文件与事件 `raw` 均不含密钥原文。
- Block deny：stdout 为 `permissionDecision:"deny"`；spool 决策事件 `action=denied`、`execution_status=emitted_deny`。
- Block redact：`permission_mode=bypassPermissions` 下输出 `permissionDecision:"allow"` 与 `updatedInput`，密钥替换为 `[REDACTED]`，`tool_input` 的其他字段保留；stdout 不含密钥原文。
- 卸载：用户 hook（含 `matcher` 与 `timeout`）保留，Axivow handler 全部移除，不残留 `hooks.json.axivow.*.bak`，`.axivow-hook-state.json` 与 `codex-integration.json` 已删除。

跳过条件（宿主机能力不足时不把用例变成环境误报）：PATH 中没有 `codex`；`codex --version` 低于 hooks stable 的 0.124.0 或无法解析；宿主机存在 Codex 托管策略文件（`/etc/codex/requirements.toml`、`/etc/codex/managed_config.toml`、Windows `%ProgramData%\OpenAI\Codex\requirements.toml`）；`-short` 模式。每个子进程有 60s 上限。

未覆盖：

- 真实 `codex` 会话加载并执行该 hook（需要登录与 `/hooks` 信任确认），本记录只验证 Agent 侧安装、stdin/stdout 决策与 spool 链路。
- Windows 实机：仅在 macOS 上运行，`commandWindows` 只做命令字符串断言，未验证 `cmd.exe` 实际执行。
- Codex Desktop/IDE/VS Code 运行表面的事件集合。

## 11. 系统托管 hooks（scope=system）

研究结论与证据见 [`codex-hooks-managed-trust.md`](codex-hooks-managed-trust.md) 方案 A。本节描述当前实现。

### 11.1 scope 语义与互斥

- `integrations.codex.scope` 只接受 `user`（默认，空串等价）或 `system`；显式 `both` 及其他值在 YAML 严格校验时拒绝。`both` 的错误文案说明系统 hooks 与用户 hooks 会叠加，每个事件执行两次。
- `user`：只写 `$CODEX_HOME/hooks.json`，用户在 Codex TUI 信任后生效；`codex exec` 静默跳过未信任 hooks。
- `system`：只写 `/etc/codex/hooks.json`，Codex 标记 `source=system`、`isManaged=true`、`trustStatus=managed`，不进入用户审核队列，`codex exec` 无头可用。per-user helper 在 system scope 下不写用户级 hooks，并删除旧的 Axivow 用户级条目与用户级安装状态，避免系统 + 用户重复执行。
- 操作系统：Linux/macOS。Windows 的系统 hooks 位于 `%ProgramData%\OpenAI\Codex\hooks.json`，当前未实现；`axivow-agent system-install` 返回 `ErrProductUnsupported` 并以非 0 退出，不静默成功。

### 11.2 安装入口

- `axivow-agent system-install --config /etc/axivow/agent.yaml`：仅 root（Unix `euid==0`）；`scope != system` 时打印 skipped 并退出 0。
- `axivow-agent system-uninstall --config /etc/axivow/agent.yaml`：同样的 root/scope 门槛。
- daemon `run` 启动时若 `scope=system` 且为 root，后台幂等补装一次；失败只写日志，不阻塞或终止 Agent，因此平台升级重启后可自动修复系统文件。
- Linux 安装脚本在服务注册完成后调用 `system-install`，失败只打印 Warning；systemd unit 的 `ReadWritePaths` 增加 `-/etc/codex`（目录可能不存在，必须带 `-`）。macOS 由 root 直接写 `/etc/codex`。

### 11.3 包装器

系统 hooks 的 12 个 command handler 形如：

```text
/opt/axivow/axivow-codex-hook PreToolUse --managed-by axivow
```

`axivow-codex-hook` 安装在 Agent 可执行文件同目录（通常 `/opt/axivow`），`0755 root:root`，由 `system-install` 写入/升级：

- 使用绝对路径调用 `<installDir>/axivow-agent hook --config "$HOME/.axivow/agent.yaml" --agent codex --event "$1" --managed-by axivow`，不依赖 PATH。
- 先校验 `HOME` 非空且 `$HOME/.axivow/agent.yaml` 存在；不满足时消费 stdin 并 `exit 0`（fail-open）。
- `$1` 只接受 12 个官方事件名，其他值同样消费 stdin 并 `exit 0`；额外参数忽略。
- 所有变量加引号，不展开未定义变量。
- 不写 `commandWindows`；Windows 不支持系统托管安装。

系统 `hooks.json` 不写死任何用户路径，因此同一端点所有用户的事件仍进入各自 `~/.axivow` 的 spool/策略缓存。

### 11.4 权限与安全

安装前检查，失败即拒绝并返回带路径的错误：

- `/etc/codex` 不存在时创建 `0755 root:root`；已存在时必须是非符号链接目录、owner 为 root、组/其他不可写（`mode&022==0`）。
- `hooks.json` 已存在时必须是常规文件（非符号链接）、owner 为 root；写入后强制 `0644 root:root`。
- 包装器目标已有文件时同样拒绝符号链接与非 root 属主；写入通过同目录临时文件 + rename，避免半写。
- hooks.json 使用 `installfile.Update`（锁 + 备份 + 原子替换），只管理命令含 `--managed-by axivow` 的条目；JSON 损坏时拒绝写入且原文件不变。
- 状态记录 `/var/lib/axivow/codex-system-integration.json`（0600，root 所有）保存 `scope=system`、`hooks_hash`、包装器路径、`created_hooks_file` 与 `installed_at`，不写用户目录。

### 11.5 卸载

`system-uninstall` 只删除 hooks.json 中带 Axivow 标记的 handler（组空删组、事件空删事件），保留管理员条目、`description` 与其他顶层字段；删除包装器与状态文件；仅当 hooks.json 由 Axivow 创建且只剩空 `hooks` 时删除该文件；不删除 `/etc/codex` 目录。卸载不修改任何用户级 hooks；用户级清理由 per-user `install`/`uninstall` 完成。

### 11.6 能力上报

- 系统 `/etc/codex/hooks.json` 可读且含 Axivow 标记条目时，`hook:trust` 上报 `supported`，reason 明确写“系统托管 hooks（managed），无需用户信任”；`hook:integrity` 以系统文件作为完整性来源。
- `scope=system` 但系统 hooks 未安装时，`hook:trust` 保持 `pending_review`，reason 提示以 root 重新运行安装器或 `system-install`。
- `hook:runtime` 仍要求首个 hook 事件证据；安装成功不等于事件已实际产生。`scope=system` 下 root 安装器不写用户目录，per-user helper 负责在用户 `$CODEX_HOME/.axivow-hook-state.json` 维护 `trust_required=false` 的运行状态：文件缺失或 `trust_required=true` 时触发一次 Install 补建，首个真实事件刷新 `last_hook_event_at`，之后 `hook:runtime` 才转为 `supported`。
- 用户级 `[hooks.state]` 信任逻辑不变：untrusted/modified 仍 `pending_review`，trusted 仍需首事件证据。Axivow 从不写 `trusted_hash`，也不使用 `--dangerously-bypass-hook-trust`。

### 11.7 升级与回滚注意事项

- 系统 hooks 的命令指向稳定包装器路径；升级 Agent 二进制通常不改变 hook 定义，因此 Codex 的 managed 身份不受影响。若调整事件集合、timeout 或包装器路径，`system-install` 会原地替换自有条目并更新状态指纹。
- unit 升级：新增 `ReadWritePaths` 依赖安装脚本重新生成 systemd unit。旧 unit 未含 `-/etc/codex` 时，`system-install`（安装脚本阶段）仍可写文件，但 daemon 启动期自动补装会被 `ProtectSystem=strict` 拒绝，只记录日志；重新运行安装器即可修复。
- 从 `user` 切到 `system`：root 阶段安装系统 hooks；per-user helper 不再写用户 hooks。用户级 `install` 以“系统 `/etc/codex/hooks.json` 含 Axivow 标记”为权威跳过条件并清理旧用户条目，因此安装脚本的常规流程（root 阶段 `system-install` + 各用户 `install`）不会留下重复条目。系统 hooks 生效时 `NeedsInstall` 只在检测到旧用户级自有条目或运行状态文件缺失/`trust_required=true` 时返回 true，触发一次清理与补建，之后回到 false。
- 从 `system` 切回 `user`：需运行 `system-uninstall` 移除系统条目，再让 per-user `install` 写用户级 hooks，避免两者叠加。
- 回滚 Agent 版本不会自动删除系统 hooks；按需运行 `system-uninstall`。卸载 Agent 的 purge 流程当前未自动清理 `/etc/codex`，需在回滚/下线清单中单独执行。

## 12. 参考

- [Codex hooks 官方文档](https://learn.chatgpt.com/docs/hooks)
- Codex 源码：`codex-rs/hooks/src/lib.rs`、`codex-rs/hooks/src/engine/command_runner.rs`、`codex-rs/config/src/hook_config.rs`
- [Agent 分发与 hooks 设计](agent-distribution-and-hooks.md) §6
- [Codex hook adapter 实施计划](../superpowers/plans/2026-10-31-codex-hook-adapter-implementation-plan.md)
