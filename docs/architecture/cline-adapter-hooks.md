# Cline Hook Adapter 契约

- 状态：契约基线，Task 1 冻结
- 日期：2026-10-31
- 范围：Axivow Endpoint Agent 的 `cline` adapter 接入 Cline（VS Code 系扩展）文件式 hooks 的版本门槛、事件目录、stdin 字段、输出契约、fail-open 语义、安装路径、表面推断与信任边界。
- 上游事实来源：`cline/cline` 源码 commit `a6507a62`（2026-10-30，v4.1.26 线）：`apps/vscode/proto/cline/hooks.proto`、`apps/vscode/src/core/hooks/hook-factory.ts`、`apps/vscode/src/sdk/hooks-adapter.ts`、`apps/vscode/src/core/hooks/HookProcess.ts`、`apps/vscode/src/core/hooks/disk.ts`、`sdk/packages/shared/src/storage/paths.ts`、`apps/vscode/src/shared/storage/state-keys.ts`；以及 Marketplace / npm / JetBrains / Desktop 发行元数据。
- 测试夹具：`agent/internal/adapter/cline/testdata/hooks/`（字段表与 golden 输出见同目录 `README.md`）。

本文档是后续 Cline hook 实现（解析、normalize、决策输出、安装、能力上报、端到端验收）的共同契约。实现与本文档不一致时，先修改本文档并说明理由，不在代码中静默偏离。

## 1. 版本门槛与运行表面

| 项 | 结论 | 依据 |
| --- | --- | --- |
| hooks 首次引入 | `3.36.0`（2025-11）；低于此版本没有 hooks | CHANGELOG / v3.36 公告 |
| SDK 运行时桥接 | `4.0.0` 起 hooks 桥接进 SDK 生命周期，4.1.x 多次修复 | CHANGELOG |
| 验收基线 | `4.1.26`：6 个事件实际接线，本契约逐字段对照该版本源码 | 源码 `a6507a62` |
| 最低支持版本（仅 VS Code 系扩展） | `minHooksVersion = "3.36.0"`；扩展版本 `< 3.36.0` 报 `unsupported`，不安装 | 本文档 |
| 扩展 | VS Code 系扩展，Marketplace `saoudrizwan.claude-dev`；Cursor / Windsurf / VSCodium / Insiders 同 ID | Marketplace |
| JetBrains | 插件 `2.0.9`，插件 ID `28247`，xmlId `bot.cline` | JetBrains Marketplace |
| CLI | npm `cline` `3.0.74`（`npm i -g cline`） | npm |
| Desktop | 约 `0.0.49`（macOS `bot.cline.app`） | 发行元数据 |
| 运行表面 | 首批只接 VS Code 系扩展（PascalCase 扩展契约）；CLI/SDK 文件 hook 只做解析兼容；JetBrains / Desktop 待实机确认 | 源码 + 本文档 |

**版本门槛的作用域**：`minHooksVersion = "3.36.0"` 只约束 **VS Code 系扩展**的版本线（4.x）。CLI / SDK 使用独立编号（CLI 当前 `3.0.74`），不参与该门槛，也不受“低于 3.36.0 不安装”约束：Axivow 对 CLI/SDK 只做解析兼容、不安装。实现必须先判定表面，再分别应用规则；不得用 payload 的 `clineVersion` 直接套用扩展门槛，把 SDK/CLI 事件（如 `sdk_tool_call.json` 的 `3.0.74`）判为 `unsupported` 并跳过解析。

能力上报规则：

- 版本 `< 3.36.0` 或无法探测（仅限 VS Code 系扩展表面）：`hook:runtime`、`hook:install` 均为 `unsupported` / `unknown`，不写脚本。
- `3.36.0 ≤ 版本 < 4.1.26`：允许安装，但只有 `4.1.26` 的逐事件接线经过源码核对；其他版本的事件集合与触发点标 `unknown`，不宣称可阻断（待实机确认）。
- 版本 `≥ 4.1.26`：按第 3 节逐事件能力表上报；收到首个 hook 事件前 `hook:runtime` 保持 `unknown` / `pending_review`。
- SDK/CLI 事件（表面 `cli`）：只解析兼容，不安装，不参与扩展版本门槛；即使 `clineVersion < 3.36.0` 也照常解析并标 `cli` 表面。
- 表面无法区分扩展 / CLI / JetBrains / Desktop 时按 payload 推断（见第 8 节）；仍不能确定时返回 `unknown`，不以 CLI 能力代表其他表面。

## 2. 两套契约的区分

Cline 存在两类可执行 hook 接入点。二者都通过 stdin JSON / stdout JSON 通信，区别在事件命名、payload 子对象和可用的输出能力。

| 维度 | 扩展文件式 hook（Axivow 安装） | SDK/CLI 文件式 hook（仅解析兼容，不安装） | SDK 进程内插件 `AgentPlugin.hooks`（范围外） |
| --- | --- | --- | --- |
| 载体 | 目录 + 文件名 `<HookName>` 的可执行脚本 | 同类脚本，由 CLI/SDK 派发 | JS 对象，SDK 进程内订阅 |
| 适用 | VS Code / Cursor / Windsurf / VSCodium / Insiders | CLI `cline`、SDK | SDK / CLI / Kanban |
| 事件名 | PascalCase：`TaskStart`、`PreToolUse` 等 | snake_case：`agent_start`、`tool_call`、`tool_result` 等 | — |
| 事件 payload | 公共字段 + 事件子对象（`preToolUse`、`postToolUse` 等） | 公共字段 + `tool_call{id,name,input}` 等专用对象 | — |
| 输出 | `cancel`、`contextModification`、`errorMessage` | 同左，另支持 `review`、`context`、`overrideInput`（仅订阅层） | `skip`、`overrideInput`、`policy.autoApprove` |
| 改写入参 | 否 | 文件 hook 仍否；`overrideInput` 只在订阅层 | 是 |
| 超时 | 30s（硬编码） | 工具 hook 120s | 3s |
| Axivow 处理 | 安装 + 解析 + 决策 + 上报 | 只解析兼容，事件名映射仅用于展示与策略匹配 | 不接入 |

关键结论：

- **文件式 hook 不能改写入参。** 输出 schema 只有 `cancel`、`contextModification`、`errorMessage`；`overrideInput` 只存在于 SDK 进程内插件。
- **Axivow 只安装扩展契约脚本。** SDK/CLI 事件名（snake_case）作为解析兼容保留，不写脚本。
- **映射只影响展示。** normalize 把 SDK 事件名映射到扩展事件名（`tool_call`→`PreToolUse`、`agent_start`→`TaskStart`、`tool_result`→`PostToolUse`、`prompt_submit`→`UserPromptSubmit`、`agent_end`→`TaskComplete`、`agent_abort`→`TaskCancel`），不改变 payload，也不改变实际可用的输出能力。

## 3. 事件目录

文件式 hook 声明 9 个事件；`4.1.26` 实际接线 6 个。事件名以 payload 的 `hookName` 为准，注册载体是文件名（第 7 节），没有 matcher。

### 3.1 已接线事件（6 个，Axivow 注册）

| 事件 | 触发点 | Axivow 控制点 | 可阻断 | 输出是否生效 | 说明 |
| --- | --- | --- | --- | --- | --- |
| `TaskStart` | `beforeRun` 第一步 | 同步 | 是 | `cancel:true` 阻止任务开始 | run 边界 |
| `UserPromptSubmit` | `beforeRun` 第二步 | 同步 | 是 | `cancel:true` 阻止本次运行 | 用户输入 |
| `PreToolUse` | `beforeTool` | 同步 | 是 | `cancel:true` 拒绝该工具调用 | 工具调用前 |
| `PostToolUse` | `afterTool` | Observe | 否 | `cancel:true` 终止整轮（事后止损，副作用已发生） | 只观察；不用于 DLP 改写 |
| `TaskComplete` | `afterRun` completed | Observe | 否 | 输出被忽略（fire-and-forget） | 只在模型成功收尾时触发 |
| `TaskCancel` | `afterRun` aborted | Observe | 否 | 输出被忽略 | 用户/系统中止 |

Axivow 只把 `PreToolUse`、`UserPromptSubmit`、`TaskStart` 当作可阻断控制点。`PostToolUse` 的 `cancel` 只能终止整轮，不能撤销已发生副作用；`TaskComplete`、`TaskCancel` 的输出完全被忽略。

### 3.2 声明但未接线（3 个，不注册）

| 事件 | 处理 |
| --- | --- |
| `TaskResume` | 只有类型 / proto / 模板：不注册；能力表标 `unknown`，reason“4.1.26 未接线” |
| `Notification` | 同上：不注册，标 `unknown` |
| `PreCompact` | 同上：不注册，标 `unknown` |

### 3.3 SDK 层专有

`TaskError`、`SessionShutdown` 只存在于 SDK 层，不属于文件式 hook 事件集，不注册、不提供夹具。

### 3.4 缺失能力

源码层面不存在以下能力，实现不得假设它们存在：

- 无 matcher：每次工具调用固定 spawn 两次（`PreToolUse` + `PostToolUse`）。
- 无 tool call id：`PreToolUse` / `PostToolUse` 无法按 ID 精确配对。
- 无 session start / end 事件：会话以 `taskId` 为原生 ID，`TaskStart` 作为 run 边界。
- 无“用户批准”事件。
- 不能改写入参。

## 4. stdin 字段

Cline 向 hook 进程 stdin 写一个 UTF-8 JSON 对象。公共字段来自 `hooks.proto`，事件字段来自 `hooks-adapter.ts`。Cline 未使用 protobuf `required`；解析端把所有字段按“可缺失”处理，缺失时写空值，并只在 `hookName` 缺失时记录覆盖缺口。

### 4.1 公共字段

| 字段 | 类型 | 必填 | 进入 `RuntimeEvent.Fields` | 进入 `KnownFieldNamesFor("cline")` | 处理 |
| --- | --- | --- | --- | --- | --- |
| `clineVersion` | string | 必填 | 是 | 是 | 映射 `cline_version`，同时写入 `EventRecord.ProductVersion` |
| `hookName` | string | 必填 | 否 | 否 | 映射 `NativeEventName`；缺失时写占位符并记录 `AxivowCoverageGap`，不猜测 |
| `timestamp` | string | 必填 | 是 | 是 | 映射 `event_timestamp`，保留原始字符串；VS Code 为 epoch 毫秒字符串，SDK 为 ISO 8601 |
| `taskId` | string | 必填 | 否 | 否 | 映射 `NativeSessionID`（`conversationId ?? runId ?? agentId`） |
| `workspaceRoots` | string[] | 必填 | 是 | 是 | 映射 `workspace_roots`；可能为空数组，缺失时按空处理 |
| `userId` | string | 必填 | 否 | 否 | Cline 安装级 ID，**不是**租户 / 用户身份，不作为身份上报依据 |
| `model` | object | 必填 | 是 | 是 | `{provider, slug}`；空值填 `"unknown"`，分别映射 `model_provider`、`model_slug` |

### 4.2 事件附加字段

事件字段位于以事件名 lowerCamelCase 命名的子对象内（`preToolUse`、`postToolUse`、`userPromptSubmit`、`taskStart`、`taskComplete`、`taskCancel`）。

| 事件 | 字段 | 类型 | 必填 | 进入 `Fields` | 进入 `KnownFieldNamesFor` | 处理 |
| --- | --- | --- | --- | --- | --- | --- |
| `PreToolUse` | `preToolUse.toolName` | string | 必填 | 是 | 是 | 映射 `tool_name` |
| `PreToolUse` | `preToolUse.parameters` | map\<string,string\> | 必填 | 是 | 是 | 映射 `tool_input`，原样保留为 map；非字符串值已被 Cline `JSON.stringify` 压成字符串 |
| `PostToolUse` | `postToolUse.toolName` | string | 必填 | 是 | 是 | 映射 `tool_name` |
| `PostToolUse` | `postToolUse.parameters` | map\<string,string\> | 必填 | 是 | 是 | 映射 `tool_input` |
| `PostToolUse` | `postToolUse.result` | string | 必填 | 是 | 是 | 映射 `tool_response`；仅观察，不改写 |
| `PostToolUse` | `postToolUse.success` | bool | 必填 | 是 | 是 | 映射 `success` |
| `PostToolUse` | `postToolUse.executionTimeMs` | int64 | 必填 | 是 | 是 | 映射 `execution_time_ms` |
| `UserPromptSubmit` | `userPromptSubmit.prompt` | string | 必填 | 是 | 是 | 最近一条非 system 注入的 user 文本，映射 `prompt` |
| `UserPromptSubmit` | `userPromptSubmit.attachments` | string[] | 可选 | 否 | 否 | 当前恒为 `[]`；不作为证据，不进入字段表 |
| `TaskStart` | `taskStart.taskMetadata` | map\<string,string\> | 必填 | 见下 | 见下 | 键为 `taskId`、`ulid`、`initialTask` |
| `TaskStart` | `taskMetadata.taskId` | string | 必填 | 否 | 否 | 与顶层 `taskId` 冗余，不单独进字段表 |
| `TaskStart` | `taskMetadata.ulid` | string | 可选 | 是 | 是 | 映射 `task_ulid`；SDK 桥接后**可能为空**，不得当作稳定 ID |
| `TaskStart` | `taskMetadata.initialTask` | string | 可选 | 是 | 是 | 映射 `initial_task`；SDK 桥接后可能为空 |
| `TaskComplete` | `taskComplete.taskMetadata` | map\<string,string\> | 必填 | 见下 | 见下 | 键为 `taskId`、`ulid`、`result` |
| `TaskComplete` | `taskMetadata.taskId` | string | 必填 | 否 | 否 | 与顶层冗余 |
| `TaskComplete` | `taskMetadata.ulid` | string | 可选 | 是 | 是 | 映射 `task_ulid`；可能为空 |
| `TaskComplete` | `taskMetadata.result` | string | 可选 | 是 | 是 | 映射 `task_result` |
| `TaskCancel` | `taskCancel.taskMetadata` | map\<string,string\> | 必填 | 见下 | 见下 | 键为 `taskId`、`ulid`、`completionStatus` |
| `TaskCancel` | `taskMetadata.taskId` | string | 必填 | 否 | 否 | 与顶层冗余 |
| `TaskCancel` | `taskMetadata.ulid` | string | 可选 | 是 | 是 | 映射 `task_ulid`；可能为空 |
| `TaskCancel` | `taskMetadata.completionStatus` | string | 可选 | 是 | 是 | 映射 `completion_status`；具体取值待实机确认 |

### 4.3 `KnownFieldNamesFor("cline")`

实现必须返回且仅返回 normalize 实际会产生的字段，避免出现永远 `not_observed` 的伪覆盖项：

```text
prompt, tool_name, tool_input, tool_response, success, execution_time_ms,
workspace_roots, cline_version, model_provider, model_slug, task_ulid,
initial_task, completion_status, task_result, event_timestamp
```

`hookName`、`taskId` 映射到原生事件名 / 会话 ID；`userId` 不进入字段表、不作为身份；`attachments` 当前恒空，不进入字段表。未知顶层字段不静默丢弃：原始 JSON 进入 `RuntimeEvent.Raw`（脱敏后），解析端对未知顶层字段保留原值（`HookEvent.Extra`）。

### 4.4 SDK/CLI 契约字段（仅解析兼容）

- 事件名：`agent_start`、`agent_resume`、`agent_abort`、`agent_end`、`agent_error`、`tool_call`、`tool_result`、`prompt_submit`、`PreCompact`、`session_shutdown`。
- 工具调用载荷：`tool_call{id, name, input}`；`id` 在 SDK 契约中存在，但文件式扩展契约没有等价字段，normalize 不把它当作跨事件稳定关联。
- 输出额外支持 `review`、`context`、`overrideInput`，仅存在于 SDK 订阅层，Axivow 不使用。

## 5. 输出契约

hook 进程向 stdout 写一个 JSON 对象；Cline 取 stdout 中**最后一个合法 JSON**。stdout 为空表示“无意见 / 放行”。

### 5.1 输出 schema

```json
{
  "cancel": true,
  "contextModification": "<string，可选，≤50,000 字符>",
  "errorMessage": "<string，可选>"
}
```

- `cancel`（bool，可选）：唯一能阻断的字段；只有显式 `true` 生效。
- `contextModification`（string，可选）：上限 50,000 字符，超出截断，注入 `<hook_context>`。
- `errorMessage`（string，可选）：`cancel:true` 时展示给用户。
- 已废弃的 `shouldContinue` 会被判为非法输出；不得输出。
- 文件式 hook 不支持 `overrideInput`。

### 5.2 逐事件 golden

reason / message 文本来自策略，测试应断言结构与取值字段，不绑定固定文案。

| 事件 | 策略结果 | stdout |
| --- | --- | --- |
| `PreToolUse` | allow / 无规则 | 空输出 |
| `PreToolUse` | deny | `{"cancel":true,"errorMessage":"<policy reason>"}` |
| `PreToolUse` | redact | 空输出（运行时已降级为 `would_redact`，Cline 无法改写） |
| `UserPromptSubmit` | deny | `{"cancel":true,"errorMessage":"<policy reason>"}` |
| `UserPromptSubmit` | allow / 无规则 / redact | 空输出 |
| `TaskStart` | deny | `{"cancel":true,"errorMessage":"<policy reason>"}` |
| `TaskStart` | allow / 无规则 / redact | 空输出 |
| `PostToolUse` | 任意 | 空输出 |
| `TaskComplete` | 任意 | 空输出 |
| `TaskCancel` | 任意 | 空输出 |
| SDK/CLI `tool_call` | 任意 | 空输出（不安装、不参与决策） |
| 未知事件 | 任意 | 空输出 |

`errorMessage` 为空时使用兜底文案，不输出空字符串。

### 5.3 不使用的输出能力

- `contextModification`：Axivow 不输出，避免把策略原因注入模型上下文。
- `shouldContinue`：已废弃且判为非法，不输出。
- `overrideInput`：文件式 hook 不支持，不输出。
- `PostToolUse` 的 `cancel`：虽然能事后终止整轮，但不撤销已发生副作用；Axivow 只观察、输出空。
- SDK 订阅层的 `review`、`context`：不使用。

### 5.4 执行状态

Cline 不返回“策略已生效”确认。spool 中 `execution_status` 只能使用 `emitted_deny`、`emitted_redact`、`not_applied`，不得使用 `enforced`；平台层不得把它显示为“已确认阻断”。redact 在 Cline 上无法执行，只能记录 `would_redact` / `not_applied`。

## 6. fail-open 语义与限额

- **fail-open**：非零退出码、stdout 非法 JSON、进程崩溃、超时都不阻断；只有显式 `{"cancel":true}` 阻断。任何“未执行”都不得当作安全通过。
- **超时**：VS Code 文件 hook 30s 硬编码；SDK 工具 hook 120s。
- **输出上限**：stdout + stderr 合计 1 MiB。
- **context 上限**：`contextModification` 50,000 字符（约 50 KB），超出截断。
- **输入上限**：adapter 自身限读 1 MiB；超过时丢弃原载荷、写覆盖缺口、stdout 为空并返回错误，不上报未检查内容。
- **多目录并行合并**：同名 hook 在所有匹配目录中**全部并行执行**，跨目录无顺序保证：
  - `cancel` 取逻辑或（OR）；
  - `contextModification` 以 `\n\n` 拼接；
  - `errorMessage` 以 `\n` 拼接。
- **stdin 环境**：单个 UTF-8 JSON；继承宿主完整环境变量；工作区 hook 的 cwd 为对应 workspace root，全局 hook 的 cwd 为主 workspace root。
- **禁用 / 未执行**：hook 超时、崩溃、输出非法、`hooksEnabled=false`、扩展被禁用都意味着“未执行”，能力表必须是 `unknown` / `unsupported` + 原因，不能当作安全通过。

## 7. 安装目录、文件命名与启用开关

安装前必须确认 Cline 已安装：VS Code 系扩展、npm/全局 CLI、JetBrains 插件或 macOS Desktop 任一存在，或已收到真实 Hook 事件（`~/.axivow/cline-runtime.json`）。全部未发现时安装器不写任何文件，并清理清单中记录的自有脚本；否则 `~/Documents/Cline/Hooks` 会被发现层当成产品证据，在控制台形成“未检测到安装”的产品卡片。

### 7.1 目录

| 目录 | 扫描方 | Axivow |
| --- | --- | --- |
| 全局 `<Documents>/Cline/Hooks/<HookName>` | 扩展 + CLI | 默认安装位置 |
| 项目 `<workspace>/.clinerules/hooks/<HookName>` | 扩展 + CLI | 仅 `install_scope: workspace` 时安装 |
| `~/.cline/hooks/` | 仅 CLI | 不安装（扩展不扫描） |
| `.cline/hooks/` | 仅 CLI | 不安装（扩展不扫描） |

Windows 下 `<Documents>` 若 `~/OneDrive/Documents` 存在且 `~/Documents` 不存在则取前者；无法确定时返回错误，由调用方报 `unknown`。默认只装全局目录，不同时装两处，避免同一事件被触发两次。

### 7.2 文件命名与执行

- 注册方式是“目录 + 文件名 `<HookName>`”，没有 JSON 配置，没有 matcher。
- Unix：文件名无扩展名，需可执行位与 shebang（`#!/bin/sh`），权限 `0755`。
- Windows：仅 `<HookName>.ps1`，经 `powershell -NoProfile -NonInteractive -ExecutionPolicy Bypass -File <path>` 执行。

### 7.3 启用开关

- `~/.cline/data/globalState.json` 的 `hooksEnabled`，缺省 `true`。
- Unix 另可用执行位逐文件禁用；Windows 逐文件 toggle 未实现。
- Axivow 默认不修改用户 `hooksEnabled`（`manage_hooks_enabled: false`）；显式开启时原子读改写，保留未知键并记录原值，卸载时恢复。

### 7.4 所有权

- Axivow 脚本第 2 行固定为 `# axivow-managed-hook: cline/v1`。
- 卸载与完整性校验只认“标记 + 文件哈希”都匹配的文件；不覆盖同名非 Axivow 文件，不删除用户文件，不修改 `.clinerules` 其他内容。
- 写入使用临时文件 + rename，Unix 保留 `0755`。

## 8. 表面推断与供应链风险

### 8.1 表面推断

表面由 payload 契约推断，不做进程嗅探：

| payload 特征 | 推断表面 |
| --- | --- |
| `hookName` 为 PascalCase 扩展事件（`TaskStart`、`UserPromptSubmit`、`PreToolUse`、`PostToolUse`、`TaskComplete`、`TaskCancel`） | `vs-code` |
| `hookName` 为 snake_case SDK 事件（`tool_call`、`agent_start` 等） | `cli` |
| 其他 / 无法识别 | `unknown` |

`DetectSurfaceFor("cline")` 本身返回 `unknown`，由 normalize 依据 payload 覆盖。Remote-SSH / Dev Containers / WSL 下表面对本地 Agent 的可观察性待实机确认，未确认前标 `unknown`。JetBrains / Desktop 是否执行文件 hook 未确认，标 `unknown`。

### 8.2 供应链风险

- `.clinerules/hooks/` 是仓库内可提交目录，Cline 自动发现并执行脚本，继承用户完整权限、无沙箱。发现阶段把它作为可执行资产标记（只读、不执行），供 AI BOM / 审计使用。
- 不读取 `secrets.json`、`providers.json`、remote-config 中的密钥；只记录存在性与路径。
- 脚本本身不含任何密钥、后端地址或策略文本，只调用 `axivow-agent hook`。

## 9. 已核实事实与仍需实机确认

已核实（源码 `a6507a62`，2026-10-30）：

1. 文件式 hook 声明 9 个事件，`4.1.26` 实际接线 6 个；`TaskResume`、`Notification`、`PreCompact` 只有类型 / proto / 模板。
2. `TaskStart`、`UserPromptSubmit`、`PreToolUse` 的 `cancel:true` 分别阻止任务开始、本次运行、该工具调用。
3. `PostToolUse` 的 `cancel:true` 终止整轮但是事后止损；`TaskComplete`、`TaskCancel` 输出被忽略。
4. 公共 stdin 字段为 `clineVersion`、`hookName`、`timestamp`、`taskId`、`workspaceRoots`、`userId`、`model{provider,slug}`。
5. 事件字段位于 lowerCamelCase 子对象内；`parameters` 为 `map<string,string>`，非字符串值被 `JSON.stringify` 压成字符串。
6. 输出 schema 为 `cancel` / `contextModification` / `errorMessage`；`shouldContinue` 判为非法；文件式 hook 无 `overrideInput`。
7. fail-open；VS Code 文件 hook 超时 30s、SDK 工具 hook 120s；stdout+stderr 1 MiB；context 50,000 字符截断。
8. 多目录同名 hook 全部并行执行，`cancel` OR、`contextModification` 以 `\n\n` 拼接、`errorMessage` 以 `\n` 拼接、无跨目录顺序。
9. 目录与命名：全局 `<Documents>/Cline/Hooks/`、项目 `<workspace>/.clinerules/hooks/`、CLI 另有 `~/.cline/hooks/` 与 `.cline/hooks/`；Unix 无扩展名 + 可执行位 + shebang；Windows 仅 `<HookName>.ps1` 经 PowerShell 执行。
10. `~/.cline/data/globalState.json` 的 `hooksEnabled` 缺省 `true`。
11. 无 matcher、无 tool call id、无 session start / end 事件、无“用户批准”事件、不能改写入参。
12. `.clinerules/hooks/` 可提交且自动执行，继承用户完整权限、无沙箱。

仍需实机确认：

1. `userId` 是否在所有表面、所有事件中始终存在；契约按必填写入，解析端容忍缺失。
2. JetBrains 插件与 Desktop 是否执行文件式 hook，以及它们扫描哪些目录。
3. CLI `yolo` 模式是否关闭运行期 hook 派发；文件式 hook 是否一并关闭。
4. `taskMetadata.ulid`、`taskMetadata.initialTask`、`userPromptSubmit.attachments` 在 SDK 桥接后是否为空；实现不得把 `ulid` 当作稳定 ID。
5. `taskCancel.taskMetadata.completionStatus` 的实际取值集合。
6. `PostToolUse` 的 `cancel:true` 在 `4.1.26` 之外的小版本是否同样终止整轮。
7. Remote-SSH / Dev Containers / WSL 下表面对本地 Agent 的可观察性。
8. `TaskComplete` 在异常收尾路径是否触发；契约按“只在模型成功收尾时触发”处理。

## 10. 夹具约定

`agent/internal/adapter/cline/testdata/hooks/` 下：

- 6 个已接线扩展事件各一个 JSON 文件，文件名使用 snake_case：`task_start.json`、`user_prompt_submit.json`、`pre_tool_use.json`、`post_tool_use.json`、`task_complete.json`、`task_cancel.json`。
- `task_start`、`user_prompt_submit`、`pre_tool_use`、`post_tool_use` 属于同一条 run，共享 `taskId` / `ulid`；`task_complete` 与 `task_cancel` 是这条 run 的**互斥终态**（`afterRun` completed vs aborted），测试必须二选一载入，**不得把两者同时回放**，否则会构造出不可能的事件序列。
- `sdk_tool_call.json` 是 SDK 契约兼容样例（`hookName: "tool_call"` + `tool_call{id,name,input}`），不安装、不参与决策。
- 夹具是合成数据，字段名保持官方原文，值为可读的虚构内容，不含真实凭据、真实路径或真实会话。
- 字段必填 / 可选表与逐夹具 golden 输出见同目录 `README.md`。

## 11. 参考

- [Agent 分发与 hooks 设计](agent-distribution-and-hooks.md) §6
- Cline 源码 commit `a6507a62`：`apps/vscode/proto/cline/hooks.proto`、`apps/vscode/src/core/hooks/hook-factory.ts`、`apps/vscode/src/sdk/hooks-adapter.ts`、`apps/vscode/src/core/hooks/HookProcess.ts`、`apps/vscode/src/core/hooks/disk.ts`、`sdk/packages/shared/src/storage/paths.ts`、`apps/vscode/src/shared/storage/state-keys.ts`
- [Cline hook adapter 实施计划](../superpowers/plans/2026-10-31-cline-hook-adapter-implementation-plan.md)

## 12. 验收记录（2026-11-01）

### 12.1 验收环境与自动化覆盖

- 测试机：macOS 27.2 arm64（Parallels VM，`10.211.55.9`），Go 1.26.10，`GOTOOLCHAIN=local`、`GOPROXY=off`。
- 该 VM **没有** VS Code、Cline 扩展、`code` CLI 和 `~/Documents/Cline/Hooks`；按任务约束未安装 VS Code/Cline。因此第 12.3 节的真实 4.1.26 实机步骤**本次未执行**，本节只登记自动化已验证的部分。
- 自动化入口：`test/integration/cline_hook_test.go`。测试黑盒驱动构建出的 `axivow-agent` 二进制，覆盖 CLI 装配 + 真实 adapter 链路（脚本安装 → hook 子命令 → `cline.HandleHook` → 解析 → normalize → DLP → `runtime.SynchronousDecision` → spool → stdout）；未 mock 这些函数。所有用例使用 `t.TempDir()` 临时 home 与显式路径，不读取开发者真实 home。
- 已执行命令（均在上述 VM 内）：
  - `go test ./test/integration/ -run Cline -v`
  - `go test ./agent/... ./test/integration/ && go vet ./agent/... && go build ./agent/cmd/axivow-agent`

| 自动化场景 | 已验证断言 | 结果 |
| --- | --- | --- |
| 夹具 → hook → spool（`pre_tool_use.json`，注入合成密钥 `sk-…`） | stdout 为 `{"cancel":true,"errorMessage":"<非空>"}` 且只含契约字段；spool `agent_product="cline"`、`native_event_name="PreToolUse"`、`session_id=taskId`、`session_id_source="native"`、`product_version="4.1.26"`、`surface="vs-code"`；`tool_input.command` 与 `native_payload` 均为 `[已脱敏:secret.api_key]`，整个 spool 文件不含密钥原文；`_axivow_dlp.applied=false` 且含 `secret.api_key`；覆盖声明 `tool_input=observed`、`prompt=not_observed`；决定记录 `execution_status="emitted_deny"`、`target_event_id` 关联观察事件 | 通过 |
| 安装往返（全局目录） | `install --agent cline` 生成 6 个脚本；第 2 行精确为 `# axivow-managed-hook: cline/v1`；Unix 权限 `0755`；脚本命令为 `hook --config … --agent cline --event <HookName>`；manifest `schema=axivow.cline.integration/v1`、`client=vscode-extension`、6 条目 sha256 与文件一致、`mode=0755`；执行真实安装的 `PreToolUse` 脚本可得到 cancel 决策并写入 spool；`uninstall` 删除全部自有脚本与 manifest，用户自建同名目录内文件保留 | 通过 |
| 同名用户 hook 冲突 | 预置非自有 `PreToolUse` 时安装失败并说明“冲突”，用户文件内容不变，不产生其他脚本，不写 manifest | 通过 |
| `hooksEnabled` 开关 | 默认 `manage_hooks_enabled=false` 时安装/卸载都不改写 `~/.cline/data/globalState.json`；显式 `true` 时安装置为 `true`、卸载恢复原 `false`，且未知键保留 | 通过 |
| 完整性校验 | 安装后篡改脚本，`uninstall` 报告冲突、保留被篡改文件与 manifest，不删除用户内容 | 通过 |
| helper 路径与本地回退 | helper 可达时决策与本地回退完全相同，且不记录 `AxivowHelperUnavailable`；helper 地址不可达时回退本地决策，并记录一条 `AxivowHelperUnavailable` | 通过 |
| 安装脚本执行 | Cline 实际调用的入口（安装出的脚本）以 stdin 夹具执行后，stdout 决策与 spool 记录与直接 `hook` 命令一致 | 通过 |

### 12.2 能力上报状态

自动化测试通过**不改变**能力上报：

- `vsCodeSurfaceVerified` 仍为 `false`；真实 Cline 4.1.26 端点完成第 12.3 节验收前，`hook:runtime`、`hook:surface:vs-code` 保持 `unknown`。
- `hook:redact` 与 `kill:session` 保持 `unsupported`；Cline 文件式 hook 不能改写入参，redact 只能记录 `would_redact` / `not_applied`。
- 安装成功不等于事件已生效：首个真实 Hook 事件到达前不宣称 `supported`。

### 12.3 仍需人工在真实 4.1.26 端点完成的验收

必须在装有 VS Code + Cline 4.1.26 的端点上逐项执行并记录证据（截图、spool 片段、Trace/事件视图）：

1. [ ] **安装 6 个脚本**：在 `<Documents>/Cline/Hooks/` 看到 `TaskStart`、`UserPromptSubmit`、`PreToolUse`、`PostToolUse`、`TaskComplete`、`TaskCancel`，第 2 行为所有权 marker，Unix 权限 `0755`；manifest 记录 6 条哈希。
2. [ ] **运行一次真实任务并观察事件**：`TaskStart`、`UserPromptSubmit`、`PreToolUse`、`PostToolUse`、`TaskComplete`（或 `TaskCancel`，二者互斥）到达 Backend；Trace/会话按同一 `taskId` 归组；`product_version` 为实际扩展版本。
3. [ ] **`PreToolUse` deny**：配置 deny 规则后触发工具调用，确认该工具调用被取消、模型收到 `errorMessage`，spool 记录 `execution_status=emitted_deny`。
4. [ ] **`UserPromptSubmit` deny**：确认本次运行被取消。
5. [ ] **`TaskStart` deny**：确认任务未开始。
6. [ ] **redact 降级**：配置 redact 规则，确认 payload 未被改写，事件以 `would_redact` / `not_applied` 记录，不出现“已脱敏执行”的表述。
7. [ ] **`hooksEnabled=false`**：关闭开关后运行任务，确认零事件；能力为 `unknown` 且带原因，UI 不显示“已保护”。
8. [ ] **同名用户 hook 冲突**：在真实目录预置用户 hook 后安装，确认不覆盖、安装失败并给出原因（adapter 行为已自动化验证，仍需确认真实端点上的安装/UI 呈现）。
9. [ ] **升级**：Agent 升级改变二进制/配置路径后再次安装，确认脚本原地替换、manifest 更新，旧脚本不残留，升级后 Hook 仍可执行。
10. [ ] **卸载**：确认 6 个自有脚本与 manifest 被移除、用户文件保留；仅当 Axivow 改过 `hooksEnabled` 时恢复原值，其他 Cline 配置不变。
11. [ ] **Windows（可选）**：确认 `.ps1` 生成、PowerShell 执行、路径含空格/中文，以及企业 `ExecutionPolicy` 限制下的失败表现（应 fail-open 并明确上报未执行）。
12. [ ] **失败路径**：删除/篡改 hook 脚本后确认 integrity 不一致被报告；hook 超过 30s 记录 `not_applied`；扩展被禁用时零事件且能力为 `unknown`，不得当作安全通过。

完成第 12.3 节全部条目后，方可把 `vsCodeSurfaceVerified` 改为 `true` 并相应更新能力表。
