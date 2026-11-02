# 三项遗留问题攻关报告：Skill 关联、MCP 风险核对、工具执行证据

- 日期：2026-11-02
- 范围：Skill 资产与运行时调用/告警关联、MCP 配置与清单风险核对、工具执行结果证据链
- 环境：本地 Backend（真实 PostgreSQL + VM 上报事件）、Umi 控制台 `http://127.0.0.1:8000`
- 方式：三个 subagent 并行实现，主代理统一集成共享文件（`router.go`、`api/openapi/axivow.yaml`）并完成串行测试与浏览器验收

## 1. 委派与文件所有权

| Subagent | 负责范围 | 未触碰的共享文件 |
|---|---|---|
| `skill-linkage` | Skill 双向关联后端/前端 | router、OpenAPI、go.mod、dev server |
| `mcp-risk` | MCP 风险规则、接口、页面 | router、OpenAPI、go.mod、dev server |
| `tool-evidence` | Claude Code Hook 采集、Mods classic 回退、告警执行证据 UI | backend storage/router/OpenAPI、go.mod |

主代理负责：路由注册、OpenAPI 契约、PostgreSQL 集成测试串行执行、Backend 重启、Playwright 真实验收、报告汇总。未使用 git worktree，未提交。

## 2. Skill → 运行时调用/告警

### 关联口径

- **Skill → 调用**：按 `asset_id` 读取 Skill 名称与 `state='observed'` 的终端集合；只在这些终端匹配 `PreToolUse` 且 `normalized_fields->>'tool_name'='Skill'`、`tool_input->>'skill'` 与资产名称**精确相等**的事件；事件与资产都上报产品时产品必须一致。
- **告警 → Skill**：优先用告警 `scope.runtime_session_id` 解析内部会话，失败时回退原生会话 + 端点；读取该会话内 Skill 调用名称，再在同一端点已观测 Skill 资产中精确匹配。
- 同名多资产/多产品全部列出并标记 `ambiguous`，不自动选择；未匹配名称单独返回并说明原因。
- 固定返回匹配依据和边界说明：“同会话出现同名 Skill 调用不代表该 Skill 导致了本告警”。

### 新增接口

- `GET /api/v1/assets/{id}/runtime-invocations?limit=&offset=`（`runtime:read`）
- `GET /api/v1/runtime/alerts/{alertID}/related-skills?limit=`（`runtime:read`）

### 前端

- Skill 检测详情新增“运行时调用记录”，按会话展示终端、Agent 产品、会话状态（进行中/已恢复/已结束）、最近调用、次数、关联告警，并深链会话与告警；空态明确“未发现可确认的运行时调用，不代表未使用”。
- 告警“关联调查”新增“关联 Skill 资产”，展示匹配资产、安装路径、匹配依据、歧义候选与未匹配名称；空态说明可能原因。

### 验证

用可控、可复现的测试事件向真实告警会话写入一次 `PreToolUse` / `tool_name=Skill` / `skill=release-notes-helper` 事件（该 Skill 在告警终端确有 `state='observed'` 安装）：

- Skill → 调用：返回 1 个会话，终端 `kye的虚拟机`，Claude Code，调用 1 次，关联告警 1 条，`tool_use_id` 正确。
- 告警 → Skill：返回 matched `release-notes-helper`，安装路径 `/Users/kye/.claude/skills/release-notes-helper/SKILL.md`，证据包含 `tool_input.skill=release-notes-helper`、产品一致、同终端已观测同名资产。
- 清理测试事件后，两个接口恢复空态；测试事件残留计数为 0。

## 3. MCP 配置与清单风险核对

### 明确边界

实现的是**基于已观测配置与工具清单的风险核对**，不是代码级静态扫描：不读取工具描述原文、不执行工具、不做代码审计。页面和接口均明确声明未覆盖项。

### 规则

| rule_id | 严重度 | 依据 |
|---|---|---|
| `mcp.server.unapproved` | 中危 | 资产未批准（治理缺口，不等于已隔离） |
| `mcp.server.remote_transport` | 中危 | `transport` 为 sse/http/streamable-http |
| `mcp.server.unpinned_runner` | 中危 | 启动命令使用 npx/uvx/bunx 且无可见精确版本 |
| `mcp.tool.definition_drift` | 高危 | 同一 server/tool/scope 存在多个定义哈希 |
| `mcp.tool.definition_changed` | 中危 | 当前哈希与历史版本不同 |
| `mcp.tool.risky_capability` | 高/中危 | 工具名分词命中 exec/shell/credential/delete/upload 等能力词（名称启发式） |
| `mcp.inventory.coverage_gap` | 提示 | 覆盖缺口、工具清单截断或延迟采集 |

所有 finding 携带真实证据、规则依据与局限；没有工具观测时 `tool_inventory=not_observed`，不输出“无风险”；`risk_level=none` 也只表示“未命中当前规则”。

### 新增接口

- `GET /api/v1/mcp-servers/risk?q=&agent_product=&endpoint_id=&endpoint_hostname=&limit=&offset=`（`assets:read`）
- `GET /api/v1/mcp-servers/{id}/risk`（`assets:read`）

### 前端

MCP 列表新增“风险核对”列；详情抽屉新增“风险核对”页签，展示风险等级、规则、证据、规则依据、局限和未知盲区；保留“资产与使用”页签。

### 真实数据结果

当前 4 个 MCP Server：

- `antd`：高危，4 条规则（高风险能力名、未批准、未固定运行器、采集缺口）。
- `codegraph`：中危，2 条规则（未批准、未固定运行器）。
- `playwright`：中危，5 条规则。
- `ida-pro-mcp`：中危，2 条规则（远程 SSE、未批准）；工具清单未观测，页面明确提示 `mcp.tool.*` 规则未执行。

### 额外修正

- 修正 `npx pkg@latest`、`pkg@^1.2.3`、`pkg@1.2` 被误判为“已固定版本”的问题；现在只接受完整 `major.minor.patch`（可带预发布/构建后缀），并补充了表驱动测试。
- 修正 MCP 风险表 `rowKey` 使用 antd 已废弃的 index 参数导致的 Console 错误。
- 修正“工具清单未观测”提示中把工具层面 unknown 误写成总体 unknown 的文案。

## 4. 工具执行结果证据链

### 发现的真实缺陷

1. **MCP 工具 Hook 事件整条丢失（高）**：Claude Code 2.1.274+ 的 `mcp_server` 是 `{name, source}` 对象，原实现声明为 `string`，导致 MCP 的 PreToolUse/PostToolUse/PostToolUseFailure 输入解析失败，事件、DLP 和策略评估全部不执行且无告警。已改为 `json.RawMessage`，兼容字符串和对象。
2. **Mods `classic.<Event>` 回退无法关联工具结果（中）**：事件名保留 `classic.*`、工具字段只在嵌套 payload、`NativeToolID` 为空，导致会话 trace 和告警无法按 `tool_use_id` 配对。已规范化事件名、提升工具字段并写入 `NativeToolID`，仍经过 DLP 脱敏。

### 审计结论

- `PostToolUseFailure` 省略 matcher 与 `"*"` 等价，可收到全部工具失败事件；已加回归测试锁定 matcher 不得收窄。
- `tool_use_id`、`tool_response`、`error`、`is_interrupt`、`duration_ms` 归一化正确；失败事件不伪造 `tool_response`。

### 前端四种证据状态

复用真实 `GET /sessions/{id}/trace` 的 `trace_profiles`、`events`、`events_truncated`：

| 状态 | 判定 | 文案边界 |
|---|---|---|
| 产品不回执 | Profile 已声明但无 tool_end 事件 | 不代表未执行 |
| PreToolUse 已见但未回执 | 有 tool_start 无 tool_end | 可能仍在执行/权限拒绝/未上报/超出窗口 |
| 已采集 Post 但无返回 | 有 tool_end，无 `tool_response`/`error` | 不代表成功或失败；无敏感权限时标“内容不可见” |
| 已采集返回 | 有 tool_end 且有返回 | 成功/失败分别展示 |

另区分：未读取、读取中、读取失败、事件窗口截断、缺少 `tool_use_id`、产品未声明 Profile。匹配支持 `native_tool_id`、`tool_use_id`、`call_id`。

### VM 验证

- VM：`10.211.55.9`，Claude Code 2.1.316，macOS 27.2（arm64）。
- 部署新 Agent 并重启 LaunchDaemon，策略版本 `rev-2-b35f50dc57d3`，Mods bridge 已启动。
- **真实 Claude Code 工具调用未完成**：VM 配置的模型代理对工具定义返回 422（`unknown variant tool_definition`），无法完成工具调用；未使用绕过权限模式的方式继续。
- 改用官方文档 stdin 形状驱动已部署 Hook 二进制（隔离 spool）：
  - `PostToolUse`：`native_tool_id=toolu_vm_ok_20261102`，`tool_response` 含 stdout/stderr/interrupted，`duration_ms=12`。
  - `PostToolUseFailure`：`native_tool_id=toolu_vm_fail_20261102`，`error="Exit code 1"`，无 `tool_response`。
  - MCP `PreToolUse`：`mcp_server={"name":"memory","source":"user"}` 完整保留，修复前会整条解析失败。
- 未向真实 spool/Backend 注入合成事件，因此 Backend 入库与控制台展示的端到端往返未在 VM 上验证；本地控制台用现有真实事件验证了“已采集返回”和“缺少 tool_use_id”两种状态。

## 5. 变更文件

后端新增：

- `backend/internal/runtime/skill_linkage.go`
- `backend/internal/storage/postgres/skill_linkage.go`、`skill_linkage_test.go`
- `backend/internal/transport/http/skill_linkage.go`、`skill_linkage_test.go`
- `backend/internal/inventory/mcp_risk.go`、`mcp_risk_test.go`
- `backend/internal/storage/postgres/mcp_risk.go`
- `backend/internal/transport/http/mcp_risk.go`、`mcp_risk_test.go`

后端修改：

- `backend/internal/transport/http/router.go`（4 条路由）
- `api/openapi/axivow.yaml`（2 组 paths + 7 个 schemas）

Agent：

- `agent/internal/adapter/claudecode/hook.go`、`hook_test.go`、`settings_test.go`
- `agent/internal/app/mods.go`、`mods_classic_test.go`

前端：

- `frontend/src/services/axivow/skill-linkage.ts`
- `frontend/src/services/axivow/mcp-risk.ts`
- `frontend/src/pages/skills/detail/runtime-invocations.tsx`、`index.tsx`
- `frontend/src/pages/runtime/alerts/related-skills.tsx`、`investigation.tsx`
- `frontend/src/pages/runtime/alerts/execution-evidence.ts`、`execution-evidence.test.ts`、`overview.tsx`
- `frontend/src/pages/runtime/alerts/index.test.tsx`（补充 umi mock 的 request）
- `frontend/src/pages/mcp/risk.tsx`、`index.tsx`

## 6. 验证结果

- `go build ./...`：通过。
- `go test ./backend/internal/inventory ./backend/internal/runtime ./backend/internal/transport/http`：通过。
- `go test ./backend/internal/storage/postgres -run 'TestSkillRuntimeInvocationsLinkage|TestAlertRelatedSkillsLinkage'`：通过。
- `go test ./agent/internal/adapter/claudecode ./agent/internal/app`：通过。
- `npx tsc --noEmit`：通过。
- `npx vitest run`：18 个文件、204 个用例全部通过。
- `npx biome check`（本轮 18 个前端文件）：通过。
- `npx antd lint`（`mcp`、`runtime/alerts`、`skills/detail`）：0 issues。
- `npm run build`：exit 0。
- OpenAPI YAML 解析：通过（74 paths、133 schemas）。
- Backend 已用新二进制重启，4 条新路由实际可访问；前端 dev server 已恢复并只保留一个实例。
- Playwright 真实验收：MCP 风险列/页签、Skill 运行时调用记录（正向与清理后空态）、告警关联 Skill、执行结果“已采集返回”与“缺少 tool_use_id”状态均通过；其余执行证据状态由 12 个解析单测覆盖。相关页面 Console 0 error。
- 测试事件已删除，残留计数 0。

## 7. 仍未解决与真实限制

- **Skill 关联仍不等于因果**：只证明“同会话调用了同名且同终端已观测的 Skill”，不能证明该 Skill 导致告警；Skill 名称缺失、资产未观测、名称不一致时只能显示未匹配。
- **MCP 风险核对不是代码扫描**：工具描述原文未落库，无法做描述语义分析；`unpinned_runner` 受 Target 通常不含参数的限制；`risky_capability` 是名称启发式；未覆盖实现代码漏洞、实际调用行为、凭证与数据流、远程服务端实现。
- **工具执行证据仍受产品能力限制**：PostToolUseFailure 对执行前校验失败、权限拒绝、用户取消不触发；非 classic Mods 事件没有独立工具结果事件；Trace API 只返回最近 1000 条事件；空返回与采集失败在无敏感读权限时不可区分。
- **VM 未完成真实 Claude Code 工具调用**：模型代理 422 导致无法执行工具；仅用官方 stdin 形状验证了 Hook 二进制。完整端到端仍需可用的模型代理或可用工具调用的 VM 环境。
- **既有 Biome 格式问题**：`skills/detail` 下 6 个既有文件（disposition-modal、finding-trace、findings-panel、presentation、report-summary、restore-modal）存在既有格式/import 排序问题，不属于本轮改动，未修改。
- **服务状态**：本地 Backend 与前端 dev server 由本会话启动/重启，仍在运行。
