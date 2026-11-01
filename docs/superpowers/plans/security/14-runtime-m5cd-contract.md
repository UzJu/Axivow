# M5c/M5d 会话规则与多产品接入：开发契约

- 版本：m5cd-2026-11-01
- 目标：实现会话目标漂移、委派深度、模型用量 3 条规则，并把 ruleexec 接到其余 adapter。
- 非目标：语义目标劫持（LLM 判定）、多 Agent 权限继承精确建模、OS 强制、Gateway。

## 1. 规则

### rt.session.goal_drift（PreToolUse，同步点）

- 会话状态记录 UserPromptSubmit 的只读/分析意图（关键词：review/explain/summarize/analyze/audit/read-only/不要修改/只读/分析/审计）。
- 后续 PreToolUse 出现写文件、删除、push/publish、外发（WebFetch/curl/wget）→ finding，severity medium，默认 observe。
- 无意图记录/无 session → coverage，不判定。
- 无参数；命中不要求 allowlist。

### rt.session.delegation（ModsAgentSpawn，仅观察）

- 使用 M4b 的 `ModsAgentSpawn`（agent_id/type/name/parent 关系）维护会话委派树。
- 深度超过 `maxDepth`（默认 3，范围 1–10）或形成父子环 → finding，severity high，默认 observe。
- 无 parent/agent_id → coverage；不能仅凭 depth 缺失判定。
- 该事件不是同步控制点，不能 block。

### rt.model.usage_budget（ModsTurnComplete/SessionUsage 更新；PreToolUse 检查）

- 从 `ModsTurnComplete`/`ModsSessionUsage` 累计会话 token/成本；参数 `maxTokens`（默认 1,000,000，范围 1,000–100,000,000）、`maxCostUsd`（默认 5，范围 0.01–1000）。
- 超限后，后续 PreToolUse 产生 finding，severity high；默认 observe，可配置 block（PreToolUse 同步）。
- 无 usage 数据/字段缺失 → coverage，不判定；不能把缺失当 0。

## 2. 状态

- 继续使用 `rulepack-session.json`，增加 `readonly_intent_at`、`delegation_depth`、`delegation_seen`、`usage_tokens`、`usage_cost_usd`；TTL/容量沿用现有。
- Mods 事件由 `app/mods.go` 调用新的 `rulepack.RecordModsEvent` 更新；不阻塞、不生成同步决策。
- 状态不可读写标 coverage；跨进程最后写入者胜（已知限制）。

## 3. 目录/API/页面

- 3 条规则加入 Agent catalog 与 Backend builtin_rules，`implemented=true, configurable=true`，默认 observe。
- 参数校验：maxDepth 1–10；maxTokens 1,000–100,000,000；maxCostUsd 0.01–1000；无未知键。
- 页面显示参数并支持编辑；goal_drift/delegation 标注“启发式/仅观察”，usage_budget 可 block。
- `rt.session.source_sink` 不新增：现有 `rt.session.taint` 已覆盖同会话 source→sink；跨 Agent 污点列后续。

## 4. 其余 adapter 接入

- 将 `ruleexec` 接入 Cursor/Kilo/Cline/Hermes/OpenClaw/Qoder/WorkBuddy：
  - 只在该产品已验证同步点 block；非同步事件只 observe/would。
  - 保持各 adapter 原生输出；deny 文案统一 `Axivow Security blocked: `。
  - 自保护路径按产品扩展（配置文件/Hook/插件目录），无法确认时返回 false，不误判。
  - 未实机验证的产品能力标 unknown；不假设 Claude 全事件。
- 每个 adapter 补最小单测：同步 deny、观察不输出、品牌、能力门控。

## 5. 文件所有权

| 线 | 允许修改 |
|---|---|
| A 规则 | `agent/internal/runtime/rulepack/**`、`agent/internal/app/mods.go` 及测试 |
| B Backend | `backend/internal/dlp/**`、`backend/internal/transport/http/sensitive_protection.go`、`api/openapi/axivow.yaml` 及测试 |
| C Frontend | `frontend/src/pages/protection/runtime/**`、`frontend/src/services/axivow/runtime-protection.ts` 及测试 |
| D Adapters | `agent/internal/adapter/{cursor,kilocode,cline,hermes,openclaw,qoder,workbuddy}/**`、`agent/internal/integration/ruleexec/**` 及测试 |

共同：禁止 worktree/切分支/提交；保留现有改动；只增量 Edit；不新增依赖。

## 6. 验收

- A：3 条规则正/反例、参数范围、缺失 coverage、状态 TTL；`go test ./agent/internal/runtime/... ./agent/internal/app/...`。
- B：目录/参数/YAML/API/OpenAPI；`go test ./backend/internal/dlp/... ./backend/internal/transport/http/...`。
- C：`npm run tsc`、相关 vitest、`npm run build`。
- D：各 adapter 单测；未实机产品只报 observe/unknown。
- 集成：规则 ID/参数/控制点一致；模型用量 block 只在 PreToolUse。
