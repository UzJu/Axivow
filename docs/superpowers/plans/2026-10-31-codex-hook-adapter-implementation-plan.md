# Codex Hook Adapter 实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 让 Axivow Endpoint Agent 在 OpenAI Codex CLI 上具备运行时事件采集、本地 DLP 和已验证控制点阻断/改写能力，并把 Codex 事件纳入平台会话与审计。

**Architecture:** 复用现有 `integration.HookHandler`、`runtime.Policy/Decide`、DLP、spool 和 helper IPC；新增独立的 `agent/internal/adapter/codex` hook 实现，负责 Codex 原生事件解析、Codex 输出协议和 `~/.codex/hooks.json` 增量安装。通用运行时只做按产品注册的泛化，不改动 Claude Code 行为。Backend 侧补齐运行时事件产品字段与 Span Profile，属于跨模块契约变更，单独作为可延后任务。

**Tech Stack:** Go 1.26.10、标准库 `encoding/json`、现有 TOML 只读解析（`github.com/BurntSushi/toml`）、PostgreSQL 迁移、React 现有 Trace 页面（无新增前端组件）。

**Spec:** [Codex hooks 官方文档](https://learn.chatgpt.com/docs/hooks)、[Codex hooks 源码](https://github.com/openai/codex/tree/main/codex-rs/hooks)、[Agent 分发与 Hooks 设计](../../architecture/agent-distribution-and-hooks.md)、[首阶段实现细节](../../architecture/phase-1-implementation-details.md)。

## 评审修正摘要

初版计划经三路评审（事实核对、安全、完整性）后修正了以下关键问题：

| 初版问题 | 修正 |
| --- | --- |
| hook 超时 10s/3s、redact 审批语义硬编码 | 进入 `integrations.codex` YAML 配置，并加范围校验 |
| 只检测用户 `config.toml` 的 hooks 开关 | 增加 `requirements.toml` 的 `allow_managed_hooks_only` / `[features].hooks=false` 检测 |
| 只声明 `hook:trust unknown` | 读取 `config.toml [hooks.state]` 报告 untrusted/trusted/modified，首个事件前 runtime 保持 pending_review |
| Kill Switch 只匹配 Claude 进程 | 新增按产品匹配进程的任务，Codex 会话可终止 |
| spool 写 `enforced` | 改为 `emitted_deny` / `emitted_redact` / `not_applied`，不声称已确认生效 |
| PreToolUse redact 一律 allow | 仅在 `bypassPermissions`/`acceptEdits` 下输出 allow；其他模式显式 deny |
| `updatedInput` 规则过宽 | 仅 Bash/apply_patch 要求 string `command`，其他工具按对象替换 |
| 12 个事件与“12+2”表述矛盾 | 事件目录只注册官方 12 个；experimental 只出现在能力表 |
| 多处 `file:line` 错误、Task 8 列已存在 | 逐条更正；`runtime_events.agent_product` 已存在，不再新增 |
| 既有测试会因能力变化失败 | 明确列出 `adapter_test.go`、`integration_test.go` 的修改 |

## 调研结论（计划的前提）

以下事实已由官方文档与源码交叉核对；标注“待复核”的项在 Task 1 中固化。

| 事实 | 结论 | 依据 |
| --- | --- | --- |
| hooks 可用性 | Stable、默认开启；`[features].hooks=false` 可关闭，`codex_hooks` 为废弃别名 | 官方文档；`codex-rs/features/src/lib.rs` |
| 最低版本 | 0.99.0 为内部实现；0.114.0 引入 experimental 引擎（仅 SessionStart/Stop）；0.124.0 宣布 hooks stable；0.141.0 修复 `codex exec` 的 hook trust/exec | GitHub release `rust-v0.99.0` / `0.114.0` / `0.124.0` / `0.141.0` |
| 注册载体 | `~/.codex/hooks.json`、`~/.codex/config.toml` 内联 `[hooks]`、仓库 `.codex/`、插件、`requirements.toml` managed hooks；多层合并而非覆盖 | 官方文档 |
| 事件（文档 12 个） | SessionStart、SessionEnd、SubagentStart、SubagentStop、PreToolUse、PermissionRequest、PostToolUse、PreCompact、PostCompact、UserPromptSubmit、Stop、Interrupt | 官方文档 |
| 事件（源码另含） | PreModelRequest、PostModelRequest（**未文档化，仅能力表标 experimental，不注册**） | `codex-rs/hooks/src/lib.rs` |
| matcher | 仅 9 个事件有 matcher；工具事件按正则匹配 `tool_name`，`apply_patch` 可用 `Edit`/`Write` 别名，但事件里 `tool_name` 恒为 `apply_patch` | 官方文档 |
| stdin 公共字段 | `session_id`、`transcript_path`、`cwd`、`hook_event_name`、`model`、`turn_id`、`permission_mode` | 官方文档 |
| 工具事件字段 | `tool_name`、`tool_use_id`、`tool_input`；PostToolUse 另有 `tool_response`；Stop/SubagentStop 有 `last_assistant_message`、`stop_hook_active`；Subagent* 有 `agent_id`、`agent_type`、`agent_transcript_path` | 官方文档 |
| 阻断输出 | PreToolUse：`permissionDecision:"deny"` 或 exit 2；PermissionRequest：`decision.behavior:"deny"`；UserPromptSubmit：`decision:"block"` 或 exit 2 | 官方文档 |
| 改写输入 | 仅 PreToolUse 的 `permissionDecision:"allow"` + `updatedInput`；Bash/apply_patch 必须含 string `command`，MCP/其他本地工具接受参数对象 | 官方文档 |
| 失败语义 | 超时、崩溃、输出不合法一律 **fail-open**；只有显式 deny/exit 2 才阻断 | 官方文档 |
| 并发/超时 | 同事件多 hook 并发启动，无法互相阻止；默认 600s，SessionEnd/Interrupt 1s（上限 3s） | 官方文档 |
| 信任模型 | 非托管 hook 必须经 `/hooks` 审阅并按定义 hash 信任，未信任直接跳过；**安装或升级改变定义 hash 后需要重新信任** | 官方文档 |
| 托管路径 | 企业可用 `requirements.toml` 的 `managed_dir` + `allow_managed_hooks_only`，托管 hook 天然受信；`allow_managed_hooks_only=true` 会跳过所有用户级 hook | 官方文档 |
| 运行表面 | 官方 hooks 文档未列 IDE/Desktop/VS Code；仅明确 Cloud/Work 编排禁用 command hook。IDE/Desktop 标 unknown，实机验收确认 | 官方文档 |
| requirements.toml 路径 | Unix `/etc/codex/requirements.toml`；Windows `%ProgramData%\OpenAI\Codex\requirements.toml`；legacy `/etc/codex/managed_config.toml`；macOS 另支持 MDM managed preferences | `codex-rs/config/src/loader/mod.rs:105-140` |
| hooks.json 严格性 | `HooksFile` 使用 `#[serde(deny_unknown_fields)]`，只允许 `description` 与 `hooks`；不能写自定义元数据 | `codex-rs/config/src/hook_config.rs:12-19` |
| 信任状态存储 | 用户级信任状态在 `$CODEX_HOME/config.toml` 的 `[hooks.state."<hooks.json 路径>:<event_key>:<group>:<handler>"]`，含 `trusted_hash` / `enabled` | `codex-rs/config/src/hook_config.rs:21-38`、`hooks_tests.rs:192-237` |
| Windows 执行 | 通过 `COMSPEC`（默认 `cmd.exe`）以 `/C` 执行；Unix 用 `SHELL`（默认 `/bin/sh`） | `codex-rs/hooks/src/engine/command_runner.rs:450-504` |
| apply_patch 输入 | 官方文档与源码均按 `tool_input.command` 读取（Bash 与 apply_patch） | 官方文档、`codex-rs/core/src/hook_runtime.rs:249-250` |
| 已知盲区 | hosted 工具（WebSearch 等）不触发 Pre/PostToolUse；`write_stdin` 不重跑 PreToolUse；后台 hook 不能阻断 | 官方文档 |

**对方案的直接影响：** Axivow 只能把 PreToolUse / PermissionRequest / UserPromptSubmit 当作可阻断控制点；PostToolUse 的 `decision:"block"` 只是替换工具结果，不等于撤销副作用，不作为 DLP 改写手段；hook 超时或异常不得记为“已阻断”；升级后必须提示用户重新信任。

## 设计决策

1. **注册载体选 `~/.codex/hooks.json`。** 不写 `config.toml`：Codex 的 TOML 解析器不保证保留注释与格式。`hooks.json` 与内联 `[hooks]` 会合并，因此只需维护一个文件。该文件使用 `deny_unknown_fields`，只允许 `description` 与 `hooks`，Axivow 不能写入任何自定义元数据；安装器必须保留用户条目与 `description`。
2. **所有权标记用 CLI 参数 `--managed-by axivow`。** 环境变量前缀在 Codex 的 `$SHELL -lc` 下对 fish 等非 POSIX shell 不可靠；独立参数跨 shell、跨平台稳定。`runHookCommand` 接受并忽略该参数。
3. **首次信任不可自动化，但可检测。** 信任状态存放在 `$CODEX_HOME/config.toml` 的 `[hooks.state."<hooks.json 路径>:<event_key>:<group>:<handler>"]`。Axivow 只读该状态，绝不写入 `trusted_hash`（否则等于绕过用户审阅）。安装时把自有命令指纹写入状态文件；每次能力探测比对 `trusted_hash` 是否存在、命令是否变化，输出 `untrusted` / `trusted` / `modified` / `unknown`。命令或定义变化后回到 `pending_review`。`--dangerously-bypass-hook-trust` 不作为默认，也不写入配置。
4. **默认 Observe，阻断需显式策略。** hook 始终上报；只有策略 `action: deny` 且事件在产品同步控制点目录中时才输出 deny。
5. **执行状态只表达“已提交”。** Codex 不返回“已生效”确认，spool 只能记录 `emitted_deny` / `emitted_redact` / `not_applied`；平台层不得把它显示为“已确认阻断”。
6. **redact 不绕过审批。** PreToolUse 的 `allow` 会跳过 Codex 正常审批。只有 `permission_mode` 为 `bypassPermissions` 或 `acceptEdits` 时才输出 allow+updatedInput；其他模式显式 deny，理由为“需要审批，无法自动改写”。
7. **超时与限额进 YAML。** `integrations.codex.hook_timeout_seconds`（1–120，默认 10）、`hook_timeout_short_seconds`（1–3，默认 3）。redact 只在 `bypassPermissions`/`acceptEdits` 下 allow，不提供放宽开关。hook 进程自身目标 <2s；helper IPC 的 200ms 是现有共享行为，不在本计划改动。
8. **事件目录只注册官方 12 个。** 移除现有 `codexEvents` 中并不存在的 TurnStart/ToolCall/ToolResult 等名字；experimental 事件只进入能力表。旧策略若引用被移除的名字会得到明确解析错误，需在发布说明中标注。
9. **同步点必须显式限定产品。** `synchronousEventForScope` 在 `scope.products` 为空时改为“对所有已注册产品都同步才放行”，避免 Codex 专属同步点被 Claude 策略误用。
10. **Kill Switch 按产品匹配进程。** 端点级 Kill Switch 覆盖 Claude 与 Codex；会话级终止使用记录中的产品，避免误杀同名进程。

## 范围与非目标

- **范围内：** Codex 事件采集、本地 DLP、spool 上报、PreToolUse/PermissionRequest/UserPromptSubmit 阻断、PreToolUse 输入改写、hooks.json 安装/卸载与完整性校验、逐事件能力上报、信任闭环、Kill Switch 产品化、Backend 事件字段补齐与 Span 映射。
- **范围外：** Codex 插件分发、`mcp_tool` 类型 hook、Cloud/Work 编排接入、`PostToolUse` 结果改写、`PreModelRequest`/`PostModelRequest` 的正式支持、企业 `managed_dir` hooks 的实现（仅检测并报告）。
- **不做：** 修改 Codex 的 `config.toml`、auth.json、sessions、history；不自动执行 `/hooks` 信任；不为 Codex 引入新的运行时依赖。

## Global Constraints

- Agent 配置只从显式 YAML 读取；禁止 `os.Getenv`/`LookupEnv` 读取 Axivow 配置。`CODEX_HOME` 仅作为第三方产品环境观察（`agent/internal/adapter/codex/adapter.go:45-55`）。
- 所有默认时间、限额和重试参数必须进入 YAML schema、`configs/agent.yaml`、范围校验与 `agent/CLAUDE.md`；不得在 adapter 内硬编码可部署配置。
- 安装器只增量管理 Axivow 自有条目：保留用户 hook、未知字段与顺序；写入必须加锁、备份、原子替换；卸载不得删除整个文件。
- 观察不得标成阻断；策略下发、adapter 决策、端点执行结果三者分开记录。
- 事件离开端点前完成凭证脱敏；无法解析的原载荷丢弃而不是原样上报；`transcript_path` / `agent_transcript_path` 只记录路径，不读取文件内容。
- 代码分析使用 codegraph；Go 代码 `gofmt`；每个 Task 合入前运行 `go test ./agent/...`、`go vet ./agent/...` 和目标构建。
- 涉及 `api/`、`backend/`、数据库迁移的改动遵循 `docs/architecture/development-workflow.md` 的契约先行与单写者规则。

## File Structure

| 路径 | 责任 |
| --- | --- |
| `agent/internal/adapter/codex/hook.go` | Codex HookEvent 解析、normalize、决策输出、HandleHook |
| `agent/internal/adapter/codex/event.go` | Codex 事件与策略决定的 spool 记录、session 身份 |
| `agent/internal/adapter/codex/hooksfile.go` | `hooks.json` 保留式读取、合并、安装、卸载 |
| `agent/internal/adapter/codex/capabilities.go` | 逐事件/版本/表面/信任状态能力表 |
| `agent/internal/adapter/codex/testdata/hooks/` | 官方 12 个事件的 stdin 夹具 |
| `agent/internal/adapter/installfile/` | 从 claudecode/settings.go 抽出的锁、备份、原子写工具 |
| `agent/internal/adapter/hookcmd/` | 跨产品共用的 shell 引号 |
| `agent/internal/runtime/catalog.go` | 按产品注册事件、同步点、可改写点 |
| `agent/internal/runtime/dlp.go` | 按产品选择已知字段名与字段检查 |
| `agent/internal/runtime/decision.go`（新建） | 通用决策标签词表（emitted_*） |
| `agent/internal/runtime/eventlog.go` | EventRecord 增加 native agent/tool/schema 字段 |
| `agent/internal/runtime/sessionmap.go` | 会话 PID 记录增加产品 |
| `agent/internal/runtime/surface.go` | 按产品解析运行表面 |
| `agent/internal/config/config.go`、`configs/agent.yaml` | `integrations.codex` 配置与校验 |
| `agent/internal/app/commands.go` | Kill Switch 按产品匹配进程 |
| `agent/internal/app/events.go` | proto 映射补齐 native 字段 |
| `agent/internal/integration/codex.go` | Codex adapter 装配 HookHandler 与安装路径 |
| `backend/migrations/00017_runtime_event_product_context.sql` | 运行时事件补充产品字段（Task 9） |
| `backend/internal/runtime/runtime.go` | Event/StoredEvent 新字段 |
| `backend/internal/transport/agentgrpc/events.go` | 落库字段映射（Task 9） |
| `backend/internal/transport/http/runtime.go` | Trace 返回新字段（Task 9） |
| `backend/internal/runtime/spans.go` | 按产品 Span Profile（Task 9） |
| `test/integration/codex_hook_test.go` | 夹具驱动的端到端事件链路（Task 10） |

---

## Task 1: 冻结 Codex Hook 契约与测试夹具

**Files:**
- Create: `docs/architecture/codex-adapter-hooks.md`
- Create: `agent/internal/adapter/codex/testdata/hooks/{session_start,session_end,user_prompt_submit,pre_tool_use,permission_request,post_tool_use,pre_compact,post_compact,subagent_start,subagent_stop,stop,interrupt}.json`
- Create: `agent/internal/adapter/codex/testdata/hooks/README.md`（字段表与 golden 输出）
- Modify: `docs/architecture/agent-distribution-and-hooks.md` §6

**Interfaces:**
- Produces: 每个事件的 stdin 夹具与期望输出；后续 Task 直接引用。

- [ ] **Step 1: 写契约文档**，固定事件表、matcher 语义、stdin 字段、输出契约、失败语义、信任模型、版本门槛；源码中未文档化的两个事件标 `experimental`。
- [ ] **Step 2: 写字段表**：公共字段 + 每事件附加字段，逐项标注 required/optional 与是否进入 `KnownFieldNamesFor`；明确 `transcript_path`/`agent_transcript_path` 不读取。
- [ ] **Step 3: 生成 12 个夹具**，每个包含该事件全部文档字段；`README.md` 给出每个夹具对应的期望输出（空输出 / deny / block / allow+updatedInput）。
- [ ] **Step 4: 更新总设计文档** §6：把“Codex hooks 运行时采集与阻断尚未接入”改为指向新文档，并写明 P0 范围。
- [ ] **Step 5: 评审**：对照官方 schema 确认字段；确认 experimental 事件只出现在能力表；把“已核实事实”与“仍需实机确认”两项写进文档。

**验证：** `python3 -m json.tool` 逐个校验夹具；文档链接可达。

---

## Task 2: 通用 Hook 运行时按产品泛化

**Files:**
- Modify: `agent/internal/runtime/dlp.go:51,155-170`
- Modify: `agent/internal/runtime/catalog.go:44-55,107-147`
- Modify: `agent/internal/runtime/policy_yaml.go:118-150`
- Modify: `agent/internal/runtime/surface.go:13-25`
- Modify: `agent/internal/adapter/claudecode/hook.go:217-231`
- Create: `agent/internal/runtime/decision.go`
- Test: `agent/internal/runtime/catalog_test.go`（新建）、`dlp_test.go`、`policy_yaml_test.go`、`surface_test.go`

**Interfaces:**
- Produces:
  - `func KnownFieldNamesFor(product string) []string`
  - `func ScrubFieldsFor(product string, fields map[string]any) DLPResult`（内置规则集）
  - `func ScrubFieldsWithFor(set DetectorSet, product string, fields map[string]any) DLPResult`（平台策略规则集；`ScrubFieldsWith` 保留为 Claude 默认包装）
  - `func RegisterProductRedactable(product string, events ...string)`
  - `func DecisionLabelsFor(product string, d Decision) (action, execStatus string)`：Claude 保持现有 `denied`/`redacted` + `enforced`/`not_applied`；Codex 的 action 仍为 `denied`/`redacted`，execution_status 为 `emitted_deny`/`emitted_redact`/`not_applied`
  - `func ReplaceRedactionPlaceholders(v any, replacement string) any`
  - `func DetectSurfaceFor(product string) string`
  - `func synchronousEventForScope(event string, products []string) bool`（空 products 时要求所有已注册产品都同步）
- Consumes: 现有 `RegisterProductEvents`、`DetectSurface`、策略解析。

- [ ] **Step 1: 写失败测试**：`TestCodexCatalogRegistersOfficialEvents` 断言 12 个官方事件可见、`TurnStart`/`ToolCall` 不在目录；`TestCodexSynchronousEvents` 断言仅三个同步点；`TestKnownFieldNamesPerProduct` 断言 Codex 返回包含 `prompt/tool_name/tool_input/tool_response/model/permission_mode/turn_id/agent_id/agent_type`；`TestRedactableRegistry` 断言 Codex PreToolUse 可改写、PostToolUse 不可；`TestSyncEventRequiresExplicitProducts` 断言无 products 的 Codex 专属同步点策略被拒绝。
- [ ] **Step 2: 运行测试确认失败**：`go test ./agent/internal/runtime/ -run 'TestCodex|TestKnownFieldNames|TestRedactable|TestSyncEvent' -v`。
- [ ] **Step 3: 实现目录与注册**：`codexEvents` 替换为官方 12 个；`RegisterProductEvents("codex", codexEvents, []string{"UserPromptSubmit","PreToolUse","PermissionRequest"})`；`RegisterProductRedactable("codex","PreToolUse")`。
- [ ] **Step 4: 实现字段与决策泛化**：`KnownFieldNamesFor` 按产品返回；新增 `ScrubFieldsFor`，`ScrubFields` 保留为 Claude 默认包装；`DecisionLabelsFor` 从 claudecode 包迁到 runtime；`ReplaceRedactionPlaceholders` 迁到 runtime。
- [ ] **Step 5: 实现表面与同步校验**：`DetectSurfaceFor("codex")` 默认 `cli`，无法区分 CLI/Desktop/IDE 时返回 `unknown`；`synchronousEventForScope` 空 products 改为 `synchronousEventForAllProducts`。
- [ ] **Step 6: 运行回归**：`go test ./agent/internal/runtime/ ./agent/internal/adapter/claudecode/ -v`。
- [ ] **Step 7: 提交**：`git add agent/internal/runtime agent/internal/adapter/claudecode && git commit -m "refactor(agent): make hook runtime product-aware"`。

**注意：** Claude Code 行为必须逐字节不变；`DecisionLabelsFor("claude-code", …)` 必须返回原有标签，Codex 才使用 `emitted_*`；保留 `TestLegacyCodexPolicyEventRejected` 记录被移除的旧事件名会明确报错。

---

## Task 3: 抽取共享安装文件与命令构造工具

**Files:**
- Create: `agent/internal/adapter/installfile/installfile.go`
- Create: `agent/internal/adapter/installfile/installfile_test.go`
- Create: `agent/internal/adapter/hookcmd/quote.go`
- Create: `agent/internal/adapter/hookcmd/quote_test.go`
- Modify: `agent/internal/adapter/claudecode/settings.go:432-492`

**Interfaces:**
- Produces:
  - `func Update(path string, mutate func([]byte) ([]byte, error)) error`：加锁、读取、调用 mutate、备份、临时文件 + rename、失败不替换原文件。
  - `func RemoveOwnedBackups(path string)`。
  - `func ShellQuote(s string) string`、`func WindowsQuote(s string) string`。命令字符串仍由各 adapter 自建：Claude 保留环境变量标记，Codex 使用 `--managed-by axivow` 参数标记，避免共享构造器改变 Claude 行为。
- Consumes: 现有 claudecode 的锁/备份/引号实现（`settings.go:438-455` 锁、`settings.go:457-490` 原子写、`settings.go:434-436` 引号）。

- [ ] **Step 1: 写测试**：并发 Update 不丢写；mutate 返回错误时原文件不变；写入失败不产生半文件；备份权限 `0600`；含空格/引号的路径在两种平台上正确转义。
- [ ] **Step 2: 运行确认失败**：`go test ./agent/internal/adapter/installfile/ ./agent/internal/adapter/hookcmd/ -v`。
- [ ] **Step 3: 实现**并让 `claudecode/settings.go` 改用这两个包；保留原有 `settings_test.go` 作为回归网。
- [ ] **Step 4: 运行**：`go test ./agent/internal/adapter/... -v`。
- [ ] **Step 5: 提交**：`git commit -m "refactor(agent): extract install-file and hook command helpers"`。

---

## Task 4: Codex HookEvent 解析、normalize 与决策输出

**Files:**
- Create: `agent/internal/adapter/codex/hook.go`
- Test: `agent/internal/adapter/codex/hook_test.go`

**Interfaces:**
- Produces:
  - `type HookEvent`（字段同官方 stdin；`json.RawMessage` 保留 `tool_input`/`tool_response`）
  - `func normalize(e HookEvent) adapter.RuntimeEvent`
  - `func writeDecision(w io.Writer, e HookEvent, d runtime.Decision, redacted json.RawMessage) error`
- 输出按事件拆成两个类型，避免顶层 `decision`（字符串）与 `hookSpecificOutput.decision`（对象）混淆：

```go
type preToolUseOutput struct {
    HookSpecificOutput struct {
        HookEventName            string          `json:"hookEventName"`
        PermissionDecision       string          `json:"permissionDecision"`
        PermissionDecisionReason string          `json:"permissionDecisionReason,omitempty"`
        UpdatedInput             json.RawMessage `json:"updatedInput,omitempty"`
    } `json:"hookSpecificOutput"`
}

type promptSubmitOutput struct {
    Decision string `json:"decision"`
    Reason   string `json:"reason,omitempty"`
}

type permissionRequestOutput struct {
    HookSpecificOutput struct {
        HookEventName string `json:"hookEventName"`
        Decision      struct {
            Behavior string `json:"behavior"`
            Message  string `json:"message,omitempty"`
        } `json:"decision"`
    } `json:"hookSpecificOutput"`
}
```

**决策映射（必须逐条实现）：**

| 事件 | 策略结果 | 输出 |
| --- | --- | --- |
| PreToolUse | allow / 无规则 | 空输出 |
| PreToolUse | deny | `permissionDecision:"deny"` + reason |
| PreToolUse | redact，`permission_mode` 为 `bypassPermissions`/`acceptEdits`，且可生成合法 updatedInput | `permissionDecision:"allow"` + `updatedInput` |
| PreToolUse | redact，但 `permission_mode` 需要审批 | `permissionDecision:"deny"`，reason “需要审批，无法自动改写” |
| PreToolUse | redact，Bash/apply_patch 缺 string `command`，或其他工具 `tool_input` 非对象 | `permissionDecision:"deny"`，reason 说明无法安全改写 |
| PermissionRequest | deny | `decision:{behavior:"deny",message}` |
| PermissionRequest | 其他 | 空输出（走 Codex 正常审批） |
| UserPromptSubmit | deny | `decision:"block"` + reason |
| 其他事件 | 任意 | 空输出（Observe） |

- [ ] **Step 1: 写失败测试**：用 Task 1 夹具逐事件覆盖上表；额外覆盖未知字段保留、`tool_input` 非 JSON、Bash `updatedInput` 缺 `command` 时 deny、MCP 对象替换成功、`permission_mode=default` 时 redact 降级 deny、UserPromptSubmit 阻断、PermissionRequest deny、其它事件零输出。
- [ ] **Step 2: 运行确认失败**：`go test ./agent/internal/adapter/codex/ -run TestHook -v`。
- [ ] **Step 3: 实现解析与 normalize**：字段映射到 `RuntimeEvent.Fields`：`prompt`、`tool_name`、`tool_use_id`、`tool_input`、`tool_response`、`cwd`、`model`、`permission_mode`、`turn_id`、`source`、`reason`、`trigger`、`agent_id`、`agent_type`、`stop_hook_active`、`last_assistant_message`；`NativeSessionID = session_id`；`NativeAgentID = agent_id`（subagent 事件），否则为空；`NativeToolID = tool_use_id`。
- [ ] **Step 4: 实现 writeDecision**，复用 `runtime.ReplaceRedactionPlaceholders`；Bash/apply_patch 判定按 `tool_name`，不按 matcher 别名。
- [ ] **Step 5: 运行**：`go test ./agent/internal/adapter/codex/ -v`。
- [ ] **Step 6: 提交**：`git commit -m "feat(agent): add Codex hook event parsing and decisions"`。

---

## Task 5: Codex HandleHook、spool 记录与事件字段扩展

**Files:**
- Modify: `agent/internal/adapter/codex/hook.go`
- Create: `agent/internal/adapter/codex/event.go`
- Modify: `agent/internal/runtime/eventlog.go:13-28`
- Modify: `agent/internal/app/events.go:129-158`
- Test: `agent/internal/adapter/codex/hook_test.go`、`event_test.go`、`agent/internal/runtime/eventlog_test.go`

**Interfaces:**
- Produces: `func HandleHook(stdin io.Reader, stdout io.Writer, p runtime.Policy, spoolPath, agentInstanceID string) error`
- 扩展 `runtime.EventRecord`：`NativeAgentID`、`NativeToolID`、`NativeSchemaVersion`；`toProtoEvent` 同步映射。
- Consumes: `runtime.ScrubFieldsFor("codex", ...)`、`runtime.Decide`、`runtime.AppendEventRecord`、`runtime.RecordSessionPID`。

- [ ] **Step 1: 写失败测试**：`TestHandleHookRedactsAndRecords` 断言 spool 内容不含测试密钥、含 `_axivow_dlp`、coverage 完整；`TestHandleHookDenyOutput` 断言 deny JSON；`TestHandleHookParseFailureRecordsGap` 断言畸形 JSON 写入 `AxivowCoverageGap` 且 stdout 为空；`TestHandleHookOversizeTruncates` 断言超大 `tool_response` 截断并标 `truncated`；`TestSessionIdentityFallback` 覆盖 session_id → transcript → synthetic；`TestMissingTurnIDMarked` 断言 `turn_id` 缺失时写入显式标记供 Span 退回事件序配对；`TestEventRecordNativeIDs` 断言 native id 不丢失。
- [ ] **Step 2: 运行确认失败**。
- [ ] **Step 3: 实现 HandleHook**：限读 1 MiB → 解析（失败写 coverage gap 后返回 error）→ normalize → `ScrubFieldsFor` → `Decide` → 生成 redacted（仅 PreToolUse，必须基于 DLP 脱敏后的 `normalized.Fields["tool_input"]`，不得使用原始 `e.ToolInput`）→ 写 spool → 写决策。流程顺序参考 `claudecode/hook.go:83-107`。
- [ ] **Step 4: 实现 event.go**：写入观测事件与 `AxivowPolicyDecision`，`AgentProduct="codex"`；`action` 使用 `denied` / `redacted` / `would_block` / `detected`；`execution_status` 使用 `emitted_deny` / `emitted_redact` / `not_applied`，不使用 `enforced`；超限字段截断并记录 coverage。
- [ ] **Step 5: 扩展 EventRecord 与 proto 映射**，运行 `go test ./agent/internal/runtime/ ./agent/internal/app/ -v`。
- [ ] **Step 6: 运行**：`go test ./agent/internal/adapter/codex/ -v`。
- [ ] **Step 7: 提交**：`git commit -m "feat(agent): record Codex hook events with native ids"`。

---

## Task 6: 配置、`hooks.json` 安装/卸载与完整性校验

**Files:**
- Modify: `agent/internal/config/config.go`（新增 `IntegrationsConfig`）
- Modify: `configs/agent.yaml`
- Modify: `agent/CLAUDE.md`（更新“Codex 只读发现”的描述）
- Create: `agent/internal/adapter/codex/hooksfile.go`
- Test: `agent/internal/adapter/codex/hooksfile_test.go`
- Modify: `agent/internal/adapter/codex/adapter.go`（导出 `HooksPath`、`RequirementsPaths`）
- Modify: `agent/internal/adapter/codex/install.go`
- Modify: `agent/internal/integration/codex.go`
- Modify: `agent/internal/integration/integration.go`（`InstallOptions` 增加 `HookTimeoutSeconds`、`HookTimeoutShortSeconds`）
- Modify: `agent/cmd/axivow-agent/main.go:74-80`（接受 `--managed-by`）
- Modify: `agent/cmd/axivow-agent/main.go:158-172,308-320`（安装时把 `cfg.Integrations.Codex` 的超时传入；`enabled=false` 时跳过 Codex 安装）
- Modify: `agent/internal/adapter/codex/adapter_test.go:12-33`、`agent/internal/integration/integration_test.go:43-45`

**Interfaces:**
- Produces:
  - `InstallOptions` 新字段：`HookTimeoutSeconds`、`HookTimeoutShortSeconds`
  - `func HooksPath(home string) string` → `CodexHome(home)/hooks.json`
  - `func InstallHooks(path, exePath, configPath string, opts HookTimeouts) error`
  - `func UninstallHooks(path string) error`
  - `func HooksAllowed(home string) error`（检测 config.toml 与 requirements.toml）
  - `func VerifyHooks(path string, expectedHash string) (state string, err error)`
  - `integration.Codex` 实现 `HookHandler`。
- 配置：

```yaml
integrations:
  codex:
    enabled: true
    hook_timeout_seconds: 10       # 1–120
    hook_timeout_short_seconds: 3  # 1–3，用于 SessionEnd/Interrupt
```

- 安装条目（每个受管事件一个 matcher 组，matcher 省略即匹配全部）：

```json
{
  "hooks": {
    "PreToolUse": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "'/path/axivow-agent' hook --config '...' --agent codex --event PreToolUse --managed-by axivow",
            "commandWindows": "\"C:\\...\\axivow-agent.exe\" hook --config \"...\" --agent codex --event PreToolUse --managed-by axivow",
            "timeout": 10
          }
        ]
      }
    ]
  }
}
```

- [ ] **Step 1: 写失败测试**：保留用户 hook 与未知字段；重复安装幂等；升级时原地替换命令；卸载只删精确 `--managed-by axivow` 条目、清理自有备份并保留其他事件；损坏 JSON 返回 error 且不覆盖原文件；版本低于 0.124.0 拒绝安装；`[features].hooks=false` 返回 `HooksDisabledError`；requirements.toml 的 `allow_managed_hooks_only=true` 返回 `HooksDisabledError`；SessionEnd/Interrupt 的 timeout 取 short 值；配置超范围被拒绝。
- [ ] **Step 2: 运行确认失败**。
- [ ] **Step 3: 实现配置**：`IntegrationsConfig` + 默认值 + 范围校验 + `configs/agent.yaml` 样例 + `agent/CLAUDE.md` 更新。
- [ ] **Step 4: 实现保留式解析**：顶层用 `map[string]json.RawMessage`，`hooks` 用 `map[string][]json.RawMessage`；只解析含自有标记的 handler，其余原样写回；写入通过 `installfile.Update`；命令构造使用 `hookcmd.ShellQuote`/`hookcmd.WindowsQuote`，标记方式由 Codex adapter 自建。
- [ ] **Step 5: 实现托管策略检测**：读取 `$CODEX_HOME/config.toml` 的 `[features].hooks`；按平台读取 `requirements.toml`（Unix `/etc/codex/requirements.toml`、Windows `%ProgramData%\OpenAI\Codex\requirements.toml`、legacy `/etc/codex/managed_config.toml`），命中顶层 `allow_managed_hooks_only=true` 或 `[features].hooks=false` 即拒绝安装。
- [ ] **Step 6: 实现完整性与信任状态**：安装时把期望命令的 SHA-256 写入 `codex-integration.json`（0600）；`VerifyHooks` 返回 `ok`/`missing`/`modified`/`foreign`。信任状态从 `config.toml` 的 `[hooks.state]` 读取，key 为 `<HooksPath>:<event_key>:0:0`（例如 `/Users/kye/.codex/hooks.json:pre_tool_use:0:0`）；只读，不写 `trusted_hash`。
- [ ] **Step 7: 装配**：`integration.Codex.Paths` 返回 `SettingsPath=HooksPath(home)`；`Install` 先检查版本（`DetectVersion`，低于 0.124.0 或无法探测时拒绝写入并返回明确错误）、再 `HooksAllowed`、再 `InstallHooks`，成功后再写 state（含 `trust_required=true`）；`Uninstall` 先移除 hooks 与自有备份（`installfile.RemoveOwnedBackups`）再删 state；`Codex` 实现 `HandleHook`。
- [ ] **Step 8: main.go** 接受并忽略 `--managed-by`（仅允许 `axivow`，其他值报错退出 1，非阻断）。
- [ ] **Step 9: 更新既有测试**：`adapter_test.go` 的能力断言、`integration_test.go` 的“Codex 不应实现 HookHandler”断言改为新语义。
- [ ] **Step 10: 运行**：`go test ./agent/... && go vet ./agent/... && go build ./agent/cmd/axivow-agent`。
- [ ] **Step 11: 提交**：`git commit -m "feat(agent): install Codex hooks with config and integrity state"`。

---

## Task 7: 能力上报、版本门槛与信任闭环

**Files:**
- Create: `agent/internal/adapter/codex/capabilities.go`
- Create: `agent/internal/adapter/codex/runtime_state.go`
- Modify: `agent/internal/adapter/codex/adapter.go`（移除内联 Capabilities）
- Modify: `agent/internal/adapter/codex/install.go`（安装写入运行状态）
- Modify: `agent/internal/adapter/codex/event.go`（事件成功后刷新 `last_hook_event_at`）
- Test: `agent/internal/adapter/codex/capabilities_test.go`、`runtime_state_test.go`

**Interfaces:**
- Produces:
  - `func Capabilities(home string) []adapter.Capability`（签名不变，实现迁移）
  - `func RuntimeStatePath(home string) string` → `CodexHome(home)/.axivow-hook-state.json`（0600，原子写）
  - 运行状态字段：`last_hook_event_at`、`hooks_hash`、`trust_required`、`updated_at`
  - 信任读取：只读 `$CODEX_HOME/config.toml` 的 `[hooks.state."<HooksPath>:<event_key>:<group>:<handler>"]`；组/处理器索引必须从 hooks.json 中 Axivow 条目的实际位置计算，不能固定 0:0
- 能力状态只能使用 `supported` / `unsupported` / `unknown`；`pending_review`、`untrusted`、`modified` 等用 `Reason` 表达：
  - `hook:runtime`：`supported` 仅当版本 ≥0.124.0、未被托管禁用、integrity=ok、信任为 trusted 且已收到首个事件；否则 `unknown`，reason 写明 pending_review/untrusted/modified；版本不足或托管禁用为 `unsupported`。
  - `hook:install`：版本 ≥0.124.0 且未被禁用时 `supported`；版本不足 `unsupported`；无法探测 `unknown`。
  - `hook:trust`：全部 12 个 state key 有非空 `trusted_hash` 且 `hooks_hash` 未变为 `supported`；缺失为 `unsupported` + reason `untrusted`；命令/定义变化为 `unsupported` + reason `modified`；config.toml 不可读为 `unknown`。
  - `hook:integrity`：`ok` → `supported`；`missing`/`modified`/`foreign` → `unsupported` + reason。
  - `hook:sync:PreToolUse` / `:PermissionRequest` / `:UserPromptSubmit`：actions `observe`、`block`；PreToolUse 另加 `redact`。
  - `hook:observe:SessionStart` 等其余 9 个官方事件：`observe`。
  - `hook:surface:cli`：版本 ≥0.124.0 时 `supported`。
  - `hook:surface:exec`：`<0.124.0` 或 ≥0.141.0 之外为 `unknown`（0.124–0.140 的 trust/exec 未修复）；≥0.141.0 为 `supported`；`<0.124.0` 为 `unsupported`。
  - `hook:surface:cloud`：`unsupported`。
  - experimental 事件（PreModelRequest/PostModelRequest）：`unknown`，reason “experimental、未文档化”。

- [ ] **Step 1: 写失败测试**：用 fake `codex --version` 覆盖 0.123.0 / 0.124.0 / 0.140.0 / 0.141.0 / 无法探测；断言能力状态与 reason；未收到事件时 `hook:runtime` 为 unknown + reason pending_review；运行状态写入 `last_hook_event_at` 后变 supported；integrity 四态；trust 四态（无 state、trusted、命令指纹变化、config 不可读）。
- [ ] **Step 2: 运行确认失败**。
- [ ] **Step 3: 实现**版本判断复用 `version.go`，能力表按上述映射；只读信任状态，不写 `trusted_hash`。
- [ ] **Step 4: 实现运行状态**：安装写入 `hooks_hash`/`trust_required`；`HandleHook` 成功后原子刷新 `last_hook_event_at`；状态文件 0600。
- [ ] **Step 5: 更新既有测试**：`adapter_test.go` 的能力断言改为新语义。
- [ ] **Step 6: 运行**：`go test ./agent/internal/adapter/codex/ ./agent/internal/integration/ -v -count=1`、`go vet`、`gofmt -l`。
- [ ] **Step 7: 提交**：`git commit -m "feat(agent): report Codex hook capabilities and trust state"`。

---

## Task 8: Kill Switch 按产品匹配并解析客户端进程

**Files:**
- Modify: `agent/internal/app/commands.go:184-268`
- Modify: `agent/internal/runtime/sessionmap.go`（`SessionPID` 增加 `Product`、`PIDKind`、`LastResolveFailedAt`）
- Modify: `agent/cmd/axivow-agent/main.go`（调用 helper 前用真实 hook 进程 PID 记录 session）
- Modify: `agent/internal/adapter/claudecode/hook.go`（记录产品与 `hook` 类型）
- Modify: `agent/internal/adapter/codex/event.go`（记录 `codex` 与 `hook` 类型）
- Test: `agent/internal/app/commands_test.go`、`agent/internal/runtime/sessionmap_test.go`

**Interfaces:**
- Produces:
  - `type SessionPID struct { SessionID string; Product string; PID int; PIDKind string; ObservedAt time.Time }`；`PIDKind` 为 `hook`（hook 进程自己）或 `client`（已解析的客户端）。
  - `func RecordSessionPID(spoolPath, sessionID, product string, pid int, kind string) error`：写入时用平台进程表从 hook PID 沿 PPID 解析客户端祖先进程，成功则记录 `PIDKind=client` 与客户端 PID；解析失败才记录 `PIDKind=hook` 并写 `LastResolveFailedAt`，10 分钟内不再枚举。
  - `main.go` 在调用 helper 前解析 payload 的 `session_id`，用真实 hook 进程 PID 记录；helper 内的记录会被新鲜 client 记录短路。历史记录无 `Product` 时按 `claude-code`、无 `PIDKind` 时按 `hook` 兼容。
  - `func ProcessMatcherFor(product string) func(platform.Process) bool`：`claude-code` 匹配 basename 含 `claude`，`codex` 匹配 basename 含 `codex`。
  - `killSessionProcess(product, sessionID string)`：优先终止记录中 `PIDKind=client` 的 PID（产品匹配校验）；旧记录为 `hook` 时再从记录 PID 沿 `PPID` 向上最多 8 层解析；找不到时返回明确错误，不回退杀 hook/shell。
  - 端点级 `killManagedProcesses(products []string)`。

- [ ] **Step 1: 写失败测试**：构造 `hook → shell → codex` 假进程表，断言会话级 kill 终止的是 codex、不是 hook/shell；Claude 同样工作；记录过期、PID 不存在、未知产品、找不到客户端祖先时返回明确错误且不误杀；端点级 kill 同时覆盖两产品。
- [ ] **Step 2: 运行确认失败**。
- [ ] **Step 3: 实现** `SessionPID` 字段与 `RecordSessionPID` 签名；写入时通过 `platform/probefactory` 枚举进程并解析客户端祖先（同 session 已有新鲜的 client 记录则跳过枚举）；Claude/Codex 调用点传产品与 `hook`；`killSessionProcess` 优先用 client 记录，旧 hook 记录才沿 PPID 解析。
- [ ] **Step 4: 兼容旧记录**：无 `Product` 视为 `claude-code`，无 `PIDKind` 视为 `hook`，并加测试。
- [ ] **Step 5: 运行**：`go test ./agent/internal/app/ ./agent/internal/runtime/ ./agent/internal/adapter/... -v`。
- [ ] **Step 6: 提交**：`git commit -m "feat(agent): make kill switch product-aware"`。

---

## Task 9: Backend 运行时事件产品字段（Trace Profile 已存在）

> **前置：** 修改 `backend/migrations/` 与 Backend 运行时结构，须先按 `docs/architecture/development-workflow.md` 完成接口评审并由契约负责人单写。`api/events/v1/runtime-event.schema.json` 已包含产品字段，本 Task 不修改共享 schema。并发会话已实现 `TraceProfile`、`ProfilesFor("codex")` 与 HTTP `BuildSpansFor` 接线，本 Task 只补落库字段并验证配对。

**Files:**
- Create: `backend/migrations/00017_runtime_event_product_context.sql`（编号接现有 00016_policy_category）
- Modify: `backend/internal/transport/agentgrpc/events.go:27-43`
- Modify: `backend/internal/runtime/runtime.go`（`Event`、`StoredEvent`）
- Modify: `backend/internal/storage/postgres/runtime.go`（INSERT 与两处 SELECT）
- Modify: `backend/internal/transport/http/runtime.go`（仅在 Trace 响应需要显式字段时）
- Test: `backend/internal/transport/agentgrpc/events_test.go`、`backend/internal/runtime/spans_test.go`、`backend/internal/storage/postgres/runtime_test.go`（若存在）

**Interfaces:**
- 新增列：`adapter_version`、`product_version`、`native_schema_version`、`native_agent_id`、`native_tool_id`、`field_coverage jsonb`。`agent_product` 已在 `00003_runtime_policy_audit.sql:32`，不重复新增。
- `Event` 与 `StoredEvent` 增加对应字段；`field_coverage` 以 JSON 数组存储。
- 现有 `BuildSpansFor(ProfilesFor(product), status, sessionID, events, decisions)` 与 Codex profile 保持不变；验证 `NativeToolID`/`NativeAgentID` 落库后能按 native_id/agent_id 配对。

- [ ] **Step 1: 写迁移与回落测试**：旧行可读；新事件写入产品字段；未知产品不被拒绝；`field_coverage` 可空。
- [ ] **Step 2: 写 Span 验证测试**：Codex 用 `UserPromptSubmit` 开 turn、`Stop` 收 turn，`PreToolUse/PostToolUse` 按 `tool_use_id` 配对；`Interrupt` 收 turn；Claude 配对结果不变。
- [ ] **Step 3: 实现**：gRPC 映射补齐字段；`Event`/`StoredEvent` 加字段；PostgreSQL INSERT 与两处 SELECT 同步；Trace 返回新字段。
- [ ] **Step 4: 验证（VM）**：`vmsync_go && vmgo 'go test ./backend/... -count=1'`。
- [ ] **Step 5: 提交**：`git commit -m "feat(backend): persist product context for runtime events"`。

---

## Task 10: 端到端验证与验收

**Files:**
- Create: `test/integration/codex_hook_test.go`
- Modify: `docs/architecture/codex-adapter-hooks.md`（验收记录）

- [ ] **Step 1: 夹具链路测试**：从 `testdata/hooks/pre_tool_use.json` 读取 → `HandleHook` → 断言 deny JSON 与 spool 记录；通过导出的 app 测试辅助或直接构造 `agentruntime.EventRecord` 校验 `agent_product="codex"`、`native_event_name="PreToolUse"`、native id 与无密钥。
- [ ] **Step 2: 安装往返测试**：`InstallHooks` 到一个显式传入的临时 home（不要依赖 `CODEX_HOME`，因为 `CodexHome` 只对当前用户家目录读取该变量）→ 校验文件与完整性状态 → `UninstallHooks` → 校验用户内容原样保留。
- [ ] **Step 3: helper 路径测试**：启动 helper 后通过 `HandleHook` 同一载荷走 `helper.Evaluate`，断决输出与本地路径一致；helper 返回空体时断言本地回退。
- [ ] **Step 4: 实机验收（macOS）**：在装有 Codex ≥ 0.141.0 的端点安装 Agent，执行 `/hooks` 信任，运行一次 Bash 工具与一次用户提问，确认事件到达 Backend、Trace 可见、策略 deny 生效；升级 Codex 或重装后确认需要重新信任；记录版本、surface、结果。
- [ ] **Step 5: 失败路径验收**：未信任（零事件，能力保持 pending_review）、hooks 被 `requirements.toml` 禁用（安装拒绝）、hooks.json 被篡改（integrity=modified）、hook 超时（记录 not_applied）。
- [ ] **Step 6: 全量验证**：`go test ./... && go vet ./... && go build ./agent/cmd/axivow-agent`。
- [ ] **Step 7: 提交**：`git commit -m "test: cover Codex hook adapter end to end"`。

---

## 风险与开放问题

| 风险 | 影响 | 缓解 |
| --- | --- | --- |
| 信任状态可读但 hash 算法未复刻 | 可能把 stale `trusted_hash` 误判为可信 | 同时比对命令指纹与 `last_hook_event_at`；命令变化即回 `pending_review` |
| 安装或升级改变 hook 定义 hash | 已信任的 hook 失效，需重新审阅 | 安装/升级后状态回到 `pending_review`；Task 10 覆盖 |
| requirements.toml 只在系统级生效 | 用户无法关闭托管策略，但可能被企业策略整体禁用 | 按已确认路径读取；命中 `allow_managed_hooks_only` 时拒绝安装并报告 |
| 用户级 hook 未信任即被跳过 | 安装成功但零事件 | 安装结果与能力显式提示；企业部署改用 managed_dir（范围外） |
| hooks.json 可被用户篡改 | 删除/替换/注入 hook 无法阻止 | 记录期望命令摘要并周期校验，上报 `integrity` |
| 同事件多 hook 并发、无法排序 | Axivow deny 与用户 hook 结果不可预期 | 只承诺“Axivow 自身输出的 deny 生效” |
| PreToolUse `allow` 跳过审批 | redact 可能绕过用户确认 | 仅在 `bypassPermissions`/`acceptEdits` 下 allow；其他模式 deny |
| `$SHELL -lc` 引号/平台差异 | 命令无法执行 | 复用 `hookcmd` 转义；Windows 实机验收 |
| SessionEnd/Interrupt 1s 预算 | 事件可能来不及写 spool | 3s 超时 + 只做本地追加；超时记录 coverage gap |
| `codex exec` 版本门槛 | CI 场景静默无事件 | 0.124–0.140 在 exec 表面标 `unknown`，验收以 ≥0.141.0 为准 |
| Cloud/Work 禁用 command hook | 云端会话无保护 | 能力标 unsupported，不宣称覆盖 |
| 移除旧事件名破坏已发布策略 | 策略解析失败 | 解析错误明确；发布说明标注；Task 2 加回归测试 |
| Span 配对依赖 `turn_id`/`tool_use_id` | 字段缺失时无法建 Span | 先落库字段；缺失时退回按事件序配对并标 unknown |
| 进程名匹配误杀 | 终止同名但无关的进程 | 会话级只用记录的 PID + 产品校验收；端点级仅匹配已知产品名 |

**已核实（2026-10-31）：**

1. 0.99.0 为内部实现；0.114.0 引入 experimental 引擎（仅 SessionStart/Stop）；0.124.0 宣布 hooks stable；`codex exec` 的 hook 修复在 0.141.0。
2. `requirements.toml`：Unix `/etc/codex/requirements.toml`；Windows `%ProgramData%\OpenAI\Codex\requirements.toml`；legacy `/etc/codex/managed_config.toml`；macOS 还支持 MDM managed preferences。
3. `hooks.json` 为 `deny_unknown_fields`，只接受 `description` 与 `hooks`。
4. Windows 通过 `COMSPEC`（默认 `cmd.exe`）以 `/C` 执行；Unix 通过 `SHELL`（默认 `/bin/sh`）。
5. Bash 与 apply_patch 的输入按 `tool_input.command` 读取。
6. 用户级信任状态在 `config.toml` 的 `[hooks.state]`，key 为 `<hooks.json 路径>:<event_key>:<group>:<handler>`。

**仍需实机确认：**

1. Codex Desktop/IDE 实际触发的事件集合是否与 CLI 一致；不一致时按 unknown 报告。
2. `PermissionRequest.tool_input.description` 是否在所有工具上存在；按可选字段处理。

## 交付顺序与并行边界

```text
Task 1 契约冻结
  ├─ Task 2 运行时泛化 ─ Task 4 事件解析 ─ Task 5 spool ─┐
  ├─ Task 3 安装/命令工具 ───────────────────────────────┼─ Task 6 配置与安装 ─ Task 7 能力 ─ Task 10 验收
  ├─ Task 8 Kill Switch（依赖 Task 5 的 PID 记录）───────┘
  └─ Task 9 后端字段（契约评审后，可与 4–7 并行设计）
```

- Task 2 与 Task 3 无依赖，可并行；两者不修改同一文件。
- Task 4 依赖 Task 2 的 `DecisionLabelsFor`/字段接口，必须在 Task 2 合入后开工。
- Task 5 依赖 Task 4；Task 6 依赖 Task 3 与 Task 5；Task 7 依赖 Task 6。
- Task 8 只改 `app/commands.go` 与 `sessionmap.go`，可与 Task 6/7 并行。
- Task 9 不与 Task 1 同批合入；先评审迁移与 REST 语义。
- Task 2 与 Task 4 不再声称并行修改 `claudecode/hook.go`：两处迁移都归 Task 2。

## 验收标准

- Codex hook 事件能在 Backend Trace 中按产品、事件名、session、turn 正确呈现。
- PreToolUse deny、PermissionRequest deny、UserPromptSubmit block 在实机验证中确实阻止对应操作；其他事件只观察。
- PreToolUse redact 只在允许绕过审批的模式下生成合法 `updatedInput`；其他情况显式 deny，不静默放行。
- 安装/卸载幂等，保留用户 hook 与未知字段；hooks 被禁用时安装失败并给出明确原因；升级后信任状态回到待审阅。
- hooks.json 篡改能被发现并上报 integrity 状态。
- Codex 会话可以被 Kill Switch 按产品终止，且不误杀其他进程。
- 所有失败路径记录为 `not_applied` 或 coverage gap，不出现“已阻断”的错误结论。
