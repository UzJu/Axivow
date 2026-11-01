# M5 运行时采集与规则实现计划（防止遗忘）

- 日期：2026-11-01
- 前置：M4 已完成跨产品 ruleexec、Mods 结构化、MCP 描述哈希基线、OS Probe 字段补全。见 `12-runtime-collection-gaps.md`。
- 原则：先补采集，再上规则；没有采集证据的规则只能 observe/unknown；跨产品能力不能互相冒充。

## 1. 状态

已实现：17 条内置规则；Claude/Codex 规则执行；Mods 结构化；tool.describe 哈希基线；OS Probe 字段；告警/策略/页面。

未完成：
- MCP `tools/list`/schema/annotations 与 Backend per-tool 资产、跨端点漂移。
- 记忆/供应链：CLAUDE.md、memory、rules、AGENTS.md、Skill/插件目录、npm 版本。
- 会话序列：目标劫持、多 Agent 委派链、source→sink、模型 token/费用。
- 其余 adapter 的 ruleexec 接入。
- OS 强制与 Gateway DLP。

## 2. 工作包

### M5a MCP 工具清单与 per-tool 资产

Agent：
- 新增被动采集：从配置/Mods tool.describe 生成 `mcp_tool` 资产（server/tool/hash/scope/truncated/coverage）。
- 可选主动 `tools/list`：配置开关默认关闭；stdio 不执行任意 shell、仅配置 env 键；HTTP 仅配置 URL/header 键、TLS 校验、禁重定向、超时/大小限制；失败标 auth_required/connect_failed/timeout/unsupported。
- 不采集 env/header 值、OAuth token；描述只存哈希与有界元数据。
- 资产经现有 AssetSnapshot 上报；新增 AssetType `mcp_tool`。

Backend：
- 接受 `mcp_tool` 资产；资产版本 hash/source_hash；跨端点比较；工具新增/消失/描述/schema 变化告警。
- 需要时新增 AssetType/统计/API；不新造第二套资产表。
- 不把首次观测直接判恶意；基线需人工/策略批准。

### M5b 记忆与供应链哈希

Agent：
- 扩展 discovery：CLAUDE.md、CLAUDE.local.md、`.claude/rules/*.md`、AGENTS.md、auto memory 目录；Skill/插件目录 manifest（path+size+sha256）；npm/npx 包名@版本。
- 复用现有 Asset 类型（Prompt/Skill/Plugin/MCP server）；必要时只加 metadata，不破坏 schema。
- InstructionsLoaded/FileChanged 字段标准化；按 file_path+hash+session 关联。
- 规则：记忆文件变更、Skill/插件内容漂移、npm 版本降级/@latest（先 observe，block 仅高置信同步点）。

Backend：
- 资产版本/漂移展示与告警；跨端点聚合；已知良好基线审批。

### M5c 会话序列、委派链、模型用量

Agent：
- 使用 M4b 的 `ModsTurn*`、`ModsAgentSpawn`、`ModsSessionUsage`、`ModsPrompt*` 与会话状态。
- 规则：
  - `rt.session.goal_drift`：原 prompt/计划与后续工具序列偏离（先 observe）。
  - `rt.session.delegation`：子 Agent 委派链、权限继承异常（先 observe）。
  - `rt.session.source_sink`：敏感读取→外发（已有 taint，补跨会话/委派）。
  - `rt.model.usage_budget`：token/成本/调用速率阈值。
- 新增 rule ID、params、coverage；默认 observe。

Backend/前端：
- 规则目录/参数/页面；能力矩阵按产品。

### M5d 其余 adapter 接入

- 将 `ruleexec` 接入 Cursor/Kilo/Cline/Hermes/OpenClaw/Qoder/WorkBuddy；各 adapter 只按其已验证同步点 block。
- 自保护路径按产品扩展；非同步事件只 observe。
- 每个产品能力表逐项更新；未实机验证标 unknown。

### M5e OS 强制（后续，不在本轮）

- macOS ES/Network Extension、Linux eBPF/fanotify/Landlock、Windows ETW/minifilter/WFP。
- 需要 entitlement/驱动/管理员权限；先做可行性/合规/性能原型，不伪装成已实现。

## 3. 文件所有权

| 工作包 | 允许修改 |
|---|---|
| M5a Agent | `agent/internal/discovery/mcptools/**`、`agent/internal/discovery/claudecode/mcp.go`、`agent/internal/inventory/asset.go`、`agent/internal/app/discovery.go`、测试 |
| M5a Backend | `backend/internal/inventory/**`、`backend/internal/storage/postgres/assets.go`、`backend/internal/transport/agentgrpc/assets.go`、`backend/internal/transport/http/**`、`api/openapi/axivow.yaml`、测试 |
| M5b Agent | `agent/internal/discovery/claudecode/{prompts,skills,plugins,assets}.go`、新增 memory/content 文件、`agent/internal/runtime/rulepack/**`（memory/supply 规则）、测试 |
| M5c Agent | `agent/internal/runtime/rulepack/**`（session/model 规则）、`agent/internal/app/mods.go`（只读可）、测试 |
| M5d | `agent/internal/adapter/{cursor,kilocode,cline,hermes,openclaw,qoder,workbuddy}/**`、`agent/internal/integration/ruleexec/**`、测试 |

共同：禁止 worktree/切分支/提交；保留现有改动；跨线契约先对齐；不新增依赖。

## 4. 验收

- 每条新规则有正/反例、coverage、observe/block 语义；未采集不得判安全。
- MCP 工具资产可跨端点比较；首次基线不告警为恶意。
- 记忆/供应链漂移有 hash/版本证据；不读取/上传 env/header/token 值。
- 会话规则只 observe 先行；block 仅高置信、已验证同步点。
- 其余 adapter 未实机验证的只报 unknown/observe。
- 不得把 `tools/list` 失败当工具不存在；不得把首次观测当安全。

## 5. 顺序

1. M5a Agent + Backend（MCP 工具资产/清单）——先做，当前最大缺口。
2. M5b 记忆/供应链哈希。
3. M5c 会话/委派/模型用量。
4. M5d 其余 adapter。
5. M5e OS 强制原型。

## 6. 完成状态（2026-11-01）

### M5a Agent：已完成（被动）

- `discovery/mcptools` 消费 M4b 的 `mcp-tools.json` 基线，生成 `mcp_tool` 资产；不含描述原文/env/header。
- 资产 SourceKey/AssetID 稳定；基线缺失/损坏标 coverage；mcp_tool scope `Complete=false`，不判定移除。
- 未做主动 `tools/list` 与 MCP server 执行。

### M5a Backend：已完成（资产/查询）

- proto 新增 `ASSET_TYPE_MCP_TOOL=9` 并重新生成；资产接收/版本/查询 `GET /mcp-tools`。
- 跨端点 hash variants、drift、previous_hash 查询；没有伪造漂移告警。
- 修复 tombstone：`mcp-tool:` scope 不会被完整快照自动标记 removed；移除由后续 Backend 基线/审批决定。
- 未做 per-tool 告警、tools/list、schema/annotations。

### M5b Agent：已完成（采集）

- 新增 CLAUDE.local.md、rules、AGENTS.md、auto memory、Skill/插件目录 manifest、npm/npx 版本采集；有界哈希。
- InstructionsLoaded/FileChanged 字段标准化；FileChanged matcher 覆盖记录；未改 Claude 用户配置。
- 未新增记忆/供应链规则 ID；规则与告警在 M5c/后续实现。

### M5c 会话/委派/模型用量：已完成（Agent + Backend + 页面）

- 新增 `rt.session.goal_drift`、`rt.session.delegation`、`rt.model.usage_budget`，规则总数 20。
- 会话状态扩展只读意图、委派深度/边、usage token/成本；缺数据 coverage。
- goal_drift/usage_budget 在 PreToolUse 可 observe/block；delegation 仅 observe。
- Backend 目录/参数/API/OpenAPI 与页面参数已对齐；usage_budget 在 Claude 也暂标 unknown，直到 Mods usage 实机验证。

### M5d 其余 adapter：已完成（接入，未实机验证）

- Cursor/Kilo/Cline/Hermes/OpenClaw/Qoder/Qoder-CN/WorkBuddy 已接 ruleexec。
- 七个产品设置 `RulesUnverified: true`：规则只产生 would_block/observe，不实际 deny；自保护保持 always-on（版本不可证明时除外）。
- Hermes/OpenClaw canonical 映射（terminal/exec→bash、pre_tool_call/before_tool_call→PreToolUse 等）与 Qoder/WorkBuddy 原生形状已处理。
- 产品能力矩阵进入 Backend API：仅 Claude（端到端）与 Codex（hook 级）可标 block；其余 unknown/observe，页面按产品展示，不冒充。
- 未在真实 Cursor/Kilo/Cline/Hermes/OpenClaw/Qoder/WorkBuddy 上实机验证阻断。

### 待做

- M5a 主动 tools/list、schema/annotations、per-tool 漂移告警与审批。
- 记忆/供应链漂移规则、页面、Backend 告警。
- Codex 真实 `codex exec` E2E；七个产品的 VM 验证。
- OS 强制与 Gateway DLP。

## 7. 验收原则
