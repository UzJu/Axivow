# Qoder Hook Adapter 实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 让 Axivow Endpoint Agent 在 Qoder CLI（国际版 `qoder` 与国内版 `qoder-cn`）上具备运行时事件采集、本地 DLP 和已验证控制点阻断/改写能力，并把 Qoder 事件纳入平台会话、审计与 Trace；安装覆盖机器上的每个真实用户 home（用户级配置）。

**Architecture:** 复用现有 `integration.HookHandler`、`runtime.Policy/Decide`、`ScrubFieldsWithFor`、spool、helper IPC 与 `installfile`/`hookcmd` 工具；新增独立的 `agent/internal/adapter/qoder`，以 `Variant` 参数化国际版 `qoder` 与国内版 `qoder-cn`，负责 Qoder 原生事件解析、Claude-like 输出协议和每个用户 home 下 `~/.qoder`/`~/.qoder-cn` 的保留式增量安装。Qoder 的 `settings.json` 支持 `//` 注释，因此新增一个最小 JSONC 保留式编辑器，只做字节级插入/删除，不动用户其余内容。通用运行时只新增按产品注册（catalog/dlp/surface/decision），不改动 Claude Code 与 Codex 行为。Kill Switch 与 Backend 事件目录/ Span Profile 目前仍是 Claude 专用，本计划一并产品化，Codex 同样受益。

**Tech Stack:** Go 1.26.10、标准库 `encoding/json`、自研 JSONC 定位器（不引入新依赖）、PostgreSQL 迁移（仅 Span/事件字段确需时）、React 现有 Trace 页面（无新增前端组件）。

**Spec:** [Qoder CLI Hooks](https://docs.qoder.com/cli/hooks)、[Hooks Reference](https://docs.qoder.com/cli/hooks-reference)、[Settings](https://docs.qoder.com/cli/settings)、[Permissions](https://docs.qoder.com/cli/permissions)、[Release Notes](https://docs.qoder.com/release-notes/qoder-cli)、[Qoder Hook Adapter 契约](../../architecture/qoder-adapter-hooks.md)、[Agent 分发与 Hooks 设计](../../architecture/agent-distribution-and-hooks.md)、[Codex Hook Adapter 实施计划](2026-10-31-codex-hook-adapter-implementation-plan.md)（结构模板）。

## 调研结论（计划的前提）

以下事实来自官方文档与 `@qoder-ai/qodercli@1.1.81` 的静态分析（bundle 解压只读，未执行 CLI），标注“待复核”的项在 Task 1 / Task 11 固化。

| 事实 | 结论 | 依据 |
| --- | --- | --- |
| 产品与版本 | Qoder CLI 1.1.81（2026-10-29）；npm `@qoder-ai/qodercli`；命令 `qoder`/`qodercli`；Node ≥ 20 | npm 元数据、安装文档 |
| 实现来源 | 1.x 为 Gemini CLI 重度改造分支 + Claude Code 兼容层；官方 2025-12“自研 Go”说法对应 0.1.x 旧实现 | bundle 静态分析、社区 PR 复核、官方答疑 |
| hooks 里程碑 | `/hooks` GA 1.0.8；`hookEventName` 必填与 PreToolUse fail-closed 1.0.29；headless/SDK PreToolUse 修复 1.0.47 | Release Notes |
| 注册载体 | 用户级 `~/.qoder/settings.json`、项目级 `.qoder/settings.json`、`.qoder/settings.local.json` 三层合并 | Settings 文档 |
| 配置目录 | `QODER_CONFIG_DIR` 可改写默认 `~/.qoder`；`settings.json` 支持 `//` 注释与环境变量引用 | Settings 文档 |
| 事件 | 官方 27 个事件名，23 个有完整 schema；Axivow 注册其中 18 个 | Hooks Reference |
| handler | `command`/`http`/`prompt`/`agent`；command 支持 shell form 与 `args` exec form | Hooks 文档 |
| stdin 公共字段 | `session_id`、`transcript_path`、`cwd`、`hook_event_name`；`model`/`permission_mode`/`agent_id`/`agent_type` 按事件出现 | Hooks 文档 + 静态分析 |
| 阻断输出 | PreToolUse `permissionDecision:"deny"`；UserPromptSubmit `decision:"deny"`；PermissionRequest `decision.behavior:"deny"` | Hooks 文档 |
| 改写输入 | 仅 PreToolUse 的 `permissionDecision:"allow"` + `updatedInput` | Hooks 文档 |
| 关键坑 1 | `hookSpecificOutput` 缺 `hookEventName` 时整段 JSON 被拒绝 | Hooks 文档 + 静态分析 |
| 关键坑 2 | PreToolUse 输出非法 JSON/schema 时 fail-closed deny；stdout 混入日志会误拦工具 | 静态分析（1.0.29 语义） |
| 关键坑 3 | 顶层 `decision:"block"` 通过校验但**不阻断**；只认 `deny`/`ask`/`allow` | 静态分析 |
| 权限优先级 | PreToolUse hook 的 deny 优先于权限模式，bypass/YOLO 模式仍生效 | Permissions 文档 |
| 超时 | command/http 默认 600s、prompt 30s、agent 60s；PreToolUse 超时 fail-closed | Hooks 文档、Release Notes |
| 旁路开关 | `disableAllHooks`、`hooksConfig.enabled=false`、`hooksConfig.headlessFastMode`/`--headless-fast-hooks`/`QODER_HEADLESS_FAST_HOOKS`、`--setting-sources` | Settings 参考静态分析、Release Notes |
| 目录信任 | 未信任工作区不加载项目级 hooks；静态分析显示交互式下所有 hook 被执行器拒绝，headless 不受限 | 排查文档 + 静态分析（口径不一致，待实机确认） |
| 运行表面 | CLI 交互式与 headless 已文档化；GUI 声称兼容但 P0 不覆盖 | 官方文档 |
| 国内版 | `@qodercn-ai/qoderclicn` 1.1.81（同日发布），命令 `qodercn`/`qoderclicn`，配置目录 `~/.qoder-cn`；hook schema 与事件名同国际版 | 官方 CN 文档、npm；待实机交叉验证 |
| 多用户 | 机器服务以 root/SYSTEM 运行；`os.UserHomeDir()` 只返回服务账户 home，现有 install 命令未枚举其他用户；discovery 已有 `discovery.user_homes_glob` | `agent/internal/app/discovery.go:39-67`、`cmd/axivow-agent/main.go` install 路径 |
| 无 trust hash | 未发现 Codex 式 per-hook 信任哈希；完整性由 Axivow 自维护 | 静态分析 |

**对方案的直接影响：** Qoder 可把 `PreToolUse`、`UserPromptSubmit`、`PermissionRequest` 当作可阻断控制点，且 PreToolUse 的 deny 在 YOLO 下仍生效，适合做组织级强制拦截；但 stdout 必须绝对纯净（否则 fail-closed 误拦），顶层 `decision:"block"` 不可用，未信任目录与 headless 旁路必须诚实上报，不能把“已安装”当成“已生效”。

## 与既有 Codex adapter 的复用关系

当前仓库已落地：`agent/internal/adapter/codex/`（解析、安装、能力、完整性）、`runtime.KnownFieldNamesFor`/`ScrubFieldsWithFor`/`DecisionLabelsFor`/`DetectSurfaceFor`/`RegisterProductEvents`、`adapter/installfile`、`adapter/hookcmd`、产品无关的 `RuntimeEvent`/`EventRecord`/proto/schema。

本计划只新增 Qoder 专属部分：
- `agent/internal/adapter/qoder/`（新）
- `runtime` 四个按产品分支的登记（catalog/dlp/surface/decision）
- `agent/internal/adapter/jsonc/`（Qoder 需要；后续其他产品可复用）
- `discovery/qoder`、`integration/qoder.go`
- Kill Switch 产品化（当前仍只匹配 `claude`，Codex 同样未覆盖，本计划兜底）
- Backend 事件目录、Span Profile、展示名（当前只认 Claude 事件）

若某项在实施时发现已由其他分支完成，以现有实现为准并只补 Qoder 分支，不重复实现。

## 设计决策

1. **两个产品 ID：`qoder` 与 `qoder-cn`。** 两者 hook schema、事件名、stdin/stdout 契约相同，但 npm 包、命令、配置目录、环境变量前缀不同。实现用一个 `qoder` 包内的 `Variant` 描述符参数化（`ID`、`Commands`、`ConfigDirName`、`ConfigEnv`），分别注册 `NewQoder()` 与 `NewQoderCN()`；事件目录、能力、策略作用域按产品 ID 独立，互不继承。配置用两个 YAML 块（`integrations.qoder`、`integrations.qoder_cn`），避免一个开关误关另一个版本。
2. **安装到每个真实用户的 `<configDir>/settings.json`。** 不写项目级：项目级 hooks 在未信任目录被阻断；不通过 `--settings` 启动参数注入（用户不可见、易丢失）。插件分发（`hooks/hooks.json`）列为 P1。安装目标分两个维度：产品变体（国际/国内）× 用户 home（服务账户 home + `discovery.user_homes_glob` 枚举的真实用户 home）。当前 `runManageCommand` 只用 `os.UserHomeDir()`，需要把 `discoveryHomes` 的枚举逻辑抽成共享函数供安装/卸载复用；某个 home 写入失败只影响该用户该变体实例，记录原因后继续。安装后确认文件属主仍是该用户（root 写入需回 `chown`），否则用户侧 Qoder 可能拒绝读取。
3. **JSONC 保留式编辑。** `settings.json` 支持 `//` 注释，不能用 `encoding/json` 整体重写。新增字节级定位器：只识别顶层的 `hooks` 对象与事件数组边界，插入/删除 Axivow 自有 group，其余字节（注释、空行、键顺序、CRLF、BOM）原样保留；解析失败时返回错误且不写文件。写入复用 `installfile.Update`（加锁、备份、原子替换）。
4. **所有权标记 `--managed-by axivow`。** 与 Codex 一致，作为命令参数的一部分；安装器只识别同时含 `--managed-by axivow` 与 `--agent qoder` 的 handler。不写任何自定义配置字段（避免未知字段风险）。
5. **命令优先用 exec form。** `{"type":"command","command":"<exe>","args":["hook","--config",...,"--agent","qoder","--event","PreToolUse","--managed-by","axivow"]}` 不经过 shell，规避 Git Bash/PowerShell 引号差异；若实机确认 exec form 不可用，回退 shell form 并显式写 `shell`。两种形式都写 `timeout`、`async:false`。
6. **默认 Observe，阻断需显式策略。** hook 始终上报；只有策略 `action: deny` 且事件在 Qoder 同步控制点目录中时才输出 deny。
7. **redact 不绕过审批。** PreToolUse 的 `allow` 会跳过正常审批；只有 `permission_mode` 为 `bypassPermissions`/`acceptEdits` 时才输出 allow+`updatedInput`，其他或未知模式显式 deny，理由“需要审批，无法自动改写”。
8. **stdout 绝对纯净。** adapter 的日志、错误、诊断一律写 stderr 或本地日志；stdout 只允许单个合法 JSON 或空。PreToolUse 上有专门回归测试，防止一次日志输出导致工具被误拦。
9. **执行状态只表达“已提交”。** `execution_status` 使用 `emitted_deny`/`emitted_redact`/`would_block`/`not_applied`，不使用 `enforced`。
10. **版本门槛 1.0.29 / 1.0.47。** `<1.0.29` 不安装并报 `unknown`；`1.0.29–1.0.46` 只宣称交互式 CLI；`≥1.0.47` 才宣称 headless。探测失败不猜测。
11. **旁路检测只读。** 读取 `disableAllHooks`、`hooksConfig.enabled`、`hooksConfig.headlessFastMode` 与运行的 headless 信号，能力上报 `hook:bypass` 状态；绝不修改用户的 `permissions`/`security`/`hooksConfig`。
12. **事件目录只注册 18 个有完整 schema 的事件。** 5 个文档化但 P0 不接入的事件与 4 个未文档化事件只出现在能力表，状态 `unknown`/`unsupported`；策略引用未注册事件得到明确解析错误。

## 范围与非目标

- **范围内：** 18 个事件采集、本地 DLP、spool 上报、PreToolUse/UserPromptSubmit/PermissionRequest 阻断、PreToolUse 输入改写、国际版与国内版双变体、每个用户 home 的 `settings.json` 安装/卸载/完整性、旁路检测、逐事件能力上报、JSONC 编辑器、Kill Switch 产品化、Backend 事件目录/Span Profile/展示名、端到端与实机验收。
- **范围外：** GUI/IDE 表面、插件分发、`updatedToolOutput`/`updatedMCPToolOutput` 改写、`Elicitation` 响应改写、Worktree 事件、`Notification`/`InstructionLoaded`/`CwdChanged`/`FileChanged` 的 P1 接入、未文档化的 4 个事件、企业 `policySettings` 路径（未确认）、`qoder migrate`。
- **不做：** 修改用户 `settings.json` 以外的 Qoder 文件；写 `permissions`/`security`/`mcpServers`；自动执行 `/hooks` 或 `qoder migrate`；为 Qoder 引入新运行时依赖。

## Global Constraints

- Agent 配置只从显式 YAML 读取；禁止 `os.Getenv`/`LookupEnv` 读取 Axivow 配置。`QODER_CONFIG_DIR` 仅作为第三方产品安装路径观察，且只在解析当前用户配置目录时使用，不作为 Axivow 配置。
- 所有默认时间、限额和开关必须进入 YAML schema、`configs/agent.yaml`、范围校验与 `agent/CLAUDE.md`；不得在 adapter 内硬编码可部署配置。
- 安装器只增量管理 Axivow 自有条目：保留用户 hook、注释、未知字段与顺序；写入必须加锁、备份、原子替换；卸载不得删除整个文件。
- 观察不得标成阻断；策略下发、adapter 决策、端点执行结果三者分开记录。
- 事件离开端点前完成凭证脱敏；无法解析的原载荷丢弃而不是原样上报；`transcript_path`/`agent_transcript_path` 只记录路径，不读取文件内容。
- Go 代码 `gofmt`；每个 Task 合入前运行 `go test ./agent/...`、`go vet ./agent/...` 和目标构建。
- 涉及 `backend/`、数据库迁移的改动遵循 [`docs/architecture/development-workflow.md`](../../architecture/development-workflow.md) 的契约先行与单写者规则。
- 单文件超过约 500 行时必须拆分；Qoder adapter 按 hook/settings/capabilities/event 分文件。

## File Structure

| 路径 | 责任 |
| --- | --- |
| `docs/architecture/qoder-adapter-hooks.md` | Qoder hook 契约基线（本计划 Task 1 冻结） |
| `agent/internal/adapter/qoder/hook.go` | HookEvent 解析、normalize、决策输出、HandleHook |
| `agent/internal/adapter/qoder/event.go` | Qoder 事件与策略决定的 spool 记录、session 身份 |
| `agent/internal/adapter/qoder/settingsfile.go` | `settings.json` 保留式读取、安装、卸载、旁路检测 |
| `agent/internal/adapter/qoder/capabilities.go` | 逐事件/版本/表面/旁路能力表 |
| `agent/internal/adapter/qoder/adapter.go` | 版本探测、配置目录解析、Descriptor |
| `agent/internal/adapter/qoder/variant.go` | 国际版/国内版变体描述符（产品 ID、命令、配置目录、环境变量前缀） |
| `agent/internal/adapter/qoder/integrity.go` | `qoder-integration.json` 指纹与完整性状态 |
| `agent/internal/adapter/qoder/testdata/hooks/` | 18 个事件的 stdin 夹具 |
| `agent/internal/adapter/jsonc/jsonc.go` | JSONC 字节级定位与保留式编辑（无新依赖） |
| `agent/internal/discovery/qoder/discover.go` | 只读资产发现（安装、settings、MCP、插件、Skills） |
| `agent/internal/integration/qoder.go` | 实现 `integration.Adapter`，装配国际版/国内版两个实例与 HookHandler |
| `agent/internal/app/discovery.go`、`agent/cmd/axivow-agent/main.go` | 抽取多用户 home 枚举与逐用户安装循环，供 Qoder 安装/卸载复用 |
| `agent/internal/integration/integration.go` | `DefaultAdapters()` 注册 `NewQoder()` |
| `agent/internal/runtime/catalog.go` | 注册 Qoder 事件、同步点、可改写点 |
| `agent/internal/runtime/dlp.go` | Qoder 已知字段名与产品化脱敏入口 |
| `agent/internal/runtime/surface.go` | Qoder 运行表面探测 |
| `agent/internal/runtime/decision.go` | Qoder 的 `emitted_*` 执行状态 |
| `agent/internal/runtime/sessionmap.go` | `SessionPID.Product` 产品字段 |
| `agent/internal/app/commands.go` | Kill Switch 按产品匹配进程 |
| `agent/internal/config/config.go`、`configs/agent.yaml` | `integrations.qoder` 与 `integrations.qoder_cn` 配置与校验 |
| `agent/CLAUDE.md` | Qoder 接入约定 |
| `backend/internal/dlp/policy.go` | Backend 事件目录与同步点 |
| `backend/internal/transport/http/policies.go` | 策略校验接受 Qoder 事件 |
| `backend/internal/runtime/spans.go` | Qoder Span Profile |
| `backend/internal/transport/agentgrpc/assets.go` | 产品展示名 |
| `frontend/src/components/AIInventory/model.ts` | 产品名映射、图标（可选） |
| `test/integration/qoder_hook_test.go` | 夹具驱动的端到端事件链路 |

---

## Task 1: 冻结 Qoder Hook 契约与测试夹具

**Files:**
- Modify: `docs/architecture/qoder-adapter-hooks.md`（状态改为“契约基线”，写入实机确认结果）
- Create: `agent/internal/adapter/qoder/testdata/hooks/{session_start,session_end,user_prompt_submit,pre_tool_use,post_tool_use,post_tool_use_failure,permission_request,permission_denied,stop,stop_failure,subagent_start,subagent_stop,pre_compact,post_compact,notification,config_change,elicitation,elicitation_result}.json`
- Create: `agent/internal/adapter/qoder/testdata/hooks/README.md`（字段表与 golden 输出）
- Modify: `docs/architecture/agent-distribution-and-hooks.md` §6（多产品接入章节增加 Qoder 边界）

**Interfaces:**
- Produces: 每个注册事件的 stdin 夹具与期望输出；后续 Task 直接引用。

- [ ] **Step 1: 实机核对版本与字段（国际 + 国内）。** 在 macOS 测试端点分别安装国际版（`@qoder-ai/qodercli` 或官方脚本）与国内版（`@qodercn-ai/qoderclicn`）1.1.81，记录 `qoder --version`/`qodercli --version` 与 `qodercn --version`/`qoderclicn --version` 输出、`/hooks` 行为；各用一个最小 `type:"command"` hook 打印收到的 stdin，确认公共字段、`permission_mode` 取值与 PreToolUse 字段在两个变体上一致；合成数据，不采集真实凭证，测试文件放在端点临时目录。同时用第二个普通用户 home 验证 root 写入后的属主/权限与 hook 可执行性。
- [ ] **Step 2: 更新契约文档。** 把第 8 节“仍需实机确认”的 10 项逐项标注已确认/仍未确认；未确认项保留在文档中，能力上报按保守语义。
- [ ] **Step 3: 生成 18 个夹具**，每个包含该事件全部文档字段；`README.md` 给出每个夹具对应的期望输出（空输出 / deny / deny+updatedInput）。
- [ ] **Step 4: 更新总设计文档** §6：把 Qoder 从“未接入”改为指向本契约，并写明 P0 范围与旁路限制。
- [ ] **Step 5: 评审**：对照官方 schema 逐字段确认；确认未注册事件只在能力表；把“已核实事实”与“仍需实机确认”写进文档。

**验证：** `python3 -m json.tool` 逐个校验夹具；文档链接可达；实机 stdin 记录与夹具字段一致。

---

## Task 2: 运行时按产品注册 Qoder

**Files:**
- Modify: `agent/internal/runtime/catalog.go:58-63`
- Modify: `agent/internal/runtime/dlp.go:74-83`
- Modify: `agent/internal/runtime/surface.go:18-27`
- Modify: `agent/internal/runtime/decision.go:35-47`
- Test: `agent/internal/runtime/catalog_test.go`、`dlp_test.go`、`surface_test.go`、`decision_test.go`

**Interfaces:**
- Consumes: 现有 `RegisterProductEvents`、`RegisterProductRedactable`、`KnownFieldNamesFor`、`ScrubFieldsWithFor`、`DecisionLabelsFor`、`DetectSurfaceFor`。
- Produces:
  - `qoderEvents`（18 个，见契约 §2）、`qoderSynchronousEvents = {UserPromptSubmit, PreToolUse, PermissionRequest}`
  - `qoderKnownFieldNames`（契约 §4.3 全量）
  - `detectQoderSurface() string`：默认 `cli`；`TERM_PROGRAM=vscode` 返回 `unknown`（GUI/IDE 未验证）；无法区分 headless 时由 adapter 结合运行参数标注
  - `emissionStatus("qoder", …)` → `emitted_deny`/`emitted_redact`

- [ ] **Step 1: 写失败测试**：`TestQoderCatalogRegistersOfficialEvents` 断言 18 个事件可见、`WorktreeCreate`/`TaskCreated` 不在目录；`TestQoderSynchronousEvents` 断言仅 3 个同步点；`TestKnownFieldNamesQoder` 断言字段集与契约一致；`TestRedactableQoder` 断言仅 PreToolUse 可改写；`TestQoderExecutionStatus` 断言 `emitted_*` 且无 `enforced`；`TestQoderSurface` 覆盖 cli/vscode/unknown。
- [ ] **Step 2: 运行确认失败**：`go test ./agent/internal/runtime/ -run 'TestQoder|TestKnownFieldNamesQoder|TestRedactableQoder' -v`。
- [ ] **Step 3: 实现目录与注册**：`init()` 增加 `RegisterProductEvents("qoder", qoderEvents, qoderSynchronousEvents)`、`RegisterProductEvents("qoder-cn", qoderEvents, qoderSynchronousEvents)`，并分别 `RegisterProductRedactable("qoder"/"qoder-cn", "PreToolUse")`；两个产品共享同一事件切片，但目录互相独立。
- [ ] **Step 4: 实现字段、表面与决策分支**：`KnownFieldNamesFor`、`DetectSurfaceFor`、`emissionStatus` 同时增加 `qoder` 与 `qoder-cn` 分支；`detectQoderSurface` 被两个产品复用。
- [ ] **Step 5: 运行回归**：`go test ./agent/internal/runtime/ ./agent/internal/adapter/claudecode/ ./agent/internal/adapter/codex/ -v`。
- [ ] **Step 6: 提交**：`git commit -m "feat(agent): register qoder hook catalog in runtime"`。

**注意：** Claude Code 与 Codex 行为必须逐字节不变；`DecisionLabelsFor("claude-code"/"codex", …)` 保持原有标签。

---

## Task 3: JSONC 保留式编辑器

**Files:**
- Create: `agent/internal/adapter/jsonc/jsonc.go`
- Create: `agent/internal/adapter/jsonc/jsonc_test.go`
- Create: `agent/internal/adapter/jsonc/doc.go`

**Interfaces:**

```go
// UpsertManagedGroup 在 hooks.<event> 数组末尾插入或替换 Axivow 自有的 matcher group。
// 其余字节（注释、空行、键顺序、换行风格）保持不变。
func UpsertManagedGroup(raw []byte, event string, owned func(group []byte) bool, group []byte) ([]byte, error)

// RemoveManagedGroups 删除 hooks 下所有满足 owned 的 group；不删除整个 hooks 或文件。
func RemoveManagedGroups(raw []byte, owned func(group []byte) bool) ([]byte, error)

// ParseHooks 返回 hooks 对象的结构化视图（只读，供旁路检测/完整性校验使用）。
func ParseHooks(raw []byte) (map[string]json.RawMessage, error)
```

实现要点：
- 最小 JSONC 扫描器：跳过 `//` 与 `/* */` 注释、识别字符串中的转义，**不得把字符串内的 `//`（如 URL）当注释**。
- 只定位顶层 `hooks` 键与各事件数组元素边界；不重排、不重序列化其余内容。
- 支持 UTF-8 BOM、CRLF、混合缩进；空文件与不存在 `hooks` 时按需创建。
- 任何语法错误返回 `(nil, error)`，调用方不得写文件。

- [ ] **Step 1: 写失败测试**：注释与空行保留；字符串内 URL 不被当注释；CRLF/BOM 保留；重复插入幂等；替换同一所有权 group 不产生重复；删除只删自有 group；损坏 JSON 返回错误；`hooks` 不存在时创建；顶层其他键顺序不变。
- [ ] **Step 2: 运行确认失败**：`go test ./agent/internal/adapter/jsonc/ -v`。
- [ ] **Step 3: 实现扫描器与编辑逻辑**（保持单文件 < 500 行，必要时拆 `scan.go`）。
- [ ] **Step 4: 运行**：`go test ./agent/internal/adapter/jsonc/ -v`。
- [ ] **Step 5: 提交**：`git commit -m "feat(agent): add comment-preserving JSONC editor"`。

---

## Task 4: Qoder HookEvent 解析、normalize 与决策输出

**Files:**
- Create: `agent/internal/adapter/qoder/hook.go`
- Create: `agent/internal/adapter/qoder/hook_test.go`

**Interfaces:**
- Produces:
  - `type HookEvent`（字段同契约 §4；`tool_input`/`tool_response`/`content`/`requested_schema`/`permission_suggestions` 用 `json.RawMessage`）
  - `func normalize(e HookEvent) adapter.RuntimeEvent`
  - `func writeDecision(w io.Writer, e HookEvent, d runtime.Decision, redacted json.RawMessage) error`
- 输出类型按事件拆分，避免顶层 `decision` 与 `hookSpecificOutput` 混淆：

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

**决策映射（逐条实现）：**

| 事件 | 策略结果 | 输出 |
| --- | --- | --- |
| PreToolUse | allow / 无规则 | 空输出 |
| PreToolUse | deny | `permissionDecision:"deny"` + reason |
| PreToolUse | redact，`permission_mode` 为 `bypassPermissions`/`acceptEdits`（含 snake_case 变体），且可生成合法 updatedInput | `permissionDecision:"allow"` + `updatedInput` |
| PreToolUse | redact，但需要审批或模式未知 | `permissionDecision:"deny"`，reason “需要审批，无法自动改写” |
| PreToolUse | redact，`tool_input` 非对象或序列化失败 | `permissionDecision:"deny"`，reason 说明无法安全改写 |
| UserPromptSubmit | deny | `decision:"deny"` + reason |
| PermissionRequest | deny | `decision:{behavior:"deny",message}` |
| 其他事件 | 任意 | 空输出（Observe） |

- [ ] **Step 1: 写失败测试**：用 Task 1 夹具逐事件覆盖上表；额外覆盖未知字段保留、`tool_input` 非 JSON、`PermissionDenied` 的 `denial_reason` 别名、MCP 工具名 `mcp__server__tool`、未知工具名原样保留、`permission_mode=default`/缺失时 redact 降级 deny、所有输出都含 `hookEventName`、stdout 无额外字节。
- [ ] **Step 2: 运行确认失败**：`go test ./agent/internal/adapter/qoder/ -run TestHook -v`。
- [ ] **Step 3: 实现解析与 normalize**：字段映射见契约 §4；`NativeSessionID=session_id`、`NativeAgentID=agent_id`、`NativeToolID=tool_use_id`；`transcript_path`/`agent_transcript_path` 不读取。
- [ ] **Step 4: 实现 writeDecision**，复用 `runtime.ReplaceRedactionPlaceholders`；`updatedInput` 基于脱敏后的 `normalized.Fields["tool_input"]`。
- [ ] **Step 5: 运行**：`go test ./agent/internal/adapter/qoder/ -v`。
- [ ] **Step 6: 提交**：`git commit -m "feat(agent): add Qoder hook parsing and decisions"`。

---

## Task 5: HandleHook、spool 记录与覆盖缺口

**Files:**
- Modify: `agent/internal/adapter/qoder/hook.go`
- Create: `agent/internal/adapter/qoder/event.go`
- Test: `agent/internal/adapter/qoder/hook_test.go`、`event_test.go`

**Interfaces:**
- Produces: `func HandleHook(stdin io.Reader, stdout io.Writer, p runtime.Policy, spoolPath, agentInstanceID string) error`
- Consumes: `runtime.ScrubFieldsWithFor(p.DetectorSet(), "qoder", fields)`、`runtime.Decide`、`runtime.AppendEventRecord`、`runtime.RecordSessionPID`。

- [ ] **Step 1: 写失败测试**：`TestHandleHookRedactsAndRecords` 断言 spool 不含测试密钥、含 `_axivow_dlp`；`TestHandleHookDenyOutput` 断言 deny JSON 且 stdout 无杂质；`TestHandleHookParseFailureRecordsGap` 断言畸形 JSON 写 `AxivowCoverageGap` 且 stdout 为空；`TestHandleHookOversizeTruncates` 断言超大 `tool_response` 截断并标 `truncated`；`TestSessionIdentityFallback` 覆盖 session_id → transcript 哈希 → synthetic；`TestQoderEventRecordNativeIDs` 断言 native id 不丢失；`TestQoderExecutionStatus` 断言 `emitted_deny`/`not_applied`。
- [ ] **Step 2: 运行确认失败**。
- [ ] **Step 3: 实现 HandleHook**：限读 1 MiB → 解析（失败写 coverage gap 后返回 error）→ normalize → 产品化脱敏 → `Decide` → 生成 redacted（仅 PreToolUse）→ 写 spool → 写决策。流程参考 `agent/internal/adapter/claudecode/hook.go:83-107` 与 `codex/hook.go`。
- [ ] **Step 4: 实现 event.go**：写入观测事件与 `AxivowPolicyDecision`，`AgentProduct="qoder"`；`action` 使用 `denied`/`redacted`/`would_block`/`detected`；`execution_status` 使用 `emitted_deny`/`emitted_redact`/`not_applied`；Qoder 无 `turn_id`，事件记录保留事件序，供 Span 退回配对。
- [ ] **Step 5: 运行**：`go test ./agent/internal/adapter/qoder/ -v`。
- [ ] **Step 6: 提交**：`git commit -m "feat(agent): record Qoder hook events with native ids"`。

---

## Task 6: 配置、安装/卸载、旁路检测与完整性

**Files:**
- Modify: `agent/internal/config/config.go`（新增 `QoderIntegrationConfig`）
- Modify: `configs/agent.yaml`
- Modify: `agent/CLAUDE.md`
- Create: `agent/internal/adapter/qoder/settingsfile.go`
- Create: `agent/internal/adapter/qoder/integrity.go`
- Create: `agent/internal/adapter/qoder/settingsfile_test.go`
- Create: `agent/internal/adapter/qoder/adapter.go`
- Modify: `agent/cmd/axivow-agent/main.go`（`--managed-by` 若尚未支持则补充）

**Interfaces:**
- Produces:
  - `type Variant struct { ProductID adapter.ProductID; Commands []string; ConfigDirName string; ConfigEnv string }`；`var International = Variant{ProductID: "qoder", Commands: []string{"qoder","qodercli"}, ConfigDirName: ".qoder", ConfigEnv: "QODER_CONFIG_DIR"}`、`var CN = Variant{ProductID: "qoder-cn", Commands: []string{"qodercn","qoderclicn"}, ConfigDirName: ".qoder-cn", ConfigEnv: "QODERCN_CONFIG_DIR"}`
  - `func ConfigDir(home, explicit string, v Variant) string`：`explicit` > `v.ConfigEnv`（当前用户观察） > `home/v.ConfigDirName`
  - `func SettingsPath(configDir string) string`
  - `func InstallHooks(path, exePath, axivowConfigPath string, opts HookOptions) error`
  - `func UninstallHooks(path string) error`
  - `func DetectBypass(configDir string) BypassState`
  - `func VerifyHooks(path, expectedHash string) (state string, err error)`
  - 状态文件 `<configDir>/qoder-integration.json`（0600，记录产品 ID）
  - 安装/卸载按 `(Variant, home)` 双重循环执行；home 列表来自共享的 `discoveryHomes` 枚举，每个实例失败不影响其他实例。
- 配置：

```yaml
integrations:
  qoder:
    enabled: true
    config_dir: ""                 # 可选；为空按 QODER_CONFIG_DIR 或 <home>/.qoder
    hook_timeout_seconds: 10       # 1–120
    redact_allow_only_in_bypass: true
  qoder_cn:
    enabled: true
    config_dir: ""                 # 可选；为空按 QODERCN_CONFIG_DIR 或 <home>/.qoder-cn
    hook_timeout_seconds: 10       # 1–120
    redact_allow_only_in_bypass: true
```

- 安装条目（exec form，每个受管事件一个 group，matcher 省略即匹配全部）：

```json
{
  "hooks": {
    "PreToolUse": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "/path/axivow-agent",
            "args": ["hook", "--config", "/etc/axivow/agent.yaml", "--agent", "qoder", "--event", "PreToolUse", "--managed-by", "axivow"],
            "timeout": 10,
            "async": false
          }
        ]
      }
    ]
  }
}
```

- [ ] **Step 1: 写失败测试**：保留注释/空行/用户 hook/未知字段；重复安装幂等；升级时原地替换命令；卸载只删自有条目并保留其他事件；损坏 JSON 返回 error 且不覆盖原文件；`disableAllHooks=true`、`hooksConfig.enabled=false`、`hooksConfig.headlessFastMode=true` 均被 `DetectBypass` 识别；配置超范围被拒绝；`config_dir` 为空时按 `Variant.ConfigEnv` → `home/.qoder(-cn)` 解析；两个变体互不写对方的配置目录；多用户 fixture（两个临时 home）各自安装成功，单 home 失败不阻断另一个。
- [ ] **Step 2: 运行确认失败**。
- [ ] **Step 3: 实现配置**：`QoderIntegrationConfig` 复用于 `integrations.qoder` 与 `integrations.qoder_cn` + 默认值 + 范围校验 + `configs/agent.yaml` 样例 + `agent/CLAUDE.md` 更新。
- [ ] **Step 4: 实现保留式安装**：用 `jsonc.UpsertManagedGroup`/`RemoveManagedGroups` 定位与编辑，`installfile.Update` 落盘；命令构造优先 exec form，回退 shell form + `hookcmd.ShellQuote`；标记 `--managed-by axivow`；状态文件写入产品 ID 与变体，避免两个变体共用一个状态文件。
- [ ] **Step 5: 实现旁路检测**：只读 `settings.json` 的 `disableAllHooks`、`hooksConfig.enabled`、`hooksConfig.headlessFastMode`；返回 `enabled`/`disabled_by_kill_switch`/`disabled_by_config`/`headless_fast_mode`/`unknown`。`--setting-sources` 与 `QODER_HEADLESS_FAST_HOOKS` 无法从文件观察，标 `unknown`。
- [ ] **Step 6: 实现完整性与状态**：安装时把期望命令 SHA-256 写入 `qoder-integration.json`（0600）；`VerifyHooks` 返回 `ok`/`missing`/`modified`/`foreign`；记录 `installed_at`、`last_hook_event_at`。
- [ ] **Step 7: main.go 与多用户安装**：确认 `--managed-by` 仅允许 `axivow`；`--agent qoder`/`--agent qoder-cn` 路由到对应 HookHandler；把 `discoveryHomes` 枚举抽为共享函数，install/uninstall 命令对 Qoder 两个变体按用户 home 逐个执行，成功/失败逐实例记录；root 写入后把文件属主改回该用户（若平台支持）。
- [ ] **Step 8: 运行**：`go test ./agent/... && go vet ./agent/... && go build ./agent/cmd/axivow-agent`。
- [ ] **Step 9: 提交**：`git commit -m "feat(agent): install Qoder hooks for both variants and every user home"`。

---

## Task 7: 能力上报与版本门槛

**Files:**
- Create: `agent/internal/adapter/qoder/capabilities.go`
- Create: `agent/internal/adapter/qoder/capabilities_test.go`
- Modify: `agent/internal/adapter/qoder/adapter.go`（版本探测）
- Modify: `agent/internal/adapter/qoder/settingsfile.go`（读取旁路状态）

**Interfaces:**
- Produces:
  - `func Capabilities(home string, v Variant) []adapter.Capability`；`integration.Qoder` 与 `integration.QoderCN` 各自调用并上报自己的产品 ID
  - 常量 `minHooksVersion = "1.0.29"`、`headlessHookVersion = "1.0.47"`
  - 能力条目按 `(产品 ID, 用户 home)` 实例独立计算；国内版缺失不影响国际版
- 能力条目：
  - `hook:runtime`：`pending_review`（未收到首个事件）/ `supported`（已收到事件）/ `unsupported`（版本不足或旁路禁用）；reason 写明旁路类型
  - `hook:install`：版本达标且未禁用时 supported
  - `hook:bypass`：`enabled` / `disabled_by_kill_switch` / `disabled_by_config` / `headless_fast_mode` / `unknown`
  - `hook:integrity`：`ok` / `missing` / `modified` / `foreign`
  - `hook:sync:PreToolUse`（observe/block/redact）、`:UserPromptSubmit`（observe/block）、`:PermissionRequest`（observe/block）
  - 其余 15 个事件：`hook:observe:<Event>`，actions `observe`
  - `hook:surface:gui`：unsupported；`hook:surface:headless`：版本 `<1.0.47` 时 unknown
  - 未注册事件（`WorktreeCreate` 等）：按契约 §2 标 `unsupported`/`unknown`，reason 注明原因
- 版本探测：按 `Variant.Commands` 依次尝试该变体的命令（国际版 `qoder --version` → `qodercli --version`；国内版 `qodercn --version` → `qoderclicn --version`）；解析失败或无法执行 → `unknown`；不把国际版版本号借给国内版。

- [ ] **Step 1: 写失败测试**：fake 版本输出覆盖 1.0.28 / 1.0.29 / 1.0.46 / 1.0.47 / 1.1.81 / 无法探测；断言能力状态与 reason；未收到事件时 `hook:runtime=pending_review`；`last_hook_event_at` 写入后变 `supported`；旁路状态映射；integrity 四态。
- [ ] **Step 2: 运行确认失败**。
- [ ] **Step 3: 实现版本解析与能力表**；版本不足时 `hook:runtime`/`hook:install` 明确 unsupported，不虚报。
- [ ] **Step 4: 实现状态联动**：`HandleHook` 成功记录事件后刷新 `last_hook_event_at`；`Install` 写入 `trust_required=false`（Qoder 无 per-hook 信任）与 `installed_at`。
- [ ] **Step 5: 运行**：`go test ./agent/internal/adapter/qoder/ -v`。
- [ ] **Step 6: 提交**：`git commit -m "feat(agent): report Qoder hook capabilities and bypass state"`。

---

## Task 8: 发现、adapter 装配与注册

**Files:**
- Create: `agent/internal/discovery/qoder/discover.go`（按需拆分 `mcp.go`、`plugins.go`）
- Create: `agent/internal/discovery/qoder/discover_test.go`
- Create: `agent/internal/integration/qoder.go`
- Modify: `agent/internal/integration/integration.go:145-156`

**Interfaces:**
- Produces:
  - `discovery/qoder.Discover(ctx context.Context, opts discovery.Options) inventory.Snapshot`：只读扫描安装证据、`settings.json`（JSONC 解析）、`mcpServers`（不采集 header/env 值）、插件目录、Skills、`AGENTS.md`；缺失/权限不足只影响 `Complete`，不产生占位资产（参照 `discovery/codex/discover.go:43-83`）。
  - `integration.Qoder`（国际版）与 `integration.QoderCN`（国内版）：同一个实现类型按 `Variant` 参数化，均实现 `Adapter`（`Descriptor`/`InstanceID`/`Capabilities`/`Discover`/`Paths`/`Install`/`Uninstall`）与 `HookHandler`；`Descriptor().ID` 分别为 `qoder` 与 `qoder-cn`；`InstanceID` 基于 `(产品 ID, 配置目录路径)` 哈希；`Paths` 返回该变体的 `SettingsPath` 与 `ProductStatePath`。

- [ ] **Step 1: 写失败测试**：夹具 home 下发现国际版与国内版安装、settings、MCP、插件、Skills；两个变体互不串数据；凭据字段不进入快照；JSONC 注释可解析；缺失目录返回空快照且 `Complete=false`；`InstanceID` 稳定且跨变体不同。
- [ ] **Step 2: 运行确认失败**。
- [ ] **Step 3: 实现发现与装配**；`Install` 先 `DetectBypass`，旁路禁用时拒绝安装并报告原因；`Uninstall` 先移除 hooks 再删状态文件。
- [ ] **Step 4: 注册**：`DefaultAdapters()` 增加 `_ = r.Register(NewQoder())` 与 `_ = r.Register(NewQoderCN())`。
- [ ] **Step 5: 运行**：`go test ./agent/internal/discovery/... ./agent/internal/integration/... -v`。
- [ ] **Step 6: 提交**：`git commit -m "feat(agent): add Qoder discovery and adapter wiring"`。

---

## Task 9: Kill Switch 按产品匹配进程

> 当前 `app/commands.go:196-254` 仍只匹配 basename 含 `claude` 的进程，Codex 也未被覆盖；本 Task 一并产品化，Codex 与 Qoder 同时受益。

**Files:**
- Modify: `agent/internal/app/commands.go:112-114,196-254`
- Modify: `agent/internal/runtime/sessionmap.go`（`SessionPID` 增加 `Product`，`RecordSessionPID` 增加产品参数）
- Modify: `agent/internal/adapter/claudecode/hook.go`（调用点补 `"claude-code"`）
- Modify: `agent/internal/adapter/codex/event.go`（调用点补 `"codex"`）
- Modify: `agent/internal/adapter/qoder/event.go`（调用点补 `"qoder"`）
- Test: `agent/internal/app/commands_test.go`、`agent/internal/runtime/sessionmap_test.go`

**Interfaces:**
- Produces:
  - `type SessionPID struct { SessionID string; Product string; PID int; ObservedAt time.Time }`
  - `func RecordSessionPID(spoolPath, sessionID, product string, pid int) error`；历史记录无 `Product` 时按 `claude-code` 兼容。
  - `func ProcessMatcherFor(product string) func(platform.Process) bool`：`claude-code` 匹配 basename 含 `claude`，`codex` 含 `codex`，`qoder` 与 `qoder-cn` 匹配 basename 含 `qoder`（覆盖 `qoder`/`qodercli`/`qodercn`/`qoderclicn` 四个二进制名）；未知产品返回明确错误。
  - 端点级 kill 覆盖四个内置产品；会话级 kill 使用记录中的产品。

- [ ] **Step 1: 写失败测试**：国际版与国内版会话记录 PID 后均能按会话终止；非 Qoder 进程不误杀；未知产品返回明确错误；端点级 kill 同时覆盖 Claude、Codex、Qoder 国际版、Qoder 国内版。
- [ ] **Step 2: 运行确认失败**。
- [ ] **Step 3: 实现**产品匹配与调度。
- [ ] **Step 4: 运行**：`go test ./agent/internal/app/ ./agent/internal/runtime/ -v`。
- [ ] **Step 5: 提交**：`git commit -m "feat(agent): make kill switch product-aware"`。

---

## Task 10: Backend 事件目录、Span Profile 与展示（需契约评审）

> **前置：** 本 Task 修改 Backend 策略校验、Trace 返回与展示契约，须先按 [`development-workflow.md`](../../architecture/development-workflow.md) 完成接口评审并由契约负责人单写。`api/events/v1/runtime-event.schema.json` 已产品无关，本 Task 不修改共享 schema。

**Files:**
- Modify: `backend/internal/dlp/policy.go:22-40`（事件目录与同步点）
- Modify: `backend/internal/transport/http/policies.go:215-226`（校验接受 Qoder 事件）
- Modify: `backend/internal/runtime/spans.go:45-58`（Span Profile）
- Modify: `backend/internal/transport/agentgrpc/assets.go:225-236`（展示名）
- Modify: `frontend/src/components/AIInventory/model.ts:14-21`（产品名映射；图标可选）
- Test: `backend/internal/dlp/policy_test.go`、`backend/internal/runtime/spans_test.go`

**Interfaces:**
- Backend 事件目录为 `qoder` 与 `qoder-cn` 分别注册 18 个事件（同一份事件名，两个产品）；同步点 = `UserPromptSubmit`、`PreToolUse`、`PermissionRequest`；redact 仅 `PreToolUse`。
- 展示名：`qoder` → “Qoder CLI”，`qoder-cn` → “Qoder CLI（国内版）”；前端产品名映射同步增加两项。
- Span Profile（若 `RegisterSpanProfile` 尚未存在，按 Codex 计划 Task 9 引入）：

```text
turn:       UserPromptSubmit → Stop / StopFailure
tool:       PreToolUse → PostToolUse / PostToolUseFailure（按 tool_use_id）
subagent:   SubagentStart → SubagentStop（按 agent_id）
session:    SessionStart → SessionEnd
```

- [ ] **Step 1: 写失败测试**：控制台可为两个 Qoder 产品的事件分别创建策略；`qoder` 的规则不影响 `qoder-cn`；Qoder 的 redact 规则只允许 PreToolUse；未知 Qoder 事件名被拒绝；Span 按 profile 配对；Claude/Codex Span 结果不变。
- [ ] **Step 2: 运行确认失败**。
- [ ] **Step 3: 实现**事件目录、校验、Span Profile、展示名与前端映射；Qoder 无 `turn_id` 时 Span 退回事件序配对并标 `unknown`。
- [ ] **Step 4: 验证**：`go test ./backend/... && go vet ./backend/...`。
- [ ] **Step 5: 提交**：`git commit -m "feat(backend): support qoder runtime events and spans"`。

---

## Task 11: 端到端验证与实机验收

**Files:**
- Create: `test/integration/qoder_hook_test.go`
- Modify: `docs/architecture/qoder-adapter-hooks.md`（验收记录）

- [ ] **Step 1: 夹具链路测试**：从 `testdata/hooks/pre_tool_use.json` 读取 → `HandleHook` → 断言 deny JSON 与 spool 记录；校验 `agent_product="qoder"`、`native_event_name="PreToolUse"`、native id 与无密钥。
- [ ] **Step 2: 安装往返测试**：在临时 home 分别安装国际版与国内版 → 校验注释/用户条目保留、两个变体互不污染、完整性状态 → 卸载 → 校验文件内容除自有条目外原样保留；重复安装幂等；两个临时用户 home 的安装结果独立。
- [ ] **Step 3: helper 路径测试**：启动 helper 后通过 `HandleHook` 同一载荷走 `helper.Evaluate`，断言输出与本地路径一致；helper 返回空体时断言本地回退。
- [ ] **Step 4: 实机验收（macOS 测试端点，国际版 + 国内版）**：分别安装 Qoder CLI ≥1.1.81 的两个变体与 Agent，验证：
  - SessionStart、UserPromptSubmit、PreToolUse、PostToolUse、Stop 事件到达 Backend，Trace 可见，两个产品 ID 分别呈现；
  - 策略 deny 确实阻止 Bash 命令，且在 `--yolo`/`--dangerously-skip-permissions` 下仍生效；
  - redact 在允许绕过的模式下生成合法 `updatedInput`，其他模式降级 deny；
  - 交互式未信任目录下 hook 是否执行（用户级与项目级分别验证），结果写回契约 §8；
  - `-p` headless 下 PreToolUse deny 生效（1.0.47+）；
  - `disableAllHooks=true` 时能力上报旁路，不产生“已阻断”；
  - 多用户：以 root 服务向第二个普通用户 home 安装，确认该用户运行 Qoder 时 hook 能执行、文件属主/权限正确、该用户卸载后可清理；
  - Windows：git bash 与 powershell 两种 shell、exec form 与 shell form 各验证一次（在可用 Windows 端点）。
- [ ] **Step 5: 失败路径验收**：hook 超时（记录 `not_applied`）、stdout 混入日志（应 fail-closed，确认 adapter 不会产生此类输出）、settings.json 被篡改（integrity=modified）、版本 <1.0.29（安装拒绝）。
- [ ] **Step 6: 全量验证**：`go test ./... && go vet ./... && go build ./agent/cmd/axivow-agent`。
- [ ] **Step 7: 提交**：`git commit -m "test: cover Qoder hook adapter end to end"`。

---

## 风险与开放问题

| 风险 | 影响 | 缓解 |
| --- | --- | --- |
| settings.json 注释导致整体重写 | 破坏用户配置，不可接受 | JSONC 字节级编辑器 + 损坏即拒绝写入 + 备份/原子替换 |
| PreToolUse 输出杂质 fail-closed | 一次日志输出会误拦工具 | stdout 纯净专项测试；日志只走 stderr/本地 |
| 顶层 `decision:"block"` 不阻断 | 误以为已拦截 | 只输出 `decision:"deny"`；契约显式禁用 block |
| 未信任目录交互式执行器拒绝所有 hook | 事件为零但用户以为已保护 | 能力 `pending_review` + 旁路状态 + 实机确认口径 |
| `headlessFastMode`/`--setting-sources` 旁路 | 自动化场景策略被跳过 | 检测 settings 配置；无法从文件观察的标 unknown |
| `disableAllHooks` 只关用户 hook | 误以为策略仍生效 | 能力报告旁路；不把内置 runtime hook 当证据 |
| 版本门槛判断错误 | 低版本上虚报可阻断 | `<1.0.29` 拒绝安装；未知版本 unknown |
| exec form 未实机验证 | hook 无法执行 | Task 1/11 三平台验证；回退 shell form |
| Windows Git Bash/PowerShell 差异 | 命令无法执行 | 显式 `shell` 或 exec form；Windows 实机验收 |
| Qoder 为 Gemini CLI 改造分支，schema 可能漂移 | 升级后解析失败 | 版本门槛 + 宽松解析 + 未知字段保留 + 实机回归 |
| 排队 Prompt 不触发 hook（社区反馈） | 自动化监控缺口 | Task 1 复核 1.1.81；无法修复时能力表注明 |
| 多 hook 冲突/顺序不确定 | deny 可能被用户 hook 影响 | 只承诺 Axivow 自身输出；文档说明 |
| 无 `turn_id` | Span 配对退化 | 按事件序 + tool_use_id 配对，缺失标 unknown |
| 国内版 schema 与国际版漂移 | 同一解析器处理差异字段失败 | 宽松解析 + 两变体独立能力/Span + 实机交叉验证 |
| 同一机器装有两个变体 | 重复事件、策略串扰 | 产品 ID 独立、事件目录独立、安装路径独立；实例 ID 含产品与配置目录 |
| root 服务写入用户 settings.json | 属主错误导致用户 Qoder 不读取 | 安装后回 `chown`；权限校验；失败记录到该用户实例 |
| 多用户 home 枚举不全 | 部分用户无保护 | 复用 `discovery.user_homes_glob`；能力按实例上报，不合并 |
| Backend 策略目录不同步 | Qoder 规则被拒绝 | Task 10 契约评审后两端同步修改 |

**已核实（2026-10-31）：** 见契约 §8 的 12 条。

**仍需实机确认：** 见契约 §8 的 10 条；Task 1 与 Task 11 负责固化。

## 交付顺序与并行边界

```text
Task 1 契约冻结
  ├─ Task 2 运行时注册 ─ Task 4 解析/决策 ─ Task 5 spool ─┐
  ├─ Task 3 JSONC 编辑器 ────────────────────────────────┼─ Task 6 配置/安装 ─ Task 7 能力 ─ Task 11 验收
  ├─ Task 8 发现/装配（依赖 6 的 Paths）─────────────────┘
  ├─ Task 9 Kill Switch（独立，可与 6/7 并行）
  └─ Task 10 Backend/前端（契约评审后，可与 4–7 并行设计）
```

- Task 2 与 Task 3 无依赖，可并行；两者不修改同一文件。
- Task 4 依赖 Task 2 的目录与字段接口，必须在 Task 2 合入后开工。
- Task 5 依赖 Task 4；Task 6 依赖 Task 3 与 Task 5；Task 7 依赖 Task 6；Task 8 依赖 Task 6 与 Task 7。
- Task 9 只改 `app/commands.go` 与 `sessionmap.go`，可与 Task 6/7 并行。
- Task 10 不与 Task 1 同批合入；先评审 Backend 契约语义。
- Task 11 最后执行，覆盖所有失败路径与三平台。

## 验收标准

- Qoder hook 事件能在 Backend Trace 中按产品、事件名、session、工具调用正确呈现，国际版与国内版分别标记。
- PreToolUse deny、UserPromptSubmit deny、PermissionRequest deny 在实机验证中确实阻止对应操作，且在 bypass/YOLO 模式下仍生效；其他事件只观察。
- PreToolUse redact 只在允许绕过审批的模式下生成合法 `updatedInput`；其他情况显式 deny，不静默放行。
- stdout 在 PreToolUse 上始终为合法 JSON 或空，不存在因日志导致 fail-closed 误拦的情况。
- 安装/卸载幂等，覆盖每个真实用户 home 的两个变体；保留注释、用户 hook、未知字段与键顺序；旁路配置被识别并上报；升级或篡改能被完整性校验发现。
- 版本 <1.0.29 拒绝安装；1.0.29–1.0.46 不宣称 headless；≥1.0.47 才按完整能力上报；两个变体的版本独立探测。
- Qoder 国际版与国内版会话均可被 Kill Switch 按产品终止，不误杀其他进程；Codex 同时获得该能力。
- 所有失败路径记录为 `not_applied` 或 coverage gap，不出现“已阻断”的错误结论。
