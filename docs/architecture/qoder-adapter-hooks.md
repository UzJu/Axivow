# Qoder CLI Hook Adapter 契约

- 状态：契约草案（Agent 实现已落地，待虚拟机实机验收后冻结）
- 日期：2026-10-31
- 范围：Axivow Endpoint Agent 接入 Qoder CLI hooks 的版本门槛、事件目录、stdin 字段、输出契约、失败语义、旁路检测与夹具约定；同时覆盖国际版 `qoder` 与国内版 `qoder-cn` 两个产品 ID。
- 上游事实来源：[Qoder CLI Hooks 文档](https://docs.qoder.com/cli/hooks)、[Hooks Reference](https://docs.qoder.com/cli/hooks-reference)、[Settings 文档](https://docs.qoder.com/cli/settings)、[Settings Reference](https://docs.qoder.com/cli/settings-reference)、[Permissions](https://docs.qoder.com/cli/permissions)、[排查文档](https://docs.qoder.com/cli/troubleshoot-extensions)、[Release Notes](https://docs.qoder.com/release-notes/qoder-cli)、npm 包 `@qoder-ai/qodercli@1.1.81` 静态分析。
- 测试夹具：`agent/internal/adapter/qoder/testdata/hooks/`（字段表与 golden 输出见同目录 `README.md`）。

本文档是 Qoder hook 实现（解析、normalize、决策输出、安装、能力上报、端到端验收）的共同契约。实现与本文档不一致时，先修改本文档并说明理由，不在代码中静默偏离。

事实等级标注：**[官方]** 官方文档；**[静态]** 对 1.1.81 npm bundle 的静态分析（未执行 CLI）；**[社区]** 第三方实测；**[推断]** 本仓库分析结论。官方文档与实现不一致时，以“最保守、不产生错误安全结论”的语义为准，并在第 8 节记录待实机确认项。

## 1. 版本门槛与运行表面

| 项 | 结论 | 依据 |
| --- | --- | --- |
| 产品 ID | `qoder`（国际版）与 `qoder-cn`（国内版）；两者 hook schema 相同，但命令、包名、配置目录不同，事件目录/能力/策略作用域按产品 ID 独立上报 | 本文档 |
| 国际版 | Qoder CLI 1.1.81（2026-10-29），主命令 `qoder`/`qodercli`，npm `@qoder-ai/qodercli`，Node ≥ 20，配置目录 `~/.qoder` | [官方] npm、安装文档 |
| 国内版 | `@qodercn-ai/qoderclicn` 1.1.81，命令 `qodercn`/`qoderclicn`，配置目录 `~/.qoder-cn`，环境变量前缀 `QODERCN_` | [官方]；`QODERCN_CONFIG_DIR` 名称待实机确认（[静态] 前缀逻辑） |
| hooks 管理命令 GA | `1.0.8` 起 `/hooks` 与 `qoder hooks` 可用 | [官方] Release Notes |
| hook 严格化 | `1.0.29`：`hookSpecificOutput.hookEventName` 必填、SessionEnd 超时对齐、PreToolUse fail-closed | [官方] Release Notes + [静态] |
| headless/SDK 下 PreToolUse | `1.0.47` 起生效（此前 headless 与 SDK 模式不触发） | [官方] Release Notes |
| 最低支持版本 | `minHooksVersion = "1.0.29"`；headless 表面额外要求 `1.0.47` | 本文档 |
| 运行表面 | CLI 交互式与 headless（`-p`/`--print`、`--sdk`）已文档化；Qoder GUI 文档称与 CLI hooks 兼容，但 Axivow P0 不覆盖 GUI | [官方] |
| 版本探测 | 国际版依次尝试 `qoder --version`、`qodercli --version`；国内版依次尝试 `qodercn --version`、`qoderclicn --version`；输出无法解析按无法探测处理 | 本文档 |

能力上报规则（两个产品 ID 独立计算，互不继承）：

- 版本 `< 1.0.29` 或无法探测：`hook:runtime`、`hook:install` 均为 `unsupported`/`unknown`，不写 hook 配置。
- `1.0.29 ≤ 版本 < 1.0.47`：交互式 CLI 按逐事件能力表上报；headless 表面标 `unknown`，不宣称可阻断。
- 版本 `≥ 1.0.47`：交互式与 headless 均按逐事件能力表上报；收到首个真实事件前 `hook:runtime` 保持 `pending_review`。
- 未安装国际版不影响国内版能力，反之亦然；同一台机器可同时存在两个产品实例。
- GUI/IDE 表面标 `unknown`，不以 CLI 能力代表其他表面。
- 每用户安装场景下，能力按 `(产品 ID, 用户 home)` 实例分别上报，不合并成一条“已覆盖”。

## 2. 事件目录

官方文档列出 27 个事件名，其中 23 个有逐事件 schema，4 个（`TaskCreated`、`TaskCompleted`、`TeammateIdle`、`Setup`）只在总表出现。Axivow P0 只注册下列 18 个有完整 schema 且具备安全价值的事件。

| 事件 | matcher 字段 | Axivow 控制点 | 可阻断 | 可改写输入 | 说明 |
| --- | --- | --- | --- | --- | --- |
| `SessionStart` | `source` | Observe | 否 | 否 | `startup`/`resume`/`clear`/`compact`/`new` |
| `SessionEnd` | `reason` | Observe | 否 | 否 | `clear`/`resume`/`logout`/`prompt_input_exit`/`bypass_permissions_disabled`/`other` |
| `UserPromptSubmit` | 无（忽略） | 同步 | 是 | 否 | `decision:"deny"` 或 exit 2 |
| `PreToolUse` | `tool_name` | 同步 | 是 | 是 | `permissionDecision` allow/deny/ask；`updatedInput` |
| `PostToolUse` | `tool_name` | Observe | 否 | 否 | 支持 `updatedToolOutput`，Axivow 不使用 |
| `PostToolUseFailure` | `tool_name` | Observe | 否 | 否 | 含 `error`/`error_type`/`is_interrupt` |
| `PermissionRequest` | `tool_name` | 同步 | 是 | 否 | `decision.behavior:"deny"`；不支持 ask |
| `PermissionDenied` | `tool_name` | Observe | 否 | 否 | 支持 `retry:true`，Axivow 不使用 |
| `Stop` | 无（忽略） | Observe | 是（让 Agent 继续，不使用） | 否 | 含 `stop_hook_active`、`last_assistant_message` |
| `StopFailure` | `error_type` | Observe | 否 | 否 | 通知型，输出与 exit code 被忽略 |
| `SubagentStart` | `agent_type` | Observe | 否 | 否 | 含 `agent_id`、`agent_type` |
| `SubagentStop` | `agent_type` | Observe | 是（继续子 Agent，不使用） | 否 | `agent_transcript_path` 只记录路径，不读文件 |
| `PreCompact` | `trigger` | Observe | 是（阻止压缩，不使用） | 否 | `trigger`：`manual`/`auto` |
| `PostCompact` | `trigger` | Observe | 否 | 否 | 含 `compact_summary` |
| `Notification` | `notification_type` | Observe | 否 | 否 | 用户可见通知 |
| `ConfigChange` | `source` | Observe | 是（`policy_settings` 除外，均不使用） | 否 | 配置变更审计 |
| `Elicitation` | `mcp_server_name` | Observe | 是（exit 2 = decline，不使用） | 否 | MCP elicitation |
| `ElicitationResult` | `mcp_server_name` | Observe | 是（改写为 decline，不使用） | 否 | MCP elicitation 结果 |

未注册的官方事件及处理：

| 事件 | 处理 |
| --- | --- |
| `InstructionsLoaded`、`CwdChanged`、`FileChanged` | 有完整 schema，但安全价值低、噪声高：P0 不注册；能力表标 `unknown`，reason “P1 未接入” |
| `WorktreeCreate` | 必须返回 worktree 绝对路径，与观察型 adapter 语义冲突：不注册，能力表标 `unsupported` |
| `WorktreeRemove` | 通知型，P1 候选：不注册，标 `unknown` |
| `TaskCreated`、`TaskCompleted`、`TeammateIdle`、`Setup` | 官方未给逐事件 schema：不注册；只出现在能力表，状态 `unknown`，reason “未文档化” |

策略引用未注册事件必须得到明确的“未支持事件”解析错误，不得被静默忽略。

## 3. matcher 语义

- matcher 省略、写 `"*"` 或 `""` 均匹配该事件全部发生。
- 支持精确值（`Bash`）、管道（`Bash|Edit|Write`）、正则（`mcp__.*`）。
- 工具事件匹配 `tool_name`，MCP 工具名为 `mcp__server__tool`。
- entry 级 `if`（`"Bash(git *)"`）是 Qoder 扩展：[静态] 支持，但 Axivow 安装条目**不使用** `if`，避免依赖未实机验证的过滤语义。
- 组级 `sequential`、`async` 字段存在：[静态] 确认；Axivow 安装条目显式 `async:false`，不使用异步或 `asyncRewake`（异步不参与阻断）。
- 多个 hook 冲突时 SDK 文档声明 `deny`/`block` 优先（最严格规则胜出）：[官方]。Axivow 只承诺自身输出的决策生效，不依赖执行顺序。
- `settings.json` 三层合并（用户级、项目级、项目本地级），同事件 hooks 不互相覆盖：[官方]。Axivow 只写用户级。

## 4. stdin 字段

### 4.1 公共字段

Qoder 向 command hook 的 stdin 写一个 JSON 对象。[官方] 列出的公共字段与 [静态] 构造代码一致：

| 字段 | 类型 | 必填 | 进入 `RuntimeEvent.Fields` | 进入 `KnownFieldNamesFor("qoder")` | 处理 |
| --- | --- | --- | --- | --- | --- |
| `session_id` | string | 必填 | 否 | 否 | 映射 `NativeSessionID` |
| `transcript_path` | string | 必填 | 否 | 否 | **不读取文件内容**；不作为字段上传 |
| `cwd` | string | 必填 | 是 | 是 | 当前工作目录 |
| `hook_event_name` | string | 必填 | 否 | 否 | 映射 `NativeEventName`，取值同事件目录 |
| `model` | string | 可选 | 是 | 是 | 仅在可解析到模型时存在，缺失标 `unknown` |
| `permission_mode` | string | 可选 | 是 | 是 | 事件提供时才有；缺失按“需要审批”处理，不默认 bypass |
| `agent_id` | string | 可选 | 是 | 是 | 子 Agent 事件或提供时映射 `NativeAgentID` |
| `agent_type` | string | 可选 | 是 | 是 | 子 Agent 类型 |

`permission_mode` 的取值集合官方未完整列出；按 Claude 同构推断至少含 `default`、`acceptEdits`、`bypassPermissions`（`--yolo` 对应 bypass）。Axivow 只在 `acceptEdits`/`bypassPermissions` 下允许 `PreToolUse` 的 `redact` 走 `allow`；其他值或缺失一律降级为 `deny`。大小写与下划线变体（如 `bypass_permissions`）按待实机确认项处理，Task 1 冻结。

### 4.2 事件附加字段

| 事件 | 字段 | 进入 `Fields` | 处理 |
| --- | --- | --- | --- |
| `SessionStart` | `source` | 是 | 字符串枚举 |
| `SessionEnd` | `reason` | 是 | 字符串枚举 |
| `UserPromptSubmit` | `prompt` | 是 | 用户输入 |
| `PreToolUse` | `tool_name` | 是 | Claude 风格工具名或 `mcp__server__tool`；未知工具名保留原文 |
| `PreToolUse` | `tool_input` | 是 | 原始 JSON；改写要求为对象 |
| `PreToolUse` | `tool_use_id` | 是 | 映射 `NativeToolID` |
| `PreToolUse` | `mcp_context` | 是 | MCP 工具才有；对象原样保留 |
| `PreToolUse` | `original_request_name` | 是 | MCP 重命名场景才有 |
| `PostToolUse` | `tool_name`、`tool_input`、`tool_response`、`tool_use_id` | 是 | 仅观察，不改写 |
| `PostToolUseFailure` | `tool_name`、`tool_input`、`tool_use_id`、`error`、`error_type`、`is_interrupt` | 是 | 失败原因与中断标记 |
| `PermissionRequest` | `tool_name`、`tool_input`、`permission_suggestions` | 是 | 无 `tool_use_id` |
| `PermissionDenied` | `tool_name`、`tool_input`、`tool_use_id`、`reason` | 是 | CLI 文档用 `reason`；SDK 类型写 `denial_reason`，解析端两者都接受 |
| `Stop` | `stop_hook_active`、`last_assistant_message` | 是 | 防止递归 |
| `StopFailure` | `error_type`、`error`、`error_details`、`last_assistant_message` | 是 | 通知型 |
| `SubagentStart` | `agent_id`、`agent_type` | 是 | 映射 `NativeAgentID` |
| `SubagentStop` | `agent_id`、`agent_type`、`stop_hook_active`、`last_assistant_message` | 是 | `agent_transcript_path` 不读、不上传 |
| `PreCompact` | `trigger`、`custom_instructions` | 是 | `manual`/`auto` |
| `PostCompact` | `trigger`、`compact_summary` | 是 | 摘要文本 |
| `Notification` | `notification_type`、`message`、`title`、`details` | 是 | 通知内容 |
| `ConfigChange` | `source`、`file_path` | 是 | 配置变更来源与路径 |
| `Elicitation` | `mcp_server_name`、`message`、`mode`、`url`、`elicitation_id`、`requested_schema` | 是 | 敏感字段（`requested_schema`）按不可信内容处理 |
| `ElicitationResult` | `mcp_server_name`、`action`、`content`、`mode`、`elicitation_id` | 是 | `content` 按不可信内容处理 |

### 4.3 `KnownFieldNamesFor("qoder")`

实现必须返回且仅返回 normalize 实际会产生的字段：

```text
prompt, tool_name, tool_input, tool_response, tool_use_id, mcp_context,
original_request_name, permission_suggestions, error, error_type, error_details,
is_interrupt, reason, stop_hook_active, last_assistant_message, source, file_path,
trigger, custom_instructions, compact_summary, notification_type, message, title,
details, action, content, mode, url, elicitation_id, requested_schema,
agent_id, agent_type, cwd, model, permission_mode
```

`session_id`、`hook_event_name` 映射到原生 ID/事件名；`transcript_path`、`agent_transcript_path` 不进入字段表、不读取内容、不承诺检查。未知字段不静默丢弃：原始 JSON 经过脱敏后进入 `RuntimeEvent.Raw`。

## 5. 输出契约

Hook 进程始终以退出码 0 + stdout JSON 输出决策；不使用退出码 2。stdout 必须只包含一个合法 JSON 对象或完全为空——[静态] 确认 PreToolUse 收到非法 JSON / schema 不合法时会 **fail-closed deny**，任何日志或调试文本写入 stdout 都会误拦工具。

### 5.1 逐事件 golden

| 事件 | 策略结果 | stdout |
| --- | --- | --- |
| `PreToolUse` | allow / 无规则 | 空输出 |
| `PreToolUse` | deny | `hookSpecificOutput.permissionDecision:"deny"` + `permissionDecisionReason` |
| `PreToolUse` | redact，`permission_mode` 为 `acceptEdits`/`bypassPermissions`，且 `updatedInput` 合法 | `permissionDecision:"allow"` + `updatedInput` |
| `PreToolUse` | redact，但 `permission_mode` 需要审批或未知 | `permissionDecision:"deny"`，reason “需要审批，无法自动改写” |
| `PreToolUse` | redact，但 `tool_input` 非对象或序列化失败 | `permissionDecision:"deny"`，reason 说明无法安全改写 |
| `UserPromptSubmit` | deny | `decision:"deny"` + `reason` |
| `PermissionRequest` | deny | `hookSpecificOutput.decision.behavior:"deny"` + 可选 `message` |
| 其他事件 | 任意 | 空输出（Observe） |

### 5.2 精确结构

`hookSpecificOutput` 必须带 `hookEventName`，否则整段 JSON 被 Qoder 拒绝并报错 [官方]：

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
  "decision": "deny",
  "reason": "<policy reason>"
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

### 5.3 不使用的输出能力

- 顶层 `decision:"block"`、`"approve"`：zod schema 接受，但 [静态] 确认聚合逻辑只认 `deny`/`ask`/`allow`，`"block"` **不会阻断**。Axivow 只输出 `deny`。
- 退出码 2：语义可用，但 stderr 与 stdout 混用易与 fail-closed 交互；统一使用 JSON。
- `PostToolUse.updatedToolOutput`、`updatedMCPToolOutput`：P0 不使用。
- `PermissionRequest` 的 `allow`、`updatedInput`、`updatedPermissions`、`interrupt`：P0 不输出（allow 会绕过用户审批）。
- `PermissionDenied.retry`、`Stop`/`SubagentStop` 的 `clearContext`、`continue:false`、`stopReason`：不使用。
- `Elicitation` 的 `action`/`content` 改写：不使用。

### 5.4 执行状态

Qoder 不返回“策略已生效”确认。spool 中的 `execution_status` 只能使用 `emitted_deny`、`emitted_redact`、`would_block`、`not_applied`，不得使用 `enforced`，平台层不得把它显示为“已确认阻断”。

## 6. 失败语义

- 超时：command/http 默认 600s、prompt 默认 30s、agent 默认 60s [官方]；Axivow 安装条目自行写 `timeout`（由 YAML 决定，见计划）。PreToolUse 超时按 fail-closed 处理 [官方 Release Notes 1.0.29]；其他事件超时的 fail-open/fail-closed 官方未说明，按 `not_applied` 记录，不声称阻断。
- PreToolUse 输出非法 JSON / schema 失败：Qoder 自身 deny（fail-closed）[静态]。adapter 必须保证 stdout 纯净，并有专门测试覆盖。
- 进程崩溃或非 0 且非 2 退出：Qoder 视为非阻断错误，主流程继续（fail-open）；adapter 记录 coverage gap，不产生“已阻断”结论。
- stdin 超过 1 MiB 或 JSON 无法解析：adapter 丢弃原载荷、写 coverage gap、stdout 为空并返回诊断错误；不得把未检查内容上报。
- 多 hook 并发/冲突：deny 优先 [官方 SDK 文档]，但 Axivow 只承诺自身输出生效。
- hook 被跳过：`disableAllHooks`、`hooksConfig.enabled=false`、`headlessFastMode`、`--setting-sources`、未信任目录（交互式）均可能导致 Axivow hook 不执行；记录 `not_applied`/coverage gap，不产生“已阻断”结论。

## 7. 信任与旁路模型

1. **安装载体**：`<configDir>/settings.json`；国际版 `configDir` 默认 `~/.qoder`、可被 `QODER_CONFIG_DIR` 改写；国内版默认 `~/.qoder-cn`、可被 `QODERCN_CONFIG_DIR` 改写（变量名待实机确认）[官方][静态]。Axivow 只写用户级，不写项目级（项目级 hooks 在未信任目录被阻断 [官方][静态]）。
2. **每用户安装**：Agent 常以 root/SYSTEM 机器服务运行，`os.UserHomeDir()` 只返回服务账户 home。用户级安装必须按 `discovery.user_homes_glob` 枚举的真实用户 home 逐个执行：对每个 home 解析该用户的国际版/国内版配置目录并安装；安装前确认该用户的 `settings.json` 可读、可安全写入（属主与权限），失败只影响该用户实例并记录原因。同一份二进制以绝对路径写入 hook 命令；hook 进程由该用户运行时执行，不得依赖服务账户的 `PATH` 或环境变量。
2a. **产品存在性前置条件**：该 home 下未发现 CLI、`settings.json` 不存在或只含 Axivow 自有 handler、且没有真实 Hook 事件（`qoder-integration.json` 的 `last_hook_event_at`）时，安装器不得创建配置目录或 `settings.json`，并清理旧版本留下的自有 handler。只含自有 handler 的 `settings.json` 不被发现层当成产品证据。
3. **配置格式**：`settings.json` 支持 `//` 注释与环境变量引用 [官方]。安装器必须保留注释、未知字段、键顺序与换行风格；解析失败时不得覆盖原文件。写入加锁、备份、原子替换，卸载只删除带 `--managed-by axivow` 的所有权条目。
3. **所有权标记**：命令参数 `--managed-by axivow --agent qoder --event <Event>`；兼容 `qoder migrate` 生成的用户条目，绝不改写。
4. **命令形式**：优先 `command` + `args` exec form（不经过 shell，避免引号/平台差异）[官方]；无法使用 exec form 时回退 shell form，并显式设置 `shell`。Windows 默认 Git Bash [官方 Release Notes 0.1.32]，可显式 `"shell":"powershell"`；两种形式都必须实机验收。
5. **旁路开关（只读检测，不修改）**：
   - `disableAllHooks=true`（顶层 kill switch）[静态]；
   - `hooksConfig.enabled=false` [静态]；
   - `hooksConfig.headlessFastMode=true`、CLI `--headless-fast-hooks`、环境变量 `QODER_HEADLESS_FAST_HOOKS` [静态]；文档自述“can bypass user-defined audit or policy hooks”；
   - `--setting-sources` 可过滤用户/项目 hook（插件 hook 不受过滤）[官方 Release Notes 1.0.17]；
   - `allowedHttpHookUrls` 与 Axivow 无关（只用 command）。
   上述 `disableAllHooks`/`hooksConfig` 只能关闭用户 hook，Qoder 内置 `type:"runtime"` hook 仍运行 [静态]，因此不得把它们当作“策略仍生效”的证据。
6. **目录信任**：未信任工作区不加载项目级 settings/Hooks/MCP [官方]；[静态] 显示交互式模式下 `executeHookImpl` 会拒绝执行所有来源的 hook，headless 不受目录信任限制。两种模式覆盖不一致，列为待实机确认项；能力上报必须区分“已安装”“已收到事件”两个阶段。
7. **无 per-hook 信任哈希**：未发现 Codex 式 trust hash 机制。完整性由 Axivow 自维护的 `qoder-integration.json`（0600，记录期望命令指纹）校验。
8. **不使用的绕过手段**：不执行 `qoder migrate`，不写 `--settings`，不修改用户的 `permissions`/`security` 配置。

## 8. 已核实事实与仍需实机确认

已核实（2026-10-31，官方文档与 1.1.81 静态分析交叉）：

1. 配置三档合并；用户级 `~/.qoder/settings.json`，`QODER_CONFIG_DIR` 可改写；`settings.json` 支持 `//` 注释。
2. exit code：0 成功、2 阻断（仅支持阻断的事件）、其他为非阻断错误。
3. `hookSpecificOutput` 必须包含 `hookEventName`。
4. PreToolUse 可阻断、可用 `updatedInput` 改写；PermissionRequest 用 `decision.behavior` 且不支持 ask；UserPromptSubmit 可用 exit 2 或 `decision:"deny"` 阻断。
5. PreToolUse hook 权限决策优先于权限模式，bypass/YOLO 模式下 deny 仍生效。
6. PreToolUse 非法 JSON/schema 输出 fail-closed（1.0.29 起）。
7. 顶层 `decision:"block"` 通过 schema 校验但不阻断（与 SDK 文档不一致）。
8. 默认超时 command/http 600s、prompt 30s、agent 60s。
9. hook 环境变量为 `QODER_PROJECT_DIR`、`QODER_PLUGIN_ROOT`、`QODER_PLUGIN_DATA`。
10. `1.0.47` 修复 headless/SDK 下 PreToolUse 不生效。
11. `disableAllHooks`、`hooksConfig.enabled`、`headlessFastMode` 可关闭用户 hook。
12. Qoder CLI 1.x 为 Gemini CLI 重度改造分支 + Claude Code 兼容层（[静态]+[社区]；官方 2025-12 “自研 Go” 说法对应 0.1.x 旧实现）。
13. 国内版包名 `@qodercn-ai/qoderclicn`、命令 `qodercn`/`qoderclicn`、配置目录 `~/.qoder-cn` 已由官方文档确认。

仍需实机确认（Task 1 与 Task 11 固化）：

1. `qoder --version` / `qodercli --version` 的实际输出格式。
2. `permission_mode` 的实际取值集合（camelCase 还是 snake_case）。
3. 交互式未信任目录是否连用户级 hook 也拒绝（官方与静态分析口径不一致）。
4. `command` + `args` exec form 在三平台的实际行为（尤其 Windows）。
5. 非 PreToolUse 事件超时的 fail-open/fail-closed。
6. 交互式与 headless 实际 stdin 完整字段是否与文档一致。
7. 排队 Prompt 不触发 hook 的社区反馈在 1.1.81 是否仍存在。
8. Qoder GUI/IDE 与 CLI hooks 的事件一致性。
9. `--setting-sources`、`QODER_HEADLESS_FAST_HOOKS` 能否从 hook 运行环境观察到。
10. 项目级/用户级配置在多用户或 root 服务场景下的读取权限。
11. 国内版配置目录环境变量是否确为 `QODERCN_CONFIG_DIR`，以及 `qodercn --version` 的输出格式。
12. 国内版与国际版共用同一 hook schema 的官方承诺（当前依据是同日同版本发布与官方 CN 文档，需实机交叉验证）。
13. 多用户场景下，root 服务写入普通用户 `settings.json` 后的属主/权限（是否需 `chown` 回用户）。

### 实机验收记录（2026-11-01，macOS 27.2 arm64 虚拟机，Qoder CLI 1.1.81）

已在虚拟机内完成（源码与二进制均只在虚拟机运行，本机未安装 Qoder）：

- 安装：用户级 `settings.json` 写入 18 个自有 command handler，保留 `//` 注释与用户 hook；
- `PreToolUse` 命中 deny 策略：输出 `hookSpecificOutput.permissionDecision:"deny"`，spool 记录 `AxivowPolicyDecision` 且不含原始密钥；
- `PreToolUse` 在 `bypassPermissions` 下的 redact：输出 `allow` + `updatedInput`，密钥被替换；
- `UserPromptSubmit` 命中策略：输出顶层 `decision:"deny"`（未使用不生效的 `block`）；
- 卸载：只删除自有条目，注释与用户 hook 原样保留，结果仍是合法 JSONC；
- `QODER_CONFIG_DIR` 指向测试目录后，`qodercli -p` 正常加载配置并停在登录提示（未报告 hooks 配置错误）。

仍需用户登录后在虚拟机验证：真实模型会话触发 hook、未信任目录行为、`--setting-sources`/headless fast hook 旁路、Windows 两种 shell 与 exec form 的实际执行。

## 9. 夹具约定

`agent/internal/adapter/qoder/testdata/hooks/` 下每个注册事件一个 JSON 文件，文件名使用 snake_case。夹具是合成数据，字段名保持官方原文，值为可读的虚构内容，不含真实凭据。字段必填/可选表与逐夹具 golden 输出见同目录 `README.md`。夹具必须为每个文件同时覆盖“合法输出”与“畸形输出”两类测试输入。

## 10. 参考

- [Qoder CLI Hooks](https://docs.qoder.com/cli/hooks)
- [Qoder CLI Hooks Reference](https://docs.qoder.com/cli/hooks-reference)
- [Qoder CLI Settings](https://docs.qoder.com/cli/settings)
- [Qoder CLI Settings Reference](https://docs.qoder.com/cli/settings-reference)
- [Qoder CLI Permissions](https://docs.qoder.com/cli/permissions)
- [Qoder CLI 排查文档](https://docs.qoder.com/cli/troubleshoot-extensions)
- [Qoder CLI Release Notes](https://docs.qoder.com/release-notes/qoder-cli)
- [Agent 分发与 hooks 设计](agent-distribution-and-hooks.md) §6
- [Qoder hook adapter 实施计划](../superpowers/plans/2026-10-31-qoder-hook-adapter-implementation-plan.md)
