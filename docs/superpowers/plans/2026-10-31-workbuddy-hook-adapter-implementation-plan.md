# WorkBuddy Hook Adapter 实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 让 Axivow Endpoint Agent 通过 WorkBuddy（腾讯 CodeBuddy 引擎）的 settings hooks 采集运行时事件、执行本地 DLP 与策略，并在已验证控制点阻断/改写，把 WorkBuddy 事件纳入平台会话与审计。

**Architecture:** WorkBuddy hooks 与 Claude Code hooks 同源同构，但配置根、字段集合和执行语义有实质差异。新增独立 `agent/internal/adapter/workbuddy` 包实现安装、解析、normalize 和输出协议；复用 `integration.HookHandler`、`runtime.Policy/Decide`、DLP、spool、helper IPC；runtime 只按产品注册事件目录、字段表和决策标签，不改 Claude Code 行为。首版只把 `PreToolUse` 与 `UserPromptSubmit` 作为同步控制点，其余事件仅观察。

**Tech Stack:** Go 1.26.10、标准库 `encoding/json`/`path/filepath`、现有 `installfile`/`hookcmd` 包、现有 YAML 配置与运行时管线。

**Spec:** [WorkBuddy Enterprise Hooks 配置参考](https://cloud.tencent.cn/document/product/1831/137030)、[CodeBuddy CLI Hooks](https://www.codebuddy.cn/docs/cli/hooks)、[CodeBuddy Agent SDK Hooks](https://www.tencentcloud.com/document/product/1316/84479)、[WorkBuddy 插件规范](https://www.workbuddy.ai/docs/zh/cli/plugins)、[Agent 分发与 Hooks 设计](../../architecture/agent-distribution-and-hooks.md)、[首阶段实现细节](../../architecture/phase-1-implementation-details.md)。Task 1 产出 `docs/architecture/workbuddy-adapter-hooks.md` 后，该文档成为第一契约来源。

## 调研结论（计划的前提）

证据等级：**[官方]** 腾讯云/CodeBuddy 官方文档；**[官方仓库]** 腾讯官方仓库 issue/提交；**[社区实测]** 第三方项目或文章的自述运行时观察；**[未验证]** 只有单一来源或需真机确认。

| 事实 | 结论 | 依据 |
| --- | --- | --- |
| 产品形态 | WorkBuddy 桌面端内置 CodeBuddy Code 引擎（CLI 2.x），hooks 由该引擎实现；官方 hooks 文档全部写 `~/.codebuddy`，没有 WorkBuddy 专属 hooks 文档 | [官方] 1831/137030、1316/84413；[社区实测] BetterHarness、BytePioneer |
| 用户级配置 | 事件键大小写敏感；`hooks.<Event>[].hooks[]`；`type:"command"`；`timeout` 秒；matcher 为正则 | [官方] 1831/137030 |
| 桌面端实际配置根 | 国内版 `~/.workbuddy/settings.json`；国际版 `~/.workbuddy-ai/settings.json`；两者可同机共存 | [社区实测] PowerContext PR #1337、SkillCorpus、teamai-cli 提交、issue #1650 |
| 项目级配置 | `<project>/.codebuddy/settings.json`、`settings.local.json`；WorkBuddy MCP 另用 `<project>/.workbuddy/mcp.json` | [官方] Project 文档、MCP 指南 |
| 事件数量 | 官方名单 27 个；社区在桌面端实测触发 8 个（SessionStart、UserPromptSubmit、PreToolUse、PostToolUse、PermissionRequest、Notification、Stop、PreCompact） | [官方] 1831/137030；[社区实测] workbuddy-buddy、文章 2710858 |
| 公共 stdin 字段 | `session_id`、`transcript_path`、`cwd`、`permission_mode`、`generation_id`、`hook_event_name` | [官方] 1831/137030 |
| 宿主附加字段 | `client`、`version`、`model`；PreToolUse 社区另见 `call_id` | [社区实测] SkillCorpus、文章 2710858 |
| 工具名 | CLI 风格（`Bash`/`Write`/`Edit`）与 IDE/桌面风格（`execute_command`/`write_to_file`/`replace_in_file`）并存；matcher 支持双向别名，但 payload 里是宿主原名 | [官方] IDE Hooks 文档；[社区实测] OpenLogos |
| 阻断语义 | PreToolUse：`permissionDecision:"deny"` 或 exit 2；UserPromptSubmit：`continue:false` 或 exit 2；`decision:"block"` 已废弃 | [官方] 1831/137030 |
| 输入改写 | SDK 文档与 WorkBuddy 5.7.6 实测支持 `updatedInput`；settings 文档写 `modifiedInput`；另一适配器实测 `modifiedInput` 不被读取 | [官方] 1316/84479；[社区实测] a4phone、dsh；**冲突，Task 13 实机定案** |
| 空 stdout | 社区项目称 WorkBuddy 会把空 stdout 当非法 JSON 报错，稳妥做法是输出 `{}` | [社区实测] Clawd workbuddy-hook.js |
| Stop hook | 官方 issue 称宿主 fire-and-forget、不消费 stdout，只读 `allowed`/`message` 并把 message 注入下一轮 | [官方仓库] teamai-cli#354 |
| 超时 | 官方命令 hook 默认 60s；社区报错显示 `UserPromptSubmit`/`PostToolUse` 实际约 10s | [官方] 1831/137030；[社区实测] PowerContext#1659、teamai#1216 |
| Hook 失败 | 超时或异常会阻断整轮（用户感知为消息被 block），不是静默跳过 | [社区实测] SkillCorpus、PowerContext#1659 |
| 执行方式 | 同事件多 hook 并行、相同命令去重；Windows 强制 Git Bash | [官方] 1831/137030 |
| 权限闸门 | settings 有 `disableAllHooks`；企业策略由控制台下发，无本地 managed-settings 文件可读 | [官方] settings 文档、安全中心文档；[社区实测] |
| 资产面 | 应用安装、settings/permissions/sandbox、skills、plugins、MCP、规则/命令/子代理、会话 JSONL、audit-log、logs、`workbuddy.db` | [官方] + [社区实测] |
| Mods 等价插件 | 未发现 WorkBuddy 的 Mods 运行时 API；插件 hooks 是独立机制，不提供进程内事件拦截 | [未验证] 本次调研未找到 |

**对方案的直接影响：** WorkBuddy 不能按 Claude Code 配置路径安装；不能假设所有官方事件都会触发；不能把 Stop/PostToolUse/PermissionRequest 当作可靠控制点；输出必须始终是合法 JSON；`updatedInput`/`modifiedInput` 二选一必须实机定案后才能把改写能力标为 supported。

## 设计决策

1. **产品 ID `workbuddy`，生命周期 `preview`。** 未完成实机验收前不标 `active`；能力按事件逐项上报，未验证事件一律 `unknown`。
2. **双数据根，只向已存在的根安装。** `~/.workbuddy` 与 `~/.workbuddy-ai` 都探测；两个都存在时都安装（两套发行版可同机共存）；都不存在视为产品未安装，返回明确错误，不创建目录。`WORKBUDDY_CONFIG_DIR`/`CODEBUDDY_CONFIG_DIR`/`WORKBUDDY_DIR` 只作为发现证据读取，绝不用于覆盖 Axivow 配置。
3. **安装器复制 Claude 的保留式对账逻辑到独立包。** 复用 `installfile`（锁、备份、原子写）与 `hookcmd`（引号），在 `adapter/workbuddy` 内维护自己的 `managedEvents`/`hookCommand`/`reconcileEvent`，参数化产品 ID 与 handler `timeout`。不修改 `claudecode` 包，避免回归；与 Codex adapter 各自持有安装逻辑的现状一致。
4. **所有权标记沿用 `AXIVOW_MANAGED_HOOK=1`，并额外要求命令含 `--agent workbuddy`。** 同一台机器上 Claude 与 WorkBuddy 的 settings 文件不同，但收紧识别可避免误删用户从 Claude 复制过来的命令。
5. **只注册 12 个有官方语义的事件。** `SessionStart`、`SessionEnd`、`SubagentStart`、`SubagentStop`、`UserPromptSubmit`、`PreToolUse`、`PostToolUse`、`PermissionRequest`、`Notification`、`Stop`、`PreCompact`、`PostCompact`。其余 15 个官方名单事件只进入能力表并标 `unknown`，不写入配置。
6. **同步控制点只有 `PreToolUse` 与 `UserPromptSubmit`。** Stop 因宿主不消费 stdout 且行为有版本冲突，仅观察；PostToolUse 只能改结果不能撤销副作用，仅观察；PermissionRequest 无输出 schema 且 `dontAsk` 模式不产生，仅观察、能力 `unknown`。
7. **所有路径都必须输出合法 JSON。** 无意见输出 `{}`；deny/allow 输出完整对象；解析失败或超限时也先写 `{}` 再返回非阻断错误，避免 WorkBuddy 报 invalid JSON 或误判。
8. **PreToolUse 改写用 `updatedInput`。** 契约先按 SDK 文档与 5.7.6 实测冻结；Task 13 若证明只认 `modifiedInput`，同一次提交内改契约文档、结构体 tag 与 golden，不双写两个字段。
9. **改写不绕过审批。** 只有 `permission_mode` 为 `acceptEdits` 或 `bypassPermissions` 时才输出 `allow`+`updatedInput`；其他模式（含 `auto`、`dontAsk`、`plan`、缺失）一律显式 deny，理由“需要审批，无法自动改写”。
10. **执行状态只表达“已写出”。** WorkBuddy 不回执 hook 决策是否生效，spool 只用 `emitted_deny`/`emitted_redact`/`not_applied`，绝不写 `enforced`。
11. **超时进 YAML。** `integrations.workbuddy.hook_timeout_seconds`（1–120，默认 10），安装器写入每个自有 handler 的 `timeout` 字段。选 10 是因为社区实测部分事件宿主上限约 10s；Axivow hook 自身目标 <2s。
12. **发现面按已证实路径采集，密钥值不采集。** `models.json`、`config.yaml`、`mcp.json` 的 `env`/`headers`、`workbuddy.db`、`storage/` 只记录存在性与键名，不读取值。
13. **Kill Switch 按产品匹配进程。** WorkBuddy 进程名与 Claude/Codex 不同，必须参数化匹配规则，否则端点级 Kill Switch 对 WorkBuddy 无效。

## 范围与非目标

- **范围内：** hooks 安装/卸载、12 事件解析与标准化、本地 DLP、策略评估、PreToolUse deny/改写、UserPromptSubmit 阻断、spool 上报、逐事件能力上报、7 类资产发现、Kill Switch 产品化、单元测试与端到端测试、契约文档。
- **范围外：** PostToolUse 的 `updatedToolOutput` 改写、Stop 阻断/续跑、PermissionRequest 阻断、`additionalContext` 注入、WorkBuddy 插件（`.codebuddy-plugin`）接入、企业控制台策略/审计 API、`workbuddy.db` 解析、transcript 内容上传、模型 Gateway。
- **不做：** 修改 `settings.json` 的 `hooks` 以外顶层键；改写 `models.json`/`config.yaml`/`mcp.json`；自动重启 WorkBuddy；创建不存在的产品目录；引入新的第三方 Go 依赖。

## Global Constraints

- Agent 配置只从显式 YAML 读取；禁止用环境变量读取或覆盖 Axivow 配置。产品数据根相关的 `WORKBUDDY_CONFIG_DIR`/`CODEBUDDY_CONFIG_DIR` 仅作为第三方产品观察证据（与 `CLAUDE_CONFIG_DIR` 先例一致）。
- 安装器只增量管理 Axivow 自有条目：保留用户条目、未知顶层键与语义内容（JSON 键顺序、缩进、换行可能被规范化）；写入加锁、备份、原子替换；卸载不得删除整个文件。
- 观察不得标成阻断；策略下发、adapter 决策、端点执行结果三者分开记录。
- 事件离开端点前完成凭证脱敏；无法解析的原载荷丢弃而不是原样上报；`transcript_path` 只记录路径，不读取文件内容。
- 代码分析使用 codegraph；Go 代码 `gofmt`；每个 Task 合入前运行 `go test ./agent/...`、`go vet ./agent/...` 和目标构建。
- 单文件保持单一职责，通常不超过约 500 行；新增内容放入新文件时同步更新本计划的 File Structure。
- 涉及根级文件、`go.mod`、`api/`、共享配置的改动遵循 `docs/architecture/development-workflow.md` 的单写者规则。

## File Structure

| 路径 | 责任 |
| --- | --- |
| `docs/architecture/workbuddy-adapter-hooks.md` | 事件目录、stdin 字段、输出契约、失败语义、版本门槛、实机验证记录 |
| `agent/internal/adapter/workbuddy/adapter.go` | 产品常量、`New`、`Descriptor`、数据根、`InstanceID`、版本探测 |
| `agent/internal/adapter/workbuddy/settings.go` | settings 保留式安装/卸载、所有权识别、`disableAllHooks` 闸门 |
| `agent/internal/adapter/workbuddy/install.go` | Axivow 自有 `workbuddy-integration.json` 状态文件 |
| `agent/internal/adapter/workbuddy/hook.go` | `HookEvent`、解析、`normalize`、`HandleHook` |
| `agent/internal/adapter/workbuddy/decision.go` | PreToolUse/UserPromptSubmit 输出结构、`writeDecision`、改写校验 |
| `agent/internal/adapter/workbuddy/event.go` | spool 观测事件、策略决定、覆盖缺口、会话身份 |
| `agent/internal/adapter/workbuddy/capabilities.go` | 版本/安装/hook/逐事件能力表 |
| `agent/internal/adapter/workbuddy/testdata/hooks/` | 12 个事件的 stdin 夹具与 golden 说明 |
| `agent/internal/integration/workbuddy.go` | `integration.Adapter` + `HookHandler` 装配 |
| `agent/internal/integration/integration.go` | `DefaultAdapters()` 注册 `NewWorkBuddy()` |
| `agent/internal/runtime/catalog.go` | 注册 WorkBuddy 事件目录、同步点、可改写点 |
| `agent/internal/runtime/dlp.go` | `KnownFieldNamesFor("workbuddy")` |
| `agent/internal/runtime/decision.go` | `workbuddy` 的 `emitted_*` 标签 |
| `agent/internal/discovery/workbuddy/discover.go` | 发现编排与快照组装 |
| `agent/internal/discovery/workbuddy/install.go` | 应用路径、版本、数据根证据 |
| `agent/internal/discovery/workbuddy/settings.go` | user/project settings、permissions、sandbox、hooks |
| `agent/internal/discovery/workbuddy/mcp.go` | 用户级/项目级 MCP 配置，只记键名 |
| `agent/internal/discovery/workbuddy/skills.go` | 多个候选 skills 根与 `SKILL.md` frontmatter |
| `agent/internal/discovery/workbuddy/plugins.go` | `installed_plugins.json`、`enabledPlugins`、`plugin.json` |
| `agent/internal/discovery/workbuddy/prompts.go` | `CODEBUDDY.md`、`AGENTS.md`、rules/commands/agents |
| `agent/internal/discovery/workbuddy/projects.go` | 从会话 JSONL 的 `cwd` 反推项目根 |
| `agent/internal/discovery/workbuddy/endpoints.go` | 模型端点证据，只记录 URL 主体与键名 |
| `agent/internal/app/commands.go` | Kill Switch 按产品匹配进程 |
| `agent/internal/config/config.go`、`configs/agent.yaml` | `integrations.workbuddy` 配置与校验 |
| `test/integration/agent-backend/workbuddy_hook_test.go` | 合成 hook 输入 → spool → 事件归属端到端 |

---

## Task 1: 冻结 WorkBuddy Hook 契约与测试夹具

**Files:**
- Create: `docs/architecture/workbuddy-adapter-hooks.md`
- Create: `agent/internal/adapter/workbuddy/testdata/hooks/README.md`
- Create: `agent/internal/adapter/workbuddy/testdata/hooks/*.json`（12 个事件各一份）

**Interfaces:**
- Produces: 事件名、stdin 字段表、`KnownFieldNamesFor("workbuddy")` 候选清单、逐事件 golden、能力状态定义；后续所有 Task 以本文档为准。

- [ ] **Step 1: 写契约文档骨架**

按 `docs/architecture/codex-adapter-hooks.md` 的章节结构写 `workbuddy-adapter-hooks.md`，至少包含：版本门槛与运行表面、事件目录（12 个注册 + 15 个仅能力表）、matcher 语义、stdin 字段、输出契约、失败语义、信任与权限闸门、实机验证清单。开头写明：

```markdown
- 状态：契约基线，Task 1 冻结
- 日期：2026-10-31
- 上游事实来源：腾讯云 WorkBuddy Enterprise Hooks、CodeBuddy CLI Hooks、CodeBuddy Agent SDK、社区实测
- 实现与本文档不一致时，先修改本文档并说明理由。
```

- [ ] **Step 2: 写入事件目录表**

```markdown
| 事件 | 注册 | matcher | 控制点 | 可阻断 | 可改写 | 证据 |
| --- | --- | --- | --- | --- | --- | --- |
| SessionStart | 是 | source | Observe | 否 | 否 | 官方 + 社区实测 |
| SessionEnd | 是 | reason | Observe | 否 | 否 | 官方；社区未观察到触发 |
| SubagentStart | 是 | 无 | Observe | 否 | 否 | 官方 |
| SubagentStop | 是 | 无 | Observe | 否 | 否 | 官方；社区未观察 |
| UserPromptSubmit | 是 | 无 | 同步 | 是 | 否 | 官方 + 社区实测 |
| PreToolUse | 是 | tool_name | 同步 | 是 | 是 | 官方 + 社区实测 |
| PostToolUse | 是 | tool_name | Observe | 否 | 否 | 官方；社区实测字段缺失 |
| PermissionRequest | 是 | tool_name | Observe | 否 | 否 | 官方名单；无输出 schema |
| Notification | 是 | notification_type | Observe | 否 | 否 | 官方 + 社区实测 |
| Stop | 是 | 无 | Observe | 否 | 否 | 官方；官方 issue 称不消费 stdout |
| PreCompact | 是 | trigger | Observe | 否 | 否 | 官方 + 单作者实测 |
| PostCompact | 是 | trigger | Observe | 否 | 否 | 官方；社区未观察 |
```

其余 15 个官方名单事件（`PermissionDenied`、`PostToolUseFailure`、`StopFailure`、`TaskCreated`、`TaskCompleted`、`TeammateIdle`、`InstructionsLoaded`、`ConfigChange`、`FileChanged`、`CwdChanged`、`WorktreeCreate`、`WorktreeRemove`、`Elicitation`、`ElicitationResult`、`Setup`）写入“仅能力表”小节，状态 `unknown`，不注册、不写配置。

- [ ] **Step 3: 写入 stdin 字段与输出 golden**

字段表必须逐项标注“进入 Fields / 进入 KnownFieldNames / 只作路径证据”。输出 golden 至少覆盖：

```json
{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"命中策略：禁止读取 ~/.aws/**"}}
```

```json
{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"allow","updatedInput":{"command":"grep -rn 'sk-[已脱敏:api_key]' src/"}}}
```

```json
{"continue":false,"reason":"命中策略：拒绝该提示词"}
```

```json
{}
```

- [ ] **Step 4: 建 12 个合成夹具**

每个夹具一个文件，文件名 snake_case（如 `pre_tool_use.json`），字段名与官方原文一致，值为虚构内容，不含真实凭据。`README.md` 写明每个夹具的必填/可选字段和对应 golden。示例：

```json
{
  "session_id": "fixture-session-0001",
  "transcript_path": "~/.workbuddy/projects/-Users-fixture-demo/fixture-session-0001.jsonl",
  "cwd": "/Users/fixture/demo",
  "permission_mode": "default",
  "generation_id": "gen-fixture-0001",
  "hook_event_name": "PreToolUse",
  "tool_name": "Bash",
  "tool_use_id": "toolu_fixture_0001",
  "tool_input": {"command": "cat ~/.aws/credentials"}
}
```

- [ ] **Step 5: 运行文档检查并提交**

Run: `grep -c '^|' docs/architecture/workbuddy-adapter-hooks.md && ls agent/internal/adapter/workbuddy/testdata/hooks/*.json | wc -l`
Expected: 字段表非空，夹具数为 12。

```bash
git add docs/architecture/workbuddy-adapter-hooks.md agent/internal/adapter/workbuddy/testdata/hooks/
git commit -m "docs(agent): freeze WorkBuddy hook adapter contract and fixtures"
```

---

## Task 2: Adapter 元数据、数据根、版本探测与 InstanceID

**Files:**
- Create: `agent/internal/adapter/workbuddy/adapter.go`
- Test: `agent/internal/adapter/workbuddy/adapter_test.go`

**Interfaces:**
- Produces:
  - `const ProductID = adapter.ProductID("workbuddy")`
  - `const AdapterVersion = "0.1.0"`
  - `func New() *Product`
  - `func (p *Product) Descriptor() adapter.Descriptor`
  - `func DataRoots(home string) []string`
  - `func SettingsPaths(home string) []string`
  - `func DetectVersion(home string) string`
  - `func InstanceID(home string) string`

- [ ] **Step 1: 写失败测试**

```go
func TestDataRootsIncludesBothDistributions(t *testing.T) {
	home := t.TempDir()
	mkdir(t, filepath.Join(home, ".workbuddy"))
	mkdir(t, filepath.Join(home, ".workbuddy-ai"))
	got := DataRoots(home)
	want := []string{filepath.Join(home, ".workbuddy"), filepath.Join(home, ".workbuddy-ai")}
	if !slices.Equal(got, want) {
		t.Fatalf("DataRoots = %v, want %v", got, want)
	}
}

func TestSettingsPathsAppendsSettingsJSON(t *testing.T) {
	home := t.TempDir()
	got := SettingsPaths(home)
	if got[0] != filepath.Join(home, ".workbuddy", "settings.json") {
		t.Fatalf("unexpected settings path: %v", got)
	}
}

func TestDetectVersionReadsGenieVersion(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "product.json")
	if err := os.WriteFile(path, []byte(`{"genieVersion":"5.9.3"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := readGenieVersion(path); got != "5.9.3" {
		t.Fatalf("version = %q, want 5.9.3", got)
	}
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./agent/internal/adapter/workbuddy/ -run 'TestDataRoots|TestSettingsPaths|TestDetectVersion' -v`
Expected: FAIL，`undefined: DataRoots` 等。

- [ ] **Step 3: 写最小实现**

```go
package workbuddy

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/adapter"
)

const (
	ProductID      = adapter.ProductID("workbuddy")
	AdapterVersion = "0.1.0"
)

var dataRootNames = []string{".workbuddy", ".workbuddy-ai"}

type Product struct{}

func New() *Product { return &Product{} }

func (p *Product) Descriptor() adapter.Descriptor {
	return adapter.Descriptor{
		ID:          ProductID,
		DisplayName: "WorkBuddy",
		Lifecycle:   adapter.LifecyclePreview,
		Version:     AdapterVersion,
	}
}

func DataRoots(home string) []string {
	roots := make([]string, 0, len(dataRootNames))
	for _, name := range dataRootNames {
		roots = append(roots, filepath.Join(home, name))
	}
	return roots
}

func SettingsPaths(home string) []string {
	roots := DataRoots(home)
	out := make([]string, 0, len(roots))
	for _, root := range roots {
		out = append(out, filepath.Join(root, "settings.json"))
	}
	return out
}

func ExistingSettingsPaths(home string) []string {
	out := make([]string, 0, 2)
	for _, path := range SettingsPaths(home) {
		if info, err := os.Stat(filepath.Dir(path)); err == nil && info.IsDir() {
			out = append(out, path)
		}
	}
	return out
}

func DetectVersion(home string) string {
	for _, path := range productJSONPaths() {
		if v := readGenieVersion(path); v != "" {
			return v
		}
	}
	return ""
}

func productJSONPaths() []string {
	switch runtime.GOOS {
	case "darwin":
		return []string{
			"/Applications/WorkBuddy.app/Contents/Resources/app.asar.unpacked/cli/product.json",
			"/Applications/WorkBuddy AI.app/Contents/Resources/app.asar.unpacked/cli/product.json",
		}
	case "windows":
		local := os.Getenv("LOCALAPPDATA") // OS 安装路径，不是 Axivow 配置
		if local == "" {
			return nil
		}
		return []string{
			filepath.Join(local, "Programs", "WorkBuddy", "resources", "app.asar.unpacked", "cli", "product.json"),
			filepath.Join(local, "Programs", "WorkBuddyAI", "resources", "app.asar.unpacked", "cli", "product.json"),
		}
	default:
		return nil
	}
}

func readGenieVersion(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	var meta struct {
		GenieVersion string `json:"genieVersion"`
	}
	if json.Unmarshal(data, &meta) != nil {
		return ""
	}
	return meta.GenieVersion
}

func InstanceID(home string) string {
	if strings.TrimSpace(home) == "" {
		home, _ = os.UserHomeDir()
	}
	sum := sha256.Sum256([]byte(filepath.Clean(home) + "\x00workbuddy"))
	return "workbuddy-" + hex.EncodeToString(sum[:8])
}
```

`adapter.LifecyclePreview` 若不存在，按现有枚举名（`scaffold`/`preview`/`active`）使用实际常量名。

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./agent/internal/adapter/workbuddy/ -v`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
gofmt -w agent/internal/adapter/workbuddy/adapter.go agent/internal/adapter/workbuddy/adapter_test.go
git add agent/internal/adapter/workbuddy/adapter.go agent/internal/adapter/workbuddy/adapter_test.go
git commit -m "feat(agent): add WorkBuddy adapter metadata and data roots"
```

---

## Task 3: Settings Hooks 安装与卸载

**Files:**
- Create: `agent/internal/adapter/workbuddy/settings.go`
- Create: `agent/internal/adapter/workbuddy/install.go`
- Test: `agent/internal/adapter/workbuddy/settings_test.go`

**Interfaces:**
- Consumes: `installfile.Update`, `installfile.RemoveOwnedBackups`, `hookcmd.ShellQuote`/`WindowsQuote`。
- Produces:
  - `const ManagedHookMarker = "AXIVOW_MANAGED_HOOK=1"`
  - `var ManagedEvents []string`
  - `func Install(home, exePath, configPath, statePath string, timeoutSeconds int) error`
  - `func Uninstall(home, exePath, configPath, statePath string) error`
  - `func InstallSettings(path, exePath, configPath string, timeoutSeconds int) error`（单文件测试入口）
  - `func UninstallSettings(path, exePath, configPath string) error`
  - `func EnsureHooksAllowed(settingsPath string) error`
  - `func InstalledEvents(settingsPath string) map[string]bool`
  - `type HooksDisabledError struct{ Reason string }`
  - `type IntegrationState struct`、`WriteIntegrationState`、`RemoveIntegrationState`（与 `adapter/codex/install.go` 一致的 Axivow 自有状态文件）

- [ ] **Step 1: 写失败测试**

```go
func TestInstallPreservesUserHooksAndTopLevelKeys(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	original := `{
  "theme": "dark",
  "hooks": {
    "PreToolUse": [
      {"matcher": "Bash", "hooks": [{"type": "command", "command": "user-guard.sh"}]}
    ]
  }
}`
	writeFile(t, path, original)
	if err := InstallSettings(path, "/opt/axivow-agent", "/etc/axivow/agent.yaml", 10); err != nil {
		t.Fatal(err)
	}
	root := readJSON(t, path)
	if root["theme"] != "dark" {
		t.Fatalf("top-level key lost: %v", root)
	}
	assertHandlerCount(t, root, "PreToolUse", 2) // 用户 1 + Axivow 1
}

func TestInstallIsIdempotent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	writeFile(t, path, "{}")
	for i := 0; i < 3; i++ {
		if err := InstallSettings(path, "/opt/axivow-agent", "/etc/axivow/agent.yaml", 10); err != nil {
			t.Fatal(err)
		}
	}
	assertHandlerCount(t, readJSON(t, path), "PreToolUse", 1)
}

func TestUninstallRemovesOnlyOwnedHandlers(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	writeFile(t, path, `{"hooks":{"PreToolUse":[{"hooks":[{"type":"command","command":"user-guard.sh"}]}]}}`)
	if err := InstallSettings(path, "/opt/axivow-agent", "/etc/axivow/agent.yaml", 10); err != nil {
		t.Fatal(err)
	}
	if err := UninstallSettings(path, "/opt/axivow-agent", "/etc/axivow/agent.yaml"); err != nil {
		t.Fatal(err)
	}
	assertHandlerCount(t, readJSON(t, path), "PreToolUse", 1)
}

func TestDisableAllHooksReturnsError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	writeFile(t, path, `{"disableAllHooks":true}`)
	err := EnsureHooksAllowed(path)
	var disabled *HooksDisabledError
	if !errors.As(err, &disabled) {
		t.Fatalf("want HooksDisabledError, got %v", err)
	}
}
```

说明：测试直接调用包内 `InstallSettings(path, ...)`；对外 `Install(home, ...)` 只是遍历 `ExistingSettingsPaths(home)` 的包装，便于单文件测试。

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./agent/internal/adapter/workbuddy/ -run TestInstall -v`
Expected: FAIL，`undefined: InstallSettings`。

- [ ] **Step 3: 写实现**

以 `agent/internal/adapter/claudecode/settings.go` 为蓝本，差异如下：

```go
// ManagedEvents 是首版注册的官方事件；其余官方名单事件只在能力表出现。
var ManagedEvents = []string{
	"SessionStart", "SessionEnd", "SubagentStart", "SubagentStop",
	"UserPromptSubmit", "PreToolUse", "PostToolUse", "PermissionRequest",
	"Notification", "Stop", "PreCompact", "PostCompact",
}

func hookCommand(exePath, configPath, event string, timeoutSeconds int) (string, int) {
	command := ManagedHookMarker + " " + hookcmd.ShellQuote(exePath) +
		" hook --config " + hookcmd.ShellQuote(configPath) +
		" --agent workbuddy --event " + event
	if runtime.GOOS == "windows" {
		command = "set \"" + ManagedHookMarker + "\" && " + hookcmd.WindowsQuote(exePath) +
			" hook --config " + hookcmd.WindowsQuote(configPath) +
			" --agent workbuddy --event " + event
	}
	return command, timeoutSeconds
}

func isAxivowHookCommand(command string) bool {
	return strings.Contains(command, ManagedHookMarker) &&
		strings.Contains(command, " hook ") &&
		strings.Contains(command, "--agent workbuddy")
}
```

`reconcileEvent` 复制 Claude 版本并做两处修改：

1. 新分组 handler 写入 `timeout`：

```go
newGroup := map[string]any{
	"matcher": "*",
	"hooks": []map[string]any{{
		"type": "command", "command": want, "timeout": timeoutSeconds,
	}},
}
```

2. 已有 Axivow handler 的 `command` 或 `timeout` 任一不同都原地更新：

```go
var currentTimeout int
_ = json.Unmarshal(fields["timeout"], &currentTimeout)
if current != want || currentTimeout != timeoutSeconds {
	fields["command"] = mustJSON(want)
	fields["timeout"] = mustJSON(timeoutSeconds)
	updated, err := json.Marshal(fields)
	...
}
```

`hookPolicyBlockReason` 只检查 `disableAllHooks`（WorkBuddy 官方 schema 有该字段；`allowManagedHooksOnly` 未在 WorkBuddy 文档出现，不臆造）：

```go
func hookPolicyBlockReason(settingsPath string) (string, bool) {
	paths := []string{settingsPath, filepath.Join(filepath.Dir(settingsPath), "settings.local.json")}
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var root struct {
			DisableAllHooks *bool `json:"disableAllHooks"`
		}
		if json.Unmarshal(data, &root) != nil {
			continue
		}
		if root.DisableAllHooks != nil && *root.DisableAllHooks {
			return "Hook 已禁用（" + path + " 中 disableAllHooks=true）", true
		}
	}
	return "", false
}
```

`Install(home, ...)` 的行为：

```go
type IntegrationState struct {
	Product        string    `json:"product"`
	AdapterVersion string    `json:"adapter_version"`
	Home           string    `json:"home,omitempty"`
	Mode           string    `json:"mode"`
	SettingsPaths  []string  `json:"settings_paths"`
	InstalledAt    time.Time `json:"installed_at"`
}

func NewIntegrationState(home string, paths []string) IntegrationState {
	return IntegrationState{
		Product:        string(ProductID),
		AdapterVersion: AdapterVersion,
		Home:           filepath.Clean(home),
		Mode:           "hooks",
		SettingsPaths:  append([]string(nil), paths...),
		InstalledAt:    time.Now().UTC(),
	}
}

// ErrProductNotInstalled 表示两个数据根都不存在；不得创建目录，也不得报告已安装。
var ErrProductNotInstalled = errors.New("未发现 WorkBuddy 数据目录，产品未安装")

func Install(home, exePath, configPath, statePath string, timeoutSeconds int) error {
	paths := ExistingSettingsPaths(home)
	if len(paths) == 0 {
		return ErrProductNotInstalled
	}	for _, path := range paths {
		if err := EnsureHooksAllowed(path); err != nil {
			return err
		}
		if err := InstallSettings(path, exePath, configPath, timeoutSeconds); err != nil {
			return err
		}
	}
	return WriteIntegrationState(statePath, NewIntegrationState(home, paths))
}

func Uninstall(home, exePath, configPath, statePath string) error {
	for _, path := range ExistingSettingsPaths(home) {
		if err := UninstallSettings(path, exePath, configPath); err != nil {
			return err
		}
		installfile.RemoveOwnedBackups(path)
	}
	return RemoveIntegrationState(statePath)
}
```

`WriteIntegrationState`/`RemoveIntegrationState` 按 `agent/internal/adapter/codex/install.go` 的模式实现：0600 权限、同目录临时文件 + rename、只删除 Axivow 自有文件。产品目录不存在时视为无需卸载，返回 nil。

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./agent/internal/adapter/workbuddy/ -run 'TestInstall|TestUninstall|TestDisableAllHooks' -v`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
gofmt -w agent/internal/adapter/workbuddy/settings.go agent/internal/adapter/workbuddy/settings_test.go
git add agent/internal/adapter/workbuddy/settings.go agent/internal/adapter/workbuddy/settings_test.go
git commit -m "feat(agent): install WorkBuddy hooks with preserve-and-reconcile"
```

---

## Task 4: HookEvent 解析、normalize 与字段表

**Files:**
- Create: `agent/internal/adapter/workbuddy/hook.go`
- Test: `agent/internal/adapter/workbuddy/hook_test.go`
- Test data: `agent/internal/adapter/workbuddy/testdata/hooks/*.json`（Task 1）

**Interfaces:**
- Produces:
  - `type HookEvent struct`
  - `func ParseHookEvent(data []byte) (HookEvent, error)`
  - `func Normalize(e HookEvent) adapter.RuntimeEvent`
  - `var KnownFieldNames []string`
- Consumes: `adapter.RuntimeEvent`、`runtime.DetectSurfaceFor`。

- [ ] **Step 1: 写失败测试（夹具驱动）**

```go
func TestNormalizePreToolUse(t *testing.T) {
	data := readFixture(t, "pre_tool_use.json")
	e, err := ParseHookEvent(data)
	if err != nil {
		t.Fatal(err)
	}
	got := Normalize(e)
	if got.Product != ProductID {
		t.Fatalf("product = %q", got.Product)
	}
	if got.NativeEventName != "PreToolUse" || got.NativeSessionID != "fixture-session-0001" {
		t.Fatalf("native identity mismatch: %+v", got)
	}
	if got.NativeToolID != "toolu_fixture_0001" {
		t.Fatalf("native tool id = %q", got.NativeToolID)
	}
	if _, ok := got.Fields["tool_input"]; !ok {
		t.Fatal("tool_input missing")
	}
}

func TestNormalizeToleratesMissingToolResponse(t *testing.T) {
	data := []byte(`{"hook_event_name":"PostToolUse","session_id":"s","tool_name":"Read"}`)
	e, err := ParseHookEvent(data)
	if err != nil {
		t.Fatal(err)
	}
	got := Normalize(e)
	if _, ok := got.Fields["tool_response"]; ok {
		t.Fatal("missing tool_response must not appear as a field")
	}
}

func TestKnownFieldNamesMatchNormalize(t *testing.T) {
	// 用全字段夹具断言 Normalize 产出的键集合 == KnownFieldNames 的子集，
	// 且差异只能是“该事件不提供的字段”。
	e, _ := ParseHookEvent(readFixture(t, "all_fields.json"))
	fields := Normalize(e).Fields
	for name := range fields {
		if !slices.Contains(KnownFieldNames, name) {
			t.Fatalf("normalize produced undeclared field %q", name)
		}
	}
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./agent/internal/adapter/workbuddy/ -run 'TestNormalize|TestKnownFieldNames' -v`
Expected: FAIL，`undefined: ParseHookEvent`。

- [ ] **Step 3: 写实现**

```go
// HookEvent 是 WorkBuddy command hook 的 stdin 信封。官方公共字段与
// CodeBuddy/Claude 同构；client/version/model/call_id 为社区实测的宿主附加字段。
type HookEvent struct {
	HookEventName string `json:"hook_event_name"`
	SessionID     string `json:"session_id"`
	TranscriptPath string `json:"transcript_path"`
	Cwd           string `json:"cwd"`
	PermissionMode string `json:"permission_mode"`
	GenerationID  string `json:"generation_id"`
	Client        string `json:"client"`
	HostVersion   string `json:"version"`
	Model         string `json:"model"`

	Prompt        string          `json:"prompt"`
	ToolName      string          `json:"tool_name"`
	ToolUseID     string          `json:"tool_use_id"`
	CallID        string          `json:"call_id"`
	ToolInput     json.RawMessage `json:"tool_input"`
	ToolResponse  json.RawMessage `json:"tool_response"`
	Source        string          `json:"source"`
	Reason        string          `json:"reason"`
	Trigger       string          `json:"trigger"`
	CustomInstructions string     `json:"custom_instructions"`
	CompactSummary string         `json:"compact_summary"`
	NotificationType string       `json:"notification_type"`
	Message       string          `json:"message"`
	AgentID       string          `json:"agent_id"`
	AgentType     string          `json:"agent_type"`
	StopHookActive *bool          `json:"stop_hook_active"`
	LastAssistantMessage string   `json:"last_assistant_message"`

	Extra map[string]json.RawMessage `json:"-"`
}
```

`UnmarshalJSON` 与 `hookEventFieldNames` 直接复用 Codex 的反射派生写法（`agent/internal/adapter/codex/hook.go:99-131`），保证未知字段保留在 `Extra`。

`Normalize` 的字段集必须与 `KnownFieldNames` 逐项一致：

```go
var KnownFieldNames = []string{
	"prompt", "tool_name", "tool_use_id", "call_id", "tool_input", "tool_response",
	"cwd", "permission_mode", "generation_id", "model", "client", "version",
	"source", "reason", "trigger", "custom_instructions", "compact_summary",
	"notification_type", "message", "agent_id", "agent_type",
	"stop_hook_active", "last_assistant_message",
}

func Normalize(e HookEvent) adapter.RuntimeEvent {
	fields := map[string]any{}
	addString(fields, "prompt", e.Prompt)
	addString(fields, "tool_name", e.ToolName)
	addString(fields, "tool_use_id", e.ToolUseID)
	addString(fields, "call_id", e.CallID)
	addRaw(fields, "tool_input", e.ToolInput)
	addRaw(fields, "tool_response", e.ToolResponse)
	addString(fields, "cwd", e.Cwd)
	addString(fields, "permission_mode", e.PermissionMode)
	addString(fields, "generation_id", e.GenerationID)
	addString(fields, "model", e.Model)
	addString(fields, "client", e.Client)
	addString(fields, "version", e.HostVersion)
	addString(fields, "source", e.Source)
	addString(fields, "reason", e.Reason)
	addString(fields, "trigger", e.Trigger)
	addString(fields, "custom_instructions", e.CustomInstructions)
	addString(fields, "compact_summary", e.CompactSummary)
	addString(fields, "notification_type", e.NotificationType)
	addString(fields, "message", e.Message)
	addString(fields, "agent_id", e.AgentID)
	addString(fields, "agent_type", e.AgentType)
	if e.StopHookActive != nil {
		fields["stop_hook_active"] = *e.StopHookActive
	}
	addString(fields, "last_assistant_message", e.LastAssistantMessage)

	toolID := e.ToolUseID
	if toolID == "" {
		toolID = e.CallID
	}
	return adapter.RuntimeEvent{
		Product:         ProductID,
		AdapterVersion:  AdapterVersion,
		Surface:         adapter.Surface(runtime.DetectSurfaceFor(string(ProductID))),
		NativeEventName: e.HookEventName,
		NativeSessionID: e.SessionID,
		NativeAgentID:   e.AgentID,
		NativeToolID:    toolID,
		Fields:          fields,
	}
}
```

`addString`/`addRaw` 从 Codex 的 `addStringField`/`addRawField` 复制，行为一致：空值不产生字段。

- [ ] **Step 4: 补齐 `all_fields.json` 并运行测试**

Run: `go test ./agent/internal/adapter/workbuddy/ -run 'TestNormalize|TestKnownFieldNames' -v`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
gofmt -w agent/internal/adapter/workbuddy/hook.go agent/internal/adapter/workbuddy/hook_test.go
git add agent/internal/adapter/workbuddy/hook.go agent/internal/adapter/workbuddy/hook_test.go agent/internal/adapter/workbuddy/testdata/hooks/
git commit -m "feat(agent): parse and normalize WorkBuddy hook events"
```

---

## Task 5: 决策输出（PreToolUse / UserPromptSubmit / 无意见 `{}`）

**Files:**
- Create: `agent/internal/adapter/workbuddy/decision.go`
- Test: `agent/internal/adapter/workbuddy/decision_test.go`

**Interfaces:**
- Produces:
  - `func WriteDecision(w io.Writer, e HookEvent, d runtime.Decision, redacted json.RawMessage) error`
  - `func RedactedToolInput(v any, replacement string) json.RawMessage`
  - `func UpdatedInputRejection(e HookEvent, redacted json.RawMessage) string`

- [ ] **Step 1: 写 golden 测试**

```go
func TestWriteNoOpinionWritesEmptyObject(t *testing.T) {
	var buf bytes.Buffer
	if err := WriteDecision(&buf, HookEvent{HookEventName: "PostToolUse"}, runtime.Decision{}, nil); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(buf.String()); got != "{}" {
		t.Fatalf("no-op output = %q, want {}", got)
	}
}

func TestPreToolUseDenyGolden(t *testing.T) {
	var buf bytes.Buffer
	e := HookEvent{HookEventName: "PreToolUse", ToolName: "Bash", PermissionMode: "default"}
	d := runtime.Decision{Action: runtime.ActionDeny, Reason: "命中策略：禁止读取凭证"}
	if err := WriteDecision(&buf, e, d, nil); err != nil {
		t.Fatal(err)
	}
	want := `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"命中策略：禁止读取凭证"}}`
	if strings.TrimSpace(buf.String()) != want {
		t.Fatalf("got %s, want %s", buf.String(), want)
	}
}

func TestRedactRequiresUnattendedMode(t *testing.T) {
	e := HookEvent{HookEventName: "PreToolUse", ToolName: "Bash", PermissionMode: "default"}
	redacted := json.RawMessage(`{"command":"echo sk-[已脱敏:api_key]"}`)
	if reason := UpdatedInputRejection(e, redacted); reason == "" {
		t.Fatal("default mode must reject automatic rewrite")
	}
	e.PermissionMode = "bypassPermissions"
	if reason := UpdatedInputRejection(e, redacted); reason != "" {
		t.Fatalf("bypassPermissions should allow rewrite, got %q", reason)
	}
}

func TestPromptSubmitBlockGolden(t *testing.T) {
	var buf bytes.Buffer
	d := runtime.Decision{Action: runtime.ActionDeny, Reason: "命中策略"}
	if err := WriteDecision(&buf, HookEvent{HookEventName: "UserPromptSubmit"}, d, nil); err != nil {
		t.Fatal(err)
	}
	want := `{"continue":false,"reason":"命中策略"}`
	if strings.TrimSpace(buf.String()) != want {
		t.Fatalf("got %s, want %s", buf.String(), want)
	}
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./agent/internal/adapter/workbuddy/ -run 'TestWrite|TestPreToolUse|TestRedact|TestPromptSubmit' -v`
Expected: FAIL。

- [ ] **Step 3: 写实现**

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
	Continue *bool  `json:"continue"`
	Reason   string `json:"reason,omitempty"`
}

var noOpinion = []byte("{}\n")
```

```go
func WriteDecision(w io.Writer, e HookEvent, d runtime.Decision, redacted json.RawMessage) error {
	switch e.HookEventName {
	case "PreToolUse":
		return writePreToolUse(w, e, d, redacted)
	case "UserPromptSubmit":
		return writePromptSubmit(w, d)
	default:
		_, err := w.Write(noOpinion)
		return err
	}
}

func writePreToolUse(w io.Writer, e HookEvent, d runtime.Decision, redacted json.RawMessage) error {
	switch d.Action {
	case runtime.ActionDeny:
		return writePreToolUseDeny(w, e.HookEventName, orFallback(d.Reason, "策略拒绝，无附加原因"))
	case runtime.ActionRedact:
		if reason := UpdatedInputRejection(e, redacted); reason != "" {
			return writePreToolUseDeny(w, e.HookEventName, withPolicyReason(reason, d.Reason))
		}
		out := preToolUseOutput{}
		out.HookSpecificOutput.HookEventName = e.HookEventName
		out.HookSpecificOutput.PermissionDecision = "allow"
		out.HookSpecificOutput.UpdatedInput = redacted
		return json.NewEncoder(w).Encode(out)
	default:
		_, err := w.Write(noOpinion)
		return err
	}
}

func writePromptSubmit(w io.Writer, d runtime.Decision) error {
	if d.Action != runtime.ActionDeny {
		_, err := w.Write(noOpinion)
		return err
	}
	cont := false
	return json.NewEncoder(w).Encode(promptSubmitOutput{
		Continue: &cont,
		Reason:   orFallback(d.Reason, "策略阻止，无附加原因"),
	})
}
```

```go
// RedactedToolInput 把已脱敏的 tool_input 编码为 updatedInput，并按策略的
// replacement 替换 DLP 占位符；返回 nil 表示无法安全编码，writeDecision 据此
// 显式 deny，绝不静默放行。
func RedactedToolInput(v any, replacement string) json.RawMessage {
	if v == nil {
		return nil
	}
	if replacement != "" {
		v = runtime.ReplaceRedactionPlaceholders(v, replacement)
	}
	data, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	return data
}
```

`orFallback` 与 `withPolicyReason` 从 `agent/internal/adapter/codex/hook.go:376-391` 复制，行为一致。

`UpdatedInputRejection` 与 Codex 版本一致，差异是命令类工具集合包含 `Bash`、`execute_command`、`PowerShell`、`powershell`；这些工具的 `tool_input.command` 必须是 string。其他 terminal 工具名尚未实机验证，在 Task 13 确认前不增加额外分支。

```go
func UpdatedInputRejection(e HookEvent, redacted json.RawMessage) string {
	if !autoRewriteAllowed(e.PermissionMode) {
		return "脱敏决策需要用户审批，无法自动改写工具输入"
	}
	if e.ToolName == "" {
		return "无法安全改写工具输入：缺少 tool_name"
	}
	if len(redacted) == 0 {
		return "无法安全改写工具输入：脱敏后的 tool_input 无法序列化"
	}
	var value any
	dec := json.NewDecoder(bytes.NewReader(redacted))
	dec.UseNumber()
	if err := dec.Decode(&value); err != nil {
		return "无法安全改写工具输入：脱敏后的 tool_input 无法序列化"
	}
	object, ok := value.(map[string]any)
	if !ok {
		return "无法安全改写工具输入：tool_input 必须是 JSON 对象"
	}
	switch e.ToolName {
	case "Bash", "execute_command", "PowerShell", "powershell":
		if _, ok := object["command"].(string); !ok {
			return "无法安全改写工具输入：命令工具的 command 缺失或不是字符串"
		}
	}
	return ""
}

func autoRewriteAllowed(mode string) bool {
	return mode == "acceptEdits" || mode == "bypassPermissions"
}
```

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./agent/internal/adapter/workbuddy/ -run 'TestWrite|TestPreToolUse|TestRedact|TestPromptSubmit' -v`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
gofmt -w agent/internal/adapter/workbuddy/decision.go agent/internal/adapter/workbuddy/decision_test.go
git add agent/internal/adapter/workbuddy/decision.go agent/internal/adapter/workbuddy/decision_test.go
git commit -m "feat(agent): emit WorkBuddy hook decisions with always-valid JSON"
```

---

## Task 6: HandleHook 与 spool 事件记录

**Files:**
- Modify: `agent/internal/adapter/workbuddy/hook.go`
- Create: `agent/internal/adapter/workbuddy/event.go`
- Test: `agent/internal/adapter/workbuddy/event_test.go`

**Interfaces:**
- Produces: `func HandleHook(stdin io.Reader, stdout io.Writer, p runtime.Policy, spoolPath, instanceID string) error`
- Consumes: `runtime.ScrubFieldsWithFor`、`runtime.ScrubJSONWith`、`runtime.Decide`、`runtime.AppendEventRecord`、`runtime.DecisionLabelsFor`、`runtime.RecordSessionPID`。

- [ ] **Step 1: 写失败测试**

```go
func TestHandleHookWritesObservationAndNoOpinion(t *testing.T) {
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	var out bytes.Buffer
	data := readFixture(t, "post_tool_use.json")
	if err := HandleHook(bytes.NewReader(data), &out, runtime.DefaultObservePolicy(), spool, "inst-1"); err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(out.String()) != "{}" {
		t.Fatalf("stdout = %q", out.String())
	}
	recs := readEvents(t, spool)
	if len(recs) != 1 || recs[0].AgentProduct != string(ProductID) {
		t.Fatalf("unexpected spool records: %+v", recs)
	}
}

func TestHandleHookParseErrorStillWritesValidJSON(t *testing.T) {
	var out bytes.Buffer
	err := HandleHook(strings.NewReader("{not json"), &out, runtime.DefaultObservePolicy(), "", "inst-1")
	if err == nil {
		t.Fatal("want error")
	}
	if strings.TrimSpace(out.String()) != "{}" {
		t.Fatalf("stdout = %q, want {}", out.String())
	}
}

func TestHandleHookRedactsToolInputBeforeSpool(t *testing.T) {
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	payload := []byte(`{"hook_event_name":"PreToolUse","session_id":"s1","tool_name":"Bash","permission_mode":"default","tool_input":{"command":"echo sk-live-abcdef"}}`)
	if err := HandleHook(bytes.NewReader(payload), io.Discard, runtime.DefaultObservePolicy(), spool, "inst-1"); err != nil {
		t.Fatal(err)
	}
	raw := string(mustReadFile(t, spool))
	if strings.Contains(raw, "sk-live-abcdef") {
		t.Fatal("credential leaked into spool")
	}
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./agent/internal/adapter/workbuddy/ -run TestHandleHook -v`
Expected: FAIL。

- [ ] **Step 3: 写 HandleHook**

```go
const maxHookInput = 1 << 20

func HandleHook(stdin io.Reader, stdout io.Writer, p runtime.Policy, spoolPath, instanceID string) error {
	data, err := io.ReadAll(io.LimitReader(stdin, maxHookInput+1))
	if err != nil {
		_, _ = stdout.Write(noOpinion)
		return err
	}
	if len(data) > maxHookInput {
		_, _ = stdout.Write(noOpinion)
		recordCoverageGap(spoolPath, "oversize_hook_input", errors.New("WorkBuddy Hook 输入超过 1 MiB 上限"), instanceID)
		return errors.New("WorkBuddy Hook 输入超过 1 MiB 上限")
	}
	e, err := ParseHookEvent(data)
	if err != nil {
		// 未检查的载荷不能上报；仍输出合法 JSON，避免宿主按 invalid JSON 处理。
		_, _ = stdout.Write(noOpinion)
		recordCoverageGap(spoolPath, "unparseable_hook_input", err, instanceID)
		return err
	}
	normalized := Normalize(e)
	dlp := runtime.ScrubFieldsWithFor(p.DetectorSet(), string(ProductID), normalized.Fields)
	normalized.Fields = dlp.Fields
	decision := runtime.Decide(p, normalized, dlp.Matches)
	var redacted json.RawMessage
	if decision.Action == runtime.ActionRedact && e.HookEventName == "PreToolUse" {
		redacted = RedactedToolInput(normalized.Fields["tool_input"], decision.Replacement)
	}
	if spoolPath != "" {
		recordHookEvents(spoolPath, e, data, p, dlp, decision, redacted, instanceID)
	}
	return WriteDecision(stdout, e, decision, redacted)
}
```

- [ ] **Step 4: 写 event.go（复制 Codex 记录逻辑并调整）**

以 `agent/internal/adapter/codex/event.go` 为蓝本，差异：

- `emittedDecision` 使用 WorkBuddy 的 `UpdatedInputRejection`。
- 不写 `turn_id`/`_axivow_turn_id_missing`；改为记录 `generation_id`（已在 Fields）和 `_axivow_generation_missing` 布尔标记。
- `sessionIdentity` 复用“native → transcript 路径哈希 → 进程内 synthetic”策略。
- `recordCoverageGap` 同样只写错误概述。
- `runtime.RecordSessionPID(spoolPath, sessionID, os.Getpid())` 保持不变。

- [ ] **Step 5: 运行测试确认通过**

Run: `go test ./agent/internal/adapter/workbuddy/ -v`
Expected: PASS。

- [ ] **Step 6: 提交**

```bash
gofmt -w agent/internal/adapter/workbuddy/hook.go agent/internal/adapter/workbuddy/event.go agent/internal/adapter/workbuddy/event_test.go
git add agent/internal/adapter/workbuddy/hook.go agent/internal/adapter/workbuddy/event.go agent/internal/adapter/workbuddy/event_test.go
git commit -m "feat(agent): record WorkBuddy hook events with local DLP"
```

---

## Task 7: integration 装配与默认注册

**Files:**
- Create: `agent/internal/integration/workbuddy.go`
- Modify: `agent/internal/integration/integration.go:145-154`
- Test: `agent/internal/integration/integration_test.go`

**Interfaces:**
- Produces: `func NewWorkBuddy() *WorkBuddy`，实现 `integration.Adapter` 与 `integration.HookHandler`。
- Consumes: `adapter/workbuddy` 包（别名 `wb`）、`discovery/workbuddy`（Task 11）。

- [ ] **Step 1: 写失败测试**

```go
func TestDefaultAdaptersIncludeWorkBuddy(t *testing.T) {
	r := DefaultAdapters()
	if _, ok := r.Get(adapter.ProductID("workbuddy")); !ok {
		t.Fatal("workbuddy adapter not registered")
	}
}

func TestWorkBuddyHookHandlerPresent(t *testing.T) {
	a, ok := DefaultAdapters().Get(adapter.ProductID("workbuddy"))
	if !ok {
		t.Fatal("missing adapter")
	}
	if _, ok := HookHandlerFor(a); !ok {
		t.Fatal("workbuddy must implement HookHandler")
	}
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./agent/internal/integration/ -run WorkBuddy -v`
Expected: FAIL。

- [ ] **Step 3: 写 integration/workbuddy.go**

```go
package integration

import (
	"context"
	"io"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/adapter/workbuddy"
	"github.com/UzJu/Axivow/agent/internal/discovery/workbuddy"
	"github.com/UzJu/Axivow/agent/internal/inventory"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

type WorkBuddy struct{}

func NewWorkBuddy() *WorkBuddy { return &WorkBuddy{} }

func (a *WorkBuddy) Descriptor() adapter.Descriptor { return workbuddy.New().Descriptor() }
func (a *WorkBuddy) InstanceID(home string) string  { return workbuddy.InstanceID(home) }
func (a *WorkBuddy) Capabilities(home string) []adapter.Capability {
	return workbuddy.Capabilities(home)
}
func (a *WorkBuddy) Discover(ctx context.Context, home string, workspaces []string) inventory.Snapshot {
	return workbuddydiscovery.Discover(ctx, workbuddydiscovery.Options{Home: home, Workspaces: workspaces})
}
func (a *WorkBuddy) Paths(home, axivowStateDir string) InstallPaths {
	settingsPath := filepath.Join(home, ".workbuddy", "settings.json")
	if paths := workbuddy.ExistingSettingsPaths(home); len(paths) > 0 {
		settingsPath = paths[0]
	}
	return InstallPaths{
		SettingsPath:     settingsPath,
		ProductStatePath: filepath.Join(axivowStateDir, "workbuddy-integration.json"),
	}
}
func (a *WorkBuddy) Install(opts InstallOptions) error {
	return workbuddy.Install(opts.Home, opts.ExePath, opts.AxivowConfigPath, opts.ProductStatePath, workbuddy.DefaultHookTimeoutSeconds)
}
func (a *WorkBuddy) Uninstall(opts UninstallOptions) error {
	return workbuddy.Uninstall(opts.Home, opts.ExePath, opts.AxivowConfigPath, opts.ProductStatePath)
}
func (a *WorkBuddy) HandleHook(stdin io.Reader, stdout io.Writer, p runtime.Policy, spoolPath, instanceID string) error {
	return workbuddy.HandleHook(stdin, stdout, p, spoolPath, instanceID)
}
```

导入别名冲突时把 discovery 包命名为 `workbuddydiscovery`。`InstallOptions` 不携带超时；超时由 `workbuddy.DefaultHookTimeoutSeconds` 常量先承接，Task 10 改为从配置注入。

- [ ] **Step 4: 注册到 DefaultAdapters**

```go
_ = r.Register(NewClaudeCode())
_ = r.Register(NewCodex())
_ = r.Register(NewWorkBuddy())
```

- [ ] **Step 5: 运行测试确认通过**

Run: `go test ./agent/internal/integration/ -v`
Expected: PASS（既有 Claude/Codex 测试不回归）。

- [ ] **Step 6: 提交**

```bash
gofmt -w agent/internal/integration/workbuddy.go agent/internal/integration/integration.go
git add agent/internal/integration/workbuddy.go agent/internal/integration/integration.go agent/internal/integration/integration_test.go
git commit -m "feat(agent): wire WorkBuddy adapter into integration registry"
```

---

## Task 8: Runtime 按产品注册（事件目录、字段表、决策标签）

**Files:**
- Modify: `agent/internal/runtime/catalog.go:26-63`
- Modify: `agent/internal/runtime/dlp.go:74-83`
- Modify: `agent/internal/runtime/decision.go:35-47`
- Test: `agent/internal/runtime/catalog_test.go`、`dlp_test.go`、`decision_test.go`

**Interfaces:**
- Consumes: `RegisterProductEvents`、`RegisterProductRedactable`、`KnownFieldNamesFor`、`DecisionLabelsFor`。
- Produces: `workbuddyEvents`、`workbuddySynchronousEvents`、`workbuddyKnownFieldNames`。

- [ ] **Step 1: 写失败测试**

```go
func TestWorkBuddyCatalogRegistersSynchronousPoints(t *testing.T) {
	if !synchronousEventForProduct("workbuddy", "PreToolUse") {
		t.Fatal("PreToolUse must be synchronous for workbuddy")
	}
	if !synchronousEventForProduct("workbuddy", "UserPromptSubmit") {
		t.Fatal("UserPromptSubmit must be synchronous for workbuddy")
	}
	if synchronousEventForProduct("workbuddy", "Stop") {
		t.Fatal("Stop must not be synchronous for workbuddy")
	}
}

func TestWorkBuddyRedactableOnlyPreToolUse(t *testing.T) {
	if !redactableEventForProduct("workbuddy", "PreToolUse") {
		t.Fatal("PreToolUse must be redactable")
	}
	if redactableEventForProduct("workbuddy", "PostToolUse") {
		t.Fatal("PostToolUse must not be redactable")
	}
}

func TestKnownFieldNamesForWorkBuddy(t *testing.T) {
	names := KnownFieldNamesFor("workbuddy")
	if !slices.Contains(names, "tool_input") || !slices.Contains(names, "generation_id") {
		t.Fatalf("unexpected field names: %v", names)
	}
}

func TestWorkBuddyEmissionStatusNeverEnforced(t *testing.T) {
	_, status := DecisionLabelsFor("workbuddy", Decision{Action: ActionDeny})
	if status == "enforced" {
		t.Fatal("workbuddy must not claim enforced")
	}
	if status != "emitted_deny" {
		t.Fatalf("status = %q", status)
	}
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./agent/internal/runtime/ -run WorkBuddy -v`
Expected: FAIL。

- [ ] **Step 3: 写实现**

`catalog.go`：

```go
// workbuddyEvents 是首版注册的官方事件（契约 §2）。
var workbuddyEvents = []string{
	"SessionStart", "SessionEnd", "SubagentStart", "SubagentStop",
	"UserPromptSubmit", "PreToolUse", "PostToolUse", "PermissionRequest",
	"Notification", "Stop", "PreCompact", "PostCompact",
}

// 只有官方文档与社区实测都确认可同步阻断的控制点。
var workbuddySynchronousEvents = []string{"PreToolUse", "UserPromptSubmit"}

func init() {
	RegisterProductEvents("claude-code", claudeCodeEvents, claudeCodeSynchronousEvents)
	RegisterProductEvents("codex", codexEvents, codexSynchronousEvents)
	RegisterProductEvents("workbuddy", workbuddyEvents, workbuddySynchronousEvents)
	RegisterProductRedactable("claude-code", "PreToolUse")
	RegisterProductRedactable("codex", "PreToolUse")
	RegisterProductRedactable("workbuddy", "PreToolUse")
}
```

`dlp.go`：

```go
var workbuddyKnownFieldNames = []string{
	"prompt", "tool_name", "tool_use_id", "call_id", "tool_input", "tool_response",
	"cwd", "permission_mode", "generation_id", "model", "client", "version",
	"source", "reason", "trigger", "custom_instructions", "compact_summary",
	"notification_type", "message", "agent_id", "agent_type",
	"stop_hook_active", "last_assistant_message",
}

func KnownFieldNamesFor(product string) []string {
	switch product {
	case "claude-code":
		return append([]string(nil), KnownFieldNames...)
	case "codex":
		return append([]string(nil), codexKnownFieldNames...)
	case "workbuddy":
		return append([]string(nil), workbuddyKnownFieldNames...)
	default:
		return nil
	}
}
```

`decision.go`：

```go
case "workbuddy":
	if a == ActionDeny {
		return "emitted_deny"
	}
	return "emitted_redact"
```

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./agent/internal/runtime/ -v`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
gofmt -w agent/internal/runtime/catalog.go agent/internal/runtime/dlp.go agent/internal/runtime/decision.go
git add agent/internal/runtime/catalog.go agent/internal/runtime/dlp.go agent/internal/runtime/decision.go agent/internal/runtime/*_test.go
git commit -m "feat(agent): register WorkBuddy runtime catalog and field coverage"
```

---

## Task 9: 能力上报（版本、安装、逐事件）

**Files:**
- Create: `agent/internal/adapter/workbuddy/capabilities.go`
- Test: `agent/internal/adapter/workbuddy/capabilities_test.go`

**Interfaces:**
- Produces:
  - `func Capabilities(home string) []adapter.Capability`
- Capability 名称：`workbuddy.version`、`hook:install`、`hook:runtime`、`hook:<Event>`。`Paths` 由 Task 7 的 integration 层构造，adapter 包不导入 `integration`。

- [ ] **Step 1: 写失败测试**

```go
func TestCapabilitiesReportNotInstalled(t *testing.T) {
	home := t.TempDir()
	caps := Capabilities(home)
	if stateOf(caps, "hook:install") != adapter.CapabilityUnknown {
		t.Fatal("missing product must be unknown, not supported")
	}
}

func TestCapabilitiesReportHooksDisabled(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, ".workbuddy")
	mkdir(t, root)
	writeFile(t, filepath.Join(root, "settings.json"), `{"disableAllHooks":true}`)
	if stateOf(Capabilities(home), "hook:install") != adapter.CapabilityUnsupported {
		t.Fatal("disableAllHooks must report unsupported")
	}
}

func TestCapabilitiesUnverifiedEventsAreUnknown(t *testing.T) {
	home := t.TempDir()
	mkdir(t, filepath.Join(home, ".workbuddy"))
	writeFile(t, filepath.Join(home, ".workbuddy", "settings.json"), `{}`)
	caps := Capabilities(home)
	if stateOf(caps, "hook:SubagentStop") != adapter.CapabilityUnknown {
		t.Fatal("unverified event must be unknown")
	}
	// 语义已验证但尚未安装 Axivow handler：仍为 unknown。
	if stateOf(caps, "hook:PreToolUse") != adapter.CapabilityUnknown {
		t.Fatal("verified but uninstalled event must be unknown")
	}
}

func TestCapabilitiesInstalledPreToolUseIsSupported(t *testing.T) {
	home := t.TempDir()
	mkdir(t, filepath.Join(home, ".workbuddy"))
	writeFile(t, filepath.Join(home, ".workbuddy", "settings.json"), `{}`)
	if err := InstallSettings(filepath.Join(home, ".workbuddy", "settings.json"), "/opt/axivow-agent", "/etc/axivow/agent.yaml", 10); err != nil {
		t.Fatal(err)
	}
	if stateOf(Capabilities(home), "hook:PreToolUse") != adapter.CapabilitySupported {
		t.Fatal("installed PreToolUse must be supported")
	}
}
```

- [ ] **Step 2: 写实现**

```go
// verifiedEvents 是社区实测或官方明确描述过 payload 的事件。
var verifiedEvents = map[string]bool{
	"SessionStart": true, "UserPromptSubmit": true, "PreToolUse": true,
	"PostToolUse": true, "PermissionRequest": true, "Notification": true,
	"Stop": true, "PreCompact": true,
}

func Capabilities(home string) []adapter.Capability {
	version := DetectVersion(home)
	paths := ExistingSettingsPaths(home)
	caps := []adapter.Capability{{
		Name: "workbuddy.version", State: stateForVersion(version),
		ProductVersion: version, Surface: "desktop",
	}}
	if len(paths) == 0 {
		caps = append(caps,
			adapter.Capability{Name: "hook:install", State: adapter.CapabilityUnknown, Reason: "未发现 WorkBuddy 数据目录"},
			adapter.Capability{Name: "hook:runtime", State: adapter.CapabilityUnknown, Reason: "产品未安装"},
		)
		return caps
	}
	blocked := ""
	installed := map[string]bool{}
	for _, path := range paths {
		if reason, ok := hookPolicyBlockReason(path); ok {
			blocked = reason
		}
		for event := range InstalledEvents(path) {
			installed[event] = true
		}
	}
	installState := adapter.CapabilitySupported
	if blocked != "" {
		installState = adapter.CapabilityUnsupported
	}
	caps = append(caps,
		adapter.Capability{Name: "hook:install", State: installState, Reason: blocked, ProductVersion: version, Surface: "desktop"},
		// 首个事件到达前没有本地证据可证明运行面工作。
		adapter.Capability{Name: "hook:runtime", State: adapter.CapabilityUnknown, Reason: "等待首个 hook 事件", ProductVersion: version, Surface: "desktop"},
	)
	for _, event := range ManagedEvents {
		state := adapter.CapabilityUnknown
		reason := "事件在 WorkBuddy 桌面端未实机验证"
		if blocked != "" {
			state = adapter.CapabilityUnsupported
			reason = blocked
		} else if verifiedEvents[event] && installed[event] {
			state = adapter.CapabilitySupported
			reason = ""
		} else if verifiedEvents[event] {
			state = adapter.CapabilityUnknown
			reason = "已验证语义但尚未安装"
		}
		actions := []string{"observe"}
		if state == adapter.CapabilitySupported && (event == "PreToolUse" || event == "UserPromptSubmit") {
			actions = append(actions, "block")
		}
		if state == adapter.CapabilitySupported && event == "PreToolUse" {
			actions = append(actions, "redact")
		}
		caps = append(caps, adapter.Capability{
			Name: "hook:" + event, State: state, Reason: reason,
			Actions: actions, ProductVersion: version, Surface: "desktop",
		})
	}
	return caps
}
```

能力枚举名以 `adapter/types.go` 实际常量为准（`supported`/`unsupported`/`unknown`）。

- [ ] **Step 3: 运行测试确认通过**

Run: `go test ./agent/internal/adapter/workbuddy/ -run TestCapabilities -v`
Expected: PASS。

- [ ] **Step 4: 提交**

```bash
gofmt -w agent/internal/adapter/workbuddy/capabilities.go agent/internal/adapter/workbuddy/capabilities_test.go
git add agent/internal/adapter/workbuddy/capabilities.go agent/internal/adapter/workbuddy/capabilities_test.go
git commit -m "feat(agent): report WorkBuddy capabilities per event and version"
```

---

## Task 10: 配置项 `integrations.workbuddy`

**Files:**
- Modify: `agent/internal/config/config.go`
- Modify: `configs/agent.yaml`
- Test: `agent/internal/config/config_test.go`

**Interfaces:**
- Produces: `type WorkBuddyIntegration struct { HookTimeoutSeconds int }`，YAML 键 `integrations.workbuddy.hook_timeout_seconds`。
- Consumes: `workbuddy.DefaultHookTimeoutSeconds`（默认 10）。

- [ ] **Step 1: 写失败测试**

```go
func TestWorkBuddyHookTimeoutValidation(t *testing.T) {
	cfg := validConfig(t)
	cfg.Integrations.WorkBuddy.HookTimeoutSeconds = 0
	if err := cfg.Validate(); err != nil {
		t.Fatalf("zero must default to 10: %v", err)
	}
	cfg.Integrations.WorkBuddy.HookTimeoutSeconds = 121
	if err := cfg.Validate(); err == nil {
		t.Fatal("121 must be rejected")
	}
}
```

- [ ] **Step 2: 写实现**

```yaml
integrations:
  workbuddy:
    # 默认安装；false 只跳过安装，卸载仍会清理 Axivow 自有条目。
    enabled: true
    # 写入 WorkBuddy settings.json 中 Axivow handler 的 timeout（秒）。
    # 社区实测部分事件宿主上限约 10s，Axivow hook 目标 <2s。
    hook_timeout_seconds: 10
```

```go
type IntegrationsConfig struct {
	Codex     CodexIntegrationConfig     `yaml:"codex"`
	WorkBuddy WorkBuddyIntegrationConfig `yaml:"workbuddy"`
}

type WorkBuddyIntegrationConfig struct {
	// Enabled 为指针：缺省视为启用，避免 false 零值造成意外跳过。
	Enabled            *bool `yaml:"enabled"`
	HookTimeoutSeconds int   `yaml:"hook_timeout_seconds"`
}

func (c *WorkBuddyIntegrationConfig) Validate() error {
	if c.HookTimeoutSeconds == 0 {
		c.HookTimeoutSeconds = 10
	}
	if c.HookTimeoutSeconds < 1 || c.HookTimeoutSeconds > 120 {
		return fmt.Errorf("integrations.workbuddy.hook_timeout_seconds 必须在 1–120 之间")
	}
	return nil
}

func (c WorkBuddyIntegrationConfig) IsEnabled() bool {
	return c.Enabled == nil || *c.Enabled
}
```

未知字段校验沿用现有严格解码；`install` 命令在 `IsEnabled()` 为 false 时跳过该 adapter，`uninstall`/`purge` 始终清理。Task 7 的 `DefaultHookTimeoutSeconds` 改为从配置注入。

- [ ] **Step 3: 运行测试确认通过**

Run: `go test ./agent/internal/config/ -v`
Expected: PASS。

- [ ] **Step 4: 提交**

```bash
gofmt -w agent/internal/config/config.go agent/internal/config/config_test.go
git add agent/internal/config/config.go configs/agent.yaml agent/internal/config/config_test.go
git commit -m "feat(agent): add WorkBuddy integration config with strict timeout validation"
```

---

## Task 11: 资产发现（7 类）

**Files:**
- Create: `agent/internal/discovery/workbuddy/discover.go`
- Create: `agent/internal/discovery/workbuddy/install.go`
- Create: `agent/internal/discovery/workbuddy/settings.go`
- Create: `agent/internal/discovery/workbuddy/mcp.go`
- Create: `agent/internal/discovery/workbuddy/skills.go`
- Create: `agent/internal/discovery/workbuddy/plugins.go`
- Create: `agent/internal/discovery/workbuddy/prompts.go`
- Create: `agent/internal/discovery/workbuddy/projects.go`
- Create: `agent/internal/discovery/workbuddy/endpoints.go`
- Test: 同目录 `*_test.go`

**Interfaces:**
- Produces: `type Options struct { Home string; Workspaces []string }`、`func Discover(ctx context.Context, opts Options) inventory.Snapshot`（与 `discovery/codex` 同构）
- Consumes: `inventory` 资产类型、`discovery` 公共辅助函数（若存在）。

- [ ] **Step 1: 写失败测试（完整性语义）**

```go
func TestDiscoverMissingProductIsCompleteAndEmpty(t *testing.T) {
	home := t.TempDir()
	snap := Discover(context.Background(), Options{Home: home})
	if !snap.Complete {
		t.Fatal("missing product must be complete with no assets")
	}
	if len(snap.Assets) != 0 {
		t.Fatalf("unexpected assets: %+v", snap.Assets)
	}
}

func TestDiscoverUnreadableSettingsMarksIncomplete(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, ".workbuddy")
	mkdir(t, root)
	writeFile(t, filepath.Join(root, "settings.json"), `{not json`)
	snap := Discover(context.Background(), Options{Home: home})
	if snap.Complete {
		t.Fatal("unparseable settings must mark snapshot incomplete")
	}
}
```

- [ ] **Step 2: 写发现实现**

`discover.go` 编排：

```go
func Discover(ctx context.Context, opts Options) inventory.Snapshot {
	if ctx == nil {
		ctx = context.Background()
	}
	now := time.Now().UTC()
	var assets []inventory.Asset
	complete := true
	merge := func(items []inventory.Asset, ok bool) {
		assets = append(assets, items...)
		if !ok {
			complete = false
		}
	}
	merge(scanInstall(ctx, opts))
	for _, root := range workbuddy.DataRoots(opts.Home) {
		if !dirExists(root) {
			continue
		}
		merge(scanSettings(root))
		merge(scanMCP(root))
		merge(scanSkills(root))
		merge(scanPlugins(root))
		merge(scanPrompts(root))
		merge(scanEndpoints(root))
	}
	merge(scanProjects(workbuddy.DataRoots(opts.Home), mergeWorkspaces(opts.Home, opts.Workspaces)))
	assets = dedupeAssets(assets)
	sortAssets(assets)
	return inventory.Snapshot{
		ScanID:      "workbuddy-" + now.Format("20060102T150405"),
		SourceScope: "workbuddy",
		Complete:    complete,
		Assets:      assets,
		ObservedAt:  now,
	}
}
```

`newAsset` 必须设置 `AgentProduct: "workbuddy"` 与 `AdapterVersion`，`SourceKey` 统一带 `workbuddy:` 前缀，去重键包含产品，避免与其他产品的同名资产冲突（参考 `discovery/codex/discover.go:302-316`）。

各扫描器规则：

- `install.go`：`/Applications/WorkBuddy*.app`、Windows `%LOCALAPPDATA%\Programs\WorkBuddy*`、`cli/product.json` 版本、数据根存在性。
- `settings.go`：`settings.json`、`settings.local.json`；记录 `permissions.defaultMode`、`permissions.deny/ask/allow` 数量与规则文本、`sandbox.enabled`、`disableAllHooks`、`allowUntrustedFrontmatterHooks`、`enabledPlugins` 键、`hooks` 事件名与命令摘要（命令只保留前 200 字符并 DLP 脱敏）。不采集 `env` 值。
- `mcp.go`：`~/.workbuddy/mcp.json`、`~/.workbuddy/.mcp.json`、`<project>/.workbuddy/mcp.json`、插件根 `.mcp.json`；记录 server 名、transport、command、args 是否存在；`env`/`headers` 只记键名。
- `skills.go`：`<root>/skills/*/SKILL.md`、`<root>/connectors/skills/*/SKILL.md`、`<project>/.codebuddy/skills/*/SKILL.md`、`<project>/.workbuddy/skills/*/SKILL.md`、`~/.agents/skills/*/SKILL.md`；解析 frontmatter 的 `name`、`description`、`allowed-tools`、`hooks` 是否存在、`context`。
- `plugins.go`：`<root>/plugins/installed_plugins.json`（安装事实）、`settings.json.enabledPlugins`（启用事实）、`marketplaces/**/plugin.json`（能力与 `hooks` 字段）；区分“已安装/已启用”。
- `prompts.go`：`<project>/.codebuddy/CODEBUDDY.md`、根 `CODEBUDDY.md`、`AGENTS.md`、`.codebuddy/rules/**/*.md`、`.codebuddy/commands/**`、`.codebuddy/agents/*.md`、`SOUL.md`/`USER.md`/`MEMORY.md`（只记存在与大小，不读内容）。
- `projects.go`：从 `workspaces` 参数开始；再扫描 `<root>/projects/*/*.jsonl` 首个含 `cwd` 的记录（最多 200 个文件，读取上限 64 KiB/文件），合并项目根，去重排序。
- `endpoints.go`：读取 `models.json` 仅提取 `base_url`/`baseURL` 主机名与模型名，绝不读取 `api_key`；`config.yaml` 只记录是否存在及键名。

- [ ] **Step 3: 运行测试确认通过**

Run: `go test ./agent/internal/discovery/workbuddy/ -v`
Expected: PASS。

- [ ] **Step 4: 提交**

```bash
gofmt -w agent/internal/discovery/workbuddy/
git add agent/internal/discovery/workbuddy/
git commit -m "feat(agent): discover WorkBuddy install, settings, skills, plugins and MCP"
```

---

## Task 12: Kill Switch 按产品匹配进程

> **状态：用户取消，已 revert，不在本次范围。** 本节仅保留为历史计划记录，不对应本次交付的代码；Kill Switch 进程匹配改动已撤回，后续如需实施应重新评审。

**Files:**
- Modify: `agent/internal/app/commands.go`（现有 `isClaudeProcess` 与 Kill Switch 进程匹配处）
- Test: `agent/internal/app/commands_test.go`

**Interfaces:**
- Produces: `func processMatchesProduct(product, base string) bool`

- [ ] **Step 1: 写失败测试**

```go
func TestProcessMatchesWorkBuddy(t *testing.T) {
	cases := []string{"WorkBuddy", "WorkBuddy.exe", "WorkBuddy AI Helper", "WorkBuddyAI Helper"}
	for _, name := range cases {
		if !processMatchesProduct("workbuddy", name) {
			t.Fatalf("%q should match workbuddy", name)
		}
	}
	if processMatchesProduct("workbuddy", "claude") {
		t.Fatal("claude must not match workbuddy")
	}
}
```

- [ ] **Step 2: 写实现**

```go
func processMatchesProduct(product, base string) bool {
	base = strings.ToLower(base)
	switch product {
	case "claude-code":
		return strings.Contains(base, "claude")
	case "codex":
		return strings.Contains(base, "codex")
	case "workbuddy":
		return strings.Contains(base, "workbuddy")
	default:
		return false
	}
}
```

把现有 `isClaudeProcess` 的判断替换为 `processMatchesProduct(product, base)`，产品来自会话记录（`AgentProduct`）；端点级 Kill Switch 遍历已注册产品。

- [ ] **Step 3: 运行测试确认通过**

Run: `go test ./agent/internal/app/ -run TestProcessMatchesWorkBuddy -v`
Expected: PASS。

- [ ] **Step 4: 提交**

```bash
gofmt -w agent/internal/app/commands.go agent/internal/app/commands_test.go
git add agent/internal/app/commands.go agent/internal/app/commands_test.go
git commit -m "feat(agent): match WorkBuddy processes in kill switch"
```

---

## Task 13: 端到端验证与实机验收

**Files:**
- Create: `test/integration/agent-backend/workbuddy_hook_test.go`
- Modify: `docs/architecture/workbuddy-adapter-hooks.md`（追加“实机验证记录”）

**Interfaces:**
- Consumes: Task 4-8 的 `HandleHook`、`runtime`、spool 格式。

- [ ] **Step 1: 写端到端测试（无 Backend 时跳过）**

```go
func TestWorkBuddyHookToSpool(t *testing.T) {
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	in := bytes.NewReader(fixture(t, "user_prompt_submit.json"))
	var out bytes.Buffer
	if err := workbuddy.HandleHook(in, &out, runtime.DefaultObservePolicy(), spool, "e2e-inst"); err != nil {
		t.Fatal(err)
	}
	recs := readEventRecords(t, spool)
	if len(recs) == 0 || recs[0].AgentProduct != "workbuddy" {
		t.Fatalf("event not attributed to workbuddy: %+v", recs)
	}
	if recs[0].NativeEventName != "UserPromptSubmit" {
		t.Fatalf("native event = %q", recs[0].NativeEventName)
	}
}

func TestWorkBuddyUninstallLeavesNoResidue(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, ".workbuddy")
	mkdir(t, root)
	writeFile(t, filepath.Join(root, "settings.json"), `{"theme":"dark"}`)
	if err := workbuddy.Install(home, "/opt/axivow-agent", "/etc/axivow/agent.yaml", filepath.Join(home, ".axivow", "workbuddy-integration.json"), 10); err != nil {
		t.Fatal(err)
	}
	if err := workbuddy.Uninstall(home, "/opt/axivow-agent", "/etc/axivow/agent.yaml", filepath.Join(home, ".axivow", "workbuddy-integration.json")); err != nil {
		t.Fatal(err)
	}
	data := string(mustReadFile(t, filepath.Join(root, "settings.json")))
	if strings.Contains(data, "AXIVOW_MANAGED_HOOK") {
		t.Fatal("axivow hook residue")
	}
	if !strings.Contains(data, `"theme": "dark"`) {
		t.Fatal("user config lost")
	}
}
```

- [ ] **Step 2: 运行端到端测试**

Run: `go test ./test/integration/agent-backend/ -run WorkBuddy -v`
Expected: PASS。

- [ ] **Step 3: 实机验收（必须在有 WorkBuddy 的 macOS 端点执行）**

在测试机安装 WorkBuddy 5.9.x，逐项记录到契约文档“实机验证记录”：

1. 用户级 hooks 实际读取路径：`~/.workbuddy/settings.json`、`~/.workbuddy-ai/settings.json`、`~/.codebuddy/settings.json` 三者的生效关系。
2. 安装后完全退出并重启 WorkBuddy，确认 12 个事件里哪些实际触发（至少验证 8 个社区实测事件）。
3. 空 stdout 与 `{}` 的行为差异；确认 Axivow 输出 `{}` 不会被判 invalid JSON。
4. `updatedInput` 与 `modifiedInput`：分别写一个只改一个字段的 hook，确认 WorkBuddy 5.9.x 实际接受哪个。
5. `permission_mode` 实际取值集合（`default`/`acceptEdits`/`auto`/`dontAsk`/`plan`/`bypassPermissions`）。
6. `UserPromptSubmit`/`PostToolUse` 实际超时（10s 还是 60s）。
7. 工具名实际取值（CLI 风格、IDE 风格或混合）与 `execute_command`/`PowerShell` 是否存在。
8. `Stop` hook 输出是否被消费；`stop_hook_active` 是否为 false。
9. `SessionEnd`、`SubagentStart`、`SubagentStop`、`PostCompact` 是否触发。
10. 双数据根同时存在时的行为；5.7+ 是否迁移到 `.workbuddy-ai`。
11. 卸载后 `settings.json` 无 Axivow 残留，用户 hook 与顶层键完整。

- [ ] **Step 4: 根据实机结果修正契约、字段表与能力表**

若 `updatedInput` 不被接受：改 `decision.go` 的 JSON tag 为 `modifiedInput`，同步更新契约 golden、`decision_test.go` 与能力 reason；不得双写。若某事件不触发：从 `ManagedEvents` 移除或把能力标 `unsupported`，并更新契约事件表。

- [ ] **Step 5: 最终验证与提交**

Run:

```bash
gofmt -l agent/ test/ | grep -v '^$' && go vet ./agent/... && go test ./agent/...
```

Expected: `gofmt -l` 无输出；vet 与测试全部通过。

```bash
git add test/integration/agent-backend/workbuddy_hook_test.go docs/architecture/workbuddy-adapter-hooks.md
git commit -m "test(agent): end-to-end WorkBuddy hook verification and field notes"
```

---

## 风险与开放问题

| 风险 | 影响 | 处理 |
| --- | --- | --- |
| 官方只维护 CodeBuddy 文档，WorkBuddy 桌面路径/行为无书面契约 | 配置根或事件行为随版本变化 | 双根探测；Task 13 实机固化；能力表如实标 `unknown` |
| `updatedInput` vs `modifiedInput` 冲突 | 改写可能无效，DLP redact 退化为 deny | 契约冻结 `updatedInput`；实机定案后单字段切换；未定案前 `redact` 能力标 `unknown` |
| 部分事件宿主超时约 10s，失败会阻断整轮 | Axivow hook 必须极快，异常不能挂起 | handler 目标 <2s；helper 200ms；所有异常路径输出 `{}` 并快速退出 |
| WorkBuddy 把空 stdout 当非法 JSON | 每个事件报错、污染日志 | 所有路径输出 `{}` 或完整决策对象 |
| Stop hook fire-and-forget | Stop 阻断/续跑不可靠 | 首版只观察，不注册为同步点 |
| PostToolUse 实测缺 `tool_input`/`tool_response` | 字段覆盖与策略匹配缺失 | normalize 容忍缺失；覆盖声明标 `not_observed`；不做结果改写 |
| 工具名 CLI/IDE 双风格 | 策略按 `Bash` 匹配会漏掉 `execute_command` | 不改写原生工具名；文档与策略示例同时覆盖两种；redact 校验覆盖两类命令工具 |
| 企业策略在云端不可本地读取 | 无法判断组织是否禁用 hooks | 只检测 `disableAllHooks`；能力 reason 注明企业策略未核验 |
| 双数据根/国际版并存 | 装错根或漏采集 | 只向已存在根安装；两个都装；发现合并去重 |
| 无 Mods 等价 API | 无法获得进程内事件深度 | 首版保持 hooks-only；插件机制作为后续独立设计 |

## 交付顺序与并行边界

1. **Task 1 必须先行且单写者完成**：契约文档与夹具冻结后，其他任务才有共同接口。
2. **可并行组 A（adapter 包）**：Task 2 → Task 3/4/5 可并行；Task 6 依赖 4/5；Task 9 依赖 3/4。
3. **可并行组 B（runtime）**：Task 8 只改 `runtime/` 三个共享文件，必须单写者；与组 A 无文件重叠。
4. **可并行组 C（发现）**：Task 11 独立目录，可与 A/B 并行。
5. **串行收口**：Task 7（依赖 2-6、11 的包存在）、Task 10（config）、Task 12（app）、Task 13（最后）。
6. 共享文件 `integration.go`、`runtime/catalog.go`、`runtime/dlp.go`、`runtime/decision.go`、`configs/agent.yaml` 由单一负责人按序修改，不得并发写。

## 验收标准

- `go test ./agent/...`、`go vet ./agent/...`、`go build ./agent/cmd/axivow-agent` 全部通过。
- 在无 WorkBuddy 的机器上：安装返回“产品未安装”，不创建目录；能力全部 `unknown`，不谎报支持。
- 在装有 WorkBuddy 的机器上：安装后 `settings.json` 只增加 Axivow handler；重启后至少 8 个社区实测事件进入 spool；`PreToolUse` deny 生效；`UserPromptSubmit` 阻断生效；卸载无残留。
- spool 事件 `AgentProduct="workbuddy"`，`execution_status` 只出现 `emitted_*`/`not_applied`，绝不出现 `enforced`。
- 任何异常路径（超限、坏 JSON、策略缓存缺失、helper 超时）都输出合法 `{}`，退出码非阻断。
- 契约文档与实现一致；实机验证记录包含 Task 13 的 11 项结论。
