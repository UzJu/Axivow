# OpenClaw Adapter Hooks 契约

本文冻结 Axivow OpenClaw adapter 的 hook 事件目录、桥接信封、决策输出、失败语义、权限门控与安装机制。它是 `agent/internal/adapter/openclaw`、桥接插件和 Backend 事件映射的共同依据。

- 基线版本：OpenClaw **2026.10.9**（commit `8b18b55`），macOS 27.2 arm64，Node 26.13.0。
- 验证方式：在测试虚拟机安装 OpenClaw、加载桥接插件、用本地 mock OpenAI provider 触发真实 agent turn；文中【实机】为实际抓取，【官方】为官方文档，【未验证】为尚未实机确认。
- 同一份事实以 `openclaw config schema`（2026.10.9，2.5 MB）为准；OpenClaw 采用 CalVer，升级后必须重跑本契约的兼容检查。

## 1. 版本门槛与兼容策略

| 项 | 结论 |
| --- | --- |
| 支持基线 | 完整验证基线 `2026.10.9`；本契约的字段抓取与事件目录以该版本为准 |
| 最低支持 | `2026.4.15`（旧版兼容基线；低于此版本能力按 `unsupported` 上报，不声明已接入）；`2026.4.16`–`2026.10.8` 未逐一验证，能力保持 `unknown`，见 §17 |
| 高于基线的版本 | 允许安装，能力标 `untested_version` / `unknown`，直到跑完兼容检查 |
| 兼容检查 | 每次 OpenClaw 新稳定版与最新 beta：加载插件 → 抓取 P0 事件 → 验证两个阻断点 → 校验配置补丁 |
| 不写死上限 | 代码中不设置最高版本；差异通过 capability 探测与字段覆盖表达 |

## 2. 扩展形态与进程边界

OpenClaw 只有两套 hook 系统：

| 层 | 载体 | 能否阻断 | Axivow 是否使用 |
| --- | --- | --- | --- |
| 内部目录 hooks | `HOOK.md` + JS/TS handler，进程内 | 否 | 不使用 |
| typed plugin hooks | 原生插件 + `api.on`，进程内 | 是 | **唯一路径** |
| Gateway WS / HTTP hooks | 进程外 | 否（触发/观察） | 仅作降级观察，不在本契约 P0 |

插件通过 `definePluginEntry({ id, name, register })` 注册，`register(api)` 内调用 `api.on(name, handler, { priority, timeoutMs })`。插件运行在 Gateway 进程内、非沙箱，拥有 Gateway 的文件/网络/环境权限；Axivow 插件必须保持薄桥接。

【实机】插件通过 `plugins.load.paths` 加载，`plugins.entries.axivow-security.enabled=true`，`entries.<id>.hooks.allowConversationAccess=true` 后可收到会话类事件。插件注册成功后，Gateway 启动日志显示 `http server listening (2 plugins: ...)`。

## 3. P0 事件目录

事件名保持 OpenClaw 原生名称；Axivow `RuntimeEvent.NativeEventName` 原样记录，不做 `classify` 重命名。

| 事件 | 方向 | 能力 | 验证状态 | 载荷来源 |
| --- | --- | --- | --- | --- |
| `session_start` | observe | 观察 | 【实机】 | plugin event/ctx |
| `session_end` | observe | 观察 | 【实机】 | plugin event/ctx |
| `before_agent_run` | sync gate | observe + block | 【实机】 | plugin event/ctx |
| `llm_input` | observe | 观察 | 【实机】 | plugin event |
| `llm_output` | observe | 观察 | 【实机】 | plugin event |
| `before_tool_call` | sync gate | observe + block + rewrite | 【实机】 | plugin event/ctx |
| `after_tool_call` | observe | 观察 | 【实机】 | plugin event/ctx |
| `agent_end` | observe | 观察 | 【实机】 | plugin event/ctx |
| `session_start` 以外的会话事件 | observe | 观察 | 见各条 | — |
| `message_received` | observe | 观察 | 【官方】字段；【未验证】实机 | 内部 hooks 文档 / typed reference |
| `message_sent` | observe | 观察 | 【官方】字段；【未验证】实机 | 内部 hooks 文档 / typed reference |
| `before_compaction` | observe | 观察 | 【官方】字段；【未验证】实机 | typed reference |
| `after_compaction` | observe | 观察 | 【官方】字段；【未验证】实机 | typed reference |
| `subagent_spawned` | observe | 观察 | 【官方】字段；【未验证】实机 | typed reference |
| `subagent_ended` | observe | 观察 | 【实机（会话删除时触发）】 | plugin event/ctx |

**不在 P0：** `before_prompt_build`、`agent_turn_prepare`（需要 prompt injection 权限，且 Axivow 不修改系统提示）、`before_channel_ingress`（需要 `channel-ingress-transform-v1`）、`message_sending` / `reply_payload_sending`（返回 schema 尚未实机确认）、`tool_result_persist` / `before_message_write`（同步持久化改写语义未确认）。

## 4. 实机载荷字段（2026.10.9）

以下字段为实际抓取；未列出的字段可能随版本增加，adapter 必须保留未知字段。

### 4.1 `session_start`

```json
{
  "event": { "sessionId": "460f1daa-...", "sessionKey": "agent:main:spike" },
  "ctx": { "sessionId": "460f1daa-...", "sessionKey": "agent:main:spike", "agentId": "main" }
}
```

### 4.2 `session_end`

```json
{
  "event": {
    "sessionId": "460f1daa-...",
    "sessionKey": "agent:main:spike-block-2",
    "messageCount": 0,
    "reason": "deleted",
    "sessionFile": "/Users/kye/.openclaw/agents/main/sessions/....zst",
    "transcriptArchived": true
  },
  "ctx": {
    "sessionId": "460f1daa-...",
    "sessionKey": "agent:main:spike-block-2",
    "agentId": "main",
    "endedTranscript": { "available": true }
  }
}
```

`sessionFile` 只记录路径，不读取、不上传文件内容；`endedTranscript` 只记录可用性。

### 4.3 `before_agent_run`

```json
{
  "event": { "prompt": "...", "systemPrompt": "...", "messages": [], "senderIsOwner": true },
  "ctx": {
    "runId": "28239e06-...",
    "trace": { "...": "opaque" },
    "agentId": "main",
    "sessionKey": "agent:main:spike",
    "sessionId": "460f1daa-...",
    "sandboxed": false,
    "workspaceDir": "/Users/kye/.openclaw/workspace",
    "trigger": "user",
    "activeProjectKeys": [],
    "modelProviderId": "mock",
    "modelId": "mock-tool"
  }
}
```

返回 `{ "outcome": "block", "reason": "..." }` 时，【实机】agent 退出码 1，消息被拒（`Your message could not be sent: blocked by axivow-security`），且不会产生 `llm_input`。

### 4.4 `llm_input`

```json
{
  "event": {
    "runId": "...",
    "sessionId": "...",
    "provider": "mock",
    "model": "mock-tool",
    "systemPrompt": "...",
    "prompt": "...",
    "historyMessages": [],
    "imagesCount": 0,
    "tools": []
  },
  "ctx": { "runId": "...", "agentId": "main", "sessionKey": "...", "sessionId": "...", "sandboxed": false, "workspaceDir": "...", "trigger": "user" }
}
```

实机 payload 可达数百 KB（system prompt + tools + history）。适配器必须限长、截断并记录 coverage。

### 4.5 `llm_output`

```json
{
  "event": {
    "runId": "...",
    "sessionId": "...",
    "provider": "mock",
    "model": "mock-tool",
    "contextTokenBudget": 24000,
    "contextWindowSource": "...",
    "resolvedRef": "...",
    "harnessId": "...",
    "assistantTexts": ["mock-done"],
    "lastAssistant": "mock-done",
    "usage": { "cacheRead": 0, "cacheWrite": 0, "cost": { "total": 0 } }
  }
}
```

`usage` 的 token 字段在不同 provider 下可能不同；adapter 按存在字段映射，缺失标 `not_observed`。

字段形态随网关版本变化：较早版本把 `lastAssistant` 作为纯文本字符串；2026.12.3
发送 OpenAI 风格消息对象，正文在 `content` 分片的 `text` 中（`thinking` /
`tool_use` 分片不属于助手正文），且 `assistantTexts` 可能为空数组。适配器先按
消息对象提取可见文本分片，再回退到字符串形态与 `assistantTexts`，把结果写入
规范化字段 `output`；否则会话页只能看到用户输入，助手正文显示“未采集”。

### 4.6 `before_tool_call`

```json
{
  "event": {
    "toolName": "read",
    "params": { "path": "/tmp/axivow-spike.txt" },
    "runId": "...",
    "toolCallId": "call_spike_1"
  },
  "ctx": {
    "toolName": "read",
    "agentId": "main",
    "sessionKey": "agent:main:spike",
    "sessionId": "...",
    "runId": "...",
    "abortSignal": "opaque",
    "trace": { "...": "opaque" },
    "toolCallId": "call_spike_1",
    "requester": { "channel": "...", "accountId": "...", "senderId": "...", "senderIsOwner": true }
  }
}
```

返回值：

| 返回 | 效果 |
| --- | --- |
| `undefined` / 空对象 | 放行 |
| `{ "block": true, "blockReason": "..." }` | 【实机】工具调用失败，agent 继续；`toolSummary.failures=1` |
| `{ "params": { ... } }` | 改写工具参数（本契约只允许对象参数；无法安全改写时改为 block） |
| `{ "requireApproval": { ... } }` | 不在 P0；需要审批通道，超时 fail-closed |

### 4.7 `after_tool_call`

```json
{
  "event": {
    "toolName": "read",
    "params": { "path": "/tmp/AXIVOW_BLOCK.txt" },
    "runId": "...",
    "toolCallId": "call_spike_1",
    "result": {
      "content": [{ "type": "text", "text": "axivow spike block" }],
      "details": {
        "status": "blocked",
        "deniedReason": "plugin-before-tool-call",
        "reason": "axivow spike block"
      }
    },
    "error": "axivow spike block",
    "durationMs": 1
  }
}
```

被阻断的工具调用仍会产生 `after_tool_call`；`details.status="blocked"` 与 `deniedReason="plugin-before-tool-call"` 是执行结果的权威信号。适配器不得把 `error` 字段当成策略结论，必须结合 `details.status`。

### 4.8 `agent_end`

```json
{
  "event": { "messages": ["..."], "success": true, "durationMs": 1040, "runId": "..." },
  "ctx": { "runId": "...", "agentId": "main", "sessionKey": "...", "sessionId": "...", "modelProviderId": "mock", "modelId": "mock-tool", "trigger": "user" }
}
```

### 4.9 其余事件字段（官方文档，未实机）

- `message_received`：`from`、`content`、`channelId`；可选 `timestamp`、`accountId`、`conversationId`、`messageId`、`media`、`metadata`（`senderId`、`senderName`、`guildId` 等）。消息事件是选定观察点，不是完整传输审计。
- `message_sent`：`to`、`content`、`success`、`channelId`；可选 `error`、`accountId`、`conversationId`、`messageId`、`isGroup`、`groupId`。必须检查 `success`。
- `before_compaction`：`sessionId`、`missingSessionKey`、`messageCount`、可选 `tokenCount`、`messageCountOriginal`、`tokenCountOriginal`。
- `after_compaction`：`compactedCount`、`summaryLength`、`tokensBefore`、`tokensAfter`、`firstKeptEntryId`。
- `subagent_spawned`：`childSessionKey`，解析后含 `resolvedModel`、`resolvedProvider`。
- `subagent_ended`：`targetSessionKey`、`targetKind`、`reason`、可选 `outcome`、`error`、`runId`、`endedAt`、`accountId`、`sendFarewell`；不含 `agentId`/`childSessionKey`。

## 5. 桥接信封 v1

插件 → Axivow helper / `axivow-agent hook` 的 stdin：

```json
{
  "schema": "axivow.openclaw.bridge/v1",
  "event_name": "before_tool_call",
  "gateway_version": "2026.10.9",
  "plugin_version": "0.1.0",
  "received_at_ms": 1761912345678,
  "event": { "...": "OpenClaw hook event" },
  "ctx": { "...": "OpenClaw hook context" }
}
```

约束：

- `schema` 必须精确匹配；未知 schema 直接拒绝并记录 coverage gap。
- `event_name` 必须在 adapter 注册的事件目录内；未知事件不进入策略判定。
- `event`/`ctx` 原样保留；adapter 解析已知字段，未知字段进入 `RuntimeEvent.Raw`。
- 单条上限 1 MiB；超过时截断并写 coverage gap。
- 批量观察入口：`POST /v1/events/openclaw`，请求体 `{"schema":"axivow.openclaw.bridge/v1","events":[...]}`，单批 ≤100 条 / ≤1 MiB。

## 6. 决策输出契约

`axivow-agent hook --agent openclaw --event <name>` 的 stdout 或 helper 响应体，直接作为插件 handler 的返回值：

| 策略结果 | 事件 | stdout/响应 |
| --- | --- | --- |
| allow / 无规则 | 任意 | 空（插件返回 `undefined`） |
| deny | `before_tool_call` | `{"block":true,"blockReason":"<reason>"}` |
| redact（可安全改写） | `before_tool_call` | `{"params":{...}}` |
| redact（不可安全改写） | `before_tool_call` | `{"block":true,"blockReason":"..."}` |
| deny | `before_agent_run` | `{"outcome":"block","reason":"<reason>"}` |
| 其他 | 任意 | 空（只观察） |

执行状态标签：

- 输出 block → `emitted_block`
- 输出 params → `emitted_rewrite`
- 无法输出/超时/插件不可用 → `not_applied` + coverage gap

不使用 `enforced`：OpenClaw 不返回事后生效回执；只有 `after_tool_call.details.status="blocked"` 可作为“实际被拦截”的证据，记录在对应的工具事件上。

## 7. 失败与超时语义

| 场景 | 行为 |
| --- | --- |
| 插件未启用 / 不在 allow / deny | 零事件；能力 `unsupported`，安装时拒绝或显式警告 |
| 缺少 `allowConversationAccess` | 会话类 hook 不派发；能力 `missing_permission` |
| `allowPromptInjection:false` | prompt 类 hook 关闭；P0 不依赖该权限 |
| helper 不可用 | 回退 `axivow-agent hook` 子进程；两者都不可用时记录 `not_applied` 与 gap |
| hook 超时 | OpenClaw 停止等待但不取消 handler；adapter 记录 `not_applied`，不声称阻断 |
| 插件异常/崩溃 | 事件丢失；Gateway 不应因此崩溃；能力保持 `unknown`/`failed`，并周期复检 |
| 版本不在验证矩阵 | 允许安装，能力 `untested_version`；关键事件标 `unknown` |
| incognito 会话 | `llm_input`/`llm_output` 不派发；能力与覆盖状态显式标缺口 |

## 8. 权限门控

| 配置 | 作用 | 验证状态 |
| --- | --- | --- |
| `plugins.enabled` | 全局开关；false 时插件不加载 | 【实机】插件加载依赖 |
| `plugins.allow` | 白名单；设置后仅列出的插件可加载 | 【实机】 |
| `plugins.deny` | 黑名单，优先于 allow | 【官方】 |
| `plugins.entries.<id>.enabled` | 单插件启用 | 【实机】 |
| `plugins.entries.<id>.hooks.allowConversationAccess` | 允许读取会话内容（`before_agent_run`、`llm_input`、`llm_output` 等） | 【实机】设为 true 后收到事件 |
| `plugins.entries.<id>.hooks.allowPromptInjection` | 允许修改 prompt；本 adapter 不依赖 | 【官方】 |
| `plugins.entries.<id>.hooks.timeoutMs` / `timeouts` | 单插件/单 hook 超时 | 【实机】config patch 可写 |
| `plugin.approval.*` | 审批通道；`requireApproval` 超时 fail-closed | 【官方】 |

安装器必须检测这些状态；任何一项导致事件不可达时，控制台显示 blocked/unknown，不得显示为安全。

## 9. 安装与所有权

### 9.1 实测结论

| 操作 | 结果 |
| --- | --- |
| `plugins.load.paths` + `plugins.entries` | 【实机】插件被发现、加载、hook 生效 |
| `openclaw plugins install <local path>` | 【实机】复制到 `~/.openclaw/extensions/<id>`；重写 `openclaw.json`（丢失原始格式）；自动写入 `meta.migrations`/`meta.lastTouchedVersion`；本地路径缺少 package-owner 元数据，返回 `INVALID_REQUEST`，维护/更新受限 |
| `openclaw config patch --file <patch.json5>` | 【实机】递归合并、schema 校验、dry-run 可用、其他字段保留；文件被重新格式化 |
| `openclaw config patch --dry-run --json` | 【实机】返回 `checks.schema` / `checks.resolvability` |

### 9.2 采用方案

1. 插件文件安装到 Axivow 管理的目录（例如 `~/.axivow/integrations/openclaw/plugin/axivow-security`），通过 `plugins.load.paths` 指向该目录。
2. 通过 `openclaw config patch --file <tmp> --dry-run` 校验，再应用补丁：
   - `plugins.enabled: true`
   - `plugins.allow` 追加 `axivow-security`（保留原有项，去重）
   - `plugins.load.paths` 追加托管目录（保留原有项，去重）
   - `plugins.entries.axivow-security.enabled: true`
   - `plugins.entries.axivow-security.hooks.allowConversationAccess: true`
3. 写入 Axivow 状态文件：插件版本、配置补丁哈希、安装时间、原始 `plugins` 片段快照。
4. 卸载时只移除 `axivow-security` 条目、从 allow/load.paths 移除自有项、删除托管插件目录与状态文件；保留用户其他插件与未知字段。
5. 不使用 `plugins install` 作为默认路径：它会重写配置并引入 owner 元数据限制；仅在用户明确要求 ClawHub/npm 分发时使用。

### 9.3 配置格式化风险

`config patch` 由 OpenClaw 自己重写文件，会丢失 JSON5 注释与原始排版，但保留语义与其他字段。安装器必须在应用前备份 `openclaw.json`，并在 Axivow 状态文件中记录补丁前的 `plugins` 片段；卸载时只恢复自有项，不整体回滚。

## 10. 信任与安全

- OpenClaw 插件是 Gateway 进程内的可信代码，不是沙箱；Axivow 插件一旦被篡改，等价于 Gateway 被篡改。
- 插件只做事件转发与决策回传，不执行策略、不读取无关文件、不发起外部网络请求。
- 不读取 `sessionFile`、`transcriptPath`、`endedTranscript` 指向的文件；只记录路径与可用性。
- `llm_input.systemPrompt`、`llm_input.prompt`、`historyMessages`、`before_agent_run.messages` 视为不可信内容；进入 DLP 与字段截断后再离开端点。
- OpenClaw 自身不是多租户安全边界；Axivow 只将其作为被治理端点，不作为信任根。

## 11. 已核实事实（2026-10-31，OpenClaw 2026.10.9）

1. 插件通过 `definePluginEntry` + `api.on` 注册；`before_tool_call`、`before_agent_run` 的阻断返回值被实际执行。
2. `before_tool_call` 阻断后：工具失败、`after_tool_call.details.status="blocked"`、`deniedReason="plugin-before-tool-call"`、agent 继续运行。
3. `before_agent_run` 阻断后：agent 退出码 1，消息被拒，不产生 `llm_input`。
4. `session_start`、`session_end`、`before_agent_run`、`llm_input`、`llm_output`、`before_tool_call`、`after_tool_call`、`agent_end` 的真实字段已抓取。
5. `config patch` 可安全合并并校验；`plugins install` 会重写配置且本地路径缺少 owner 元数据。
6. `plugins.load.paths` + `entries` 足以加载插件并使其 hook 生效。
7. `accessConversation` 权限缺失时无法保证会话事件可达；安装器必须检测。

## 12. 仍需实机确认

1. `message_received` / `message_sent` 的真实 typed hook 载荷（需要渠道/QA channel）。
2. `before_compaction` / `after_compaction` 的触发条件与字段。
3. `subagent_spawned` 的载荷；`subagent_ended` 在正常子代理结束时的字段（当前仅在会话删除时观察到）。
4. incognito 会话的判定字段与事件缺口表现。
5. `message_sending` / `reply_payload_sending` 的取消/改写返回 schema。
6. `before_channel_ingress` 的 capability 与 fail-closed 实测。
7. Windows / Linux 上的 Gateway 进程特征与路径差异（本契约仅 macOS 实机验证）。

## 13. 夹具约定

- 位置：`agent/internal/adapter/openclaw/testdata/hooks/`。
- 每个夹具是一份完整的桥接信封（schema v1），`event`/`ctx` 为脱敏后的真实字段或官方字段。
- `README.md` 标注每个夹具的来源（实机/官方）与期望输出。
- 夹具中的密钥、真实用户路径、会话正文必须替换为合成值；`sessionFile` 只保留路径形状。

## 14. 验收记录（2026-10-31，测试虚拟机）

环境：macOS 27.2 arm64，Node 26.13.0，OpenClaw 2026.10.9；Axivow Agent 以独立二进制运行，OpenClaw 通过本地 mock OpenAI provider 触发真实 agent turn。

| 验证项 | 结果 |
| --- | --- |
| 安装 | `axivow-agent install --agent openclaw` 成功；插件文件写入 `openclaw-plugin/axivow-security`；配置补丁保留既有插件与 load path |
| 卸载 | 只移除 `axivow-security` 的 allow/path/entry、插件目录与状态文件；其他插件与未知字段保留 |
| 重装 | 幂等；配置与状态恢复 |
| 阻断 | `before_tool_call` deny：工具调用失败（`failures=1`），spool 含 `AxivowPolicyDecision`（`execution_status=emitted_block`）与 `after_tool_call.details.status="blocked"` |
| 放行 | Observe 策略下同一工具调用成功（`failures=0`），无策略决定记录 |
| 事件链路 | `session_start`、`before_agent_run`、`llm_input`、`before_tool_call`、`after_tool_call`、`llm_output`、`agent_end` 均写入 spool；无 `AxivowHelperUnavailable` 缺口 |
| 插件加载 | Gateway 重启后 `openclaw plugins list` 显示 `axivow-security` enabled |

已覆盖的本轮修复：

- 插件在调用子进程时传 `--no-helper`，避免重复尝试 helper 产生伪覆盖缺口。
- `after_tool_call`、`llm_output`、`agent_end`、`session_end` 立即 flush 观察队列，保证回合结束前送达。

仍未覆盖：`message_received`、`message_sent`、`before_compaction`、`after_compaction`、`subagent_spawned` 的实机触发；incognito 会话；Windows/Linux 实机。


## 15. 逐规则阻断验证状态（2026-11-03；2026-12-05 修订）

> **2026-12-05 更新：** 本地规则引擎与 `agent/internal/adapter/openclaw/hook.go` 的 `VerifiedBlockRules` 已随提交 `bce2394` 删除。当前 `before_tool_call` 同步门禁只执行 always-on 自保护（`runtime.SynchronousDecision`），不再按平台策略规则 deny；`hook:block:before_tool_call` 保持 `pending_review`。下表是已删除规则引擎的历史验证记录，不代表当前能力。

历史上 OpenClaw 的 `before_tool_call` 曾按逐规则白名单决定是否允许实际 deny；未列入白名单的规则即使策略为 block，也只记录 `would_block`。

当时 macOS VM 已验证：

| 规则 | 控制点 | 结果 |
| --- | --- | --- |
| `rt.command.download_exec` | `before_tool_call` | `denied` / `emitted_block`，工具调用失败，agent 收到品牌化 `Axivow Security blocked` 原因 |

`before_tool_call` 目前不携带 cwd/workspace 事实；依赖工作区边界的规则不得据此声明确认检查或阻断。

## 16. Skill 资产发现（2026-12-05，OpenClaw 2026.12.3）

`openclaw skills list --json` 是 Skill 清单的权威来源。2026.12.3 的输出包含
`workspaceDir`、`managedSkillsDir` 和 `skills[]`；每项含 `name`、`description`、
`eligible`、`disabled`、`source`（如 `openclaw-bundled`、`openclaw-custodian`、
`openclaw-extra`）、`bundled`、可见性标志、`missing`（bins/anyBins/env/config/os
名称，不含取值）与可选 `homepage`。bundled、custodian、plugin-skills 与本地
安装的 Skill 都通过该命令枚举。

发现规则：

1. 清单读取成功时，每个 Skill 生成一个资产，`SourceKey=openclaw:skill:<name>`，
   `metadata.name` 写入显示名；`eligible/disabled/source/bundled/missing_*` 原样
   记录，用于解释未生效原因。
2. `openclaw config get skills` 的 `entries` 只补充清单缺失项与启用状态，不重复
   上报同名 Skill。
3. 目录扫描（`skills.load.extraDirs`、`<workspace>/skills`、`managedSkillsDir`、
   `<openclaw-home>/plugin-skills`，以及安装包内的 `skills/`、`custodian-skills/`
   与 `dist/extensions/*/skills`）记录 `SKILL.md` 路径、大小与 mtime；与清单同名
   时合并到同一资产。安装包目录由 CLI 入口（符号链接解析后的 package.json）
   或全局 node_modules 定位，`skills list --json` 本身不提供路径。合并后的
   `SourcePath` 是授权内容采集（归档上传）定位 Skill 目录的依据，因此包内
   bundled/custodian/扩展 Skill 也必须补齐路径，否则资产没有可上传内容。
4. 清单命令失败或超时标记来源不完整（`Complete=false`），不能当作空清单让
   Backend 退役既有资产；config entries 与目录证据仍会上报。

只读边界：Skill 描述与缺失依赖名称属于资产元数据；`SKILL.md` 正文仍走独立的
授权内容采集流程，不进入运行时事件 DLP。

## 17. 版本回退与 2026.4.x 兼容（2026-12-05）

端点可能先安装新版、再回退到旧版（例如 2026.12.3 → 2026.4.15）。回退后插件
文件仍在，但两端的 hook 目录和配置 schema 不同，需要按“版本兼容”而不是
“插件故障”处理。

事实与已实现行为：

1. 2026.4.15 的 typed hook 目录没有 `before_agent_run`（2026.5.12 才加入）；
   未知事件名在 4.15 被警告并忽略，在部分新版注册器会抛错。插件因此对 16 个
   事件逐个 `api.on` 并逐项 try/catch，单个事件失败不影响其它事件；注册失败
   只在 Gateway 日志告警。
2. 旧版用户输入观察点：新增 `before_agent_start`（4.15–7.1 存在）与
   `before_prompt_build`（4.15 起存在）作为观察事件。它们只写 spool，不参与
   同步门禁，TraceProfile 不声明 `message.user`。2026-12-05 在 Ubuntu 24.04
   ARM64 + OpenClaw 2026.4.15 实测一次 agent 往返，两个事件均携带 prompt 与
   sessionId；它们仍不作为阻断依据。
3. `plugins.entries.<id>.hooks.allowConversationAccess` 在 2026.4.24 前不存在；
   安装器按探测到的版本决定是否写入该键（<4.24 省略，未知版本保持写入），
   避免回退后配置校验失败。实测 4.15 下条目保持 `{"enabled":true}`。
4. 用户会话投影：当一个完整的 OpenClaw 窗口里没有任何 `message.user` 事件时，
   Backend 从 `llm_input.prompt` 派生用户轮次（相同 prompt 折叠，条目标注
   `derived_from=llm_input_fallback`），并让 `llm_output` 助手回复附着到该轮次。
   有 `before_agent_run` 的会话不走该回退。实测 4.15 事件入库并产生可读的用户
   轮次与助手回复。
5. `bridge.json` 的 `gatewayVersion` 与 `openclaw-integration.json` 的
   `openclaw_version` 是安装时快照。插件在网关进程内按
   `OPENCLAW_SERVICE_VERSION`（systemd 服务环境）或运行入口上溯到的
   `openclaw/package.json` 取得实时版本：事件信封始终使用实时版本作为
   `gateway_version`，并把新值写回 `bridge.json`（插件以用户身份运行，系统
   服务无法写家目录时回退为只读旧快照）。Go hook 与诊断因此不再依赖安装时值；
   `openclaw-integration.json` 的版本字段仍可能滞后，只作展示用途。
6. 旧版 CLI 差异：2026.4.15 没有 `config patch` 子命令，且未设置路径时把
   `Config path not found: <path>` 写到 stderr 而不是 JSON 信封。安装器在识别
   这两类提示后回退到 `config set --batch-file` / `config unset`：把 patch 展开
   为 dot-path 写入，插件条目整体覆盖以清除旧版不认识的 `hooks` 键；未设置的
   路径按空值处理，其他失败仍然报错。配置文件是严格 JSON 时，能力探测与安装
   直接读取文件（4.15 的 `config get` 单次约 6 秒，会超出 4 秒的产品探测预算）；
   JSON5 注释等无法直接解析的情况仍回退到 CLI。
7. 4.15 的 `message_received` 载荷没有 `sessionKey`/`sessionId`：`messageId`、
   `senderId` 在 `metadata`，`channelId` 只在插件 context。事件因此保持
   `session_id` 为空、不伪造会话绑定；归一化保留 `message_id`、`sender_id`、
   `sender_name`、`channel_id`、`conversation_id` 作为独立证据。用户轮次仍由
   `llm_input` 回退投影得到。
8. OpenClaw 自身的回退门槛安装器无法绕过：4.15 拒绝读取由 2026.12.3 写入的
   配置（`meta.lastTouchedVersion` 较新），并会因悬空的
   `plugins.load.paths`（插件目录已删除）判定整份配置无效。此时 `config get`
   全部失败，安装器只能如实报错；需要先把配置降为旧版可读、移除失效的
   Axivow 路径/条目，再重新 install。已在 `agent/CLAUDE.md` 的
   `integrations.openclaw` 条目记录该行为。

能力上报：2026.4.15 作为“旧版兼容基线”上报 supported（版本、bridge、观察事件、
`before_tool_call` 同步点），但 `before_agent_run` 的 observe/sync 明确
unsupported，`hook:block:before_tool_call` 仍为 pending_review，不声明阻断。
2026.4.16–2026.10.8 之间未逐一验证的版本保持 unknown；低于 2026.4.15 仍为
unsupported；2026.10.9 及以上维持原有基线语义。

未验证/待办：控制台（control-ui）路径下两个旧版观察点的触发次数，以及 4.15
在既有会话中派发 `session_start` 的时机。4.15 不提供任何会话标识，
`message_received` 的安全会话绑定不做内容猜测，保持未绑定观察。
