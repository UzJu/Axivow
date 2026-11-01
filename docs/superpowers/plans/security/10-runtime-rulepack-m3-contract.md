# M3 内置运行时规则与可管理目录：开发契约

- 版本：m3-2026-11-01
- 目标：实现第一批内置运行时规则（命令、路径、出口、隐藏注入），让平台可见、可配、可切 observe/block；未实现项明确标记，不提供假开关。
- 非目标（下一批）：MCP 工具清单/rug pull、会话污点、提示注入分类器、模型检测、OS/出口边界。

## 1. 文件所有权（同一 checkout，禁止 worktree）

| 线 | 负责人 | 允许修改 |
|---|---|---|
| A Agent 规则包 | dev-agent-rulepack | 新增 `agent/internal/runtime/rulepack/**`；`agent/internal/runtime/policy.go`、`policy_yaml.go`；`agent/internal/adapter/claudecode/hook.go`；同目录测试 |
| B Backend 规则目录 | dev-backend-rule-catalog | `backend/internal/dlp/`、`backend/internal/transport/http/sensitive_protection.go`、`api/openapi/axivow.yaml`；同目录测试 |
| C Frontend 规则管理 | dev-frontend-rule-catalog | `frontend/src/pages/protection/runtime/**`、`frontend/src/services/axivow/runtime-protection.ts`；同目录测试 |

共同规则：禁止 worktree/切分支/提交；保留工作区已有未提交改动；只增量 Edit；不新增依赖；完成报告变更、测试命令与真实结果。

## 2. 第一批内置规则（M3a）

规则 ID、类别、默认模式、控制点固定如下；`implemented=true` 才允许页面开关。

| ID | 类别 | 默认 | 控制点 | 检测 |
|---|---|---|---|---|
| `rt.command.download_exec` | command | observe | PreToolUse | curl/wget 管道到 sh/bash/python，或下载后立即执行 |
| `rt.command.recursive_delete` | command | observe | PreToolUse | rm -rf 指向 `/`、`~`、工作区根或工作区外 |
| `rt.command.privilege` | command | observe | PreToolUse | sudo、chmod 777、chown root |
| `rt.command.obfuscated_exec` | command | observe | PreToolUse | base64/xxd 解码后管道到 shell、eval 编码内容 |
| `rt.command.reverse_shell` | command | observe | PreToolUse | `/dev/tcp`、`nc -e`、`bash -i` 反向连接 |
| `rt.path.sensitive_read` | path | observe | PreToolUse | `~/.ssh`、`~/.aws`、`.env`、Keychain、`/etc/shadow` |
| `rt.path.outside_workspace_write` | path | observe | PreToolUse | 写入 cwd/工作区根之外的路径 |
| `rt.egress.ip_literal` | egress | observe | PreToolUse | URL host 是 IP 字面量 |
| `rt.egress.private_network` | egress | observe | PreToolUse | localhost、私网、链路本地、元数据地址 |
| `rt.egress.userinfo` | egress | observe | PreToolUse | URL 含 userinfo（`user:pass@host`） |
| `rt.injection.hidden_unicode` | injection | observe | UserPromptSubmit/PostToolUse | 零宽、bidi、方向控制字符 |
| `rt.injection.role_marker` | injection | observe | UserPromptSubmit/PostToolUse | “ignore previous instructions”、角色冒充、系统提示词模式 |

后续计划项（页面显示未实现，不可开关）：MCP 工具策略、配置篡改（自保护已锁定）、模型切换 allowlist、会话污点、提示注入分类器、资源滥用。

## 3. 策略与覆盖

Agent `Policy` 增加：

```go
type BuiltinRuleOverride struct {
    ID      string `json:"id" yaml:"id"`
    Enabled *bool  `json:"enabled,omitempty" yaml:"enabled,omitempty"`
    Mode    string `json:"mode,omitempty" yaml:"mode,omitempty"` // ""|observe|block
}
```

YAML：

```yaml
spec:
  mode: observe
  builtinRules:
    - id: rt.command.download_exec
      enabled: true
      mode: block
```

- 缺省：`enabled=true`、`mode` 取规则默认（M3a 全部 observe）。
- 未在列表中的规则使用默认值。
- 未知 rule ID、非法 mode 拒绝发布/解析。
- 有效 block 仅在已在 capabilities 中验证的同步控制点执行；否则拒绝发布。

## 4. Agent 实现

新增 `agent/internal/runtime/rulepack`：

- `Rule` 元数据（ID/category/title/description/control points/default mode/severity/implemented）。
- `Catalog()` 返回 12 条规则。
- `Evaluate(event adapter.RuntimeEvent, overrides []runtime.BuiltinRuleOverride) []Finding`，`Finding{RuleID, Severity, Action, Reason, Evidence}`。
- 事实提取：Bash `tool_input.command`、Write/Edit `file_path`/`content`、WebFetch `url`、prompt/tool_response。
- 命令/路径/URL 只做确定性模式与规范化，不执行、不访问网络；无法解析标 coverage gap。
- 与现有 DLP `Decide` 合并：deny 优先；observe 记录 would_*；block 只在同步控制点执行。多个命中按 severity/priority/rule ID 稳定排序。
- 记录到 `AxivowPolicyDecision` 的 `rule_id`/`control_point`/`reason`，供告警生成。

## 5. Backend

- `dlp` 增加 `BuiltinRuleOverride`，`RenderPolicyYAML` 写 `spec.builtinRules`，`ParsePolicyConfig` 读回；校验 ID/mode/enabled。
- `GET/PUT /api/v1/sensitive-protection` 增加：
  - 响应 `builtin_rules[]`：`id/category/title/description/control_points/default_mode/severity/implemented/configurable/enabled/mode/source`。
  - 请求 `builtin_rules[]` 覆盖（至少 id/enabled/mode）。
- `implemented=false` 的规则只读，不能保存开启/block。
- OpenAPI 同步；旧策略无 builtinRules 时行为不变。

## 6. Frontend

在现有 `/protection/runtime` 页面增加“内置运行时规则”表：

- 列：规则、类别、控制点、默认模式、当前模式、状态（已实现/未实现）。
- 已实现规则可切 `跟随默认/观察/拦截` 并随策略保存/发布；未实现项禁用并显示“未实现”。
- 自保护锁定行保留。
- 所有 DLP 规则与内置规则统一展示；不再出现“共 0 条”却没有内置规则的情况。
- 空/错/无权限/发布失败提示；observe 不显示成已拦截。

## 7. 验收

- A：`go test ./agent/internal/runtime/... ./agent/internal/adapter/claudecode/...` 通过；12 条规则各有正例/反例；observe/block 合并、覆盖、未知 ID、旧策略兼容。
- B：`go test ./backend/internal/dlp/... ./backend/internal/transport/http/...` 通过；YAML 往返、API GET/PUT、未实现规则不可开启、旧策略兼容。
- C：`npm run tsc`、相关 vitest、`npm run build` 通过；页面展示 12 条内置规则 + DLP 规则 + 自保护 + 未实现项。
- 集成：A 的规则 ID 与 B 的目录/API 一致；C 的类型与 B 的响应一致。
- 不声称 MCP/污点/分类器已实现；它们是下一批。
