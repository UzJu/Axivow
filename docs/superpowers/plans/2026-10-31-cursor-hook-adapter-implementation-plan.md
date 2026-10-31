# Cursor Hook Adapter 实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 让 Axivow Endpoint Agent 通过 Cursor Hooks beta 采集 Cursor 会话事件，并在已验证的 deny 控制点上执行本地 DLP 与策略阻断，把 Cursor 事件纳入平台会话、Trace 与审计。

**Architecture:** 复用现有 `integration.Adapter`/`HookHandler`、`runtime.Decide`、DLP、spool、`installfile`、`hookcmd` 与按产品注册的事件目录；新增 `agent/internal/adapter/cursor`，负责 Cursor 原生事件解析、camelCase 输出协议和 `hooks.json` 增量安装：**用户级 `~/.cursor/hooks.json` 与项目级 `<workspace>/.cursor/hooks.json` 默认同时安装**，同一事件按身份去重。Cursor 与 Claude Code 的 hook 协议不同（事件名、字段、阻断语义、Windows 执行方式），只共享通用核心，不共享产品实现。Backend 事件白名单与 Span Profile 属于跨模块契约变更，单独作为可延后任务。

**Tech Stack:** Go 1.26.10、标准库 `encoding/json`、现有 YAML 配置、PostgreSQL（无需新迁移）、React 现有 Trace 页面（无新增前端组件）。

**Spec:** [Cursor Hooks 官方文档](https://cursor.com/docs/agent/hooks)、[Third-Party Hooks](https://cursor.com/docs/reference/third-party-hooks)、[Cursor 1.7 Changelog](https://cursor.com/changelog/1-7)、[Agent 分发与 Hooks 设计](../../architecture/agent-distribution-and-hooks.md)、[Codex Hook Adapter 计划](2026-10-31-codex-hook-adapter-implementation-plan.md)（结构与通用基础设施先例）。

## 调研结论（计划的前提）

以下事实于 2026-10-31 由官方文档、Cursor 3.22.12 本机资源包只读分析和社区报告交叉核对。标注「社区」的项未经官方确认，实现前需实机复核；标注「本机」的项来自本机静态分析，不是官方契约。

| 事实 | 结论 | 依据 |
| --- | --- | --- |
| Hooks 状态 | **beta**，Cursor 1.7（2025-09-29）引入；`hooks.json` 顶层 `version` 必填（使用 `1`）；“3.0 起缺失 `version` 则整个文件静默不加载”为社区/待实机确认 | 官方 changelog 1-7；官方文档；社区/本机（待实机复核） |
| 事件目录 | 官方 21 个 camelCase 事件：`sessionStart`、`sessionEnd`、`preToolUse`、`postToolUse`、`postToolUseFailure`、`subagentStart`、`subagentStop`、`beforeShellExecution`、`afterShellExecution`、`beforeMCPExecution`、`afterMCPExecution`、`beforeReadFile`、`afterFileEdit`、`beforeSubmitPrompt`、`preCompact`、`stop`、`afterAgentResponse`、`afterAgentThought`、`beforeTabFileRead`、`afterTabFileEdit`、`workspaceOpen` | 官方文档 |
| 配置来源 | 项目 `.cursor/hooks.json`、用户 `~/.cursor/hooks.json`、企业（macOS `/Library/Application Support/Cursor/hooks.json`，Linux/WSL `/etc/cursor/hooks.json`，Windows `C:\ProgramData\Cursor\hooks.json`）、Team dashboard、Plugin；优先级 Enterprise → Team → Project → User → Plugin | 官方文档 |
| 合并语义 | 同事件所有匹配 hook 执行并合并响应（执行顺序与并发性官方未说明，标 `unknown`）：`deny > ask > allow`；`user_message`/`agent_message` 拼接；`followup_message` 等取最后响应（低优先级可覆盖高优先级） | 官方文档 |
| 条目 schema | `command` 必填；`type` 为 `command`/`prompt`；`timeout` 单位秒，默认仅写「platform default」；`loop_limit` 默认 5；`failClosed` 默认 false；`matcher` 为正则，空串或 `*` 匹配全部 | 官方文档 |
| stdin 公共字段 | `conversation_id`、`generation_id`、`model`、`model_id`、`model_params`、`hook_event_name`、`cursor_version`、`workspace_roots`、`user_email`、`transcript_path` | 官方文档 |
| 会话标识 | `conversation_id` 跨轮稳定；`generation_id` 每条用户消息变化；`sessionStart`/`sessionEnd` 的 `session_id` 自 3.2.16+ 出现、可缺失，存在时等于 `conversation_id`；`workspaceOpen` 省略这些字段 | 官方文档；本机/release notes（3.2.16+，待实机复核） |
| 输出协议 | 权限类：`permission: allow\|deny`、`user_message`、`agent_message`；`preToolUse` 另有 `updated_input`；`beforeSubmitPrompt` 用 `continue: false`；`stop`/`subagentStop` 用 `followup_message` | 官方文档 |
| 退出码与失败语义 | `0` 读取 JSON；`2` 阻断；其他非零 fail-open；**权限类 hook 在 JSON 非法或 schema 不匹配时即使 `failClosed:false` 也阻断**；`failClosed:true` 时崩溃、超时、无输出也阻断 | 官方文档 |
| 阻断实际语义 | 官方称 `ask` 被接受但不强制；论坛（含 Cursor 员工回复）与 3.22.12 资源包显示 `ask`/`allow` 无实际效果，**只有 `deny` 生效** | 官方文档；社区/本机（待实机复核） |
| 项目 hooks 信任 | 项目 hooks 仅在受信任工作区加载；官方称 Workspace Trust 默认关闭（即默认打开仓库即视为受信） | 官方文档；本机（待实机复核） |
| 三方导入 | Settings → Agents → Third-Party Imports 默认开启，Cursor 读取 `.claude/settings.local.json`、`.claude/settings.json`、`~/.claude/settings.json` 并映射为 Cursor 事件；优先级从高到低为 Enterprise → Team → Project → User，三个 `.claude` 来源低于所有 Cursor 来源（Claude project local/project 低于 Cursor user，Claude user 最低）；`Notification`、`PermissionRequest` 不支持 | 官方 third-party-hooks 文档 |
| 运行表面 | 官方只给出配置路径证据；逐表面（Desktop/CLI/Windows/云代理）支持度未给出完整矩阵，统一标 `unknown`；社区记录 Windows 桌面端通过 PowerShell 管道执行、云代理可能仅支持 command hooks 与 project/team/enterprise 来源 | 官方文档（配置路径）；社区/本机（待实机复核） |
| CLI | `cursor-agent` 2026-01 起支持部分 hooks 事件（session、stop、pre-compaction、subagent）；`-p` 模式社区报告缺 `stop`/`beforeSubmitPrompt` | 官方 CLI changelog；社区 |
| 交付保证 | 无重试、去重或补偿；社区报告队列消息跳过 `beforeSubmitPrompt`/`afterAgentResponse`/`stop`、后台子 Agent 的 `subagentStop` 不触发、启动竞态不重放 | 社区 |
| 输入内容 | `after*` 看到原始文件内容与完整终端输出；`beforeReadFile` 的 `content` 可能写入本地 Hooks 调试日志（即使 deny） | 官方文档；社区 |
| 安全事件 | Lumia 报告 BugBot 评审 fork PR 时 checkout 并执行攻击者 `hooks.json`，构成 RCE，Cursor 以 informational 关闭 | 社区（安全报告，需独立验证） |
| 默认超时 | 官方未给出具体秒数，只写「platform default」 | 官方文档 |
| 版本字段 | `session_id` 自 3.2.16 出现；`parent_agent_id`/`child_conversation_id` 等字段仍在增加 | 本机；官方 release notes |

**对方案的直接影响：** Axivow 只把 `preToolUse`、`subagentStart`、`beforeShellExecution`、`beforeMCPExecution`、`beforeReadFile`、`beforeTabFileRead`、`beforeSubmitPrompt` 当作可阻断控制点；其中只有 `preToolUse` 支持 `updated_input` 改写。Cursor 的 `ask` 不作为审批手段，Axivow 永远不输出 `ask`。事件无交付保证，平台不得把“没有收到事件”解读为“没有发生”。项目级 hooks 是主安装载体，其加载依赖工作区受信状态，必须由能力表如实报告。

### 关键分歧与待实机验证

| 分歧点 | 官方口径 | 社区/本机口径 | 计划采取的姿态 |
| --- | --- | --- | --- |
| `ask`/`allow` 是否生效 | 接受但不强制 | 实际只认 `deny` | 只输出 `deny`；能力表标 `ask: unsupported` |
| Workspace Trust 默认值 | 项目 hooks 仅在受信任工作区加载 | 默认关闭信任功能，仓库 hooks 默认执行 | 项目级为主安装载体；受信/未受信两种工作区都实机验证，能力表标 `hook:workspace_trust` |
| 非法 JSON 的失败方向 | 权限类 hook 阻断 | Windows BOM/编码导致解析失败时曾静默放行（旧版本） | 解析器容忍 BOM；输出只写一次完整 JSON |
| CLI 事件矩阵 | 未给完整矩阵 | `-p` 缺 `stop`/`beforeSubmitPrompt` | CLI 逐事件标 `unknown`，直到实机确认 |
| 默认超时 | platform default | 社区观察约 60s | Axivow 显式写 `timeout`，不依赖默认值 |

## 设计决策

1. **用户级与项目级同时安装（与 Claude Code adapter 的既有用户级行为对齐，并补齐项目级）。** 用户级 `~/.cursor/hooks.json` 提供全局覆盖；项目级 `<workspace>/.cursor/hooks.json` 让策略随仓库生效。`integrations.cursor.scope`（默认 `both`）可选 `project`/`user` 只装一层。Cursor 会执行所有来源的匹配 hook，同一事件可能触发两次；adapter 在写 spool 前按原生事件身份去重（见决策 15），但两个进程仍各自输出决策，保证合并结果与执行顺序无关。项目根来自 `integrations.cursor.project_roots`，为空时使用 `discovery.workspace_roots`。不写企业/Team 路径（只检测并报告），不修改 `~/.claude/settings*.json`。
2. **所有权标记用命令参数 `--managed-by axivow`。** 与 Codex adapter 相同，不向 `hooks.json` 写入任何自定义元数据；`main.go` 接受并忽略该参数（若 Codex Task 6 已实现，直接复用）。
3. **只输出 `deny`，不输出 `allow`/`ask`。** `ask` 不可靠；`allow` 在多来源合并中会削弱其他 hook 的判定。Observe 模式输出空。`preToolUse` 的 `redact` 是唯一例外：输出 `permission:"allow"` + `updated_input`，且仅在 Block 模式、能生成合法 `updated_input` 时使用，否则降级为 `deny`。
4. **`failClosed` 默认 false，可配置。** Cursor 默认 fail-open；设为 true 会在 Agent 崩溃/超时/无输出时阻断全部受管操作，有“锁死 IDE”的可用性风险。计划默认 false，并在 `configs/agent.yaml` 注释与能力表显式暴露当前值；安全关键部署（尤其 `beforeMCPExecution`）建议开启，Task 10 实机验证两种取值。
5. **事件目录只注册官方 21 个，名称保持 camelCase。** 不同产品的事件名不互译：策略必须使用 `scope.products: ["cursor"]` + Cursor 原生事件名。`sessionStart`/`sessionEnd` 等 fire-and-forget 事件只注册为 Observe。
6. **同步控制点注册 7 个，可改写点只注册 `preToolUse`。** `beforeShellExecution` 没有 `updated_input`；`beforeSubmitPrompt` 的 `continue:false` 只能整条阻止、不能改写，且社区报告可通过重试绕过。
7. **会话身份不依赖 `generation_id` 配对。** `NativeSessionID = conversation_id`（缺失时退回 `session_id`）；`generation_id` 作为普通字段上报，不用于跨事件配对（IDE 与 CLI 语义不一致）。`NativeToolID = tool_use_id` 或 `tool_call_id`；`NativeAgentID = subagent_id`。
8. **`transcript_path` 只记录路径、不读文件。** `user_email` 不进入字段表、不上报（最小数据原则），原始载荷保留但由 DLP 统一脱敏。
9. **安装必须保留式合并。** `hooks.<event>` 是数组，条目可能混有用户与插件条目；按 `--managed-by axivow` 识别自有条目，未知字段原样回写，`version` 保持 `1`，写入加锁、备份、原子替换，卸载不删除整个文件。读取容忍 UTF-8 BOM。
10. **三方导入冲突显式处理。** Cursor 默认会把 Axivow 写给 Claude Code 的 hooks 当作 Cursor hooks 执行，造成重复事件与错误决策。Claude Code hook handler 增加形状保护：stdin 存在 Cursor 独有的 `cursor_version`（含 sessionStart/sessionEnd 同时带 `session_id` 的情况），或存在 `conversation_id` 且不存在 `session_id` 时，静默退出 0、不记录、不决策；Cursor adapter 能力表报告 `hook:conflict:third_party_import`。
11. **版本门槛 `3.0.0`。** 只有 3.0+ 保证 `version:1` 语义与当前事件集；低于门槛时 `hook:runtime`、`hook:install:project`、`hook:install:user` 标 `unsupported`，不写 `hooks.json`。逐事件用 `NativeSince` 标注字段/事件引入版本。
12. **action 与 execution_status 分开。** Cursor 不返回“策略已生效”确认。`action` 使用 `denied`/`redacted`/`detected`/`would_block`/`would_redact`（`would_block`/`would_redact` 是 action，不是 execution_status）；`execution_status` 使用 `emitted_deny`/`emitted_redact`/`not_applied`，不使用 `enforced`。`failClosed:true` 下超时阻断由 Cursor 完成、Axivow 无法观测，记为 `not_applied` 并注明“由 Cursor failClosed 生效”。
13. **表面先报 `unknown`。** Cursor hook 进程没有可靠的 Desktop/CLI 区分信号；`DetectSurfaceFor("cursor")` 返回 `unknown`，同时把共享事件 Schema 的 `surface` 枚举补上 `unknown`（当前枚举只有 `cli/desktop/vs-code/os-probe`，而运行时已会返回 `unknown`，这是既有的不一致）。
14. **项目级安装的仓库影响必须可见可撤销。** 只增量管理带 `--managed-by axivow` 的条目；Axivow 新建的 `.cursor/` 目录与 `hooks.json` 在卸载后若为空则删除。不修改 `.gitignore`/`.git/info/exclude`；安装状态记录 `git_tracked`（`git ls-files` 可判定时）并暴露给能力与安装结果，提醒该文件可能随仓库提交。命令使用 `ExePath` 绝对路径；团队共享要求各端点的 Agent 安装路径一致，路径缺失时按 `fail_closed` 语义处理。
15. **跨来源重复事件去重。** 用户级与项目级同时安装时，同一事件会被两个 hook 进程各上报一次。写 spool 前用 `(conversation_id, generation_id, hook_event_name, tool_use_id/tool_call_id)` 的 SHA-256 作为键；当两个 tool id 都缺失时，键还必须并入载荷判别字段（`command`、`file_path`、`tool_name`、`tool_input` 的规范化哈希），避免同一 generation 内两次不同的 shell/读取/MCP 操作被合并。在 `cursor-dedupe.jsonl` 中查询并登记：TTL 10 秒、文件锁、有界条目数；命中则跳过 spool 写入，stdout 决策照常输出。去重只影响事件记录，不影响阻断。

## 范围与非目标

- **范围内：** Cursor 事件采集、本地 DLP、spool 上报、7 个 deny 控制点、`preToolUse` 输入改写、用户级与项目级 `hooks.json` 安装/卸载/完整性（默认双层）、逐事件能力与版本门槛、三方导入冲突防护、Cursor Kill Switch 进程匹配、Backend 事件白名单产品化与 Span 映射。
- **范围外：** 企业/Team hooks 安装（只检测报告）、prompt 型 hook、`postToolUse.updated_mcp_tool_output`（MCP 结果改写，P1 再评估）、`stop`/`subagentStop` 的 `followup_message` 续跑、云代理接入、Cursor 插件/扩展分发。
- **不做：** 修改用户仓库内 `.cursor/` 之外的文件、修改 Cursor 设置（含 Third-Party Imports 开关）、读取 `transcript_path` 指向的文件、采集 `user_email`、为 Cursor 引入新的第三方依赖。

## Global Constraints

- Agent 配置只从显式 YAML 读取；禁止 `os.Getenv`/`LookupEnv` 读取 Axivow 配置。`CURSOR_PROJECT_DIR`、`CURSOR_VERSION` 等仅作为第三方产品环境观察。
- 新增可部署参数（超时、`fail_closed`、改写开关）必须同时进入 YAML schema、`configs/agent.yaml`、范围校验与 `agent/CLAUDE.md`；adapter 内不得硬编码。
- 安装器只增量管理带 `--managed-by axivow` 的条目；保留用户条目、未知字段与顺序；写入加锁、备份、原子替换；卸载不得删除整个文件。项目级安装遵守同一规则，且不改写仓库其他文件；Axivow 新建的空 `hooks.json`/空 `.cursor` 目录在卸载后清理。
- 观察不得标成阻断；策略下发、adapter 决策、端点执行结果三者分开记录。无事件不等于安全。
- 事件离开端点前完成凭证脱敏；无法解析的原载荷丢弃而不是原样上报；`transcript_path` 只记录路径。
- Cursor hook 的 stdin 全部视为不可信内容：限读 1 MiB，解析失败写 coverage gap，不把未检查内容上报。
- 代码分析使用 codegraph（若根索引缺失，用定向 Read/Grep 并在评审中说明）；Go 代码 `gofmt`；每个 Task 合入前运行 `go test ./agent/...`、`go vet ./agent/...` 和目标构建。
- 所有构建、单元测试、夹具校验与实机验证只在测试虚拟机（10.211.55.9）执行；禁止在宿主 Mac 安装 Agent/Cursor 或运行 Agent 测试。验证入口：`/Users/kye/.axivow-vm/vm-verify.sh`（同步当前 worktree 到 VM 后执行）。
- 涉及 `api/`、`backend/` 的改动遵循 `docs/architecture/development-workflow.md` 的契约先行与单写者规则。
- Cursor Hooks 仍为 beta：所有依赖的行为在实现时（而非本计划撰写时）重新对照官方文档核实；官方未确认的结论必须标 `unknown`。

## File Structure

| 路径 | 责任 |
| --- | --- |
| `agent/internal/adapter/cursor/adapter.go` | Descriptor、`CursorHome`、版本探测、InstanceID |
| `agent/internal/adapter/cursor/hook.go` | HookEvent 解析、normalize、决策输出、`HandleHook`、spool 记录 |
| `agent/internal/adapter/cursor/hooksfile.go` | `~/.cursor/hooks.json` 保留式读取、合并、安装、卸载、完整性 |
| `agent/internal/adapter/cursor/capabilities.go` | 版本门槛、逐事件能力、冲突与 failClosed 状态 |
| `agent/internal/adapter/cursor/testdata/hooks/` | 官方 21 个事件的 stdin 夹具 |
| `agent/internal/discovery/cursor/` | Cursor 资产与配置只读发现（preview） |
| `agent/internal/integration/cursor.go` | 实现 `integration.Adapter` 与 `HookHandler`，按 scope 装配项目级/用户级安装路径 |
| `agent/internal/integration/integration.go` | `InstallOptions`/`UninstallOptions` 增加 `Workspaces`；`DefaultAdapters()` 注册 `NewCursor()` |
| `agent/internal/runtime/catalog.go` | 注册 cursor 事件、同步点、可改写点 |
| `agent/internal/runtime/dlp.go` | `cursorKnownFieldNames` 与 `KnownFieldNamesFor("cursor")` |
| `agent/internal/runtime/surface.go` | `DetectSurfaceFor("cursor")` |
| `agent/internal/adapter/types.go` | 新增 `CapabilityPendingReview` 状态常量 |
| `agent/internal/adapter/hookcmd/quote.go` | 新增 `PowerShellQuote`（Windows 走 PowerShell） |
| `agent/internal/adapter/claudecode/hook.go` | Cursor 形状 stdin 的三方导入保护 |
| `agent/internal/config/config.go`、`configs/agent.yaml` | `integrations.cursor` 配置与校验 |
| `agent/internal/runtime/sessionmap.go`、`agent/internal/app/commands.go` | Kill Switch 按产品匹配进程；安装/卸载时传递 workspace roots |
| `api/events/v1/runtime-event.schema.json` | `surface` 枚举补 `unknown`（契约评审） |
| `backend/internal/dlp/policy.go` | 产品化事件白名单 |
| `backend/internal/runtime/spans.go` | Cursor Span Profile |
| `docs/architecture/cursor-adapter-hooks.md` | 契约（Task 1 产出） |
| `test/integration/cursor_hook_test.go` | 夹具驱动的端到端链路 |

---

## Task 1: 冻结 Cursor Hook 契约与测试夹具

**Files:**
- Create: `docs/architecture/cursor-adapter-hooks.md`
- Create: `agent/internal/adapter/cursor/testdata/hooks/{session_start,session_end,pre_tool_use,post_tool_use,post_tool_use_failure,subagent_start,subagent_stop,before_shell_execution,after_shell_execution,before_mcp_execution,after_mcp_execution,before_read_file,after_file_edit,before_submit_prompt,pre_compact,stop,after_agent_response,after_agent_thought,before_tab_file_read,after_tab_file_edit,workspace_open}.json`
- Create: `agent/internal/adapter/cursor/testdata/hooks/README.md`
- Modify: `docs/architecture/agent-distribution-and-hooks.md` §6

**Interfaces:**
- Produces: 每个事件的 stdin 夹具与期望 stdout golden；后续 Task 直接引用。

- [ ] **Step 1: 写契约文档。** 固定事件表（21 个、camelCase）、matcher 语义、stdin 公共与事件字段、输出契约、退出码与失败语义、安装来源与信任、版本门槛。把「官方明确」与「社区/本机」分列，并写明抓取日期。
- [ ] **Step 2: 写字段表。** 公共字段与每事件附加字段逐项标注 required/optional、是否进入 `RuntimeEvent.Fields`、是否进入 `KnownFieldNamesFor("cursor")`；明确 `transcript_path` 不读取、`user_email` 不采集。
- [ ] **Step 3: 生成 21 个夹具。** 每个夹具包含该事件全部文档字段；`README.md` 给出逐夹具 golden 输出（空输出 / `permission:"deny"` / `continue:false` / `permission:"allow"` + `updated_input`）。
- [ ] **Step 4: 更新总设计文档 §6。** 把「Cursor 尚未接入」改为指向新文档，并写明 P0 范围与 beta 风险。
- [ ] **Step 5: 评审。** 对照官方页面逐字段确认；确认社区结论只出现在“风险/待验证”节，不写进契约。

**验证：** `python3 -m json.tool` 逐个校验夹具；文档内部链接可达。

---

## Task 2: 通用运行时注册 Cursor 事件、字段与表面

**Files:**
- Modify: `agent/internal/runtime/catalog.go:44-63`
- Modify: `agent/internal/runtime/dlp.go:60-83`
- Modify: `agent/internal/runtime/surface.go:18-27`
- Modify: `agent/internal/adapter/types.go:27-31`
- Test: `agent/internal/runtime/catalog_test.go`、`dlp_test.go`、`surface_test.go`（无则新建）

**Interfaces:**
- Produces:
  - `var cursorEvents = []string{...21 个 camelCase...}`
  - `var cursorSynchronousEvents = []string{"preToolUse", "subagentStart", "beforeShellExecution", "beforeMCPExecution", "beforeReadFile", "beforeTabFileRead", "beforeSubmitPrompt"}`
  - `RegisterProductEvents("cursor", cursorEvents, cursorSynchronousEvents)`、`RegisterProductRedactable("cursor", "preToolUse")`
  - `var cursorKnownFieldNames []string`（清单以契约 §4.4 为唯一来源，Task 4 不得另行枚举）
  - `func KnownFieldNamesFor("cursor") []string`
  - `func DetectSurfaceFor("cursor") string` → `"unknown"`
  - `adapter.CapabilityPendingReview CapabilityState = "pending_review"`
- Consumes: 现有 `RegisterProductEvents`、`synchronousEventForAllProducts`、`redactableEventForAllProducts`。

- [ ] **Step 1: 写失败测试。** `TestCursorCatalogRegistersOfficialEvents` 断言 21 个事件可见、`PreToolUse`（PascalCase）不在目录；`TestCursorSynchronousEvents` 断言恰好 7 个；`TestCursorRedactableOnlyPreToolUse` 断言 `beforeShellExecution` 不可改写；`TestCursorKnownFieldNames` 断言字段集与契约 §4.4 一致；`TestCursorPolicyRequiresExplicitProducts` 断言未写 `scope.products` 的 `cursor` 事件 deny 规则被拒绝；`TestCapabilityPendingReview` 断言新常量存在且序列化为 `pending_review`。
- [ ] **Step 2: 运行确认失败。** `go test ./agent/internal/runtime/ -run 'TestCursor|TestCapabilityPendingReview' -v`。
- [ ] **Step 3: 实现注册。** 在 `catalog.go` 增加 `cursorEvents`/`cursorSynchronousEvents` 并在 `init()` 注册；`dlp.go` 增加 `cursorKnownFieldNames` 与 case；`surface.go` 增加 cursor 分支返回 `unknown`；`types.go` 增加状态常量。
- [ ] **Step 4: 运行回归。** `go test ./agent/internal/runtime/ ./agent/internal/adapter/... -v`。
- [ ] **Step 5: 提交。** `git commit -m "feat(agent): register cursor hook event catalog"`。

**注意：** 不得修改 Claude Code 与 Codex 的既有注册结果；`knownEventForAnyProduct` 的语义保持不变。

---

## Task 3: Cursor adapter 骨架与只读发现

**Files:**
- Create: `agent/internal/adapter/cursor/adapter.go`
- Create: `agent/internal/discovery/cursor/discover.go`
- Create: `agent/internal/integration/cursor.go`
- Modify: `agent/internal/integration/integration.go:145-154`（`DefaultAdapters`）
- Test: `agent/internal/adapter/cursor/adapter_test.go`、`agent/internal/discovery/cursor/discover_test.go`

**Interfaces:**
- Produces:
  - `func CursorHome(home string) string` → `filepath.Join(home, ".cursor")`；官方文档未提供自定义配置目录环境变量，不读取环境变量（实机确认后再扩展）
  - `func HooksPath(home string) string` → `filepath.Join(CursorHome(home), "hooks.json")`
  - `func CursorInstanceID(home string) string` → `"cursor-" + 8 字节 SHA-256`
  - `func DetectVersion(home string) (string, string)`：先 `cursor-agent --version`，再 macOS 读取 `/Applications/Cursor.app/Contents/Info.plist` 的 `CFBundleShortVersionString`；都失败返回 `("", reason)`
  - `func Capabilities(home string) []adapter.Capability`（Task 7 前只报告 `cursor.version`、`discovery:assets`）
  - `func Discover(ctx context.Context, opts Options) inventory.Snapshot`：`~/.cursor/hooks.json`、`~/.cursor/mcp.json`、`~/.cursor/extensions/*`（仅清单）、项目 `.cursor/rules/**`、`.cursor/mcp.json`、`AGENTS.md`
  - `integration.NewCursor()` 实现 `Adapter`，`Paths` 返回 `SettingsPath=HooksPath(home)`（`scope` 含 `user` 时使用）、`ProductStatePath=<axivowStateDir>/cursor-integration.json`；项目级路径由 `Install` 根据 `Workspaces` 计算
- Consumes: `adapter.Descriptor`、`inventory.Snapshot`、Codex adapter 的版本探测与实例 ID 模式。

- [ ] **Step 1: 写失败测试。** 临时 home 下构造 `.cursor/hooks.json`、`mcp.json`、项目 `.cursor/rules` 与 `AGENTS.md`，断言 Discover 返回带 `cursor` 前缀的资产；`DetectVersion` 用假 `cursor-agent` 脚本覆盖成功/失败；`CursorInstanceID` 不与 claude/codex 冲突；`Paths` 解析正确。
- [ ] **Step 2: 运行确认失败。** `go test ./agent/internal/adapter/cursor/ ./agent/internal/discovery/cursor/ -v`。
- [ ] **Step 3: 实现。** 按 Codex adapter 的结构实现，资产 `ID`/`source_scope` 带 `cursor` 前缀；发现是只读且不上传文件内容（规则与 MCP 配置作为资产证据上传，与现有 Codex discovery 行为一致）。
- [ ] **Step 4: 注册。** `DefaultAdapters()` 增加 `NewCursor()`；补齐 `adapter_test.go` 与 `integration_test.go` 的产品数量断言。
- [ ] **Step 5: 运行。** `go test ./agent/... -v && go build ./agent/cmd/axivow-agent`。
- [ ] **Step 6: 提交。** `git commit -m "feat(agent): add cursor adapter discovery"`。

---

## Task 4: Cursor HookEvent 解析、normalize 与决策输出

**Files:**
- Create: `agent/internal/adapter/cursor/hook.go`（类型、解析、normalize）
- Create: `agent/internal/adapter/cursor/output.go`（决策输出结构与 `writeDecision`）
- Test: `agent/internal/adapter/cursor/hook_test.go`、`output_test.go`（按职责拆分，单文件不超过约 500 行）

**Interfaces:**
- Produces:
  - `type HookEvent`：公共字段 + `Extra map[string]json.RawMessage` 保留未知顶层字段；`json.RawMessage` 保留 `tool_input`/`tool_output`/`updated_input` 等
  - `func parseHookEvent(data []byte) (HookEvent, error)`：先剥离 UTF-8 BOM
  - `func normalize(e HookEvent) adapter.RuntimeEvent`
  - `func writeDecision(w io.Writer, e HookEvent, d runtime.Decision, redacted json.RawMessage) error`
- 输出结构按事件拆型，避免 `permission` 与 `continue` 混用：

```go
type permissionOutput struct {
    Permission   string          `json:"permission,omitempty"`
    UserMessage  string          `json:"user_message,omitempty"`
    UpdatedInput json.RawMessage `json:"updated_input,omitempty"`
}

type promptSubmitOutput struct {
    Continue    bool   `json:"continue"`
    UserMessage string `json:"user_message,omitempty"`
}
```

- **决策映射（必须逐条实现）：**

| 事件 | 策略结果 | stdout |
| --- | --- | --- |
| `preToolUse` | allow / 无规则 | 空输出 |
| `preToolUse` | deny | `{"permission":"deny","user_message":reason}` |
| `preToolUse` | redact（Block 模式且 `updated_input` 合法） | `{"permission":"allow","updated_input":{...}}` |
| `preToolUse` | redact，但 `tool_input` 非对象或序列化失败 | `permission:"deny"`，reason 说明无法安全改写 |
| `subagentStart` | deny | `permission:"deny"` + `user_message` |
| `beforeShellExecution` / `beforeMCPExecution` | deny | `permission:"deny"` + `user_message` |
| `beforeReadFile` | deny | `permission:"deny"` + `user_message` |
| `beforeTabFileRead` | deny | `permission:"deny"` |
| `beforeSubmitPrompt` | deny | `{"continue":false,"user_message":reason}` |
| 其他 14 个事件 | 任意 | 空输出（Observe） |

所有输出都不设置 `agent_message`（契约 §5.3）；`permissionOutput` 不声明该字段。

- 字段映射到 `RuntimeEvent`：
  - `NativeSessionID = conversation_id`，缺失时 `session_id`；`SessionSource` 分别记 `conversation_id`/`session_id`
  - `NativeToolID = tool_use_id`（缺失时 `tool_call_id`）；`NativeAgentID = subagent_id`；`cursor_version` 映射 `RuntimeEvent.ProductVersion`，`NativeSchemaVersion` 不设置
  - `Fields` 与 `KnownFieldNamesFor("cursor")`：按契约 §4.2 逐事件映射，契约 §4.4 是唯一字段清单，Task 4 不再手写枚举
  - 不进入 Fields：原生 ID（`conversation_id`/`session_id`/`tool_use_id`/`tool_call_id`/`subagent_id`）、`hook_event_name`、`cursor_version`、`transcript_path`、`agent_transcript_path`、`user_email`；`model_params` 按契约 §4.1 进入 `Fields` 与 `KnownFieldNamesFor`

- [ ] **Step 1: 写失败测试。** 用 Task 1 夹具逐事件覆盖决策表；额外覆盖：未知字段保留、`tool_input` 非对象、BOM 前缀、`workspaceOpen` 缺 `conversation_id`、`user_email` 不出现在 Fields、`transcript_path` 不读取、`beforeSubmitPrompt` 输出 `continue:false`、其他事件零输出。
- [ ] **Step 2: 运行确认失败。** `go test ./agent/internal/adapter/cursor/ -run TestHook -v`。
- [ ] **Step 3: 实现解析与 normalize**，`KnownFieldNamesFor("cursor")` 必须与 normalize 实际产生的字段完全一致（用测试断言夹具字段并集）。
- [ ] **Step 4: 实现 writeDecision。** 只在 Block 模式输出 `deny`；`redact` 必须基于 DLP 脱敏后的 `tool_input`；任何序列化失败降级 `deny`。
- [ ] **Step 5: 运行。** `go test ./agent/internal/adapter/cursor/ -v`。
- [ ] **Step 6: 提交。** `git commit -m "feat(agent): parse cursor hook events and emit deny decisions"`。

---

## Task 5: HandleHook、spool 记录与三方导入保护

**Files:**
- Modify: `agent/internal/adapter/cursor/hook.go`
- Modify: `agent/internal/adapter/cursor/output.go`
- Create: `agent/internal/adapter/cursor/event.go`
- Modify: `agent/internal/runtime/decision.go`（`emissionStatus` 增加 `cursor` 分支 → `emitted_deny`/`emitted_redact`；否则默认 `not_applied`）
- Modify: `agent/internal/adapter/claudecode/hook.go:82-107`
- Modify: `agent/internal/adapter/claudecode/hook_test.go`
- Test: `agent/internal/adapter/cursor/hook_test.go`、`event_test.go`

**Interfaces:**
- Produces:
  - `func HandleHook(stdin io.Reader, stdout io.Writer, p runtime.Policy, spoolPath, agentInstanceID string) error`
  - `func isCursorPayload(raw []byte) bool`（Claude handler 使用）：存在 Cursor 独有的 `cursor_version`，或存在 `conversation_id` 且不存在 `session_id`
  - `func dedupeKey(e HookEvent) string`、`func claimEvent(spoolPath, key string) (fresh bool, err error)`：去重文件 `cursor-dedupe.jsonl` 与 spool 同目录，文件锁 + 10 秒 TTL + 有界条目
- Consumes: `runtime.ScrubFieldsFor("cursor", ...)`、`runtime.Decide`、`runtime.DecisionLabelsFor("cursor", ...)`（需 `decision.go` 的 `emissionStatus` 增加 cursor 分支）、`runtime.AppendEventRecord`、`runtime.RecordSessionPID`。

- [ ] **Step 1: 写失败测试。** `TestHandleHookRedactsAndRecords` 断言 spool 不含测试密钥、含 `_axivow_dlp`、coverage 完整、`agent_product="cursor"`；`TestHandleHookDenyOutput` 断言 deny JSON；`TestHandleHookParseFailureRecordsGap` 断言畸形 JSON 写 `AxivowCoverageGap` 且 stdout 为空；`TestHandleHookOversizeTruncates`；`TestSessionIdentityFallback` 覆盖 conversation_id → session_id → synthetic；`TestClaudeHandlerIgnoresCursorPayload` 断言 Claude handler 对 Cursor 形状 stdin 返回 nil 且不写 spool；`TestDuplicateAcrossScopesRecordsOnce` 断言两次相同事件只写一条记录、两次都输出决策；`TestDedupeExpires` 断言超过 TTL 的同一键再次记录。
- [ ] **Step 2: 运行确认失败。**
- [ ] **Step 3: 实现 HandleHook。** 限读 1 MiB → 剥离 BOM → 解析（失败写 coverage gap）→ normalize → `ScrubFieldsFor("cursor")` → `Decide` → `claimEvent` 去重 → 写 spool（观测事件 + `AxivowPolicyDecision`，`SessionSource` 取 `sessionIdentity` 的来源）→ 写决策。Raw 必须由**原始 stdin 字节**经 `ScrubJSONWith` 生成，不得重新 marshal `HookEvent`（会丢失 `Extra`）；`decision.go` 的 `emissionStatus` 增加 `cursor` 分支。流程顺序参考 `claudecode/hook.go:82-108`；去重命中时仍计算并输出决策。
- [ ] **Step 4: 实现三方导入保护。** `claudecode.HandleHook` 在解析前调用 `isCursorPayload`，命中时直接返回 nil（不读策略、不写 spool、不输出）。记录一条本地诊断日志，不产生运行时事件。
- [ ] **Step 5: 运行。** `go test ./agent/internal/adapter/cursor/ ./agent/internal/adapter/claudecode/ -v`。
- [ ] **Step 6: 提交。** `git commit -m "feat(agent): record cursor hook events with third-party import guard"`。

---

## Task 6: 配置与用户级/项目级 `hooks.json` 安装/卸载/完整性

**Files:**
- Modify: `agent/internal/config/config.go`（`IntegrationsConfig`，若 Codex Task 6 已引入则扩展）
- Modify: `configs/agent.yaml`
- Modify: `agent/CLAUDE.md`
- Create: `agent/internal/adapter/cursor/hooksfile.go`
- Modify: `agent/internal/adapter/hookcmd/quote.go`、`quote_test.go`
- Modify: `agent/internal/integration/integration.go`（`InstallOptions`/`UninstallOptions` 增加 `Workspaces []string`）
- Modify: `agent/internal/app/commands.go`（安装/卸载时传入配置的 workspace roots）
- Modify: `agent/internal/adapter/cursor/adapter.go`、`agent/internal/integration/cursor.go`
- Modify: `agent/cmd/axivow-agent/main.go`（`--managed-by`，若 Codex 已支持则复用）
- Test: `agent/internal/adapter/cursor/hooksfile_test.go`

**Interfaces:**
- Produces:
  - `type HookScope string`：`HookScopeProject`、`HookScopeUser`
  - `type HookOptions struct { TimeoutSeconds int; FailClosed bool; Scope HookScope }`
  - `func ProjectHooksPath(root string) string` → `filepath.Join(root, ".cursor", "hooks.json")`
  - `func InstallHooks(path, exePath, configPath string, opts HookOptions) error`
  - `func UninstallHooks(path string) error`
  - `func VerifyHooks(path, expectedHash string) (string, error)` → `ok`/`missing`/`modified`/`foreign`
  - `func ResolveProjectRoots(configured []string) []string`：去重、只保留存在的目录、跳过状态目录
  - `func hookcmd.PowerShellQuote(s string) string`
  - `integration.Cursor` 实现 `HandleHook`；`Install` 按 scope 写用户级文件与/或每个项目根一个文件，状态文件记录 `scope`、`user_path` 与 `projects[]`
- 配置：

```yaml
integrations:
  cursor:
    enabled: true
    scope: both                    # both | project | user；默认双层，事件按身份去重
    project_roots: []              # 为空时使用 discovery.workspace_roots
    hook_timeout_seconds: 10       # 1–120；Cursor 默认值文档未给出，必须显式写
    fail_closed: false             # true 时崩溃/超时也阻断，存在锁死 IDE 的风险
    redact_allow_updated_input: true
```

- 安装条目（写入每个项目根；`scope=user` 时只写 `~/.cursor/hooks.json`；Windows 命令为 PowerShell 语法）：

```json
{
  "version": 1,
  "hooks": {
    "preToolUse": [
      {
        "command": "'/path/axivow-agent' hook --config '/etc/axivow/agent.yaml' --agent cursor --event preToolUse --managed-by axivow",
        "timeout": 10,
        "failClosed": false
      }
    ]
  }
}
```

- [ ] **Step 1: 写失败测试。** `scope=both` 同时写入用户级与项目级；多项目根安装；保留项目文件既有用户 hook、未知字段与 `version`；重复安装幂等；升级原地替换命令；`scope` 从 `both` 切到 `project` 时用户级清理且不重复；卸载只删自有条目并保留其他事件；Axivow 新建的空 `hooks.json` 与空 `.cursor` 目录被删除；损坏 JSON 返回 error 且不覆盖原文件；带 UTF-8 BOM 的文件可读写；缺失 `version` 且仅有 `hooks` 时补 `version:1`，含未知顶层字段时拒绝并报告；配置超范围被拒绝；PowerShell 引号覆盖含空格/单引号路径。
- [ ] **Step 2: 运行确认失败。** `go test ./agent/internal/adapter/cursor/ -run TestHooksFile -v`。
- [ ] **Step 3: 实现配置与项目根解析。** `integrations.cursor` 默认值、范围校验（timeout 1–120）；`project_roots` 为空时使用 `discovery.workspace_roots`（沿用现有展开规则）；根不存在时跳过并写入状态 `skipped[]`；`enabled=false` 时 `Install` 不写任何文件，hook 子命令检测到禁用后直接退出 0（保留发现与能力上报，能力表标明 disabled）。
- [ ] **Step 4: 实现保留式解析与原子写。** 顶层 `map[string]json.RawMessage`，`hooks` 用 `map[string][]json.RawMessage`；只解析含自有标记的条目，其余原样写回；通过 `installfile.Update` 写入；命令构造用 `hookcmd.ShellQuote`/`PowerShellQuote`；路径参数化，项目级与用户级共用同一实现。
- [ ] **Step 5: 实现完整性与仓库可见性。** 安装时把期望命令的 SHA-256 写入 `cursor-integration.json`（记录 `scope`、`projects[]`、`git_tracked`）；**该文件不含密钥，权限 0644、目录 0755，与策略缓存一致，保证以普通用户运行的 hook 能读取 root 安装时写的状态**；`VerifyHooks` 区分 `ok`/`missing`/`modified`/`foreign`；`git` 可用时用 `git -C <root> ls-files --error-unmatch .cursor/hooks.json` 判定跟踪状态，不可用记 `unknown`；不修改 `.gitignore`。
- [ ] **Step 6: 装配。** `integration.Cursor.Install` 检查版本门槛与 `enabled` 后按 scope 安装（`both` 时用户级与项目级都写）；`InstallOptions.Workspaces` 由 app 从配置注入；**被禁用或版本不足而跳过安装时，必须保留上一轮状态的 `user_path`/`projects[]`，确保后续 `Uninstall` 仍能清理已写入的条目**；**安装期版本探测瞬时失败时保留上一轮 `product_version`/`hooks_hash`，不得清空为不可用**；`Uninstall` 按状态记录清理已安装路径（项目目录已不存在时记录诊断并跳过）；`HookGate` **不得每个 hook 重新探测版本**，应读取安装状态中的 `product_version`，门禁拒绝时写入 coverage gap；`HandleHook` 委托 adapter。
- [ ] **Step 7: 运行。** `go test ./agent/... && go vet ./agent/... && go build ./agent/cmd/axivow-agent`。
- [ ] **Step 8: 提交。** `git commit -m "feat(agent): install cursor hooks at project scope"`。

---

## Task 7: 能力上报、版本门槛与冲突状态

**Files:**
- Create: `agent/internal/adapter/cursor/capabilities.go`
- Modify: `agent/internal/adapter/cursor/adapter.go`（移除内联能力）
- Modify: `agent/internal/adapter/cursor/event.go`（状态写入 `last_hook_event_at`）
- Test: `agent/internal/adapter/cursor/capabilities_test.go`

**Interfaces:**
- Produces:
  - `func Capabilities(home string) []adapter.Capability`
  - 常量 `minHooksVersion = "3.0.0"`
  - 状态文件字段：`installed_at`、`last_hook_event_at`、`hooks_hash`、`integrity`、`fail_closed`
- 能力条目：
  - `cursor.version`：探测到的版本或 `unknown`
  - `discovery:assets`：`supported`（只读发现）
  - `hook:install:project` / `hook:install:user`：版本 ≥ 3.0、`enabled` 且 scope 包含该层时 `supported`，否则 `unsupported` + reason（项目层无可用根时 reason 说明）
  - `hook:workspace_trust`：项目 hooks 是否在当前工作区加载，实机确认前标 `unknown`
  - `hook:runtime`：未收到首个事件时 `pending_review`；收到后 `supported`；版本不足 `unsupported`
  - 线上映射：`pending_review` 不在 proto 能力枚举中，`toProtoCapabilities` 必须映射为 `CAPABILITY_STATE_UNKNOWN` 并在 reason 中写明“等待首个 Cursor hook 事件”；不新增 proto 枚举值（避免共享契约变更）。
  - `hook:enforce:<event>`（7 个）：actions `observe`、`block`；`preToolUse` 另加 `redact`；`ask` 标 `unsupported`
  - `hook:observe:<event>`（其余 14 个）：`observe`
  - `hook:surface:desktop` / `hook:surface:cli`：`unknown`（逐表面实机确认前，不把 CLI 能力外推）；`hook:surface:cloud`：`unsupported`（官方说明云代理无用户级 hooks 与 session 事件）
  - `hook:conflict:third_party_import`：`supported`（已防护）/`unknown`（无法判断）
  - `hook:fail_closed`：`on`/`off` 的 reason 文本

- [ ] **Step 1: 写失败测试。** 假 `cursor-agent` 输出覆盖 2.9.0 / 3.0.0 / 3.22.12 / 无法探测；断言 `hook:install:project`、`hook:install:user` 随 scope 变化；`hook:runtime` 状态；未收到事件时 `pending_review`；写入 `last_hook_event_at` 后变 `supported`；integrity 四态；`ask` 为 `unsupported`；`hook:workspace_trust` 为 `unknown`。
- [ ] **Step 2: 运行确认失败。**
- [ ] **Step 3: 实现**版本解析与能力表；事件来源版本用 `NativeSince`。
- [ ] **Step 4: 运行。** `go test ./agent/internal/adapter/cursor/ -v`。
- [ ] **Step 5: 提交。** `git commit -m "feat(agent): report cursor hook capabilities and version gate"`。

---

## Task 8: Kill Switch 按产品匹配进程

> 若 Codex 计划 Task 8 已合入，本 Task 只增加 `cursor` 的产品匹配与测试；否则先完成通用产品化。

**Files:**
- Modify: `agent/internal/runtime/sessionmap.go`（`SessionPID.Product`）
- Modify: `agent/internal/app/commands.go:184-268`
- Create: `agent/internal/procinspect/resolve.go`（父进程链解析，含可注入枚举器）
- Create: `agent/internal/procinspect/procinspect_darwin.go`、`procinspect_linux.go`、`procinspect_windows.go`（各平台 Probe 枚举器）
- Modify: `agent/internal/adapter/claudecode/hook.go`、`agent/internal/adapter/codex/event.go`、`agent/internal/adapter/cursor/event.go`（记录解析后的产品进程 PID；解析失败不记录 hook 自身 PID）
- Test: `agent/internal/app/commands_test.go`、`agent/internal/runtime/sessionmap_test.go`、`agent/internal/procinspect/resolve_test.go`

**Interfaces:**
- Produces:
  - `func MatcherFor(product string) func(platform.Process) bool`：`cursor` 匹配 basename 等于（忽略大小写）`cursor`、含 `Cursor`，或含 `cursor-agent`；`claude-code` 匹配 `claude`；`codex` 匹配 `codex`；未知产品返回 nil
  - `func ResolveProductPID(product string, startPID int, enumerate func(context.Context) ([]platform.Process, error)) (int, bool)`：从 startPID 沿 PPID 向上最多 8 层，返回首个匹配产品进程；未命中返回 `(0,false)`
  - `func DefaultEnumerator() func(context.Context) ([]platform.Process, error)`（每平台 build tag 实现）
  - `func RecordSessionPID(spoolPath, sessionID, product string, pid int) error`；历史记录无产品时按 `claude-code` 兼容
- 会话记录只写入解析到的产品进程 PID；未解析到时不记录 PID（会话级 kill 明确报“无可终止进程”），绝不把 `axivow-agent hook` 自身 PID 当作产品进程。

- [ ] **Step 1: 写失败测试。** Cursor 会话记录产品 PID 后可被会话级 kill 终止；不误杀同名无关进程；端点级 kill 覆盖三个产品；载荷带产品时与会话记录不一致则跳过；历史无产品记录按 `claude-code`；父进程链 synthetic 测试（深度 2 命中、未命中返回 false）；Linux 小写 `cursor` 精确匹配。
- [ ] **Step 2: 运行确认失败。**
- [ ] **Step 3: 实现**产品匹配、父进程链解析与三处 adapter 的 PID 记录；动作载荷缺产品时使用会话记录中的产品；未知产品明确报错。
- [ ] **Step 4: 运行。** `go test ./agent/internal/app/ ./agent/internal/runtime/ ./agent/internal/procinspect/ ./agent/internal/adapter/... -v`。
- [ ] **Step 5: 提交。** `git commit -m "feat(agent): match cursor processes in kill switch"`。

---

## Task 9: Backend 事件白名单与 Span Profile（需契约评审）

> **前置：** 修改 `api/` 与 `backend/` 前先按 `docs/architecture/development-workflow.md` 完成接口评审；`surface` 枚举补 `unknown` 属于共享 Schema 变更，必须与前端 Trace 展示同步确认。

**Files:**
- Modify: `api/events/v1/runtime-event.schema.json:37-41`（`surface` 枚举补 `unknown`）
- Modify: `backend/internal/dlp/policy.go:22-39`（`KnownEventsFor(product)`）
- Create: `backend/migrations/00017_runtime_event_native_ids.sql`（`native_agent_id`、`native_tool_id`）
- Modify: `backend/internal/runtime/runtime.go`（`Event`/`StoredEvent` 增加原生 ID）
- Modify: `backend/internal/transport/agentgrpc/events.go`（映射 `NativeAgentId`/`NativeToolId`）
- Modify: `backend/internal/storage/postgres/runtime.go`（写入与回读新列）
- Modify: `backend/internal/runtime/spans.go`（`RegisterSpanProfile`/`BuildSpans`；超过 ~500 行时把 profile/配对辅助拆到 `span_profile.go`）
- Create: `backend/internal/runtime/span_profile.go`（`SpanProfile`、注册表、原生 ID 配对辅助）
- Modify: `backend/internal/transport/http/runtime.go`（Trace 返回原生 ID）
- Test: `backend/internal/dlp/policy_test.go`、`backend/internal/runtime/spans_test.go`、`backend/internal/transport/agentgrpc/events_test.go`

**Interfaces:**
- Produces:
  - `func dlp.KnownEventsFor(product string) []string`、`func dlp.SynchronousEventsFor(product string) []string`；旧 `KnownEvents()` 保留为 `claude-code` 包装
  - `runtime.Event`/`runtime.StoredEvent` 增加 `NativeAgentID`、`NativeToolID`
  - `func runtime.RegisterSpanProfile(product string, p SpanProfile)`；Cursor profile：turn 起于 `beforeSubmitPrompt`、止于 `stop`；工具配对 `preToolUse`/`postToolUse` 按 `tool_use_id`；子代理 `subagentStart`/`subagentStop` 按 `subagent_id`
  - `BuildSpans(product, sessionID string, events []StoredEvent, decisions []Decision) []Span`

- [ ] **Step 1: 写失败测试。** 策略校验接受 `cursor` 的 21 个事件、拒绝未知事件；无 `scope.products` 的 cursor deny 在 **observe 与 block 两种模式** 都被拒绝（与 Agent `ParsePolicyYAML` 一致），observe 下同步点的 deny 仍接受；Claude 行为不变；gRPC 事件映射保留原生 ID；Cursor Span 用 `conversation_id` 配对，工具按 `tool_use_id` 配对，缺 ID 时退回事件序并标 `unknown`；`subagentStop.status=error` 标 error。
- [ ] **Step 2: 运行确认失败。**
- [ ] **Step 3: 实现**产品化白名单、原生 ID 迁移/存储/传输与 Span Profile；`agent_product` 字段已存在，只新增 `native_agent_id`、`native_tool_id` 两列（编号接 00016）。
- [ ] **Step 4: 验证。** `go test ./backend/... && go vet ./backend/...`。
- [ ] **Step 5: 提交。** `git commit -m "feat(backend): accept cursor runtime events and build spans"`。

---

## Task 10: 端到端验证与验收

**Files:**
- Create: `test/integration/cursor_hook_test.go`
- Modify: `docs/architecture/cursor-adapter-hooks.md`（验收记录）

- [ ] **Step 1: 夹具链路测试。** 从 `testdata/hooks/pre_tool_use.json` 读取 → `HandleHook` → 断言 deny JSON 与 spool 记录（`agent_product="cursor"`、`native_event_name="preToolUse"`、native id、无密钥）。
- [ ] **Step 2: 安装往返测试。** 在临时工作区与临时 home 上分别执行 `scope=both` 安装 → 校验两处文件、`version:1`、完整性状态与 `projects[]` → `UninstallHooks` → 校验用户内容原样保留、空文件/空目录被清理；带 BOM 的文件同样通过。
- [ ] **Step 3: 三方导入测试。** 构造 Cursor 形状 stdin 走 Claude handler，断言零事件、零输出。
- [ ] **Step 4: 实机验收（macOS Cursor 3.22.12 + 测试端点）。** 安装 Agent，确认 `~/.cursor/hooks.json` 与每个配置工作区的 `.cursor/hooks.json` 都被生成且保留用户条目；在受信与未受信工作区各验证一次 hooks 是否加载；在 Cursor 中执行一次 shell 命令、一次 MCP 调用、一次文件读取、一次提示发送，确认事件到达 Backend、Trace 可见，**且双层安装下每个操作只出现一条事件记录**；分别验证 `fail_closed:false` 与 `true` 下的 deny 行为。
- [ ] **Step 5: 失败路径验收。** 畸形 JSON（权限类 hook 应被 Cursor 阻断、Axivow 记录 coverage gap）、Agent 崩溃（`fail_closed:false` 放行且记 `not_applied`；`true` 阻断且注明由 Cursor 生效）、hooks.json 被篡改（integrity=`modified`）、版本 2.9（不安装）。
- [ ] **Step 6: 跨平台验证。** Windows 桌面端验证 PowerShell 引号与 BOM；记录结果或明确标注未验证。
- [ ] **Step 7: 全量验证。** `go test ./... && go vet ./... && go build ./agent/cmd/axivow-agent`。
- [ ] **Step 8: 提交。** `git commit -m "test: cover cursor hook adapter end to end"`。

---

## 风险与开放问题

| 风险 | 影响 | 缓解 |
| --- | --- | --- |
| Cursor Hooks 仍是 beta，协议可能变化 | 实现随时失效 | 契约文档记录抓取日期与版本；能力表按版本门槛；实机回归 |
| `ask`/`allow` 语义官方与社区不一致 | 误以为可实现人工审批 | 只输出 deny；能力表标 `ask: unsupported` |
| 默认 fail-open | 崩溃/超时后策略静默失效 | `fail_closed` 可配置；能力表暴露取值；失败记 `not_applied` |
| `failClosed:true` 锁死 IDE | 可用性事故 | 默认 false；文档与验收覆盖两种取值 |
| 项目级 hooks 默认执行（社区） | 恶意仓库 RCE | 项目级文件只维护自有标记条目；安装结果暴露 `git_tracked`；文档提示 Workspace Trust 与提交评审 |
| 双层安装导致同一事件执行两次 | 重复事件记录、双倍开销 | 按事件身份去重（决策 15）；决策输出保持幂等 |
| scope 切换或项目目录移除 | 残留或旧位置继续触发 | 状态记录 `scope`/`user_path`/`projects[]`；卸载按记录清理 |
| 三方导入导致重复事件/错误决策 | 同一操作重复上报、Claude adapter 误判 | Claude handler 形状保护；能力表冲突项 |
| 无事件交付保证 | 平台误判“无风险” | 能力与文档明示；不把缺失当安全 |
| `generation_id` 语义不一致 | 跨事件配对错误 | 不用它配对；以 `conversation_id` + `tool_use_id` 为准 |
| `beforeSubmitPrompt` 可重试绕过 | 阻断不彻底 | 能力表标 `block` 但注明可绕过；不作为唯一防线 |
| 事件输入含完整文件与终端输出 | DLP 压力与敏感数据落盘 | 1 MiB 限制、深度脱敏、调试日志不记录原文 |
| Windows PowerShell 引号/BOM | hook 无法执行或静默失败 | `PowerShellQuote`、BOM 容忍、实机验收 |
| `hooks.json` 被用户/其他工具改写 | 安装失效或重复 | 完整性状态 `ok/missing/modified/foreign` |
| Cursor 自动重载配置文件 | 写入竞态 | `installfile` 加锁、备份、原子替换 |
| Surface 枚举不含 `unknown` | 事件被后端拒绝或误标 | Schema 补 `unknown`（Task 9，契约评审） |
| CLI/云代理事件矩阵未确认 | 覆盖范围误报 | 逐表面标 `unknown`/`unsupported` |

**仍需实机确认（实现时必须复核）：**

1. `ask`/`allow` 是否仍无实际效果；`beforeShellExecution` 的 `ask` 是否弹审批。
2. Workspace Trust 默认值，以及用户级 hooks 是否无需逐 hook 信任。
3. 权限类 hook 在 JSON 非法时是否无条件阻断。
4. `cursor-agent` 各表面的事件支持矩阵，尤其 `-p` 与 ACP。
5. `timeout` 的实际默认秒数与超时后的合并行为。
6. 是否存在 stdout 大小限制或未知事件名校验。
7. Privacy Mode 与团队/企业策略是否禁用 hooks。

## 交付顺序与并行边界

```text
Task 1 契约冻结
  ├─ Task 2 运行时注册 ─ Task 4 解析/决策 ─ Task 5 spool/保护 ┐
  ├─ Task 3 骨架/发现 ──────────────────────────────────────┼─ Task 6 安装 ─ Task 7 能力 ─ Task 10 验收
  ├─ Task 8 Kill Switch（依赖 Task 5 的 PID 记录）──────────┘
  └─ Task 9 Backend（契约评审后，可与 4–7 并行设计）
```

- Task 2 与 Task 3 无依赖，可并行；不修改同一文件。
- Task 4 依赖 Task 2 的注册与字段接口；Task 5 依赖 Task 4；Task 6 依赖 Task 3 与 Task 5；Task 7 依赖 Task 6。
- Task 8 只改 `app/commands.go` 与 `sessionmap.go`，可与 Task 6/7 并行。
- Task 9 不与 Task 1 同批合入；先评审 Schema 枚举与 REST 语义。实机验收（Task 10）要求 Task 9 的 `surface` 枚举已合入，否则 `unknown` 表面事件可能被后端拒绝。

## 验收标准

- Cursor 事件能在 Backend Trace 中按产品、事件名、conversation、工具调用正确呈现。
- 7 个 deny 控制点在实机验证中确实阻止对应操作；其余事件只观察。
- `preToolUse` 的 redact 只在 Block 模式且能生成合法 `updated_input` 时输出 allow；其他情况显式 deny。
- 项目级 `<workspace>/.cursor/hooks.json` 与用户级 `~/.cursor/hooks.json` 安装/卸载幂等（默认 `scope=both`），保留用户条目与未知字段；切换 scope 不残留、不重复；版本不足时拒绝安装并说明原因。
- 双层安装下同一操作只产生一条事件记录（去重生效），且两次 hook 输出决策一致。
- 三方导入场景下 Claude Code handler 不处理 Cursor 形状输入，不产生重复事件。
- Cursor 会话可被 Kill Switch 按产品终止，且不误杀其他进程。
- 所有失败路径记录为 `not_applied` 或 coverage gap，不出现“已阻断”的错误结论。
