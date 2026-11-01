# 运行时防护采集缺口与下一批实现

- 日期：2026-11-01
- 依据：33 个 Settings Hooks、107 个 Mods 事件、OS Probe 代码审计；调研 MCP/供应链/记忆漂移。
- 结论：当前探针是“Hook 事件 + DLP + 17 条规则”，Mods 事件只落原始 spool，OS Probe 是有界采样；很多威胁不是规则没写，而是**采不到、没结构化、没关联、没跨产品执行**。

## 1. 当前采集事实

| 源 | 当前能力 | 关键限制 |
|---|---|---|
| Settings Hooks | 33 事件注册；Claude 适配器白名单字段标准化；DLP 后落 spool | 工具描述/schema、system prompt、请求正文不可见；error/response 形状不稳定 |
| Mods | 107 事件注册；插件转发；Go 侧 DLP 后整包落 spool | **未按事件结构化**，rulepack 完全不消费；tool.call/check 恒 `next(e)` |
| OS Probe | 进程/文件/网络有界采样；5/15/30s | 进程缺 argv/启动时间/UID；文件缺 PID、read/open、内容 hash；网络缺 DNS/SNI；Probe 事件不带 session/tool |
| Backend | 事件/资产/策略/告警 | 无 per-tool 资产类型；无跨端点 MCP 工具基线 |

## 2. 跨产品现状

| 产品 | 适配器 | 规则执行 | 可验证性 |
|---|---|---|---|
| Claude Code | 完整 | 17 条 rulepack 已接入 | VM 已验证 5 个控制点 |
| Codex | 完整 | **未接入 rulepack** | 已配置模型，可做 VM 端到端 |
| Cursor / Kilo / Cline / Hermes / OpenClaw / Qoder / WorkBuddy | 适配器存在 | 未接入 rulepack | 事件/控制点能力不一，需逐产品验证 |

## 3. 缺口 → 影响的防护

| 缺口 | 影响 |
|---|---|
| Mods 事件未结构化 | MCP 工具描述/参数一致性、turn/模型 usage、prompt context、subagent 委派、fs/process/http/mcp API 事件都不能用于规则 |
| 无 tool.describe 哈希基线 | MCP 描述投毒、rug pull、description 漂移无法检测 |
| 无 tools/list/schema | 工具 schema/annotations 漂移、工具遮蔽无法检测 |
| InstructionsLoaded/FileChanged 未标准化 | CLAUDE.md/memory 加载与变更无法关联，记忆投毒只能靠文件名 |
| 无会话 turn/委派链 | 目标劫持、多 Agent 委托/提权无法做序列规则 |
| 无 model/token 元数据 | 模型滥用、Denial of Wallet 无法度量 |
| OS 无 argv/read/PID 归因 | “敏感读取→外发”“真实副作用”无法由 OS 证据闭环 |
| 无出口控制/Gateway | 真实网络阻断只能标 coverage gap |

## 4. 可以现在做 vs 必须 OS/Gateway

现在可做（Agent/Backend）：

- Mods 事件结构化：tool.describe/call/check、turn.step/complete、agent.spawn、prompt.*、session.usage。
- `tool.describe` 描述哈希 + 端点基线 + 变更告警；`tools/list` 作为显式授权增强。
- CLAUDE.md/memory/Skill/插件/MCP 配置内容哈希与漂移。
- 会话序列：InstructionsLoaded/FileChanged/Subagent/Task/turn 关联。
- 模型切换、token/费用元数据（turn.complete/session.usage）。
- OS Probe 无特权增量：argv/cmdline/starttime/UID、probe 事件带 os_user/session 弱关联、inotify IN_ACCESS/IN_OPEN、工作区观察。
- 跨产品 rulepack：先 Codex，后其他 adapter。

必须 OS/Gateway：

- 实时 open/read/exec 审计（macOS ES、Linux eBPF/fanotify、Windows ETW/minifilter）。
- DNS/SNI、字节数、真实出口阻断（Network Extension/WFP/Landlock）。
- 模型请求/响应正文 DLP（Gateway）。
- 本地管理员防卸载的强保证（MDM/托管设置）。

## 5. 下一批实现（按优先级）

### M4a 跨产品规则执行

- 把 rulepack 接入 Codex adapter；stateless 规则（command/path/egress/injection/mcp/model）先通用，taint/resource 依赖会话状态再逐产品启用。
- 自保护路径按产品扩展：Claude settings/plugins、Codex `~/.codex/hooks.json`/`config.toml`、其他 adapter 安装文件。
- 能力矩阵显示“规则 × 产品”适用性，不再默认 Claude only。
- Codex VM E2E：PreToolUse deny、PermissionRequest deny、UserPromptSubmit block。

### M4b Mods 结构化与 MCP 描述哈希

- Go 侧解析 tool.describe/tool.call/tool.check/turn.*/agent.spawn/prompt.*；标准化字段入 spool，rulepack 可读。
- tool.describe 按 `(server,tool,scope)` 存描述哈希：`hash_version=mcp-tool-v1`、`scope=model_visible`、`truncated`；端点基线 0600，非权威。
- MCP 描述漂移规则：首见建基线只告警；同 tool 描述/schema 变→高优先级；未加载工具标 `not_observed`。
- Backend 增加 per-tool 资产/告警（需 `api` AssetType `mcp_tool` 或等价字段），跨端点基线。

### M4c OS Probe 无特权增量

- 进程补 cmdline/starttime/UID（Linux `/proc`，macOS libproc，Windows `CommandLineW`+`GetProcessTimes`）。
- Probe 事件补 `os_user_id`、`field_coverage`；sessionmap 暴露 client PID，按 PID/时间窗弱关联 Hook。
- 文件事件补 IN_ACCESS/IN_OPEN、工作区根；事件带 PID（Linux fanotify 需 CAP_SYS_ADMIN，先不做）。
- 明确 coverage：短命进程、受保护进程、macOS 30s 轮询、网络无 DNS/SNI。

### M4d 记忆/供应链/会话规则

- InstructionsLoaded/FileChanged 标准化；CLAUDE.md、memory、rules、AGENTS.md、Skill/插件目录 manifest 哈希。
- 供应链规则：MCP server 定义指纹、npm 包名@版本、Skill/插件 manifest 漂移。
- 会话规则：source→sink、目标劫持、多 Agent 委派链（依赖 M4b 的 turn/subagent 数据）。
- 模型用量规则：turn.complete/session.usage 元数据，token/费用阈值。

## 6. 验收原则

- 每条规则注明依赖采集源；采集缺失时只出 `coverage=not_observed`，不判安全。
- 未在真实产品验证的规则默认 observe；block 仅限已验证同步点。
- 跨产品能力矩阵逐项显示 product/version/event/action，不用 Claude 能力代表所有 Agent。
- MCP/工具哈希只证明“变了”，不证明恶意；首次基线、截断、未加载必须可见。

## 7. M4 实现状态（2026-11-01）

### M4a 跨产品规则执行：已完成

- 新增 `agent/internal/integration/ruleexec`：统一合并 DLP、rulepack、self-protection 决策与英文品牌。
- Codex adapter 接入：PreToolUse/PermissionRequest/UserPromptSubmit 同步决策；stateless 规则生效；taint/resource 传递 session/stateDir，不可用标 coverage。
- Codex 自保护：`$CODEX_HOME`、hooks.json、config.toml、项目 AGENTS.md、apply_patch 目标路径；`codex uninstall` 等命令。
- 修复跨产品 block 校验：内置规则按“任一适用产品的已验证同步点”判断，`scope.products=[codex]` 的 PreToolUse block 可发布。
- 验证：Codex 包/ruleexec/自保护单测通过；用真实 Codex PreToolUse 载荷完成 hook 进程级 deny。**真实 `codex exec` 未完成**：未信任 hooks 需要危险绕过参数，未采用。

### M4b Mods 结构化与 MCP 描述哈希：已完成（采集/基线）

- Mods 事件结构化：`ModsToolDescribe/ToolCall/ToolCheck/Turn*/AgentSpawn/Prompt*/SessionUsage`；args 只存类型/键名/大小，不存原文。
- `tool.describe` 描述哈希 `mcp-tool-v1`；端点基线 `mcp-tools.json`（0600、原子写、`(server,tool,scope)`），首见/变化/未变化；变更产生 `rt.mcp.tool_policy` finding（默认 observe，不声称同步阻断）。
- 插件 tool.describe 按 server/tool 去重节流，不再按事件名整批丢弃。
- 未验证：真实 Mods 字段形状/批量节流未在 VM 实测；无 tools/list，无法可靠判定工具消失；无 Backend per-tool 资产/跨端点基线。

### M4c OS Probe 字段：已完成（无特权增量）

- 进程补 cmdline/argv/start_time/UID/SID；进程/网络集合 diff；Probe 事件补 os_user_id/field_coverage 和 session PID 弱关联；Linux inotify 加 IN_ACCESS/IN_OPEN 与工作区根；macOS/Windows 标 polling/RDCW 无 PID。
- 修复 `FileOperation` structpb 类型导致文件事件被静默丢弃的问题。
- 验证：macOS 相关包与 smoke 通过；Linux/Windows 仅交叉编译，未实机；fanotify/FSEvents/ES/ETW/WFP 未实现；DNS/SNI 未采集；无出口阻断。

### 仍待实现

- Backend per-tool `mcp_tool` 资产、跨端点描述/schema 基线、变更告警。
- tools/list 主动采集（显式授权、无凭证外发）与 schema/annotations 哈希。
- 记忆/供应链：CLAUDE.md/memory/rules/AGENTS.md、Skill/插件目录 manifest、npm 包版本漂移。
- 会话序列：目标劫持、多 Agent 委派链、source→sink；turn/session usage 规则。
- OS 强制：ES/Network Extension、eBPF/fanotify、ETW/minifilter/WFP、Landlock。
- 网关模型请求/响应 DLP。
