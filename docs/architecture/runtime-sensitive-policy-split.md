# 运行时防护与敏感信息防护策略拆分契约

> **2026-12-05 更新：** 运行时策略已不再接受 `spec.builtinRules`（`backend/internal/transport/http/policies.go`、`backend/internal/dlp/policy.go` 明确拒绝），规则目录、规则告警和 Agent 本地规则执行已删除。本文 §1.1、§1.3（runtime 默认值）、§2（runtime section 示例）、§3（内置运行时规则）与 §4（运行时页内置规则）中的 `builtin_rules` 内容属于已废弃协议，仅保留历史设计参考。当前 sensitive 侧只有 detectors 与 captureOriginal 会渲染进 Agent bundle；`rules` 仍可保存在 Backend 策略记录中，但 `RenderPolicyBundle` 不下发，Agent 解析带 `rules` 的 bundle 会拒绝。运行时检测见 [`runtime-detection-implementation-status.md`](runtime-detection-implementation-status.md)。

- 日期：2026-11-02
- 目标：运行时防护（runtime）与敏感信息防护（sensitive_data）各自拥有独立策略、独立版本、独立 Observe/Block 模式；不再共用一个 `mode` 或互相覆盖规则。
- 约束：不推倒现有策略/发布/Agent 协议；不新增第三方依赖；保持 Agent 协议只传一个签名快照。

## 1. 策略与 API

Backend 使用现有 `policies.category`：
- `runtime`：运行时防护，只包含 mode、作用范围与研判（judgment）/egress 等运行时配置；不再包含内置规则覆盖。
- `sensitive_data`：敏感信息防护，只包含 detectors、DLP rules、作用范围、captureOriginal 和 mode。

两个分类各自有独立的 policy 行、revision、status、mode。发布互不影响。

### 1.1 运行时防护 API（已废弃）

当前运行时策略通过通用 `/api/v1/policies` 管理（category=`runtime`），不再接受 `builtin_rules`；以下接口与载荷仅作历史记录。

`GET /api/v1/runtime-protection`（权限 `policies:read`）：

```json
{
  "policy_id": "uuid",
  "policy_name": "运行时防护",
  "mode": "observe",
  "status": "observe_published",
  "current_revision": 3,
  "scope": { "products": [] },
  "builtin_rules": [ /* 与现有 BuiltinRuleState 相同 */ ]
}
```

`PUT /api/v1/runtime-protection`（权限 `policies:draft`）：

```json
{
  "mode": "observe",
  "scope": { "products": [] },
  "builtin_rules": [
    { "id": "rt.command.download_exec", "enabled": false, "mode": "" }
  ]
}
```

只接受 `mode`、`scope`、`builtin_rules`；不得包含 detectors/rules。

`POST /api/v1/runtime-protection/publish`（权限按 mode 同现有 sensitive publish）：

```json
{ "mode": "observe" }
```

### 1.2 敏感信息防护 API（收敛）

现有 `GET/PUT/POST /api/v1/sensitive-protection` 保留，但：
- GET 不再返回 `builtin_rules`。
- PUT 只接受 `mode`、`scope`、`detectors`、`rules`；不再接受 `builtin_rules`。
- 发布只发布 `sensitive_data` 分类。

### 1.3 后端策略读取

新增 `policy.Store.PublishedPolicyBundle(ctx, orgID)`：
- 分别读取 `runtime` 和 `sensitive_data` 分类下最新已发布 revision。
- 若某分类没有已发布 revision，该 section 使用默认值：
  - runtime：`mode=observe`（已无 `builtinRules`）
  - sensitive：`mode=observe`、`detectors=[]`、`rules=[]`、`captureOriginal=false`
- 返回 bundle YAML、bundle version（例如 `bundle-<runtimeRev>-<sensitiveRev>`，未发布用 `none`）。
- 现有 `PublishedPolicy` 可以保留用于兼容，但 agentgrpc 必须改用 bundle。

## 2. Agent 策略快照（Bundle）

`PolicySnapshot.PolicyYaml` 内容改为：

```yaml
apiVersion: axivow/v1
kind: RuntimePolicyBundle
metadata:
  name: axivow-protection
spec:
  runtime:
    version: rev-3-...
    mode: observe
    scope:
      products: []
    # judgment/egress 为可选扩展；不再有 builtinRules
  sensitive:
    version: rev-7-...
    mode: block
    scope:
      products: []
    detectors:
      - category: pii.email
        pattern: '...'
        validator: none
        enabled: true
    rules:
      - id: rule-1
        priority: 100
        when: { event: UserPromptSubmit, field: prompt, detector: pii.email }
        then: { action: deny }
    captureOriginal: false
```

> 2026-12-05 注：上面的 `sensitive.rules` 为历史设计示例。当前 `RenderPolicyBundle` 只渲染 detectors、captureOriginal、mode 与 scope，不下发 rules；Agent 严格解析 bundle，遇到 `rules` 字段会拒绝。`rules` 仍可保存在 Backend 策略记录中，但不会到达端点。

- `runtime.mode` 与 `sensitive.mode` 独立。
- 旧格式 `kind: RuntimePolicy` 必须继续被接受：视为两个 section 共用同一 mode 的兼容快照。
- 外层 `PolicySnapshot.PolicyVersion` 是 bundle version；任一分类发布后必须变化。

## 3. Agent 行为

- 解析 bundle，缓存两个 section（可新增 `PolicyBundle` 类型；不要破坏现有 `Policy` 的公开字段）。
- **DLP 识别器**（`DetectorSet`）与 `CaptureOriginal` 必须使用 `sensitive` section；本地规则列表（`Policy.Rules`）已随本地规则引擎删除，不再是策略字段。策略 mode/scope 与 `sensitive` 的 DLP 语义分别生效。
- **运行时 section**只提供 mode/scope/judgment/egress 等配置；Agent 不再执行内置运行时规则，运行时检测由 AI 语义链路承担。
- 一个 section 的 block 不得被另一个 section 的 observe 降级；反之亦然。
- 自保护（always-on）不变。
- `PolicyBundle` 需要能被 `SavePolicy`/`LoadPolicy` 持久化（或新增等价的 bundle cache API），并保持旧缓存可读。

## 4. 前端

- 运行时防护页使用通用策略接口（category=`runtime`）管理；显示并可编辑独立的 mode、版本与研判配置，不再展示内置规则列表。
- 敏感信息防护页只调用 `/api/v1/sensitive-protection`；显示独立的 mode、版本、detectors/rules。
- 两页不再互相跳转管理，不再出现对方的规则 Tab。
- 历史 6 列规则表格（规则/产品能力/模式/参数/启用/操作）已随内置规则目录移除，不再适用。

## 5. 验收

- 后端：两个分类分别保存/发布，互不改变对方的 revision/mode；bundle 同时包含两个 section；旧策略可读。
- Agent：runtime block + sensitive observe、runtime observe + sensitive block 两种组合均按各自 mode 决策；DLP 只使用 sensitive detectors/rules；旧单策略快照仍可用。
- 前端：两页独立读取/保存，浏览器 Console 0 error；运行时页在 1440/1680 宽度下不出现右侧裁切。
- 所有现有测试通过；新增拆分测试。
