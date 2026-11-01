# M2 运行时防护目录与规则级 Observe/Block：开发契约

- 版本：m2-2026-11-01
- 目标：把已实现的运行时规则统一展示到平台，并支持每条规则独立选择 `observe` / `block`；未实现的防护项明确显示“未实现”，不提供假开关。
- 非目标：新的检测引擎（危险命令、MCP、提示注入、出口控制）、告警自动响应、跨产品能力矩阵后端。

## 1. 文件所有权（同一 checkout，禁止 worktree）

| 线 | 负责人 | 允许修改 |
|---|---|---|
| A 策略运行时 | dev-policy-runtime | `agent/internal/runtime/policy.go`、`policy_yaml.go` 及其测试 |
| B Backend 规则模型 | dev-backend-rule-mode | `backend/internal/dlp/`、`backend/internal/transport/http/sensitive_protection.go`、`api/openapi/axivow.yaml` 及其测试 |
| C Frontend 防护目录 | dev-frontend-runtime-catalog | `frontend/src/pages/protection/`、`frontend/src/services/ant-design-pro/api.ts`、`frontend/config/routes.ts` 及其测试 |

共同规则：禁止 worktree/切分支/提交；保留工作区已有未提交改动；只增量 Edit；不新增依赖；完成报告变更、测试命令与真实结果。

## 2. 规则级执行模式

- `Rule` 增加可选字段 `mode`，取值 `"" | "observe" | "block"`；空表示继承 `Policy.mode`。
- 有效模式：`rule.mode != "" ? rule.mode : policy.mode`。
- `observe`：只产生 `would_block` / `would_redact`，不阻断、不写已执行。
- `block`：仅在已验证同步控制点执行 deny/redact；非同步控制点必须拒绝发布，不能静默降级。
- 自保护（`self-protection`）不在规则表里，不受该开关影响：始终拦截，页面显示锁定。

策略 YAML：

```yaml
rules:
  - id: rule-1
    priority: 100
    when:
      event: PreToolUse
      field: tool_input
      detector: secret.api_key
    then:
      action: deny
      mode: observe   # 可省略；省略时跟随 spec.mode
```

## 3. Backend API 形状

`GET /api/v1/sensitive-protection` 的 `rules[]` 增加 `mode`：

```json
{
  "id": "rule-1",
  "priority": 100,
  "event": "PreToolUse",
  "field": "tool_input",
  "detector": "secret.api_key",
  "action": "deny",
  "mode": "observe",
  "replacement": ""
}
```

`PUT /api/v1/sensitive-protection` 接受同样的 `mode`；`""`/缺省表示继承全局。

校验：

- `mode` 只能是 `""`、`observe`、`block`。
- 有效 `block` + `action=deny` 必须落在已验证同步控制点；否则拒绝发布。
- 有效 `observe` 可用于任意已注册事件，只记录 `would_*`。
- 旧策略没有 `mode` 时保持现有行为（继承全局），不得破坏回滚/回放。

## 4. Agent 决策

`Decide` 按“有效模式”分支：`observe` 返回 allow+would_action；`block` 保持现有 deny/redact/控制点校验。`ParsePolicyYAML` 校验 mode 取值。

## 5. 前端页面

新增 `/protection/runtime`「运行时防护」：

- “已实现规则”表：
  - 每条 DLP 规则显示 `id / event / field / detector / action / 有效模式 / 来源`。
  - 模式选择：`跟随全局（当前 observe/block）`、`观察`、`拦截`。
  - 修改后保存草稿并发布；无权限时禁用。
- “内置不可关闭”行：`Axivow 自保护（Hook / 设置 / 服务）`，显示“始终拦截（锁定）”，没有开关。
- “未实现/规划中”区：危险命令、MCP 工具策略、提示注入、配置篡改、模型切换、出口/数据外发、会话污点，显示“未实现”，禁用开关。
- 检测器启停仍由 `/protection/sensitive-data` 管理；目录页提供跳转，不重复造一套。
- 空/错/无权限/发布失败都要有明确提示；不得把 observe 显示成已拦截。

## 6. 验收

- A：`go test ./agent/internal/runtime/...` 通过；覆盖继承全局、规则 observe 覆盖全局 block、规则 block 覆盖全局 observe、非法 mode。
- B：`go test ./backend/internal/dlp/... ./backend/internal/transport/http/...` 通过；覆盖渲染/解析/API/校验，旧 YAML 无 mode 仍可解析。
- C：`npm run tsc`、相关 vitest、`npm run build` 通过；页面能展示规则、切换模式、锁定自保护、标记未实现项。
- 集成：A 的 YAML 字段与 B 的渲染一致；C 的类型与 B 的 API 一致。
