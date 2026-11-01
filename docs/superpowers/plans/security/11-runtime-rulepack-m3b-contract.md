# M3b 剩余运行时规则：MCP、模型、污点、分类器、资源

- 版本：m3b-2026-11-01
- 目标：把 5 条计划规则实现为可配置、可开关的运行时规则。
- 非目标：神经网络分类器训练、外部模型调用、MCP tools/list 自动抓取、跨产品验证。

## 1. 文件所有权（同一 checkout，禁止 worktree）

| 线 | 负责人 | 允许修改 |
|---|---|---|
| A Agent 规则实现 | dev-agent-rulepack-b | `agent/internal/runtime/rulepack/**`、`agent/internal/runtime/policy.go`、`policy_yaml.go`、`agent/internal/adapter/claudecode/hook.go` 及测试 |
| B Backend 参数 | dev-backend-rule-params | `backend/internal/dlp/`、`backend/internal/transport/http/sensitive_protection.go`、`api/openapi/axivow.yaml` 及测试 |
| C Frontend 参数编辑 | dev-frontend-rule-params | `frontend/src/pages/protection/runtime/**`、`frontend/src/services/axivow/runtime-protection.ts` 及测试 |

共同规则：禁止 worktree/切分支/提交；保留现有未提交改动；只增量 Edit；不新增依赖。

## 2. 规则与参数

`BuiltinRuleOverride` 增加：

```go
Params map[string]any `json:"params,omitempty" yaml:"params,omitempty"`
```

策略 YAML：

```yaml
builtinRules:
  - id: rt.mcp.tool_policy
    enabled: true
    mode: block
    params:
      allowedServers: ["github", "internal-*"]
      allowedTools: ["github_search"]
```

### rt.mcp.tool_policy（PreToolUse）

- 识别 `mcp__<server>__<tool>`。
- `allowedServers`/`allowedTools` 支持精确与 `*` 后缀通配；两者都为空时只观察（reason `no MCP allowlist configured`），**不得 block**。
- 配置了 allowlist 且 server/tool 不在其中 → finding。
- 未识别 MCP 工具名不判定。

### rt.model.switch_allowlist（PreModelSwitch）

- 读取 `to_model`/`from_model`（字段可能缺失，缺失记 coverage）。
- `allowedModels` 支持精确与 `*` 前缀/后缀通配；为空时只观察，不得 block。
- 不在 allowlist → finding。
- `PreModelSwitch` 尚未验证为同步控制点，因此即使配置了 allowlist，M3b 也只允许 observe；页面禁用 block，Backend/Agent 拒绝 block 配置。待 VM 验证该控制点后再开放。
- 若客户端不产生 PreModelSwitch，规则保持 `coverage=not_observed`，页面标注未触发。

### rt.session.taint（PreToolUse + PostToolUse）

- 会话状态文件放在 spool 目录：`rulepack-session.json`，按 session ID 存 TTL 内状态。
- 敏感读取：Read/NotebookRead/敏感路径，或 Bash 读取 `~/.ssh`/`.env`/`~/.aws` 等 → 标记 `secret_access_at`。
- 不可信内容：PostToolUse 的 WebFetch/MCP 返回 → 标记 `untrusted_at`（仅记录时间，不存原文）。
- 外发动作：PreToolUse 的 WebFetch 或 Bash curl/wget；若 TTL 内有 `secret_access` 或 `untrusted` → finding。
- 参数 `ttlSeconds` 默认 1800，范围 60–86400；状态最多 64 个会话，按 last_seen 淘汰。
- 并发写用原子写；无法读写状态时记 coverage，不声称检查完成。

### rt.resource.abuse（PreToolUse + PostToolUse）

- 参数 `maxEventsPerMinute` 默认 120，范围 1–10000；按 session 统计最近 60 秒事件数，超限 → finding。
- 内置命令模式：fork bomb、`yes` 无限输出、`dd if=/dev/zero`、`while true` 无限循环 → finding。
- 计数状态与 taint 共用会话文件；无法读写记 coverage。

### rt.injection.classifier（UserPromptSubmit + PostToolUse）

- 无外部模型：使用特征评分（指令覆盖短语、角色冒充、编码片段、工具输出中的命令式指令），阈值参数 `threshold` 默认 0.6，范围 0–1。
- 命中 → finding，severity high，默认 observe；页面标注“启发式分类器，非神经网络”。
- 仅同步 UserPromptSubmit 可 block；PostToolUse 只 observe/would。

## 3. 校验

- `params` 按规则校验：类型、范围、未知键拒绝；MCP/model 的 block 要求 allowlist 非空；taint/resource/classifier block 要求控制点有同步点。
- 旧策略无 params 使用默认值。
- 后端 GET 返回当前 `params`，PUT 接受覆盖；未实现规则不可开启/block。

## 4. 页面

- 每条已实现规则增加“配置”入口：
  - MCP：allowedServers / allowedTools 标签输入。
  - Model：allowedModels 标签输入。
  - Taint：ttlSeconds 数字输入。
  - Resource：maxEventsPerMinute 数字输入。
  - Classifier：threshold 0–1 数字输入。
- 参数随 builtin_rules 保存/发布；未实现项禁用。
- 页面标注分类器为启发式；没有 allowlist 时 MCP/model 的 block 选项禁用并提示。

## 5. 验收

- A：`go test ./agent/internal/runtime/... ./agent/internal/adapter/claudecode/...` 通过；每条规则正/反例、参数校验、空 allowlist 不 block、taint TTL/外发、资源计数、分类器阈值、状态缺失 coverage。
- B：`go test ./backend/internal/dlp/... ./backend/internal/transport/http/...` 通过；params YAML 往返、API GET/PUT、非法参数、block 前置条件、旧策略。
- C：`npm run tsc`、相关 vitest、`npm run build` 通过；5 条规则可配置、未实现项仍禁用。
- 集成：规则 ID/params 字段一致；Agent 与 Backend 的默认值一致。
