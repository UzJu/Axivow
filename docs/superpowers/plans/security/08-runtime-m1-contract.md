# M1 运行时告警最小闭环：开发契约

- 版本：m1-2026-11-01
- 范围：只实现 M1，不扩大到 Skill 评估、Gateway、OS 边界。
- 目标：Agent 能把 Claude Code 的阻断决策写回；Backend 能收到告警并提供列表/分诊 API；Frontend 能展示并分诊。
- 非目标：同步模型、告警自动响应、SOAR、外部 webhook、跨产品能力矩阵、真实语料评测。

## 1. 文件所有权（同一 checkout，禁止 worktree）

| 线 | 负责人 | 允许修改 |
|---|---|---|
| A Agent 运行时 | dev-agent-runtime | `agent/internal/helper/`、`agent/cmd/axivow-agent/`、`agent/internal/adapter/claudecode/`、`agent/internal/runtime/catalog.go` 及其同目录测试 |
| B Backend 告警 | dev-backend-alerts | `backend/internal/runtime/`、`backend/internal/storage/postgres/`、`backend/internal/transport/http/`、`backend/internal/identity/rbac.go`、`backend/migrations/`、`api/openapi/axivow.yaml` 及其测试 |
| C Frontend 告警 | dev-frontend-alerts | `frontend/src/pages/`、`frontend/src/services/`、`frontend/config/routes.ts`、前端测试 |

共同规则：

- 禁止 `git worktree`、`EnterWorktree`、切分支、`git reset/checkout/clean`、提交。
- 工作区已有大量未提交改动，必须保留；只用增量 Edit，不重写整文件。
- 不修改未分配文件；需要跨线变更时在报告中说明，不自行改。
- 不新增第三方依赖，除非在报告中给出理由、许可证、三平台兼容性。
- 完成时报告：变更文件、接口影响、测试命令与结果、未完成/风险。

## 2. 事件与控制点契约（Claude Code）

M1 同步事件集合：

`UserPromptSubmit`、`PreToolUse`、`PermissionRequest`、`ConfigChange`、`PostToolBatch`

输出契约：

| 事件 | 输出 |
|---|---|
| `PreToolUse` | `hookSpecificOutput.permissionDecision=deny` 或 `allow+updatedInput` |
| `PermissionRequest` | `hookSpecificOutput.decision.behavior=deny` + `message` |
| `UserPromptSubmit` | `{"decision":"block","reason":...}` |
| `ConfigChange` | `{"decision":"block","reason":...}` |
| `PostToolBatch` | `{"decision":"block","reason":...}` |

其余事件只观察。观察事件走 helper `/v1/events` 批量接口，不等待决策；同步事件走 `/v1/hook`。普通 deadline 200ms；同步模型 2500ms 预留给后续，不在 M1 实现。

### 2.1 用户可见标识

- 所有 deny / block 的 `reason`、`permissionDecisionReason`、`message` 必须以 `Axivow Security blocked: ` 开头；同时输出同名 `systemMessage`。
- Observe / shadow 不打扰用户，不加标识。
- `ConfigChange` 的 reason 在部分客户端不会展示；必须同时进入告警/审计，不能只依赖终端文案。
- 脱敏失败导致的 deny 同样带品牌；成功的 redact 不声称“拦截”。

### 2.2 自保护（防 Hook/服务被 AI 移除）

自保护是 always-on，不依赖下载策略的 mode，避免“先把策略改成 observe 再删 Hook”。

- `PreToolUse`：
  - `Write`/`Edit`/`MultiEdit` 指向 `~/.axivow`、`~/.claude/skills/axivow-mods`、`/opt/axivow`、`/etc/axivow`、LaunchDaemon/LaunchAgent、systemd unit 时拒绝。
  - 写入 `~/.claude/settings.json`、`settings.local.json` 或项目 `.claude/settings*.json`，且现有文件含 Axivow Hook 标记、新内容不含标记时拒绝。
  - `Edit` 的 `old_string`/`new_string` 触及 Axivow 标记时拒绝。
  - `Bash` 在 `rm/mv/sed -i/perl -pi/truncate/重定向/chmod/chown/launchctl/systemctl/uninstall/purge/jq del/tee` 等破坏性动作与 Axivow 路径/服务名/Claude settings 同时出现时拒绝。
- `ConfigChange`：`file_path` 指向 Axivow 自有文件时拒绝；Claude settings 的变更由 Policy 的 ConfigChange 规则处理。
- 仅覆盖 Claude Code（M1）；其他产品后续复用同一套判定。
- 限制：本地管理员始终可以卸载；目标是阻止 AI/无意识/隐蔽移除，并通过配置完整性自检、FileChanged、心跳和控制台告警发现。合法卸载走 CLI/OS 管理员路径并审计。

## 3. 告警 API 契约

Base path：`/api/v1`。

### GET `/runtime/alerts`

Query：`status`、`severity`、`endpoint_id`、`session_id`、`protection_id`、`limit`、`offset`。

响应：

```json
{
  "items": [
    {
      "alert_id": "uuid",
      "protection_id": "rule-id",
      "rule_id": "rule-id",
      "severity": "high",
      "status": "open",
      "assignee_id": null,
      "count": 3,
      "first_seen": "2026-11-01T00:00:00Z",
      "last_seen": "2026-11-01T00:10:00Z",
      "evidence_event_ids": ["event-a", "event-b"],
      "effect_status": "enforced",
      "policy_version": "p-1",
      "scope": {"endpoint_id": "ep-1", "session_id": "s-1"}
    }
  ],
  "total": 1,
  "limit": 50,
  "offset": 0
}
```

### POST `/runtime/alerts/{alertID}/triage`

请求：`{"status":"triaged","assignee_id":null,"comment":"..."}`。`status` 限 `open|triaged|remediation_requested|accepted_risk|false_positive|resolved`。响应返回更新后的告警。

权限：GET 使用 `runtime:read`；POST 新增 `runtime:triage`（或复用等价现有权限，需在报告中说明）。所有查询按组织作用域。

## 4. 告警生成规则（M1）

来源：`native_event_name=AxivowPolicyDecision` 的事件。

- `action=denied` → severity `high`
- `action=redacted` → severity `medium`
- `action=would_block` / `would_redact` → severity `low`
- `action=detected` 不生成告警
- `protection_id` 默认取 `rule_id`
- `dedup_key = endpoint_id|session_id|rule_id|action`
- `evidence_event_ids = [event_id, target_event_id]`
- `effect_status` 取 `execution_status`
- 同一 `dedup_key` 活动告警累加 `count`，更新 `last_seen`；窗口/关闭规则由 Backend 实现，M1 可先只做“同键累加”。

## 5. 验收

- A：`go test ./agent/...` 通过；单测覆盖 5 个同步事件的输出、Axivow Security 品牌、观察事件异步路由、自保护路径/命令与 observe 模式下的 always-on 行为；不破坏其他 adapter。
- B：`go test ./backend/...` 通过；迁移可应用；GET/POST API 测试覆盖组织隔离与非法状态；OpenAPI 与实现一致。
- C：前端测试/构建通过；告警列表可筛选、详情可下钻、分诊可提交；无权限时按钮不可用。
- 集成：B 的 API 形状与 C 的 service 类型一致；A 的事件字段能满足 B 的告警生成。
