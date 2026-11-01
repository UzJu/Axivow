# Cline Hook Adapter 实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 让 Axivow Endpoint Agent 在 Cline（首批 VS Code 扩展，其次 CLI）上具备运行时事件采集、本地 DLP 和已验证控制点的阻断能力，并把 Cline 事件纳入平台会话与审计。

**Architecture:** 复用现有 `integration.HookHandler`、`runtime.Policy/Decide`、DLP、helper IPC、spool 上报与 `installfile`/`hookcmd` 工具；新增独立的 `agent/internal/adapter/cline` 和 `agent/internal/integration/cline.go`。Cline hooks 是"目录 + 文件名"注册的可执行脚本，不是 JSON 配置；安装器生成带所有权标记的薄壳脚本。Cline 文件 hook 为 fail-open 且不支持改写入参，因此只登记已验证的同步阻断点，不登记可改写点。

**Tech Stack:** Go 1.26.10、标准库 `encoding/json`、现有 runtime/spool/transport/proto；无新增第三方依赖。

**Spec:** [Cline 源码 main @ a6507a62（v4.1.26 线）](https://github.com/cline/cline)、[Cline SDK Plugins 文档](https://docs.cline.bot/sdk/plugins)、[Cline v3.36 Hooks 公告](https://cline.bot/blog/cline-v3-36-hooks)、[Agent 分发与 Hooks 设计](../../architecture/agent-distribution-and-hooks.md)、[首阶段实现细节](../../architecture/phase-1-implementation-details.md)、本计划 Task 1 产出的 [`docs/architecture/cline-adapter-hooks.md`](../../architecture/cline-adapter-hooks.md)。

**计划基线:** HEAD `80ff995` 加工作区在途改动（Codex `event.go`、`runtime/dlp.go`、`runtime/eventlog.go`、`app/events.go` 等）。共享文件行号在在途改动合入后需复核。

## 调研修正摘要

初版假设与两份独立调研（hooks 机制、产品集成面）交叉核对后修正：

| 假设 / 旧文档 | 核实结论 |
| --- | --- |
| Cline hooks 通过 JSON 配置注册 | 错误。按"目录 + 文件名 `<HookName>`"注册可执行脚本，没有配置文件、没有 matcher |
| hooks 仅支持 macOS/Linux | 过时。4.x 起 Windows 用 `<HookName>.ps1`，经 PowerShell 执行 |
| workspace hook 覆盖同名全局 hook | 错误。多目录同名 hook **全部并行执行**：`cancel` 取 OR，`contextModification` 拼接，无顺序保证 |
| 文件 hook 可以改写工具入参 | 错误。输出 schema 只有 `cancel`/`contextModification`/`errorMessage`；`overrideInput` 只在 SDK 进程内插件（不适用于 VS Code/JetBrains） |
| 9 个声明事件都可用 | 只有 6 个在 4.1.26 实际接线；`TaskResume`/`Notification`/`PreCompact` 未接线 |
| 官方 hooks 文档是权威 | 文档参考页已在 2026-02 重构中删除；以源码为准，本计划锁定 commit `a6507a62` |
| Codex adapter 已端到端可用 | 仓库现状：Codex 只有 parse/normalize 契约代码，`integration/codex.go` 未接 `HookHandler`，事件不会进入运行时。本计划把"装配接线"列为独立验收点，不重蹈 |

## 调研结论（计划的事实基线）

以下事实来自 `cline/cline` 源码（`a6507a62`，2026-10-30）与官方文档/发行元数据，两份调研一致或已交叉核对。

| 事实 | 结论 | 证据 |
| --- | --- | --- |
| 产品形态 | VS Code 系扩展（Marketplace `saoudrizwan.claude-dev`，当前 4.1.26）、JetBrains 插件（2.0.9）、CLI（npm `cline` 3.0.74）、Desktop（约 0.0.49）、SDK `@cline/sdk` | 各市场/包元数据 |
| hooks 起始版本 | v3.36.0（2025-11）引入；v4.0.0（2026-06）SDK 化后桥接进 SDK 生命周期；4.1.x 多次 hook 修复 | CHANGELOG、v3.36 公告 |
| 两套 hook 体系 | ① 文件式脚本 hook（VS Code 扩展 + CLI 实际使用，JSON stdin/stdout）；② SDK 进程内插件 `AgentPlugin.hooks`（仅 SDK/CLI/Kanban，3s 超时，可 `overrideInput`） | `apps/vscode/src/core/hooks/*`、`sdk/packages/core/src/hooks/*`、sdk/plugins 文档 |
| 文件 hook 事件（声明） | `TaskStart`、`TaskResume`、`TaskCancel`、`TaskComplete`、`PreToolUse`、`PostToolUse`、`UserPromptSubmit`、`Notification`、`PreCompact` | `apps/vscode/src/core/hooks/utils.ts:11-21` |
| 实际接线（4.1.26） | `TaskStart`、`UserPromptSubmit`、`PreToolUse`、`PostToolUse`、`TaskComplete`、`TaskCancel`；其余三个仅有类型/proto/模板 | `apps/vscode/src/sdk/hooks-adapter.ts:1-13` |
| 公共 stdin 字段 | `clineVersion`、`hookName`、`timestamp`（VS Code 为 epoch 毫秒字符串，SDK 为 ISO 8601）、`taskId`、`workspaceRoots[]`、`userId`、`model{provider,slug}` | `apps/vscode/proto/cline/hooks.proto:9-26`、`hook-factory.ts:216-224` |
| 事件字段 | `PreToolUse{toolName, parameters: map<string,string>}`；`PostToolUse{... , result, success, executionTimeMs}`；`UserPromptSubmit{prompt, attachments[]}`；`TaskStart/TaskComplete/TaskCancel{taskMetadata{taskId, ulid, ...}}` | `hooks-adapter.ts:35-45,283-307` |
| 输出协议 | stdout 最后一个 JSON：`cancel`（bool）、`contextModification`（≤50,000 字符，注入 `<hook_context>`）、`errorMessage`；`shouldContinue` 已废弃且判为非法 | `hook-factory.ts:38-99` |
| 阻断语义 | **fail-open**：非零退出、非法 JSON、超时都不阻断；只有显式 `{"cancel": true}` 阻断 | `hook-factory.ts:285-288,520-544` |
| 超时与限额 | VS Code 文件 hook 30s 硬编码；SDK 工具 hook 120s；stdout+stderr 1MB；context 50KB 截断 | `hook-factory.ts:26`、`HookProcess.ts:10` |
| 文件命名 | Unix：无扩展名、需可执行位与 shebang；Windows：仅 `<HookName>.ps1`，经 `powershell -NoProfile -NonInteractive -ExecutionPolicy Bypass -File` | `HookProcess.ts:49-82` |
| hook 目录 | 全局 `<Documents>/Cline/Hooks/`；项目 `<workspace>/.clinerules/hooks/`；CLI 另有 `~/.cline/hooks/`、`.cline/hooks/` | `disk.ts:92-101,278-306`、`sdk/packages/shared/src/storage/paths.ts:495-508` |
| 多目录合并 | 同名 hook 全部并行执行，`cancel` OR、`contextModification` 以 `\n\n` 拼接、`errorMessage` 以 `\n` 拼接，跨目录无顺序 | `hook-factory.ts:672-705` |
| 启用开关 | `~/.cline/data/globalState.json` 的 `hooksEnabled`，缺省 `true`；Unix 另可用执行位逐文件禁用；Windows 逐文件 toggle 未实现 | `apps/vscode/src/shared/storage/state-keys.ts:282` |
| 缺失能力 | 无 matcher（每次工具调用固定两次 spawn）、无 tool call id、无 session start/end 事件、无"用户批准"事件、不能改写入参 | 源码 |
| 运行表面 | Remote-SSH/Dev Containers/WSL 下扩展与 hook 都在远端扩展宿主；本地 Agent 不可见 | 源码 `extensionKind` 未声明 + 分发文档 |
| 企业远程配置 | `RemoteConfigSchema` 不含 hooks 控制项；企业策略不会禁用也不会保证启用 hooks | 源码、remote-configuration 文档 |
| 安全边界 | `.clinerules/hooks/` 是仓库内可提交目录，Cline 自动发现并执行脚本，继承用户完整权限、无沙箱 | `disk.ts:345-357` |

**对方案的直接影响：** Axivow 只能把 `PreToolUse` / `UserPromptSubmit` / `TaskStart` 当作可阻断控制点；`PostToolUse` 的 `cancel` 只能终止整轮运行，不能撤销已发生副作用，不作为 DLP 改写手段；任何超时/崩溃/禁用都不得记为"已阻断"；redact 在 Cline 上无法执行，只能记录 `would_redact` / `not_applied`。

## 设计决策

1. **只安装文件式 hook，首批只覆盖 VS Code 扩展契约。** SDK/CLI 的 `tool_call` 事件名作为解析兼容保留，但安装器只写扩展契约脚本；JetBrains/Desktop 在实测前一律 `unknown`。
2. **注册载体是脚本文件，不是配置。** 每个受管事件生成一个脚本：Unix `<HookName>`（无扩展名、`0755`、`#!/bin/sh`），Windows `<HookName>.ps1`。脚本是调用 `axivow-agent hook --agent cline --event <Event>` 的薄壳，不含任何密钥、后端地址或策略文本。
3. **所有权靠脚本头标记，不新增 CLI 参数。** 脚本第 2 行固定为 `# axivow-managed-hook: cline/v1`；卸载与完整性校验只认"标记 + hash"都匹配的文件。`main.go` 现有 `--agent/--event/--config` 足够，不引入新 flag。
4. **默认全局目录，项目目录可选。** 默认写 `<Documents>/Cline/Hooks/`（扩展与 CLI 都扫描）；`install_scope: workspace` 时写各 `<workspace>/.clinerules/hooks/`。默认不为同一台机器同时装两处，避免同一事件被触发两次。
5. **初始同步控制点为 `PreToolUse`、`UserPromptSubmit`、`TaskStart`。** 三者都有源码证实 `cancel:true` 可阻断对应动作。`PostToolUse` 只观测——它的 `cancel` 是事后止损，平台不得显示为"已阻止该操作"。
6. **不登记可改写点。** 文件 hook 无法改写入参；新增 `runtime.DeclareProductNoRedaction("cline")`，让未限定 `scope.products` 的 block+redact 策略继续通过解析，Cline 运行时降级为 `would_redact`。`scope.products` 只包含不可改写产品（如仅 `["cline"]`）时 redact 策略解析失败；混合 scope 保持现有"任一产品可改写即通过"的语义，Cline 侧由运行时降级并在执行状态中如实体现。
7. **执行状态只表达"已提交"。** Cline 不返回"已生效"确认，spool 记录 `emitted_deny` / `not_applied`，不使用 `enforced`。
8. **fail-open 如实上报。** hook 超时、崩溃、输出非法、`hooksEnabled=false`、扩展被禁用都意味着"未执行"，能力表必须是 `unknown`/`unsupported` + 原因，不能当作安全通过。
9. **不默认修改用户 `hooksEnabled`。** `manage_hooks_enabled: false` 默认；为 `true` 时原子读改写 `globalState.json`，保留未知键并记录原值，卸载时恢复。
10. **事件名以 payload 的 `hookName` 为准。** `--event` 参数仍被进程接受但当前被 `main.go` 忽略；payload 缺少 `hookName` 时写占位符并记录 `AxivowCoverageGap`，不猜测。
11. **会话以 `taskId` 为原生 ID；`TaskStart` 作为 run 边界。** 不记录 hook 进程 PID（进程短命，Kill Switch 对 Cline 会话标 `unsupported`）。
12. **表面由 payload 契约推断。** 扩展事件名（PascalCase）→ `vs-code`；SDK 事件名（`tool_call`/`agent_start` 等）→ `cli`；其余 `unknown`。`DetectSurfaceFor("cline")` 本身返回 `unknown`，不做进程嗅探。
13. **供应链风险纳入发现。** 发现阶段把仓库内 `.clinerules/hooks/*` 作为可执行资产标记（只读、不执行），供 AI BOM/审计使用。

## 范围与非目标

- **范围内：** Cline VS Code 扩展的 6 个已接线事件采集、本地 DLP、spool 上报、`PreToolUse`/`UserPromptSubmit`/`TaskStart` 阻断、安装/卸载/完整性校验、逐事件能力上报、发现（扩展/CLI/JetBrains/Desktop 安装证据 + 规则 + hooks 清单）、`TaskStart` run 边界、redact 降级语义、文档与验收。
- **范围外：** SDK 进程内插件（`AgentPlugin.hooks`）、`overrideInput` 改写、JetBrains/Desktop 的 hook 安装（先只发现）、`TaskResume`/`Notification`/`PreCompact`（未接线，只进能力表）、`PostToolUse` 结果改写、企业远程配置下发、Backend 新表结构。
- **不做：** 修改 Cline 扩展安装目录、`secrets.json`、`providers.json`、任务数据；不自动启用被用户关闭的 hooks（除非显式配置）；不为 Cline 引入新运行时依赖。

## Global Constraints

- Agent 配置只从显式 YAML 读取；禁止 `os.Getenv` 读取 Axivow 配置。`CLINE_DIR`/`CLINE_DATA_DIR`/`CLINE_HOOKS_DIR` 仅作为第三方产品的发现线索，且不得覆盖显式 YAML。
- 所有默认值、范围与开关进入 YAML schema、`configs/agent.yaml`、`Config.Validate` 与 `agent/CLAUDE.md`；不得在 adapter 内硬编码可部署配置。
- 安装器只写 Axivow 自有脚本：不覆盖同名非 Axivow 文件、不删除用户文件、不修改 `.clinerules` 其他内容；写入必须临时文件 + rename，Unix 保留 `0755`。
- 观察不得标成阻断；策略下发、adapter 决策、端点执行结果三者分开记录。Cline fail-open 必须显式表达。
- 事件离开端点前完成凭证脱敏；无法解析的原载荷丢弃而不是原样上报；脚本本身不含任何敏感信息。
- 不读取 `secrets.json`、`providers.json`、`remote-config` 中的密钥；只记录存在性和路径。
- 代码分析使用 codegraph；Go 代码 `gofmt`；每个 Task 合入前运行 `go test ./agent/...`、`go vet ./agent/...`、`go build ./agent/cmd/axivow-agent`。
- `agent/internal/runtime/{catalog,dlp,surface,decision}.go`、`agent/internal/app/events.go`、`agent/internal/integration/integration.go`、`agent/internal/config/config.go` 是共享文件，按 `docs/architecture/development-workflow.md` 先声明所有权、单写者合入。
- 涉及 Backend `knownEvents`、Span/Trace 或 OpenAPI 的改动先做跨模块契约评审（Task 9 可延后）。

## File Structure

| 路径 | 责任 |
| --- | --- |
| `docs/architecture/cline-adapter-hooks.md`（新建） | Cline hook 契约基线：事件表、payload、输出、fail-open、版本门槛、安装路径 |
| `agent/internal/adapter/cline/adapter.go`（新建） | Descriptor、Home/ConfigPath、Documents 解析、InstanceID、DetectVersion |
| `agent/internal/adapter/cline/hook.go`（新建） | HookEvent、严格解析、normalize、writeDecision、HandleHook |
| `agent/internal/adapter/cline/event.go`（新建） | 观察事件与决策的 spool 记录、coverage gap、session 身份 |
| `agent/internal/adapter/cline/hooksfile.go`（新建） | 脚本模板、marker、`hooksEnabled` 读取、安装/卸载/完整性 |
| `agent/internal/adapter/cline/capabilities.go`（新建） | 版本/表面/安装/逐事件能力表 |
| `agent/internal/adapter/cline/testdata/hooks/*.json`（新建） | 6 个已接线事件夹具 + SDK 契约兼容夹具 + README（字段表与 golden） |
| `agent/internal/adapter/hookcmd/quote.go`（修改） | 新增 `PowerShellQuote` |
| `agent/internal/discovery/cline/discover.go`（新建） | 安装证据、规则、hooks 清单、MCP 配置存在性 |
| `agent/internal/integration/cline.go`（新建） | Adapter 装配：Paths/Install/Uninstall/Discover/Capabilities，转发 HandleHook |
| `agent/internal/integration/integration.go`（修改） | `DefaultAdapters()` 注册 `NewCline()` |
| `agent/internal/runtime/catalog.go`（修改） | 注册 Cline 事件与同步点；新增 `DeclareProductNoRedaction` |
| `agent/internal/runtime/dlp.go`（修改） | `KnownFieldNamesFor("cline")` |
| `agent/internal/runtime/surface.go`（修改） | `DetectSurfaceFor("cline")` 返回 `unknown` |
| `agent/internal/runtime/decision.go`（修改） | Cline 的 `execution_status`（`emitted_deny`/`not_applied`） |
| `agent/internal/app/events.go`（修改） | run 边界识别 `TaskStart` |
| `agent/internal/config/config.go`、`configs/agent.yaml`（修改） | `integrations.cline` 配置与校验 |
| `agent/cmd/axivow-agent/main.go` | 不改（现有 `--agent/--event/--config` 足够） |
| `agent/CLAUDE.md`、`agent/README.md`（修改） | 更新 adapter 状态，移除"仅 Claude/Codex"表述 |
| `test/integration/cline_hook_test.go`（新建） | 夹具 → HandleHook → spool/决策端到端 |
| Backend（Task 9，可选） | `backend/internal/dlp/policy.go` knownEvents、Span Profile、Trace 展示 |

---

## Task 1: 冻结 Cline Hook 契约与测试夹具

**Files:**
- Create: `docs/architecture/cline-adapter-hooks.md`
- Create: `agent/internal/adapter/cline/testdata/hooks/{task_start,user_prompt_submit,pre_tool_use,post_tool_use,task_complete,task_cancel}.json`
- Create: `agent/internal/adapter/cline/testdata/hooks/sdk_tool_call.json`（SDK 契约兼容样例，不安装）
- Create: `agent/internal/adapter/cline/testdata/hooks/README.md`
- Modify: `docs/architecture/agent-distribution-and-hooks.md`（新增 Cline 小节）

**Interfaces:**
- Produces: 6 个已接线事件的 stdin 夹具与期望输出；后续 Task 直接引用。

- [ ] **Step 1: 写契约文档**，固定：版本门槛（扩展 ≥ 3.36.0，验收基线 4.1.26）、两套契约的区分、已接线 6 事件与未接线 3 事件、stdin 公共/事件字段、输出 schema、fail-open 语义、30s/120s 超时、1MB/50KB 限额、多目录并行合并、安装目录与文件命名、`hooksEnabled`、无改写入参、表面推断规则、供应链风险。
- [ ] **Step 2: 写字段表**：逐字段标注 required/optional、是否进入 `KnownFieldNamesFor`；明确 `taskMetadata` 的 `ulid`/`initialTask` 在 SDK 桥接后可能为空，不得当作稳定 ID。
- [ ] **Step 3: 生成 6 个扩展事件夹具**，字段取自源码示例（`model` 用 `provider`/`slug`；`parameters` 为字符串 map）；`sdk_tool_call.json` 使用 `hookName: "tool_call"` 与 `tool_call{id,name,input}`。
- [ ] **Step 4: README 写字段表与 golden**：每个夹具对应的期望输出（空输出 / `cancel:true`），并注明 `PostToolUse`、`TaskComplete`、`TaskCancel` 的 stdout 被 Cline 忽略。
- [ ] **Step 5: 更新总设计文档** `docs/architecture/agent-distribution-and-hooks.md`：新增 Cline 小节，说明"首批只接文件式 hook、fail-open、不可改写"。
- [ ] **Step 6: 评审**：对照源码 commit `a6507a62` 逐字段核对；把"源码已证实"与"待实机确认"分开列出。

**验证：** `python3 -m json.tool` 逐个校验夹具；新文档链接可达。

---

## Task 2: 运行时按产品注册 Cline 与降级语义

**Files:**
- Modify: `agent/internal/runtime/catalog.go:26-63,144-207`
- Modify: `agent/internal/runtime/dlp.go:74-83`
- Modify: `agent/internal/runtime/surface.go:18-27`
- Modify: `agent/internal/runtime/decision.go:12-47`
- Modify: `agent/internal/runtime/policy_yaml.go`（仅在校验调用处补测试，不改语义）
- Test: `agent/internal/runtime/catalog_test.go`、`dlp_test.go`、`surface_test.go`、`decision_test.go`

**Interfaces:**
- Produces:
  - `var clineEvents = []string{"TaskStart","UserPromptSubmit","PreToolUse","PostToolUse","TaskComplete","TaskCancel"}`
  - `var clineSynchronousEvents = []string{"PreToolUse","UserPromptSubmit","TaskStart"}`
  - `func DeclareProductNoRedaction(product string)`：声明该产品无法改写 payload，未限定 `scope.products` 的 redact 校验跳过该产品；运行时仍返回不可改写。
  - `KnownFieldNamesFor("cline")` 精确返回 normalize 产生的字段集。
  - `DetectSurfaceFor("cline")` 返回 `"unknown"`。
  - `DecisionLabelsFor("cline", d)`：action 沿用 `denied`/`redacted`/`would_block`/`would_redact`，execution_status 为 `emitted_deny`/`emitted_redact`/`not_applied`。
- Consumes: `RegisterProductEvents`、`RegisterProductRedactable`、现有 `synchronousEventForScope`/`redactableEventForScope`。

- [ ] **Step 1: 写失败测试**：
  - `TestClineCatalogRegistersWiredEvents`：6 个事件可见；`TaskResume`/`Notification`/`PreCompact` 不在目录中。
  - `TestClineSynchronousEvents`：仅 `PreToolUse`/`UserPromptSubmit`/`TaskStart` 同步。
  - `TestUnqualifiedRedactStillParsesWithNoRedactionProduct`：注册 Claude/Codex/Cline 后，未限定 products 的 `PreToolUse` + `redact` 仍能 `ParsePolicyYAML`。
  - `TestRedactScopeToClineRejected`：`scope.products: ["cline"]` + `redact` 解析失败。
  - `TestKnownFieldNamesForCline`：字段集合与夹具 normalize 产物一致（Task 4 完成后强化）。
  - `TestClineDecisionLabels`：deny → `emitted_deny`，非同步命中 → `would_block` + `not_applied`。
  - `TestClineSurfaceUnknown`：`DetectSurfaceFor("cline") == "unknown"`。
- [ ] **Step 2: 运行确认失败**：`go test ./agent/internal/runtime/ -run 'TestCline|TestUnqualifiedRedact|TestRedactScope' -v`。
- [ ] **Step 3: 实现目录注册**：在 `init()` 增加
  ```go
  RegisterProductEvents("cline", clineEvents, clineSynchronousEvents)
  DeclareProductNoRedaction("cline")
  ```
  不调用 `RegisterProductRedactable("cline", ...)`。
- [ ] **Step 4: 实现 `DeclareProductNoRedaction`**：
  ```go
  var noRedactionProducts = map[string]bool{}

  func DeclareProductNoRedaction(product string) {
      product = strings.TrimSpace(product)
      if product == "" {
          return
      }
      catalogMu.Lock()
      defer catalogMu.Unlock()
      noRedactionProducts[product] = true
  }

  func redactableEventForAllProducts(name string) bool {
      catalogMu.RLock()
      defer catalogMu.RUnlock()
      capable := 0
      for product := range catalogs {
          if noRedactionProducts[product] {
              continue
          }
          if !redactable[product][name] {
              return false
          }
          capable++
      }
      return capable > 0
  }
  ```
  `redactableEventForScope` 对非空 products 保持严格：显式包含 `cline` 的 redact 策略解析失败。
- [ ] **Step 5: 实现字段、表面与决策标签**：
  - `KnownFieldNamesFor` 增加 `case "cline"`，返回：`prompt`、`tool_name`、`tool_input`、`tool_response`、`success`、`execution_time_ms`、`workspace_roots`、`cline_version`、`model_provider`、`model_slug`、`task_ulid`、`initial_task`、`completion_status`、`task_result`、`event_timestamp`。
  - `DetectSurfaceFor` 增加 `case "cline": return "unknown"`（adapter 在 normalize 中用 payload 契约覆盖）。
  - `DecisionLabelsFor`/`emissionStatus` 增加 `"cline"` 分支，返回 `emitted_deny`/`emitted_redact`/`not_applied`。
- [ ] **Step 6: 运行回归**：`go test ./agent/internal/runtime/ -v`，确认 Claude/Codex 行为逐字节不变。
- [ ] **Step 7: 提交**：`git commit -m "feat(agent): register Cline hook catalog and no-redaction semantics"`。

**注意：** 本 Task 修改共享运行时文件，须先按 `docs/architecture/development-workflow.md` 声明所有权；`DeclareProductNoRedaction` 属于跨产品语义变更，合入前需要一次契约评审（影响 `policy_yaml.go` 的校验结果，不影响既有 Claude/Codex 策略）。

---

## Task 3: Cline 发现（安装证据、规则与 hooks 清单）

**Files:**
- Create: `agent/internal/discovery/cline/discover.go`
- Create: `agent/internal/discovery/cline/discover_test.go`
- Test: 使用临时 home 构造 fake 扩展目录、`extensions.json`、`~/.cline`、`.clinerules` 与 hooks 脚本

**Interfaces:**
- Produces: `func Discover(ctx context.Context, home string, workspaces []string) inventory.Snapshot`
- 资产命名空间：`sha256("cline\0"+type+"\0"+scope)`；`SourceScope="cline"`、`SourceKey` 带产品前缀。

- [ ] **Step 1: 写失败测试**：VS Code 扩展（`extensions.json` 优先，目录回退）、CLI（npm 全局目录/PATH 探测）、JetBrains（`plugins/cline/lib/cline-*.jar` 文件名）、Desktop（macOS `Info.plist`）；`~/.cline` 只作活动证据；`.clinerules/hooks/*` 作为 `type=hook` 资产且标记 `executable`；读取失败时 `Complete=false`。
- [ ] **Step 2: 运行确认失败**：`go test ./agent/internal/discovery/cline/ -v`。
- [ ] **Step 3: 实现发现**：
  - 安装面：VS Code 系变体（Code/Insiders/Cursor/Windsurf/VSCodium）的 `extensions.json` 与 `saoudrizwan.claude-dev-*` 目录；CLI 的 `npm root -g`/`which cline` 结果；JetBrains 插件目录；Desktop `Info.plist`（macOS）。
  - 资产面：workspace `.clinerules/`、`.cline/rules/`、`AGENTS.md`；全局 `~/Documents/Cline/Rules/`、`~/.cline/rules/`、`~/.cline/data/settings/cline_mcp_settings.json`（只记路径与存在性，不读内容）。
  - hooks 面：`.clinerules/hooks/`、`~/.cline/hooks/`、`<Documents>/Cline/Hooks/` 的文件清单（文件名、大小、可执行位、mtime），不读取脚本内容以外不必要的信息，不执行。
  - 版本来源与证据路径写入 `inventory` 字段，无法确认时返回 `unknown`。
- [ ] **Step 4: 运行**：`go test ./agent/internal/discovery/cline/ -v`。
- [ ] **Step 5: 提交**：`git commit -m "feat(agent): discover Cline installs, rules and hook scripts"`。

---

## Task 4: Cline HookEvent 解析、normalize 与决策输出

**Files:**
- Create: `agent/internal/adapter/cline/hook.go`
- Test: `agent/internal/adapter/cline/hook_test.go`

**Interfaces:**
- Produces:
  - `type HookEvent`（含 `Extra map[string]json.RawMessage`，未知顶层字段不丢弃）
  - `func parseHookEvent([]byte) (HookEvent, error)`
  - `func normalize(HookEvent) adapter.RuntimeEvent`
  - `func writeDecision(io.Writer, HookEvent, runtime.Decision) error`
  - 常量 `productID = "cline"`、`adapterVersion = "0.1.0"`、`maxHookInput = 1 << 20`

```go
type HookEvent struct {
	ClineVersion   string   `json:"clineVersion"`
	HookName       string   `json:"hookName"`
	Timestamp      string   `json:"timestamp"`
	TaskID         string   `json:"taskId"`
	WorkspaceRoots []string `json:"workspaceRoots"`
	UserID         string   `json:"userId"`
	Model          *struct {
		Provider string `json:"provider"`
		Slug     string `json:"slug"`
	} `json:"model"`
	PreToolUse *struct {
		ToolName   string            `json:"toolName"`
		Parameters map[string]string `json:"parameters"`
	} `json:"preToolUse"`
	PostToolUse *struct {
		ToolName        string            `json:"toolName"`
		Parameters      map[string]string `json:"parameters"`
		Result          string            `json:"result"`
		Success         bool              `json:"success"`
		ExecutionTimeMS int64             `json:"executionTimeMs"`
	} `json:"postToolUse"`
	UserPromptSubmit *struct {
		Prompt      string   `json:"prompt"`
		Attachments []string `json:"attachments"`
	} `json:"userPromptSubmit"`
	TaskStart    *taskMetadataEnvelope `json:"taskStart"`
	TaskComplete *taskMetadataEnvelope `json:"taskComplete"`
	TaskCancel   *taskMetadataEnvelope `json:"taskCancel"`
	Extra        map[string]json.RawMessage `json:"-"`
}

type taskMetadataEnvelope struct {
	TaskMetadata map[string]string `json:"taskMetadata"`
}

type hookOutput struct {
	Cancel         *bool  `json:"cancel,omitempty"`
	ErrorMessage   string `json:"errorMessage,omitempty"`
}
```

**决策映射（必须逐条实现）：**

| 事件 | 策略结果 | 输出 |
| --- | --- | --- |
| `PreToolUse` | allow / 无规则 | 空输出 |
| `PreToolUse` | deny | `{"cancel":true,"errorMessage":"<reason>"}` |
| `PreToolUse` | redact | 空输出（运行时已降级为 `would_redact`） |
| `UserPromptSubmit` | deny | `{"cancel":true,"errorMessage":"<reason>"}` |
| `TaskStart` | deny | `{"cancel":true,"errorMessage":"<reason>"}` |
| `PostToolUse` / `TaskComplete` / `TaskCancel` | 任意 | 空输出（Cline 忽略输出或只能事后终止整轮） |
| 未知事件 | 任意 | 空输出 |

- [ ] **Step 1: 写失败测试**：用 Task 1 夹具覆盖：公共字段解析、`parameters` 非字符串值（若出现会被 Cline 压成字符串，测试防御性处理）、未知字段保留、`hookName` 缺失时报错、6 事件 normalize 字段集合与 `KnownFieldNamesFor("cline")` 完全一致、决策表逐行、`shouldContinue` 不产生任何行为、SDK 契约 `tool_call` 解析（事件名映射到 `PreToolUse` 仅用于兼容展示）。
- [ ] **Step 2: 运行确认失败**：`go test ./agent/internal/adapter/cline/ -run TestHook -v`。
- [ ] **Step 3: 实现解析**：1 MiB 限制在 Task 5 的 HandleHook 中统一处理；`UnmarshalJSON` 用 `reflect` 派生已声明字段集合，未知字段进 `Extra`（模式同 `agent/internal/adapter/codex/hook.go:86-120`）。
- [ ] **Step 4: 实现 normalize**：
  - `NativeEventName = HookName`（SDK `tool_call` 映射为 `PreToolUse`，`agent_start`→`TaskStart`，`tool_result`→`PostToolUse`，`prompt_submit`→`UserPromptSubmit`，`agent_end`→`TaskComplete`，`agent_abort`→`TaskCancel`；映射只影响展示与策略匹配，不改变 payload）。
  - `NativeSessionID = TaskID`；`NativeToolID = ""`；`NativeAgentID = ""`。
  - `Surface = "vs-code"`（扩展契约）/ `"cli"`（SDK 契约）/ `"unknown"`。
  - Fields：`prompt`、`tool_name`、`tool_input`（`parameters` 原样保留为 map）、`tool_response`（PostToolUse `result`）、`success`、`execution_time_ms`、`workspace_roots`、`cline_version`、`model_provider`、`model_slug`、`task_ulid`、`initial_task`、`completion_status`、`task_result`、`event_timestamp`（原始字符串，两种格式都保留）。
  - `ProductVersion` 由调用方从 `ClineVersion` 写入 EventRecord（Task 5）。
- [ ] **Step 5: 实现 writeDecision**：仅对三个同步事件输出 `cancel:true`；`errorMessage` 空时用兜底文案；绝不输出 `contextModification`（不把策略原因注入模型上下文）。
- [ ] **Step 6: 运行**：`go test ./agent/internal/adapter/cline/ -v`。
- [ ] **Step 7: 提交**：`git commit -m "feat(agent): parse Cline hook events and emit cancel decisions"`。

---

## Task 5: Cline HandleHook、spool 记录与 run 边界

**Files:**
- Modify: `agent/internal/adapter/cline/hook.go`
- Create: `agent/internal/adapter/cline/event.go`
- Modify: `agent/internal/app/events.go:163-173`
- Test: `agent/internal/adapter/cline/hook_test.go`、`event_test.go`、`agent/internal/app/events_test.go`

**Interfaces:**
- Produces:
  - `func HandleHook(stdin io.Reader, stdout io.Writer, p runtime.Policy, spoolPath, agentInstanceID string) error`
  - `func recordHookEvents(spoolPath string, e HookEvent, raw []byte, p runtime.Policy, dlp runtime.DLPResult, d runtime.Decision, agentInstanceID string)`
  - `func recordCoverageGap(spoolPath, reason string, cause error, agentInstanceID string)`
  - `func sessionIdentity(e HookEvent) (id, source string)`
- Consumes: `runtime.ScrubFieldsWithFor`、`runtime.ScrubJSONWith`、`runtime.Decide`、`runtime.AppendEventRecord`。

- [ ] **Step 1: 写失败测试**：
  - `TestHandleHookRedactsAndRecords`：spool 不含测试密钥、含 `[已脱敏:...]` 占位符与 `_axivow_dlp` 元数据。
  - `TestHandleHookDenyOutput`：`PreToolUse` deny 输出 `cancel:true`。
  - `TestHandleHookParseFailureRecordsGap`：畸形 JSON → `AxivowCoverageGap`，stdout 为空。
  - `TestHandleHookOversizeRejected`：>1 MiB 输入 → 覆盖缺口、stdout 空、返回 error。
  - `TestPostToolUseNeverCancels`：策略 deny 时 stdout 仍为空。
  - `TestSessionIdentityUsesTaskID`：`taskId` → `native`；缺失时按 `workspaceRoots` 哈希 → `synthetic`；不产生"每进程一会话"。
  - `TestEventRecordCarriesClineVersion`：`ProductVersion = clineVersion`。
  - `TestTaskStartCreatesRun`（app 包）：`TaskStart` 后 `session_run_id` 非空。
- [ ] **Step 2: 运行确认失败**：`go test ./agent/internal/adapter/cline/ ./agent/internal/app/ -run 'TestHandleHook|TestPostToolUse|TestSession|TestEventRecord|TestTaskStart' -v`。
- [ ] **Step 3: 实现 HandleHook**：限读 1 MiB+1 → 解析（失败写 gap 后返回 error）→ normalize → `ScrubFieldsWithFor(p.DetectorSet(), "cline", fields)` → `Decide` → `recordHookEvents` → `writeDecision`。顺序与 `agent/internal/adapter/claudecode/hook.go:82-107` 一致；不生成改写载荷。
- [ ] **Step 4: 实现 event.go**：写观察事件与 `AxivowPolicyDecision`（`control_point` 为同步事件名；`execution_status` 由 `DecisionLabelsFor("cline", d)` 生成）；session 身份按 taskId → workspaceRoots 哈希 → `synthetic-<random>`；**不调用** `runtime.RecordSessionPID`；Raw 用 `ScrubJSONWith`，解析失败置空并写 `native_payload / not_collected`。
- [ ] **Step 5: 扩展 run 边界**：在 `agent/internal/app/events.go:163-173` 的 run 起始事件集合加入 `TaskStart`；`TaskComplete`/`TaskCancel` 不新建 run（沿用当前"新 start 开新 run"语义）。
- [ ] **Step 6: 运行**：`go test ./agent/internal/adapter/cline/ ./agent/internal/app/ ./agent/internal/runtime/ -v`。
- [ ] **Step 7: 提交**：`git commit -m "feat(agent): record Cline hook events with DLP and run boundary"`。

---

## Task 6: 配置、脚本安装/卸载与完整性校验

**Files:**
- Modify: `agent/internal/config/config.go:28-50,291-296`
- Modify: `configs/agent.yaml`
- Modify: `agent/internal/adapter/hookcmd/quote.go`、`quote_test.go`
- Create: `agent/internal/adapter/cline/adapter.go`（Descriptor/Home/Documents/InstanceID/DetectVersion）
- Create: `agent/internal/adapter/cline/hooksfile.go`
- Test: `agent/internal/adapter/cline/hooksfile_test.go`、`adapter_test.go`
- Create: `agent/internal/integration/cline.go`（Paths/Install/Uninstall/Discover；Capabilities 先给最小实现）
- Modify: `agent/internal/integration/integration.go:145-154`
- Test: `agent/internal/integration/integration_test.go`

**Interfaces:**
- Produces:
  - `type ClineIntegrationConfig struct { Enabled bool; InstallScope string; WorkspaceRoots []string; ManageHooksEnabled bool }`
  - `func HooksDir(home string) (string, error)`：`<Documents>/Cline/Hooks`，Windows 若 `~/OneDrive/Documents` 存在且 `~/Documents` 不存在则用前者；无法确定时返回 error（由调用方报 `unknown`）。
  - `func HookScript(event string, exePath, configPath string) []byte`：按当前平台生成内容。
  - `func VerifyManagedHook(path string) (owned bool, err error)`：第 2 行 marker 精确匹配且文件可读。
  - `func InstallHooks(home, stateDir, exePath, configPath string, events []string, scope string, workspaces []string) error`
  - `func UninstallHooks(home, stateDir string) error`：按 manifest 删除自有脚本，恢复 `hooksEnabled` 原值（仅当 Axivow 改过且没有其他自有 hook）。
  - `func ReadHooksEnabled(home string) (enabled bool, known bool)`
  - `func hookcmd.PowerShellQuote(s string) string`

配置样例：

```yaml
integrations:
  cline:
    enabled: true
    install_scope: global        # global | workspace
    workspace_roots: []          # install_scope=workspace 时必填，绝对路径
    manage_hooks_enabled: false  # 默认不修改用户的 hooksEnabled
```

Unix 脚本（每个事件一个，`0755`）：

```sh
#!/bin/sh
# axivow-managed-hook: cline/v1
# 由 axivow-agent 安装器生成，请勿手工修改；卸载会校验本文件哈希。
exec '/path/to/axivow-agent' hook --config '/etc/axivow/agent.yaml' --agent cline --event PreToolUse
```

Windows 脚本（`<HookName>.ps1`）：

```powershell
# axivow-managed-hook: cline/v1
# 由 axivow-agent 安装器生成，请勿手工修改；卸载会校验本文件哈希。
$ErrorActionPreference = 'Stop'
& 'C:\Program Files\Axivow\axivow-agent.exe' hook --config 'C:\ProgramData\Axivow\agent.yaml' --agent cline --event PreToolUse
exit $LASTEXITCODE
```

状态文件 `<stateDir>/cline-integration.json`（0600）：

```json
{
  "schema": "axivow.cline.integration/v1",
  "client": "vscode-extension",
  "cline_version": "4.1.26",
  "hooks_dir": "/Users/kye/Documents/Cline/Hooks",
  "hooks_enabled_before": true,
  "installed_at": "2026-10-31T08:00:00Z",
  "entries": [
    {"event": "PreToolUse", "path": "/Users/kye/Documents/Cline/Hooks/PreToolUse",
     "sha256": "2b4c0f2e9a1d7c3e5f6081a9d2e4b7c9f0a1d3e5b7c9a2f4d6e8b0c1a3f5d7e9", "mode": "0755"}
  ]
}
```

- [ ] **Step 1: 写失败测试**：
  - 安装生成 6 个脚本，Unix `0755` 且含 marker/shebang，Windows 生成 `.ps1`；重复安装幂等。
  - 同名文件非 Axivow 所有 → 返回明确冲突错误且不覆盖；换目录策略（`global` 冲突时若项目目录可用则提示，不自动切换）。
  - 卸载只删 marker+hash 匹配的文件；hash 不匹配保留并报告。
  - `hooksEnabled=false` 时安装成功但能力上报 `unknown`；`manage_hooks_enabled=true` 时原子改 `globalState.json` 并保留未知键，卸载恢复原值。
  - `hookcmd.PowerShellQuote` 处理单引号、空格、中文路径。
  - 配置越界（scope 非法、workspace 无 roots、roots 非绝对路径）被 `Validate` 拒绝。
- [ ] **Step 2: 运行确认失败**：`go test ./agent/internal/adapter/cline/ ./agent/internal/adapter/hookcmd/ ./agent/internal/config/ -v`。
- [ ] **Step 3: 实现配置**：`IntegrationsConfig` 增加 `Cline`；默认值（`enabled=true`、`install_scope="global"`、`manage_hooks_enabled=false`）；`Validate` 增加范围与条件校验；同步 `configs/agent.yaml` 与 `agent/CLAUDE.md`。
- [ ] **Step 4: 实现脚本与安装器**：脚本模板 + marker；`installfile.Update` 复用或按"临时文件 + rename"实现（脚本是新建文件，仍要求原子写与 `0755`）；manifest 记录 hash/mode；安装前调用 `VerifyManagedHook` 检查冲突；安装后重新读取校验。
- [ ] **Step 5: 实现 `hooksEnabled`**：读取 `~/.cline/data/globalState.json`（JSON 对象，缺键视为 `true`）；`manage_hooks_enabled=false` 时只读；`true` 时原子合并写并记录原值。
- [ ] **Step 6: 装配 `integration/cline.go`**：实现 `Descriptor`（`ID="cline"`、`Lifecycle=LifecyclePreview`、`Version="0.1.0"`）、`InstanceID = "cline-"+sha256(home+"|cline")[:8]`、`Discover` 调 Task 3、`Paths` 返回 `SettingsPath=HooksDir(home)`（解析失败时留空并由 `Install` 返回明确错误）、`ProductStatePath=<stateDir>/cline-integration.json`、`Install/Uninstall` 调 `hooksfile`；`DefaultAdapters()` 注册 `NewCline()`。
- [ ] **Step 7: 更新既有测试**：`integration_test.go` 断言 `DefaultAdapters` 含 Cline；安装/卸载在临时 home 上往返。
- [ ] **Step 8: 运行**：`go test ./agent/... && go vet ./agent/... && go build ./agent/cmd/axivow-agent`。
- [ ] **Step 9: 提交**：`git commit -m "feat(agent): install Cline hook scripts with integrity manifest"`。

---

## Task 7: 能力上报、装配接线与文档同步

**Files:**
- Create: `agent/internal/adapter/cline/capabilities.go`
- Test: `agent/internal/adapter/cline/capabilities_test.go`
- Modify: `agent/internal/integration/cline.go`（实现 `HandleHook` 转发）
- Modify: `agent/internal/adapter/cline/adapter.go`（移除内联能力表）
- Modify: `agent/README.md`、`agent/CLAUDE.md`
- Modify: `docs/architecture/phase-1-implementation-details.md`（"仅 Claude Code adapter"表述）
- Test: `agent/internal/integration/integration_test.go`

**Interfaces:**
- Produces:
  - `func Capabilities(home string) []adapter.Capability`
  - `func (*Cline) HandleHook(stdin io.Reader, stdout io.Writer, policy runtime.Policy, spoolPath, instanceID string) error`（转发 `cline.HandleHook`）
- 能力条目：
  - `cline.version`：探测成功 supported；失败 unknown + reason。
  - `discovery:assets`：Task 3 成功 supported；读取失败 unknown。
  - `hook:install`：扩展 ≥ 3.36.0 且未被禁用 supported；版本不足 unsupported；版本未知 unknown。
  - `hook:runtime`：收到首个事件前 `unknown` + "尚未观测到事件"；收到后 supported；`hooksEnabled=false` 时 `unknown` + "用户已关闭 hooks"。
  - `hook:PreToolUse` / `hook:UserPromptSubmit` / `hook:TaskStart`：`Actions=["observe","block"]`，安装且版本达标 supported，否则 unknown/unsupported。
  - `hook:PostToolUse` / `hook:TaskComplete` / `hook:TaskCancel`：`Actions=["observe"]`。
  - `hook:TaskResume` / `hook:Notification` / `hook:PreCompact`：固定 `unknown` + "4.1.26 未接线"；不注册事件目录。
  - `hook:redact`：`unsupported` + "文件式 hook 不支持改写入参"。
  - `hook:surface:vs-code`：实机验收后 supported；`cli` / `jetbrains` / `desktop` 在验证前 `unknown`。
  - `kill:session`：`unsupported` + "hook 进程短命，无可终止会话进程"。

- [ ] **Step 1: 写失败测试**：用临时 home + fake 扩展版本 + `globalState.json` 覆盖 supported/unsupported/unknown；断言 `TaskResume` 等不出现在事件目录但出现在能力表；断言未收到事件时 `hook:runtime=unknown`。
- [ ] **Step 2: 运行确认失败**：`go test ./agent/internal/adapter/cline/ -run TestCapabilities -v`。
- [ ] **Step 3: 实现能力表**：按上面的条目逐项返回；每个非 supported 条目必须带 `Reason`。
- [ ] **Step 4: 实现装配转发**：`integration.Cline.HandleHook` 直接调用 `cline.HandleHook(...)`。没有这一层，`HookHandlerFor` 的类型断言会失败，hook 命令与 helper 都返回"未提供同步 Hook 处理"（Codex 当前的缺口）。
- [ ] **Step 5: 文档同步**：`agent/README.md` 与 `agent/CLAUDE.md` 更新 adapter 清单与状态（Cline：Hook 安装/运行时/能力 = preview，JetBrains/Desktop = unknown）；`phase-1-implementation-details.md` 去掉"仅 Claude Code adapter"。
- [ ] **Step 6: 运行**：`go test ./agent/... && go vet ./agent/... && go build ./agent/cmd/axivow-agent`。
- [ ] **Step 7: 提交**：`git commit -m "feat(agent): report Cline capabilities and wire hook handler"`。

---

## Task 8: 端到端验证与实机验收

**Files:**
- Create: `test/integration/cline_hook_test.go`
- Modify: `docs/architecture/cline-adapter-hooks.md`（验收记录）
- Modify: `agent/internal/adapter/cline/testdata/hooks/README.md`（若有 golden 调整）

- [ ] **Step 1: 夹具链路测试**：读取 `pre_tool_use.json` → `HandleHook` → 断言 deny 输出与 spool 记录（`agent_product="cline"`、`native_event_name="PreToolUse"`、`native_session_id=taskId`、`product_version=clineVersion`、无测试密钥）。
- [ ] **Step 2: 安装往返测试**：在临时 home 构造 `Documents/Cline/Hooks` → `InstallHooks` → 校验 6 个脚本/marker/权限/manifest → `UninstallHooks`（传入同一 home 与 stateDir）→ 校验用户文件保留、自有文件删除。
- [ ] **Step 3: helper 路径测试**：启动 helper 后以同一 payload 走 `helper.Evaluate`，断言与本地路径决策一致；helper 不可达时本地回退。
- [ ] **Step 4: macOS 实机验收（VS Code 4.1.26）**：
  - 安装 Agent 与 6 个 hook；运行一次任务，确认 `TaskStart`、`UserPromptSubmit`、`PreToolUse`、`PostToolUse`、`TaskComplete` 事件到达 Backend，Trace 按 taskId 归组。
  - 配置 `PreToolUse` deny：确认工具调用被取消，模型收到 `errorMessage`。
  - 配置 `UserPromptSubmit` deny：确认本次运行被取消。
  - 配置 `TaskStart` deny：确认任务未开始。
  - 配置 redact：确认无改写发生，事件记录为 `would_redact` / `not_applied`。
  - `hooksEnabled=false`：确认零事件、能力为 `unknown`，UI 不显示"已保护"。
  - 同名用户 hook 冲突：确认不覆盖、安装失败并给出原因。
- [ ] **Step 5: Windows 实机验收（可选但建议）**：确认 `.ps1` 生成、PowerShell 执行、路径含空格/中文、`ExecutionPolicy` 企业限制下的失败表现。
- [ ] **Step 6: 失败路径验收**：hook 脚本被删除/篡改（integrity 不一致）、30s 超时（记录 `not_applied`）、扩展被禁用（零事件）。
- [ ] **Step 7: 全量验证**：`go test ./... && go vet ./... && go build ./agent/cmd/axivow-agent`。
- [ ] **Step 8: 提交**：`git commit -m "test: cover Cline hook adapter end to end"`。

---

## Task 9（可选，跨模块）: Backend 事件目录与 Span Profile

> **前置：** 修改 Backend 策略校验、Trace/Span 或 OpenAPI 前，按 `docs/architecture/development-workflow.md` 完成契约评审。本 Task 可在 Tasks 1–8 之后独立开工。

**Files:**
- Modify: `backend/internal/dlp/policy.go:22-39`（`knownEvents` 增加 Cline 事件，供控制台敏感防护规则引用）
- Test: `backend/internal/dlp/policy_test.go`
- Modify: `backend/internal/runtime/spans.go`（Cline Span Profile：`TaskStart` 开、`TaskComplete`/`TaskCancel` 收、`PreToolUse`/`PostToolUse` 按 taskId 配对）
- Test: `backend/internal/runtime/spans_test.go`

- [ ] **Step 1: 写失败测试**：Cline 事件可通过策略校验；Span 构建按 taskId 正确配对；未知产品不被拒绝。
- [ ] **Step 2: 实现**：事件名白名单 + Span Profile 注册；不改共享 proto/schema。
- [ ] **Step 3: 验证**：`go test ./backend/... && go vet ./backend/...`。
- [ ] **Step 4: 提交**：`git commit -m "feat(backend): support Cline runtime events in policy and spans"`。

---

## 风险与开放问题

| 风险 | 影响 | 缓解 |
| --- | --- | --- |
| Cline fail-open 语义 | hook 崩溃/超时/禁用时任务照常执行 | 能力表与事件记录 `not_applied`；UI 不得显示"已保护"；超时>2s 的自身 hook 目标写进契约 |
| 无法改写入参 | block+redact 在 Cline 上只能降级 | `DeclareProductNoRedaction`；仅含不可改写产品的 redact scope 解析失败，混合 scope 运行时降级并如实记录 |
| `hooksEnabled` 被用户关闭 | 安装成功但零事件 | 安装时读取并上报；默认不自动修改；`manage_hooks_enabled` 显式开启 |
| 同名 hook 冲突 | 安装覆盖用户脚本 | 只写 marker 文件；冲突时 fail 并报告；不自动备份/包装 |
| 多目录并行执行 | 同名 hook 重复事件、无顺序 | 默认只装全局目录；事件按 `taskId+event+timestamp+toolName` 在 Backend 去重作为后续项 |
| `.clinerules/hooks` 仓库自动执行 | 恶意仓库可执行任意脚本 | 发现阶段标记为可执行资产；Axivow 不执行用户 hook；能力表提示 |
| Windows PowerShell 策略 | 企业禁用脚本执行 | 验收覆盖；失败时能力 `unknown` |
| 30s 超时与 1MB 输出 | 大 payload 或慢 helper 导致超时 | hook 自身目标 <2s；超限输入直接 gap；helper 失败立即本地回退 |
| 文档漂移 | 官方 hook 参考页已删除 | 契约文档锁定 commit `a6507a62` 与版本 4.1.26；升级时复核源码 |
| 事件声明未接线 | `TaskResume`/`Notification`/`PreCompact` 零事件 | 不注册到目录；能力表 `unknown` |
| taskId 缺失 | 无法归组会话 | 契约声明 required；缺失时 workspaceRoots 哈希 + synthetic 并记录 gap |
| redact 校验语义变更 | 影响所有产品的策略解析 | `DeclareProductNoRedaction` 评审；回归测试覆盖 Claude/Codex 既有策略 |
| 共享文件并发修改 | 与在途 Codex 改动冲突 | 先合入在途改动；共享文件单写者；逐 Task 小提交 |
| JetBrains/Desktop 支持不确定 | 误报能力 | 只发现不安装；能力 `unknown` |
| 安装目录路径分裂（OneDrive/XDG） | 写到了 Cline 不扫描的目录 | 记录实际解析路径；无法确定时安装失败并报告，不猜测 |

**已核实（2026-10-31，源码 `a6507a62`）：**

1. 文件 hook 事件仅 6 个实际接线；`TaskResume`/`Notification`/`PreCompact` 未接线。
2. 输出只有 `cancel`/`contextModification`/`errorMessage`，`overrideInput` 仅 SDK 插件。
3. fail-open：仅 `{"cancel":true}` 阻断。
4. Unix 无扩展名 + 可执行位；Windows `.ps1` + PowerShell。
5. 多目录同名 hook 并行执行，cancel OR、context 拼接。
6. `hooksEnabled` 位于 `~/.cline/data/globalState.json`，默认 true。
7. `.clinerules/hooks/` 为仓库内自动执行目录，无沙箱。

**仍需实机确认：**

1. macOS VS Code 4.1.26 下 `TaskStart`/`UserPromptSubmit` 的 `cancel:true` 实际效果与 UI 文案。
2. Windows `.ps1` 在受限 ExecutionPolicy 下的行为。
3. JetBrains 2.0.9 是否执行 `.clinerules/hooks`。
4. CLI `yolo` 模式是否同时关闭文件 hook。
5. 多根工作区下全局 hook 的 cwd 与 workspaceRoots 内容。

## 交付顺序与并行边界

```text
Task 1 契约冻结
  ├─ Task 2 运行时注册（共享文件，需评审）─ Task 4 解析/决策 ─ Task 5 spool/run ─┐
  ├─ Task 3 发现（独立）─────────────────────────────────────────────────────────┼─ Task 6 安装/配置 ─ Task 7 能力/接线 ─ Task 8 验收
  └─ Task 9 Backend（契约评审后，可独立）───────────────────────────────────────┘
```

- Task 2 与 Task 3 无依赖，可并行；两者不修改同一文件。
- Task 4 依赖 Task 2 的 `KnownFieldNamesFor`/`DecisionLabelsFor`；Task 5 依赖 Task 4。
- Task 6 依赖 Task 3（发现路径）与 Task 5（manifest 中的事件集）；Task 7 依赖 Task 6。
- Task 8 依赖全部；Task 9 不与 Task 1 同批合入，先评审。
- 共享文件（`runtime/*.go`、`app/events.go`、`integration.go`、`config.go`）由核心负责人单写，adapter 负责人只提交自己包内文件。

## 验收标准

- Cline 的 6 个已接线事件能在 Backend Trace 中按 `cline`、事件名、taskId 正确呈现；`TaskStart` 开启新 run。
- `PreToolUse` / `UserPromptSubmit` / `TaskStart` 的 deny 在实机中确实取消对应动作；`PostToolUse` 及之后事件只观察，不声称阻断。
- redact 在 Cline 上不执行改写，记录为 `would_redact` / `not_applied`；显式 scope 到 Cline 的 redact 策略被拒绝。
- 安装/卸载幂等：只管理带 marker 且 hash 匹配的脚本，保留用户同名 hook；冲突时明确失败。
- `hooksEnabled=false`、hook 超时、脚本被篡改都能被识别并如实上报，不出现"已保护"的错误结论。
- 未接线的 `TaskResume`/`Notification`/`PreCompact` 不出现在事件目录，只以 `unknown` 出现在能力表。
- 不读取任何 Cline 密钥；spool 中不出现测试密钥；字段覆盖与 `KnownFieldNamesFor("cline")` 完全一致。
- `go test ./... && go vet ./... && go build ./agent/cmd/axivow-agent` 通过；文档与 Descriptor 状态一致。
