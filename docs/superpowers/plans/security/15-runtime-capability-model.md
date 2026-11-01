# 运行时规则的产品能力模型与扩展契约

- 版本：2026-11-01
- 目标：规则定义产品无关；adapter 只提供事件映射与能力声明；平台能展示“每条规则在每个产品上能做什么”，不再用 Claude Code 能力代表所有 Agent。
- 非目标：统一各产品原生事件语义；未验证能力不冒充 supported。

## 1. 分层

```text
Rule（产品无关）
  id / category / params / canonical control points / default mode
        │
        ▼
Canonical control points（抽象动作）
  tool.before / tool.after / prompt.submit / approval.request /
  config.change / batch.after / model.switch / agent.spawn / turn.usage
        │
        ▼
Adapter capability map（产品专属）
  native event -> canonical action
  native tool/field -> canonical facts
  action -> observe | block | unsupported | unknown
```

规则只引用 canonical control points；adapter 负责 native→canonical；ruleexec 在**原始产品/原生事件**上重算同步点，只有产品已验证的 action 才能 block，其余 would_block。

## 2. 当前 canonical 映射

| Canonical | Claude Code | Codex | Cursor | Kilo | Cline | Hermes | OpenClaw | Qoder | WorkBuddy |
|---|---|---|---|---|---|---|---|---|---|
| tool.before | PreToolUse | PreToolUse | preToolUse/beforeShellExecution/beforeReadFile | tool.execute.before | PreToolUse | pre_tool_call | before_tool_call | PreToolUse | PreToolUse |
| tool.after | PostToolUse | PostToolUse | postToolUse | tool.execute.after | PostToolUse | post_tool_call | after_tool_call | PostToolUse | PostToolUse |
| prompt.submit | UserPromptSubmit | UserPromptSubmit | beforeSubmitPrompt | chat.message（观察） | UserPromptSubmit | pre_llm_call（观察） | before_agent_run | UserPromptSubmit | UserPromptSubmit |
| approval.request | PermissionRequest | PermissionRequest | — | — | — | — | — | PermissionRequest | — |
| config.change | ConfigChange | — | — | — | — | — | — | — | — |
| batch.after | PostToolBatch | — | — | — | — | — | — | — | — |
| model.switch | PreModelSwitch | — | — | — | — | — | — | — | — |
| agent.spawn | ModsAgentSpawn | — | subagentStart | — | — | subagent_start | agent.spawn | — | — |
| turn.usage | ModsTurnComplete/SessionUsage | — | — | — | — | — | — | — | — |

标注“观察”的映射只能产生 would_block，不能 block。

## 3. 产品支持状态

每条规则对每个产品返回：

```json
{
  "product": "codex",
  "status": "block|observe|unsupported|unknown",
  "control_points": ["tool.before"],
  "reason": "PreToolUse 已验证；usage 事件不可用"
}
```

- `block`：至少一个 canonical control point 在该产品已验证为同步点，且规则事实可见。
- `observe`：事件可见，但只能记录 would_block / 非同步。
- `unsupported`：该产品没有所需事件/控制点。
- `unknown`：事件存在但未实机验证；不得显示为 block。

规则的全局 mode 不是“所有产品都 block”：页面必须逐产品展示，block 只作用于支持的产品；其余产品按 observe/unknown 处理。

## 4. Backend API

`GET /sensitive-protection` 的 `builtin_rules[]` 增加：

```json
"product_support": [
  {"product":"claude-code","status":"block","control_points":["PreToolUse"],"reason":""},
  {"product":"cursor","status":"block","control_points":["preToolUse"],"reason":""},
  {"product":"hermes","status":"observe","control_points":["pre_tool_call"],"reason":"pre_tool_call 已验证；事实映射有限"}
]
```

- 产品列表来自运行时注册的产品；未知产品不返回。
- `status` 由 canonical 映射 + 已验证同步点 + 事实可见性决定；未验证标 unknown。
- 前端按该字段显示产品 chips/filters；block 选项只在至少一个产品 block 时可用，并展示不适用产品。

## 5. 扩展新 Agent

1. 在 `agent/internal/runtime/catalog.go` 注册产品事件/同步点/可改写点。
2. 在 adapter 中实现 native→canonical 映射与 tool/field facts；不得复制规则逻辑。
3. 在 `ruleexec/canonical.go` 增加映射，保留原始事件用于同步点判断。
4. 自保护按产品增加配置/Hook/插件路径，无法确认返回 false。
5. 能力表标记 supported/unknown；VM 验证后才允许 block。
6. Backend 产品支持表增加该产品；前端自动展示。

## 6. 验收

- 规则不包含产品名分支；产品差异只在 adapter/capability。
- 前端能看到每规则的产品支持与原因；不支持的产品不显示为已拦截。
- 未验证产品/事件只 observe/unknown。
- 新增 adapter 不需要改 rulepack 规则体。
