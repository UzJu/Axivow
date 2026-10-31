# WorkBuddy Hook Adapter 契约

- 状态：契约基线，Task 1 冻结
- 日期：2026-10-31
- 上游事实来源：腾讯云 WorkBuddy Enterprise Hooks、CodeBuddy CLI Hooks、CodeBuddy Agent SDK、社区实测
- 实现与本文档不一致时，先修改本文档并说明理由。
- 范围：Axivow Endpoint Agent 的 `workbuddy` adapter 接入腾讯 WorkBuddy（内置 CodeBuddy 引擎）settings hooks 的版本门槛、事件目录、stdin 字段、输出契约、失败语义、信任与权限闸门、实机验证清单。
- 测试夹具：`agent/internal/adapter/workbuddy/testdata/hooks/`（字段表与逐夹具 golden 见同目录 `README.md`）。

本文档是后续 WorkBuddy hook 实现（安装、解析、normalize、决策输出、能力上报、端到端验收）的共同契约。实现与本文档不一致时，先修改本文档并说明理由，不在代码中静默偏离。

事实等级标注：**[官方]** 腾讯云/CodeBuddy 官方文档；**[官方仓库]** 腾讯官方仓库 issue/提交；**[社区实测]** 第三方项目或文章的自述运行时观察；**[推断]** 本仓库基于同源引擎的分析结论；**[未验证]** 只有单一来源、来源冲突或需真机确认。官方文档与实测冲突时，以“不产生错误安全结论”的语义为准，并在第 8 节记录待确认项。

## 1. 版本门槛与运行表面

| 项 | 结论 | 依据 |
| --- | --- | --- |
| 产品形态 | WorkBuddy 桌面端内置 CodeBuddy Code 引擎（CLI 2.x），hooks 由该引擎实现 | [社区实测] |
| hooks 文档与实现来源 | 官方 hooks 文档全部以 CodeBuddy 命名，未提供 WorkBuddy 专属 hooks 文档 | [官方] 腾讯云 1831/137030、CodeBuddy CLI Hooks |
| 官方配置文件 | `~/.codebuddy/settings.json`（用户级）；`<project>/.codebuddy/settings.json`、`settings.local.json`（项目级） | [官方] |
| 桌面端实际配置根 | 国内版 `~/.workbuddy/settings.json`；国际版 `~/.workbuddy-ai/settings.json`；两者可同机共存 | [社区实测] |
| 已知实测版本 | WorkBuddy 5.7.6：`updatedInput` 可用；该版本是观测点，不是最低版本门槛 | [社区实测] |
| 版本探测 | WorkBuddy 应用 `product.json` 的 `genieVersion` 字段 | [社区实测]；实现见 Task 2 |
| 运行表面 | 本契约只覆盖 WorkBuddy 桌面端；CodeBuddy CLI、IDE、插件表面未纳入 | [推断] |
| Unix 执行 | 使用用户默认 shell 执行 command hook | [官方] |
| Windows 执行 | 要求 Git Bash；hooks 在 Git Bash 中执行 | [官方] |
| 命令 hook 默认超时 | 60s，可按 handler 的 `timeout`（秒）覆盖 | [官方] |
| 实测超时上限 | `UserPromptSubmit`、`PostToolUse` 约 10s 后报超时 | [社区实测] |

能力上报规则：

- `workbuddy.version` 由 `product.json` 的 `genieVersion` 决定；探测失败标 `unknown`，不因此整体否定其他能力项。
- 无已核实的最低版本门槛，不因版本号拒绝安装。5.7.6 只是 `updatedInput` 的已知观测点，不是版本下限。
- `hook:install`：数据根存在且 `disableAllHooks` 未启用即为 `supported`，表示“可安装条件满足”，不要求已写入 Axivow 条目；未发现数据根为 `unknown`；被禁用为 `unsupported`。
- `hook:runtime`：当前版本恒为 `unknown`；纯能力探测不读取 spool，不根据已落盘事件推断运行状态。`hook:install` 为 `supported` 不代表 hook 已安装或已运行。
- `hook:<Event>`：该事件语义已验证且已存在 Axivow handler 时为 `supported`；语义未验证或尚无 Axivow handler 时为 `unknown`；被 `disableAllHooks` 禁用时为 `unsupported`。社区从未观察到触发的事件（`SessionEnd`、`SubagentStart`、`SubagentStop`、`PostCompact`）即使已写入 handler 也保持 `unknown`。
- 只有 `supported` 的 `PreToolUse` 才声明 `block`/`redact` 动作，只有 `supported` 的 `UserPromptSubmit` 才声明 `block`；`supported` 的其他事件声明 `observe`。`unknown`/`unsupported` 的事件一律不声明任何 action。
- WorkBuddy 桌面端与 CodeBuddy CLI/IDE 表面不能互相代表；跨表面能力一律 `unknown`。

## 2. 事件目录

### 2.1 注册事件（12 个）

只注册下列 12 个有官方语义的事件。事件名使用官方 PascalCase，作为 `settings.json` 的事件键和 `hook_event_name` 的取值。事件键大小写敏感。

| 事件 | 注册 | matcher | 控制点 | 可阻断 | 可改写 | 证据 |
| --- | --- | --- | --- | --- | --- | --- |
| SessionStart | 是 | source | Observe | 否 | 否 | 官方 + 社区实测 |
| SessionEnd | 是 | reason | Observe | 否 | 否 | 官方；社区未观察到触发 |
| SubagentStart | 是 | 无 | Observe | 否 | 否 | 官方 |
| SubagentStop | 是 | 无 | Observe | 否 | 否 | 官方；社区未观察 |
| UserPromptSubmit | 是 | 无 | 同步 | 是 | 否 | 官方 + 社区实测 |
| PreToolUse | 是 | tool_name | 同步 | 是 | 是 | 官方 + 社区实测 |
| PostToolUse | 是 | tool_name | Observe | 否 | 否 | 官方；社区实测字段缺失 |
| PermissionRequest | 是 | tool_name | Observe | 否 | 否 | 官方名单；无输出 schema |
| Notification | 是 | notification_type | Observe | 否 | 否 | 官方 + 社区实测 |
| Stop | 是 | 无 | Observe | 否 | 否 | 官方；官方 issue 称不消费 stdout |
| PreCompact | 是 | trigger | Observe | 否 | 否 | 官方 + 单作者实测 |
| PostCompact | 是 | trigger | Observe | 否 | 否 | 官方；社区未观察 |

控制点说明：

- **同步**：adapter 在同一轮内等待本地策略并输出决策，可用于阻断。只有 `PreToolUse` 与 `UserPromptSubmit` 两个。
- **Observe**：只采集与上报，不输出阻断决策。即使宿主支持阻断能力，Axivow 也不使用。
- `PermissionRequest` 无输出 schema，`Stop` 的 stdout 不被消费，`PostToolUse` 无法撤销副作用，因此三者都只观察。
- 社区在桌面端实际观察到触发的事件只有 8 个：`SessionStart`、`UserPromptSubmit`、`PreToolUse`、`PostToolUse`、`PermissionRequest`、`Notification`、`Stop`、`PreCompact`。其余 4 个注册事件（`SessionEnd`、`SubagentStart`、`SubagentStop`、`PostCompact`）保持 `unknown`，直到实机确认。

### 2.2 仅能力表事件（15 个）

官方事件名单共 27 个。下列 15 个不注册、不写配置，只在能力表中以 `unknown` 出现；策略引用这些事件必须得到明确的“未支持事件”解析错误，不得被静默忽略。

| 事件 | 能力状态 | 说明 |
| --- | --- | --- |
| PermissionDenied | unknown | 官方名单；无逐事件 stdin/输出文档，P1 候选 |
| PostToolUseFailure | unknown | 官方名单；无逐事件 stdin/输出文档，P1 候选 |
| StopFailure | unknown | 官方名单；无逐事件 stdin/输出文档，P1 候选 |
| TaskCreated | unknown | 官方名单；无逐事件 schema |
| TaskCompleted | unknown | 官方名单；无逐事件 schema |
| TeammateIdle | unknown | 官方名单；无逐事件 schema |
| InstructionsLoaded | unknown | 官方名单；无逐事件 schema |
| ConfigChange | unknown | 官方名单；无逐事件 schema |
| FileChanged | unknown | 官方名单；无逐事件 schema |
| CwdChanged | unknown | 官方名单；无逐事件 schema |
| WorktreeCreate | unknown | 官方名单；需要返回 worktree 路径，与观察型 adapter 语义冲突 |
| WorktreeRemove | unknown | 官方名单；无逐事件 schema |
| Elicitation | unknown | 官方名单；无逐事件 schema |
| ElicitationResult | unknown | 官方名单；无逐事件 schema |
| Setup | unknown | 官方名单；无逐事件 schema |

“27 = 12 + 15”只用于说明能力表可见性。安装、事件目录和策略事件名校验只接受 2.1 的 12 个事件。

## 3. matcher 语义

- 有 matcher 的注册事件：`SessionStart`（`source`）、`SessionEnd`（`reason`）、`PreToolUse`/`PostToolUse`（`tool_name`）、`PermissionRequest`（`tool_name`，未验证）、`Notification`（`notification_type`，部分支持）、`PreCompact`/`PostCompact`（`trigger`）。
- `UserPromptSubmit`、`Stop`、`SubagentStart`、`SubagentStop` 不使用 matcher；写入 matcher 不生效，也不报错。
- `PermissionRequest` 的 `tool_name` matcher 与 `PostCompact` 的 `trigger` matcher 未出现在官方逐事件 matcher 表中（官方 CLI 页把 `PostCompact` 标为不支持 matcher）；本契约按计划保留，列为待实机确认项。安装器仍写入这些 matcher，但不得据此宣称过滤已生效。
- 省略 `matcher`、写 `"*"` 或写 `""` 都匹配该事件的全部发生。
- matcher 是**区分大小写**的正则表达式 [官方]：
  - `Write` 匹配任意包含 `Write` 的工具名（包括 `NotebookWrite`）；`^Write$` 只匹配精确名；`Edit|Write`、`Web.*` 为组合写法。
  - MCP 工具名为 `mcp__<server>__<tool>`，如 `mcp__memory__create_entities`。
- 工具名存在两套风格：
  - CLI/Claude 风格：`Bash`、`Read`、`Edit`、`Write`、`WebFetch` [官方]。
  - IDE/桌面风格：`execute_command`、`read_file`、`replace_in_file`、`write_to_file` [社区实测]。
  - matcher 支持双向别名，但 hook payload 的 `tool_name` 是宿主原名。Axivow 的策略判定必须看事件里的 `tool_name`，不能按 matcher 别名推断。
- `Notification` 的 matcher 只部分支持：`permission_prompt`、`idle_prompt`、`auth_success`；`elicitation_dialog` 暂未支持 [官方]。
- 同事件多个 hook 并行执行，相同命令去重，彼此无法阻止或排序 [官方]。Axivow 只承诺自身输出的决策生效。
- `settings.json` 各层（用户级、项目级、项目本地级、企业策略）合并而不是覆盖 [官方]。Axivow 只写用户级，并保持用户条目、未知字段与顺序。

## 4. stdin 字段

WorkBuddy 向 command hook 的 stdin 写一个 JSON 对象。公共字段与 CodeBuddy/Claude 同构；`generation_id` 是 CodeBuddy 引擎特有的轮次标识。

### 4.1 公共字段

| 字段 | 类型 | 必填 | 进入 `RuntimeEvent.Fields` | 进入 `KnownFieldNamesFor("workbuddy")` | 处理 |
| --- | --- | --- | --- | --- | --- |
| `session_id` | string | 必填 | 否 | 否 | 映射 `NativeSessionID` |
| `transcript_path` | string | 必填 | 否 | 否 | **只作路径证据**；不读取文件内容、不上传 |
| `cwd` | string | 按事件可选；实测 `SessionStart` 省略 | 是 | 是 | 当前工作目录；缺失时不产生字段，不补造 |
| `permission_mode` | string | 必填 | 是 | 是 | 官方取值 `default`、`plan`、`acceptEdits`、`bypassPermissions`；缺失按“需要审批”处理，不默认 bypass |
| `generation_id` | string | 可选 | 是 | 是 | 官方称不可用时省略；缺失时记录 `_axivow_generation_missing`，不伪造轮次 |
| `hook_event_name` | string | 必填 | 否 | 否 | 映射 `NativeEventName`，取值同事件目录 |

宿主附加字段（不是官方 hooks 文档的公共字段，按可选处理）：

| 字段 | 类型 | 必填 | 进入 `Fields` | 进入 `KnownFieldNames` | 证据 | 处理 |
| --- | --- | --- | --- | --- | --- | --- |
| `client` | string | 可选 | 是 | 是 | [社区实测] | 宿主/客户端标识，仅作证据 |
| `version` | string | 可选 | 是 | 是 | [社区实测] | 宿主版本，仅作证据 |
| `model` | string | 可选 | 是 | 是 | [社区实测] | 当前模型标识，缺失标 `unknown` |

`permission_mode` 的已知取值为官方的四值集合。社区出现的 `auto`、`dontAsk` 等值未在 hooks 文档列出，按**未验证**处理；任何非 `acceptEdits`/`bypassPermissions` 的取值（含缺失）都不得用于自动改写，必须降级为 `deny`。

不存在 `turn_id`。轮次关联使用 `generation_id`；缺失时按事件序配对并显式标记缺失，不把 `turn_id` 写进字段表。

### 4.2 事件附加字段

“进入 Fields / 进入 KnownFieldNames”列为“是”表示该字段在提供时进入对应集合；empty 值不产生字段。证据列区分官方文档与社区实测。

| 事件 | 字段 | 类型 | 必填 | 进入 `Fields` | 进入 `KnownFieldNames` | 证据 | 处理 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `SessionStart` | `source` | string | 必填 | 是 | 是 | [官方] | `startup`/`resume`/`clear`/`compact` |
| `SessionEnd` | `reason` | string | 必填 | 是 | 是 | [官方] | `clear`/`logout`/`prompt_input_exit`/`other` |
| `SubagentStart` | `agent_id` | string | 未验证 | 是 | 是 | [未验证] | 同源推断；映射 `NativeAgentID` |
| `SubagentStart` | `agent_type` | string | 未验证 | 是 | 是 | [未验证] | 子 Agent 类型 |
| `SubagentStop` | `agent_id` | string | 未验证 | 是 | 是 | [未验证] | 映射 `NativeAgentID` |
| `SubagentStop` | `agent_type` | string | 未验证 | 是 | 是 | [未验证] | 子 Agent 类型 |
| `SubagentStop` | `stop_hook_active` | bool | 必填 | 是 | 是 | [官方] | 防止递归 |
| `SubagentStop` | `last_assistant_message` | string | 未验证 | 是 | 是 | [未验证] | 子 Agent 最后一条助手消息 |
| `UserPromptSubmit` | `prompt` | string | 必填 | 是 | 是 | [官方] | 用户输入 |
| `PreToolUse` | `tool_name` | string | 必填 | 是 | 是 | [官方] | 宿主原名，可能是 CLI 或 IDE 风格 |
| `PreToolUse` | `tool_input` | object | 必填 | 是 | 是 | [官方] | 原始 JSON；改写要求为对象，`Bash` 等命令工具的 `command` 必须是 string |
| `PreToolUse` | `tool_use_id` | string | 可选 | 是 | 是 | [未验证] | 与 `call_id` 二选一；映射 `NativeToolID` |
| `PreToolUse` | `call_id` | string | 可选 | 是 | 是 | [社区实测] | 与 `tool_use_id` 二选一；两者都缺时 `NativeToolID` 为空 |
| `PostToolUse` | `tool_name` | string | 必填 | 是 | 是 | [官方] | 工具名 |
| `PostToolUse` | `tool_input` | object | 可选 | 是 | 是 | [官方]；[社区实测] 可能缺失 | 缺失时不产生字段，不补造 |
| `PostToolUse` | `tool_response` | object | 可选 | 是 | 是 | [官方]；[社区实测] 可能缺失 | 仅观察，不改写 |
| `PostToolUse` | `tool_use_id` | string | 可选 | 是 | 是 | [未验证] | 与 `PreToolUse` 配对 |
| `PostToolUse` | `call_id` | string | 可选 | 是 | 是 | [社区实测] | 与 `tool_use_id` 二选一 |
| `PermissionRequest` | `tool_name` | string | 未验证 | 是 | 是 | [未验证] | matcher 依赖该字段；输出 schema 未知 |
| `PermissionRequest` | `tool_input` | object | 未验证 | 是 | 是 | [未验证] | 原始参数；仅观察 |
| `Notification` | `notification_type` | string | 必填 | 是 | 是 | [官方] | `permission_prompt`/`idle_prompt`/`auth_success` 等 |
| `Notification` | `message` | string | 必填 | 是 | 是 | [官方] | 通知正文，按不可信内容处理 |
| `Stop` | `stop_hook_active` | bool | 必填 | 是 | 是 | [官方] | 防止 Stop hook 递归 |
| `Stop` | `last_assistant_message` | string | 出现已实测；缺失未验证 | 是 | 是 | 实机观察（Stop） | 最后一条助手消息；登录提示等终止文案也按不可信内容处理 |
| `PreCompact` | `trigger` | string | 必填 | 是 | 是 | [官方] | `manual`/`auto` |
| `PreCompact` | `custom_instructions` | string | 可选 | 是 | 是 | [官方] | 压缩指令 |
| `PostCompact` | `trigger` | string | 必填 | 是 | 是 | [官方] | `manual`/`auto` |
| `PostCompact` | `compact_summary` | string | 可选 | 是 | 是 | [官方] | 压缩摘要，按不可信内容处理 |

### 4.3 `KnownFieldNamesFor("workbuddy")`

实现必须返回且仅返回 normalize 实际会产生的字段，避免出现永远 `not_observed` 的伪覆盖项。该清单与 `agent/internal/adapter/workbuddy` 包的 `KnownFieldNames` 必须逐项一致。

```text
prompt, tool_name, tool_use_id, call_id, tool_input, tool_response, cwd,
permission_mode, generation_id, model, client, version, source, reason,
trigger, custom_instructions, compact_summary, notification_type, message,
agent_id, agent_type, stop_hook_active, last_assistant_message
```

`session_id`、`hook_event_name` 映射到原生 ID/事件名，不进入字段表；`transcript_path` 只作路径证据，不进入字段表、不读取内容、不承诺检查，覆盖状态不得标为 `observed`。未知字段不静默丢弃：原始 JSON 脱敏后进入 `RuntimeEvent.Raw`，解析端保留未知顶层字段。

## 5. 输出契约

### 5.1 基本规则

- 正常决策统一使用**退出码 0 + 单个合法 JSON 对象**，不使用退出码 2。仅第 6 节的诊断性失败允许非 0 退出，且必须先写出 `{}`。
- **无意见必须输出 `{}`，不能输出空 stdout**。社区实测称 WorkBuddy 会把空 stdout 当作非法 JSON 报错；稳妥做法是始终返回合法对象。
- stdout 只能包含一个 JSON 对象；日志、诊断和 panic 文本一律写 stderr。stdout 混入非 JSON 文本可能导致宿主误拦工具或报错。
- 不使用 `suppressOutput`、`systemMessage`、`additionalContext` 等非必要字段。
- 决策失败时也要先写出合法 JSON，再返回非阻断错误；不能留下半截或不合法输出。

### 5.2 逐事件 golden

| 事件 | 策略结果 | stdout |
| --- | --- | --- |
| `PreToolUse` | allow / 无规则 | `{}` |
| `PreToolUse` | deny | `hookSpecificOutput.permissionDecision:"deny"` + `permissionDecisionReason` |
| `PreToolUse` | redact，`permission_mode` 为 `acceptEdits`/`bypassPermissions`，且 `updatedInput` 合法 | `permissionDecision:"allow"` + `updatedInput` |
| `PreToolUse` | redact，但 `permission_mode` 需要审批或未知 | `deny`，reason“需要审批，无法自动改写” |
| `PreToolUse` | redact，但 `tool_input` 非对象、命令工具的 `command` 非 string，或序列化失败 | `deny`，reason 说明无法安全改写 |
| `UserPromptSubmit` | deny | `{"continue":false,"reason":"<policy reason>"}` |
| `UserPromptSubmit` | 其他 | `{}` |
| `PermissionRequest` | 任意 | `{}`（无输出 schema） |
| `SessionStart`、`SessionEnd`、`SubagentStart`、`SubagentStop`、`PostToolUse`、`Notification`、`Stop`、`PreCompact`、`PostCompact` | 任意 | `{}`（Observe） |

### 5.3 精确结构

`PreToolUse` deny：

```json
{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"命中策略：禁止读取 ~/.aws/**"}}
```

`PreToolUse` redact 成功（`permission_mode` 为 `acceptEdits`/`bypassPermissions`）：

```json
{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"allow","updatedInput":{"command":"grep -rn 'sk-[已脱敏:api_key]' src/"}}}
```

`UserPromptSubmit` 阻断：

```json
{"continue":false,"reason":"命中策略：拒绝该提示词"}
```

无意见（所有 Observe 事件、`PreToolUse` 放行、`UserPromptSubmit` 放行、`PermissionRequest` 任意结果）：

```json
{}
```

### 5.4 `updatedInput` 与 `modifiedInput` 的冻结决定

- 官方 sources 存在冲突：CodeBuddy CLI/WorkBuddy Hooks 文档写 `modifiedInput`；CodeBuddy Agent SDK 文档与 WorkBuddy 5.7.6 社区实测写 `updatedInput`；另有适配器实测称 `modifiedInput` 不被读取。
- **Task 1 先冻结 `updatedInput`**，只在 `PreToolUse` 的 redact 成功路径输出。禁止同一响应同时写 `updatedInput` 与 `modifiedInput`。
- Task 13 实机验证若证明宿主只认 `modifiedInput`，必须在同一次提交内同时修改本文档、结构体 tag、golden 与夹具 README，不保留双写。
- `updatedInput` 规则：
  - 命令类工具（`Bash`、`execute_command` 等）的 `updatedInput.command` 必须是 string；缺失或非 string 一律 deny，不输出部分改写。
  - 其他工具的 `updatedInput` 是完整替换参数对象；原 `tool_input` 非对象时 deny。
  - 只有能生成合法 JSON 时才输出 allow；序列化失败显式 deny，不静默放行。
  - `allow` 会绕过 WorkBuddy 权限系统 [官方]，因此只允许在 `acceptEdits`/`bypassPermissions` 下使用。

### 5.5 不使用的输出能力

- `modifiedInput`：待 Task 13 实机定案，当前不输出。
- `permissionDecision:"ask"`：把决策交还用户，Axivow 只在无法自动改写时显式 deny，不输出 ask。
- `permissionDecision:"allow"` 用于非 redact 场景：会绕过审批，不输出。
- `PermissionRequest` 的任何输出：无 schema，始终 `{}`。
- `PostToolUse.updatedToolOutput`、`additionalContext`：P0 不使用。
- `SessionStart.additionalContext`：P0 不使用。
- `Stop`/`SubagentStop` 的 `continue:false`：宿主行为有版本冲突且 stdout 可能不被消费，不输出。
- 顶层 `decision:"block"`：官方已标废弃，不输出。
- 退出码 2：语义可用但与“stdout 必须纯 JSON”约束冲突，统一不用。

### 5.6 执行状态

WorkBuddy 不返回“策略已生效”确认。spool 中的 `execution_status` 只能使用 `emitted_deny`、`emitted_redact`、`not_applied`，不得使用 `enforced`。平台层不得把“已写出 deny”显示为“已确认阻断”。

## 6. 失败语义

- 官方退出码语义：`0` 成功；`2` 阻断；其他非 0 为非阻断错误，stderr 展示给用户后继续 [官方]。
- 官方超时：command hook 默认 60s，超时后该 hook 被终止，不影响其他 hook [官方]。
- 社区实测：`UserPromptSubmit`/`PostToolUse` 约 10s 超时；超时或异常会阻断整轮，用户感知为消息被 block [社区实测]。两种口径冲突，按“hook 必须快速、始终输出合法 JSON”实现；宿主实际失败行为标 `unknown`，不得据此宣称已阻断或已放行。
- Axivow hook 自身目标执行时间 < 2s；配置 `integrations.workbuddy.hook_timeout_seconds`（1–120，默认 10）写入每个自有 handler 的 `timeout`。
- stdin 非法 JSON 或超过 1 MiB（本仓库上限，WorkBuddy 未文档化）：丢弃原载荷、写 coverage gap、stdout 输出 `{}`、stderr 写诊断并以非 0 退出；不得把未检查内容上报。
- 解析到未知事件名：按未知事件记录并输出 `{}`，不猜测语义、不执行阻断；策略引用未注册事件返回明确的“未支持事件”错误。
- 同事件多 hook 并行：Axivow 只承诺自身输出生效；用户 hook 的 allow/deny 结果不可预期。
- `disableAllHooks=true`、企业策略禁用、未安装、hook 被跳过或超时：记录 `not_applied`/coverage gap，不产生“已阻断”结论。

## 7. 信任与权限闸门

1. **安装载体**：只写用户级 `~/.workbuddy/settings.json` 与 `~/.workbuddy-ai/settings.json`，且只在对应根目录已存在时安装；不创建产品目录，不写项目级 `.codebuddy/` 配置。
2. **配置格式**：`hooks.<Event>[].hooks[]`，事件键大小写敏感；handler 使用 `type:"command"`、`command`、`timeout`（秒）。安装器保留用户条目、未知顶层键与语义内容；JSON 键顺序、缩进与换行可能被规范化，无 Axivow handler 的空 group 可能被移除。写入加锁、备份、原子替换；卸载只删除 Axivow 自有条目，不删除整个文件。
3. **所有权标记**：命令同时包含 `AXIVOW_MANAGED_HOOK=1` 与 `--agent workbuddy`。两个条件都满足才视为 Axivow 条目，避免误删从 Claude Code 复制来的命令。
4. **Kill Switch**：settings 顶层 `disableAllHooks` 为禁用 hooks 的开关 [官方 settings 文档]。为 `true` 时拒绝安装并报告原因；已安装时能力标 `unknown`/`not_applied`，不宣称策略生效。
5. **企业策略**：策略由企业控制台下发，未发现本地可读的 managed-settings 文件 [官方安全中心；社区实测]。因此端点无法证明企业策略是否强制、是否覆盖用户 hook；该状态一律 `unknown`，不能当作“策略仍生效”的证据。
6. **权限模式闸门**：只有 `permission_mode` 为 `acceptEdits` 或 `bypassPermissions` 时允许 `PreToolUse` 的 redact 走 `allow`。`default`、`plan`、缺失以及未验证的 `auto`/`dontAsk` 一律降级为 `deny`（reason“需要审批，无法自动改写”）。
7. **信任状态**：未发现 WorkBuddy/CodeBuddy 的 per-hook trust hash 机制 [未验证]。`workbuddy-integration.json` 只记录安装元数据（产品、版本、home、settings 路径、安装时间），不提供完整性校验或信任状态，也不驱动 `pending_review`。
8. **Frontmatter/插件 hooks**：用户自定义 Agent/Skill 的 frontmatter hooks 与插件 hooks 是独立机制，不受 Axivow 管理；`allowUntrustedFrontmatterHooks` 只影响非内置来源的 frontmatter hooks [官方]。Axivow 不把它们计入自身策略覆盖。
9. **不使用的绕过手段**：不修改 `disableAllHooks`、不写企业策略、不调用控制台 API、不启用 WorkBuddy 插件、不自动重启 WorkBuddy。

## 8. 已核实事实与仍需实机确认

已核实（2026-10-31，官方文档与社区实测交叉）：

1. 官方事件名单 27 个；事件名与第 2 节一致 [官方]。
2. 公共 stdin 字段为 `session_id`、`transcript_path`、`cwd`、`permission_mode`、`generation_id`、`hook_event_name`；`generation_id` 可选 [官方]。
3. `permission_mode` 官方取值为 `default`、`plan`、`acceptEdits`、`bypassPermissions` [官方]。
4. 9 个事件有逐事件 stdin 文档；`SubagentStart`、`PermissionRequest` 只有名单或 matcher 信息，`PostCompact` 仅在部分文档列出字段 [官方]。
5. matcher 是区分大小写的正则；省略、`"*"`、`""` 匹配全部 [官方]。
6. `PreToolUse` 可阻断，`permissionDecision` 支持 `allow`/`deny`/`ask`；输入改写字段在 settings 文档中为 `modifiedInput`，在 SDK 文档中为 `updatedInput` [官方]（冲突，见 5.4）。
7. `UserPromptSubmit` 用 `continue:false` + `reason` 阻断；`decision:"block"` 已废弃 [官方]。
8. `Stop`/`SubagentStop` 使用 `continue:false`；Stop 的 stdout 可能不被宿主消费 [官方仓库]。
9. 命令 hook 默认 60s，Windows 需要 Git Bash，同事件多 hook 并行且相同命令去重 [官方]。
10. 桌面端实际配置根为 `~/.workbuddy` 与 `~/.workbuddy-ai`，官方文档只写 `~/.codebuddy` [社区实测]。
11. 桌面端实测触发 8 个事件；`PostToolUse` 可能缺 `tool_input`/`tool_response` [社区实测]。
12. 空 stdout 可能被当作非法 JSON [社区实测]；WorkBuddy 5.7.6 实测可读 `updatedInput` [社区实测]。

仍需实机确认（Task 13 固化，结论写回本文档）：

1. 桌面端是否同时读取 `~/.codebuddy/settings.json`，以及三处配置的优先级与合并顺序。
2. `SessionEnd`、`SubagentStart`、`SubagentStop`、`PostCompact` 在桌面端是否触发；触发时 stdin 字段是否与 CodeBuddy CLI 文档一致。
3. `PostToolUse` 在哪些工具上缺 `tool_input`/`tool_response`；缺失时是否有替代字段。
4. `PermissionRequest` 的完整 stdin 字段与是否存在可用输出 schema。
5. `updatedInput` 与 `modifiedInput` 的最终有效字段（Task 13 定案，见 5.4）。
6. 空 stdout、纯空白 stdout、`{}`、非法 JSON 各自的实际宿主行为。
7. `Stop` hook 是否消费 stdout；`allowed`/`message` 字段是否真实存在。
8. `permission_mode` 是否出现 `auto`、`dontAsk` 等其他值；大小写与下划线变体。
9. 各事件实际生效的超时上限，以及超时/崩溃是阻断整轮还是 fail-open。
10. IDE/桌面工具名（`execute_command`/`write_to_file`/`replace_in_file`）与 matcher 别名的实际映射。
11. `generation_id` 的生成规则、缺失条件，以及是否存在 `turn_id`/`call_id` 的稳定配对关系。
12. 版本探测路径 `product.json` 的 `genieVersion` 是否在所有发行版、所有平台可用。
13. Windows 上 Git Bash 的实际路径与引号行为。
14. 企业策略是否在端点本地留下可读证据；`disableAllHooks` 的确切作用范围。
15. 插件 hooks、frontmatter hooks 与用户级 hooks 的合并与冲突规则。
16. `PostCompact` 的 `trigger` matcher 与 `PermissionRequest` 的 `tool_name` matcher 是否实际生效。

实机观察（2026-11-01，CLI）：

- 桌面应用内置 CodeBuddy CLI 的 payload `version` 是**引擎版本**（实测 `2.165.0`），不是桌面应用版本（5.9.3）；`client` 实测为 `CLI`。
- `SessionStart` 实测省略 `cwd`；`UserPromptSubmit` 与 `Stop` 提供 `cwd`。
- `Stop` 实测提供 `last_assistant_message`；`UserPromptSubmit` 实测提供未声明的 `is_internal_continuation`，`Stop` 实测提供未声明的 `is_truncation_recovery`、`background_tasks`、`session_crons`。

## 9. 夹具约定

`agent/internal/adapter/workbuddy/testdata/hooks/` 下每个注册事件一个 JSON 文件，文件名使用 snake_case。夹具是合成数据，用于后续解析、normalize、决策与端到端测试；字段名保持官方原文，值为可读的虚构内容，不含真实凭据、真实路径或真实会话。字段必填/可选表与逐夹具 golden 输出见同目录 `README.md`。

## 10. 参考

- [WorkBuddy Enterprise Hooks 配置参考](https://cloud.tencent.cn/document/product/1831/137030)
- [CodeBuddy CLI Hooks](https://www.codebuddy.cn/docs/cli/hooks)
- [CodeBuddy Agent SDK Hooks](https://www.tencentcloud.com/document/product/1316/84479)
- [WorkBuddy 插件规范](https://www.workbuddy.ai/docs/zh/cli/plugins)
- [Agent 分发与 hooks 设计](agent-distribution-and-hooks.md) §6
- [WorkBuddy hook adapter 实施计划](../superpowers/plans/2026-10-31-workbuddy-hook-adapter-implementation-plan.md)

## 11. 实机验证记录

> 状态：**部分执行：CLI 已执行；桌面 UI 与需登录的工具调用待执行**。下列记录于 2026-11-01 在 WorkBuddy 桌面 5.9.3（内置 CodeBuddy CLI 2.165.0）的 macOS 虚拟机上完成。实际只触发 `SessionStart`、`UserPromptSubmit`、`Stop` 三个事件（本次执行配置只注册了 5 个事件，其余未注册/未执行），**8 事件指标未达成，已接受部分验收并延后到桌面/登录环境**（见 11.3、11.4）。未验证条目不得据此修改第 2–8 节的契约、字段表或能力表。
>
> 自动化部分（stdin 解析 → DLP → 本地决策 → spool 输出、安装/卸载残留）由 `agent/internal/adapter/workbuddy/e2e_test.go` 覆盖，不需要真实 WorkBuddy 宿主；本节只记录自动化无法验证的宿主行为。

### 11.1 环境信息

| 项 | 值 |
| --- | --- |
| 执行日期 | 2026-11-01 |
| 执行人 | Axivow WorkBuddy adapter 实施会话（controller） |
| WorkBuddy 版本（含构建号） | 桌面应用 5.9.3；内置 CodeBuddy CLI 2.165.0 |
| macOS 版本与硬件架构 | macOS 27.2，arm64（Parallels VM `macos-aixvow`，10.211.55.9） |
| 客户端形态（CLI / 桌面 / IDE 插件） | 内置 CodeBuddy CLI（`app.asar.unpacked/cli/dist/codebuddy-lite-wb.mjs`）；桌面 UI 未操作 |
| 端点主机名 | `macos-aixvow.shared` |
| Axivow Agent 版本与 adapter 版本 | 本地 worktree 构建；adapter 0.1.0 |
| 测试用 `settings.json` 路径 | CLI：`/tmp/wb-hooktest/config/settings.json`；Axivow 安装：临时 HOME 下 `.workbuddy/settings.json` |

### 11.2 检查清单

- [ ] **1. 用户级 hooks 的实际读取路径**
  验证 `~/.workbuddy/settings.json`、`~/.workbuddy-ai/settings.json`、`~/.codebuddy/settings.json` 三者的生效关系：是否都读取、合并顺序、同名事件是否并存执行、优先级和覆盖规则。
  结论/证据：**部分验证**。CLI 从 `CODEBUDDY_CONFIG_DIR` 指向的 `/tmp/wb-hooktest/config/settings.json` 读取并执行了 hooks；三处用户级配置的合并与优先级未验证——VM 上 `~/.workbuddy/settings.json` 存在但 `hooks` 为空，`~/.workbuddy-ai` 不存在，未观察到 `~/.codebuddy/settings.json`。

- [ ] **2. 重启后的实际触发事件集合**
  安装 Axivow Hook 后完全退出并重启 WorkBuddy，逐个触发第 2.1 节注册的 12 个事件，记录实际进入 spool 的原生事件名；至少确认 8 个社区实测事件。未触发的事件列明原因（宿主版本、客户端形态、需要特定操作）。
  结论/证据：**未达成（接受部分验收）**。实际只触发 3 个事件：`SessionStart`、`UserPromptSubmit`、`Stop`；本次执行配置只注册了 5 个事件（另含 `PreToolUse`/`PostToolUse`，未触发），其余事件未注册、未执行。8 个社区实测事件的指标未达成；原因：CLI 未登录，无法产生模型/工具调用，且未操作桌面 UI。该指标作为遗留项延后到桌面/登录环境。

- [ ] **3. 空 stdout 与 `{}` 的宿主行为**
  分别让 hook 输出空 stdout、纯空白、`{}` 和非法 JSON，记录宿主是否报 invalid JSON、是否污染日志、是否影响后续事件。确认 Axivow 固定输出 `{}` 不会被判为非法。
  结论/证据：**未验证**。未构造空 stdout / 纯空白 / 非法 JSON 的对照实验；本次运行中 Axivow 与探针 hooks 未导致 CLI 提前退出，但宿主对空输出的判定本身未测。

- [ ] **4. `updatedInput` 与 `modifiedInput` 的实际生效字段**
  分别编写只修改 `tool_input` 单个字段的 hook（一个用 `updatedInput`、一个用 `modifiedInput`），在 `permission_mode=acceptEdits` 与 `bypassPermissions` 下各执行一次，记录宿主实际接受并应用的是哪一个。若 `updatedInput` 不生效，按计划 Step 4 单字段切换到 `modifiedInput`，同步更新契约 golden、`decision_test.go` 与能力 reason，不得双写。
  结论/证据：**未验证**。需要真实的 `PreToolUse` 工具调用；CLI 未登录，未产生任何工具调用。

- [ ] **5. `permission_mode` 实际取值集合**
  记录实际观察到的取值，核对 `default` / `acceptEdits` / `auto` / `dontAsk` / `plan` / `bypassPermissions` 是否都出现，以及是否存在大小写或下划线变体。`auto`、`dontAsk` 视为未验证，不能默认允许 redact 自动改写。
  结论/证据：**部分验证**。三个事件均观察到 `bypassPermissions`；`default`、`acceptEdits`、`plan`、`auto`、`dontAsk` 未观察到，仍按未验证处理。

- [ ] **6. `UserPromptSubmit` / `PostToolUse` 的实际超时**
  用可控延迟的测试 hook 测量宿主生效的超时（10s 还是 60s，是否与 settings 中的 `timeout` 一致），记录超时后是阻断整轮还是 fail-open。
  结论/证据：**未验证**。未构造延迟用例；仅确认安装写入的 `timeout: 10` 被 CLI 接受并执行，未测实际生效上限。

- [ ] **7. 工具名实际取值**
  记录各工具调用中 `tool_name` 的真实值，确认是 CLI 风格（`Bash`、`Read`、`Write`）、IDE 风格（`execute_command`、`write_to_file`、`replace_in_file`）还是混合，以及 `execute_command`、`PowerShell` 是否存在。若存在，确认 `PreToolUse` 改写校验的命令字段（`command`）对这些工具名可用。
  结论/证据：**未验证**。无工具调用，未观察到任何 `tool_name`。

- [ ] **8. `Stop` hook 输出是否被消费**
  验证 `Stop` hook 的 stdout 是否被宿主读取和应用，`stop_hook_active` 的实际取值是否为 `false`，以及 `continue:false` 是否真的阻止继续。无论结果如何，首版仍只把 `Stop` 作为观察点，不注册为同步控制点。
  结论/证据：**部分验证**。`Stop` 实际触发，`stop_hook_active=false`，`last_assistant_message` 为登录提示；宿主是否消费 `Stop` stdout 未验证。

- [ ] **9. `SessionEnd`、`SubagentStart`、`SubagentStop`、`PostCompact` 是否触发**
  逐个验证这四个事件，并记录触发时 stdin 字段是否与第 4 节字段表一致；未触发的列明条件。
  结论/证据：**未验证**。四个事件均未触发；推测需要真正的会话结束/子 Agent/压缩操作，本次未登录 CLI 无对应流程。

- [ ] **10. 双数据根同时存在时的行为**
  同时创建 `~/.workbuddy` 与 `~/.workbuddy-ai`，验证两者是否都读取、是否合并去重、安装是否双写；确认 WorkBuddy 5.7+ 是否迁移或优先使用 `.workbuddy-ai`。记录只有单一数据根时的行为作为对照。
  结论/证据：**未验证**。VM 上只有 `~/.workbuddy`，`~/.workbuddy-ai` 不存在；双根合并与迁移行为未测。安装/卸载的双根路径仅由 `agent/internal/adapter/workbuddy/e2e_test.go` 以合成 HOME 覆盖。

- [ ] **11. 卸载后的残留与用户配置完整性**
  卸载后检查 `settings.json`：无 `AXIVOW_MANAGED_HOOK`、无 Axivow 备份与锁文件、无 `workbuddy-integration.json`；用户 hook、`theme` 等顶层键及其他插件的 handler 逐项完整。对两个数据根分别执行。
  结论/证据：**部分验证**。临时 HOME 安装写入 12 个事件，handler 含 `AXIVOW_MANAGED_HOOK=1`、`--agent workbuddy`、`timeout: 10`、`matcher: "*"`；用户 `PreToolUse` handler 与 `theme` 顶层键保留。卸载后无 Axivow handler、无备份/锁文件、无 `workbuddy-integration.json`，用户内容完整。实机仅覆盖单一数据根；双根由 `agent/internal/adapter/workbuddy/e2e_test.go` 以合成 HOME 覆盖。

### 11.3 结论与后续动作

- 总体结论（通过 / 有偏差 / 阻塞）：**部分通过（接受部分验收）**——CLI 路径的 hooks 读取、3 个事件触发、Axivow 事件落盘与卸载残留已验证；桌面 UI、`PreToolUse`/`updatedInput`、超时、工具名、双数据根未验证（CLI 未登录，无法产生模型/工具调用）。
- **8 事件指标未达成**：实际触发 3 个事件（`SessionStart`/`UserPromptSubmit`/`Stop`）；本次执行配置只注册 5 个事件（另含未触发的 `PreToolUse`/`PostToolUse`），其余未注册/未执行。已接受部分验收，该指标与桌面 UI、登录后的工具调用一并延后到可登录的桌面环境，列为遗留项。
- 与第 2–8 节契约不一致的条目及处置：见 11.4；未发现需要改代码的硬冲突。
- 需要修改的代码或文档（附变更引用）：本次仅补充文档——`cwd` 改为按事件可选（实测 `SessionStart` 省略），`Stop` 的 `last_assistant_message` 标记为实机观察，并说明 `version` 是引擎版本；无代码变更。
- 遗留风险与未覆盖场景：桌面客户端的字段差异、`updatedInput`/`modifiedInput`、真实工具名、双根合并、空 stdout 行为、8 事件指标。

### 11.4 2026-11-01 实机执行记录（CLI）

**已验证 / 部分验证**

1. **hooks 读取路径（CLI）**：把 `settings.json` 放在 `CODEBUDDY_CONFIG_DIR` 指向的目录，CLI 读取了其中注册的 `SessionStart`、`UserPromptSubmit`、`PreToolUse`、`PostToolUse`、`Stop` 的 Axivow/探针 hooks。但本次 CLI 未产生工具调用，**只有 `SessionStart`、`UserPromptSubmit`、`Stop` 实际触发**；`PreToolUse`/`PostToolUse` 仅为已注册、未触发。桌面数据根 `~/.workbuddy/settings.json` 存在且 `hooks` 为空；`~/.workbuddy-ai` 不存在。
2. **实际触发事件**：一次未登录的 `-p "hello"` 触发 `SessionStart`、`UserPromptSubmit`、`Stop`；`PreToolUse`/`PostToolUse` 因没有模型/工具调用未触发。Axivow spool 记录为 `agent_product=workbuddy`、`adapter_version=0.1.0`、native session id，字段含 `client/model/permission_mode/version/generation_id`。
3. **真实 payload 附加字段**：
   - 未声明字段（保留在 `raw`，不进入 `Fields`/`KnownFieldNames`）：`UserPromptSubmit` 的 `is_internal_continuation`；`Stop` 的 `is_truncation_recovery`、`background_tasks`、`session_crons`。
   - 已声明字段：`Stop` 的 `last_assistant_message` 已在 `KnownFieldNames` 中，实测进入 `Fields`。
   - `SessionStart` 未提供 `cwd`，与 4.1 的“按事件可选”一致。
4. **版本语义**：payload 的 `version` 是引擎版本 `2.165.0`，不是桌面应用版本 `5.9.3`；`client` 为 `CLI`。
5. **Stop 观察**：`Stop` 实际触发，`stop_hook_active=false`，`last_assistant_message` 为登录提示；未验证宿主是否消费 Stop stdout。
6. **install/uninstall（临时 HOME）**：安装写入 12 个事件，Axivow handler 含 `AXIVOW_MANAGED_HOOK=1`、`--agent workbuddy`、`timeout: 10`、`matcher: "*"`；用户 `PreToolUse` handler 与 `theme` 顶层键保留；卸载后无 Axivow handler、无残留，用户内容完整。
7. **fail-open 回退**：helper 未运行时，Hook 记录 `AxivowHelperUnavailable` 覆盖缺口并使用本地策略，仍正常产生事件；spool 中可见 3 条 helper 不可用记录。

**未验证及原因**

- `updatedInput` 与 `modifiedInput`：需要 `PreToolUse` 真实工具调用；CLI 未登录，无法触发。
- `permission_mode` 全取值：只观察到 `bypassPermissions`。
- `UserPromptSubmit`/`PostToolUse` 超时、空 stdout 行为、真实工具名：未构造延迟/空输出/工具调用用例。
- `SessionEnd`、`SubagentStart`、`SubagentStop`、`PostCompact`：未触发。
- 双数据根合并：VM 只有 `~/.workbuddy`。
- 桌面 UI 的实际事件集：未操作桌面客户端。

**已知限制：配置目录环境变量**

- `WORKBUDDY_CONFIG_DIR`、`CODEBUDDY_CONFIG_DIR`、`WORKBUDDY_DIR` 只作为**发现证据**读取：记录变量名、路径与路径是否存在，写入发现资产的 `config_dir_env` / `config_dir_exists`。
- 它们**不是安装目标**。`CODEBUDDY_CONFIG_DIR` 可能指向 CodeBuddy CLI 的 `~/.codebuddy` 配置目录，向其写入会把 Axivow hooks 装进其他产品；安装仍只写已存在的 `~/.workbuddy` 与 `~/.workbuddy-ai`。

**已知一致性改进项**

- 事件 `surface` 为 `unknown`，能力表 `Surface` 为 `desktop`；建议后续按 `client` 字段（`CLI`/`WorkBuddy`）映射运行表面，或在两者都标 `unknown` 前先统一口径。

### 11.5 证据（可复核）

以下证据来自 2026-11-01 的 CLI 实机执行，均已按 DLP 脱敏，不含真实凭证。

- **spool 路径**：`/tmp/wb-e2e/agent-events.jsonl`（6 条记录：3 条事件观测 + 3 条 `AxivowHelperUnavailable` 覆盖缺口）。
- **安装状态文件**：`/tmp/wb-e2e/workbuddy-integration.json`；CLI 配置目录 `/tmp/wb-hooktest/config/settings.json`。
- **CLI 命令要点**：在 VM 上以内置 CLI（`app.asar.unpacked/cli/dist/codebuddy-lite-wb.mjs`）在未登录状态运行 `-p "hello"`，并通过 `CODEBUDDY_CONFIG_DIR` 指向 `/tmp/wb-hooktest/config/settings.json`。
- **session id**：`01a192b6-dc3b-7786-b144-e8ff8b297d4d`（`session_id_source=native`）；`generation_id` 为 `01a192b6dc697c7ab9ca23bfb2757c2c`。
- **样本 1（`SessionStart`）**：字段键 `source=startup`、`client=CLI`、`model=auto`、`version=2.165.0`、`permission_mode=bypassPermissions`，并带 `_axivow_generation_missing`；无 `cwd`。
- **样本 2（`Stop`）**：字段键 `agent_type=cli`、`client=CLI`、`model=auto`、`version=2.165.0`、`permission_mode=bypassPermissions`、`stop_hook_active=false`、`last_assistant_message="Authentication required. Please use /login command to sign in to your account"`（登录提示文案，不含凭证）；`raw` 另含 `background_tasks`、`is_truncation_recovery`、`session_crons`。
- **样本 3（`UserPromptSubmit`）**：字段键 `client=CLI`、`model=auto`、`version=2.165.0`、`permission_mode=bypassPermissions`、`cwd=<VM 工作目录>`、`prompt="hello"`、`generation_id=01a192b6dc697c7ab9ca23bfb2757c2c`；`raw` 另含 `is_internal_continuation` 与 `transcript_path`。上面的 `generation_id` 即取自本条与 `Stop` 记录（两条一致）。
- **覆盖缺口**：3 条 `AxivowHelperUnavailable`，`reason=helper_unavailable`、`error="open /tmp/wb-e2e/helper.json: no such file or directory"`（helper 未启动），`surface=cli`；Hook 仍按 fail-open 使用本地策略正常产生事件。
