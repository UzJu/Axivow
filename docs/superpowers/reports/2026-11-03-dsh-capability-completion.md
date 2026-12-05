# DeepSeek Harness 能力补全：实施与验证报告

> **追记（2026-12-05）**：文中的 `integration/ruleexec`、`rulepack`、`product_support.go` 与 v2 评估回执等规则执行链已在提交 `bce2394` 中删除；相关章节只作历史记录。DSH 当前同步门禁只执行 always-on 自保护联锁，其余发现/SSE/Skill 调用部分仍有效。开头“未做 E3”仅描述正文 E0/E1/E2 段落撰写时的状态；§4/§5 记录的三平台 E3 为后续补充结果。

日期：2026-11-03
基线：`36e45c7`（phase-1-detailed-plans）+ 本次工作区改动
方案：[`docs/superpowers/plans/2026-11-02-deepseek-capability-completion-plan.md`](../plans/2026-11-02-deepseek-capability-completion-plan.md)

## 0. 一句话命题

在固定 Harness 版本与显式 opt-in 条件下，本次把 DSH 的规则入口、重投幂等、静态/运行时资产、Skill 调用事实、正文权限、会话刷新与 SSE 续传、安装脚本逐产品结果补齐到可构建、可测、可压测的状态；所有结论只按实际取得的 E0/E1/E2 证据声明，未做 E3。

## 1. 环境

| 项 | 值 |
|---|---|
| OS | Windows 11 Pro 10.0.22621 |
| Go | 1.26.10 windows/amd64 |
| C 工具链 | MSYS2 UCRT64 GCC 16.2.0（本轮安装，`C:/msys64/ucrt64/bin/gcc.exe`） |
| CGO | 1（Backend 构建/测试）；Agent 跨平台构建用 0 |
| Node | 24.15.0 |
| PostgreSQL | 16.2，本地测试库 `axivow_test` / `axivow_test_http` |
| 构建注意 | 用户名含非 ASCII 时 MSYS2 汇编器无法写入默认 `%TEMP%`；构建/测试需把 `TMP`/`TEMP` 指到 ASCII 目录（本轮用 `F:/tmp/gotmp`）。这是本机环境事实，不是产品要求。 |

S00 的镜像修复：`deployments/docker/Dockerfile.backend` 改为 `CGO_ENABLED=1` 构建 + `distroless/base-debian12` 运行层。**本机没有 Docker，未实际构建镜像**；改动只保证构建语义正确，不声称镜像已验证。

## 2. 已实施

### S02 正文权限投影（Backend）

- `backend/internal/runtime/sensitive.go`：`output`、`tool_result` 纳入与 `prompt/tool_input/tool_response` 相同的正文移除集合；`normalized_fields` 无法解析时返回空投影 `{}`，不再透传原值。
- REST、Trace、SSE 继续共用 `ProjectEvents`。
- 证据：`TestProjectEventsDSHContentAliases`、更新后的 unparseable 用例。

### S03 安装入口与逐产品结果

- `backend/internal/transport/http/install_script_sh.go` / `install_script_ps1.go`：
  - 删除“`.claude/settings.json` 必须存在才算成功”的全局判定；改为逐产品状态（Claude Hook / DSH bundle），设备注册与服务启动独立成功。
  - shell：第二个位置参数是受控用户 YAML；已有用户配置不覆盖；交互终端才询问是否接入 DSH（默认否）；非交互且没有受控配置时保持 disabled 并打印步骤。
  - PowerShell：同样保留既有配置，仅对当前用户交互询问；其他用户只写基础配置。
  - DSH profile 优先 `desktop`，否则第一个已初始化 profile。
- `agent/internal/adapter/deepseekharness/install.go`：配置 profile 不存在时报错并列出已初始化 profile，**不静默切换**。
- 证据：模板测试通过；bash/PowerShell 模板只在字符串层验证，未在 VM 执行（E3 未做）。

### S04 共同规则入口与重投幂等（Agent）

- `agent/internal/integration/ruleexec/canonical.go`：新增 DSH 只读映射：
  - `tools/pre-execute → PreToolUse`
  - `tool/result → PostToolUse`，补 `tool_response`
  - `user/message → UserPromptSubmit`（仅真实用户输入）
  - `session/created → ModsAgentSpawn`（仅 `origin=subagent` 且有 parentSession）
  - 支持 `bash/read/write/edit/str_replace_editor/web_fetch`；未知工具写覆盖缺口
- `agent/internal/adapter/deepseekharness/hook.go`：改用 `ruleexec.Evaluate`，规则看到同次 DLP 输出字段；`RulesUnverified=true`，策略与内置规则只产出 would_block/would_redact。
- `evaluation_receipts.go`：v2 信封按 `(event_id, 输入摘要)` 持久回执；同一信封并发重投只评估一次；摘要冲突、回执损坏、锁失败均写覆盖缺口；24h / 4096 条上限。
- `rulepack/filelock.go` + `evaluate.go`：会话状态读改写加跨进程锁，超时记缺口。
- 证据：`TestDSHDownloadExecIsWouldBlockOnly`、`TestDSHPlainCommandDoesNotHit`、`TestDSHReceiptDeduplicatesConcurrentRetries`、`TestDSHReceiptRejectsDigestMismatch`、`TestDSHReceiptCorruptionIsReported`、`TestUsageAccumulatesOncePerMessage` 等。

### S05 Backend 产品能力矩阵

- `backend/internal/dlp/product_support.go` 纳入 `deepseek-harness`（11 个产品），登记 5 个 canonical 控制点；不进入 block 验证等级，所有规则最多 `unknown`。
- `api/openapi/axivow.yaml` 产品枚举与 `SkillRuntimeInvocation` 字段同步。
- 共享契约 `api/events/deepseek-harness-capabilities.json`；Agent 与 Backend 各有一条测试读取同一文件（`TestDSHCapabilityContractParity` / `TestDSHCapabilityParity`）。

### S06 静态资产发现

新增 `agent/internal/discovery/deepseekharness/{skills,mcp,instructions,models,configrows}.go`：

- Skill：用户/项目根、目录包 `SKILL.md`、flat `.md`、custom/bundled（仅静态配置出现时）；frontmatter name/description + 整文件哈希；同名多来源保留；`loaded=false`。
- MCP：`@deepseek-ai/dsh-mcp-client` 行的 transport/command/url 与 env/header **键名**；不执行、不连接、不读取值；`!!js` 行标 dynamic。
- 指令：用户全局 `AGENTS.md` 与工作目录及上级的 AGENTS/CLAUDE + local 变体；`candidate=true, loaded=false`。
- 模型端点：LLM/default-model 行的非秘密字段；不读凭据。
- profile 资产改为 `surface_coverage` 逐项结论；局部失败不删除其他根资产。

### S07 运行时目录观察

- 新插件模块 `agent/plugins/deepseek-harness/inventory.js`：读取注入的 `ctx.tools.view()` 与可选 `ctx.get("skills")`；只发名称、来源、可见性、定义哈希、字节数与覆盖；分片上限 16×160 条；不发送描述/schema/正文。
- `bridge.json` 新增 `inventoryEnabled`；`embed.go`、`package.json`、`files`、`BundleResolved` 同步要求 `inventory.js`。
- `inventory_observation.go`：`AxivowInventoryObservation` 在 handler 独立分支处理，不进 `Decide`、不建 Session；分片到齐才发布，半份/旧代/重复冲突均拒绝；写 spool 同目录 per-user cache。
- 发现流程合并运行时观察：静态 Skill 同路径补 `runtime_visible`；工具来源未知保持 `mcp_source=unassigned`。
- 与方案 S07 的偏差：DSH 不复用 Claude 的 `mcp-tools.json` 基线，而是使用自己的 per-user cache（文件按 instance 命名），因此不需要给旧基线加 product 参数，也不会出现两产品串数据；Claude 既有行为不变。
- 证据：Node `inventory.test.mjs`（5 项）、Go `TestInventoryObservation*`（7 项）、发现合并用例。

### S08 Skill 调用与告警关联

- `tool/call`（`skill` 工具）产生 `skill_invocation.outcome=attempted`；结构化结果升级为 `loaded/failed`；`user/message source.kind=skill-invocation` 记 loaded；`skill-catalog` 不产生调用。
- occurrence id = hash(session+run+call/消息)，跨 run 不复用。
- `backend/internal/storage/postgres/skill_linkage.go`：正向列表与告警反向关联共用 `skillInvocationFacts` CTE；按 occurrence 去重并优先 loaded；`invocation_count` 只计 loaded，另返回 `failed_count` / `attempted_count`。
- 前端 `runtime-invocations.tsx` 显示“已加载 / 失败 / 尝试”标签。
- 证据：`TestDSHSkillInvocationEvidence`（storage）、`TestDSHSkillInvocationIsScopedToRun`、`TestDSHSkillOutcomeUpgradesAttempt`。

### S09 告警执行证据

`frontend/src/pages/runtime/alerts/execution-evidence.ts`：

- 结果文本兼容 `tool_result`（含 content text 块）。
- 失败/中断只按 `tool_status`、显式中断标记或工具结束事件名解释，不再用字符串包含。
- 匹配加入 run 身份：同 call id 跨 run 不串；run 缺失且候选跨 run → `ambiguous_result`。
- 新增 `reported_interrupted`；受限内容不再误报为空结果。
- 证据：新增 6 个 DSH 用例（18 项全过）。

### S10 会话详情刷新

- `SessionObservability.tsx` 改用 `useSessionRefresh`；端点元信息独立键，SSE 只触发会话 Trace 重读；订阅 active/resumed；`end` 关闭并完整重查；`cursor_expired` 重查并重新订阅；刷新失败保留上一画面并显示警告。
- `use-session-refresh.ts` 增加 `refreshWith(trigger)`，`refresh()` 保持可作 onClick。
- 证据：`SessionObservability.test.tsx`（4 项）。

### S11 SSE 稳定全序与续传

- `backend/internal/runtime/sessioncursor.go`：base64url 游标 `{v,s,t,q,i}`，绑定 Session，校验 UUID 形状。
- `StoredEvent.StorageID`（`json:"-"`）来自 `runtime_events.id`；排序 `(observed_at, sequence, id)`；旧游标保持两列语义。
- `SessionEventsAfterCursor` / `SessionCursorAnchorExists`；锚点被清理时发 `cursor_expired` 并关流。
- HTTP：优先级 `Last-Event-ID`（新游标或旧数字）> `?cursor` > `after/seq`；畸形/跨会话 400。
- 迁移 `00029_runtime_events_cursor_idx.sql`。
- 前端 `openSessionStream` 增加 `cursor_expired` 回调。
- 证据：`sessioncursor_test.go`、`session_cursor_test.go`、`runtime_stream_test.go`（含 400/旧数字续传/新游标可解析）、`runtime.test.ts`。

### S12 模型、用量与子会话事实

- usage：优先权威 total；否则 input+output+cacheRead+cacheWrite 推导并标 derived；reasoning 不重复计入；缺失不是零；按原生消息 ID 去重累计。
- 模型：`agent/pre-step.modelSelection` 记录 model/provider 与 `model_selection_source=pre-step`，只观察。
- 子会话：仅 `origin=subagent` 且有 parentSession 记录委派边；普通 fork 不记录。
- 证据：`TestDSHUsageDerivation`、`TestDSHModelSelectionFact`、`TestDSHDelegationFact`、`TestUsageAccumulatesOncePerMessage`、`TestDelegationRequiresExplicitSubagentOrigin`、`TestCanonicalDeepSeekHarnessSubagentSession`。

### S14 边界能力（有证据的不支持）

- 新增 `trust_control_points` 显式开关：默认 false，策略/内置规则只产出 would_block；部署在目标 Harness 版本完成实机验证后设为 true，才允许真实拒绝。CI 已在 Linux 与 macOS 上用一条平台策略 deny 规则验证真实工具阻断。
- `hook:redact` 仍是 `unsupported`：策略 redact 命中时只输出 `allow + would_action=redact`，决策与 spool 中都不出现改写值；参数在策略前已冻结。
- 单 Session 取消已实现本地协议：CLI `control` → helper 受认证队列（64 条、60 秒过期、command_id 幂等）→ bundle 轮询 → 按 Session+run 精确 `agent.cancel()` → 等待 `whenIdle` 5 秒 → `AxivowControlResult`。能力状态为 `pending_review`（未实机验证）；旧 run 不命中新 run，共享 Host 不终止，后台 job 与外部 subagent 不在保证范围。
- 沙箱：需要独立 Linux runner、Docker Engine + runsc 与固定 harness 镜像；本机无 Docker，未实现也未声明。
- 依据方案 S14 的允许结论，本轮交付“已实现的本地取消协议 + 有证据的不支持（改写/沙箱）”，不声称扩展能力已在真实 Harness 验证。

### S13 链路与压测

`test/integration/deepseekharness_bridge_test.go` 启动**真实 Agent helper 进程**，用与插件相同的 bridge/v2 信封验证：

1. 门禁返回 `allow + would_action=deny` 且保留 event_id；
2. 8 路并发 × 25 事件全部 accepted，spool 行数与唯一身份数均为 200；
3. inventory 观察经 helper 落到 per-user cache；
4. 64 路并发同步门禁全部返回 would_block，spool 恰好 128 行（每事件 observation + decision）。

另：修复了一条既有回归——`IngestEvents` 从未调用 `recordAlert`，导致决策事件不生成告警（`TestRuntimeAlertsHTTPListAndTriage` 失败）。本轮在两条路径补上并按原事务写入。另修复 `ListSessions` 的 active 过滤不含 `resumed`。

### Linux 运行时验证方式

QEMU 11.1（便携解压，未安装系统服务）+ Alpine `vmlinuz-virt` 6.18.58 + 自建 initramfs：内核启动后由 PID 1 依次运行交叉编译的 Go 测试二进制，全部结束即断电。没有安装发行版、没有写入系统、没有安装任何 AI Agent。覆盖 8 个包、579 项用例，0 失败；这是 Linux 用户态运行证据（含 loopback helper），不是真实 Harness 的 E3。

### macOS 构建方式（仅构建证据）

Go 的 darwin CGO 运行时强制引用 CoreFoundation/Security 与 libresolv。非 macOS 主机没有 SDK，因此本轮用空的 TBD 存根 + `-undefined,dynamic_lookup` 让链接器接受这些系统符号，产出 Mach-O。真实 macOS 上符号由系统框架提供；但**没有在 macOS 加载或运行**，不能据此声明 macOS 可用。正式验证应使用新增 CI 的 macOS runner 原生构建与测试。

### 真实 Harness E3（GitHub 托管 runner，run 41853624832）

`dsh-real-*` job 在隔离的 `DSH_HOME` 中安装 npm 发布的 `@deepseek-ai/dsh@0.2.2-alpha.2`，用 `dsh plugin` 初始化 headless profile，执行 `axivow-agent install`、配置合成检查、真实 headless 会话（本地 Messages mock 模型触发 `write` 工具）、`fail_closed` 预步拒绝、自保护工具门禁拒绝与卸载。

Ubuntu、Windows 与 macOS 全部步骤 success；三平台均验证了策略 deny（`trust_control_points=true`）。

Linux（ubuntu-latest）全部步骤 success：

1. Harness 安装与版本探测；
2. Axivow bundle 注册，state 与 bundle 文件完整；
3. `dsh --dump-config` 合成结果包含 `axivow-security`；
4. 真实会话产生 `tool/call`→`tool/result`，工具写入 `dsh-marker.txt`；
5. `fail_closed=true` 且 helper/CLI 均不可用时，`agent/pre-step` 拒绝，模型调用次数不变；
6. 自保护命中时 `tools/pre-execute` 实际拒绝，bundle `package.json` 哈希不变，spool 出现 `rule_id=self-protection`；
7. `trust_control_points=true` 时，平台策略 deny 在 `tools/pre-execute` 实际阻断工具，spool 出现 `rule_id=ci-policy-deny`；
8. 卸载后状态文件与自有 bundle 清理。

三平台均已完成真实 Harness 的安装、会话、三种拒绝路径（fail_closed / 自保护 / 策略）与卸载验收。

### GitHub Actions 实测（run 41845949396，2026-11-04）

| Job | 结果 | 内容 |
|---|---|---|
| `ubuntu-latest` | success | Agent/Backend CGO 构建、DSH 单测/E2、插件 Node、前端 |
| `macos-latest` | success | 同一组步骤在真实 macOS runner 上通过：DSH 5 个 Go 包、30 项 Node、前端 4 个文件；Backend 用 clang/CGO 构建通过 |
| `backend-tests-linux` | success | Linux + PostgreSQL 服务跑 dlp/runtime/http/storage |
| `windows-latest` | success（run 41848060565，提交 9871314） | MSYS2 UCRT64 路径修复后：Agent 构建、DSH 单测/E2、Backend CGO 构建、插件 Node、前端类型检查与全量测试全部通过 |
| `dsh-real-ubuntu-latest` | success（run 41876540863） | **Linux E3 全链路通过**：真实 Harness 0.2.2-alpha.2 安装、bundle 注册、配置合成、真实 headless 会话、fail_closed 在 `agent/pre-step` 拒绝、自保护在 `tools/pre-execute` 拒绝、`trust_control_points` 下的策略 deny、卸载清理 |
| `dsh-real-windows-latest` | success（run 41884317340） | **Windows E3 全链路通过**：安装、bundle 注册、配置合成、真实会话、fail_closed 预步拒绝、自保护工具门禁、`trust_control_points` 下的策略 deny、卸载 |
| `macOS DSH E2E`（macos-15-intel，run 41876540806） | success | **macOS E3 全链路通过**：DSH 单测/E2、真实 Harness 安装、bundle 注册、配置合成、真实会话、fail_closed 预步拒绝、自保护工具门禁、策略 deny、卸载 |

后续 run 41847101996 用于验证上述两处修复与真实 Harness mock 会话；本报告在它完成前不把它计为通过。

### CI 三平台工作流

新增 `.github/workflows/cross-platform.yml`：Linux/macOS/Windows 矩阵执行 Agent 构建、DSH 单测/E2、Backend CGO 构建、插件 Node 测试与前端类型检查；另有 Linux + PostgreSQL 服务跑 Backend 全量单测。**本轮没有运行该工作流**（未推送），它是可复现的三平台验证入口，不是已通过证据。

## 3. 测试结果（本轮实际执行）

| 范围 | 命令 | 结果 |
|---|---|---|
| DSH adapter | `go test ./agent/internal/adapter/deepseekharness -count=1` | 85 pass |
| DSH discovery | `go test ./agent/internal/discovery/deepseekharness -count=1` | 11 pass |
| ruleexec | `go test ./agent/internal/integration/ruleexec -count=1` | 24 pass |
| rulepack 新增用例 | `go test ./agent/internal/runtime/rulepack -run 'TestUsage\|TestDelegationRequires'` | 7 pass |
| DSH 集成（adapter 层） | `go test ./agent/internal/integration -run TestDeepSeekHarness` | 9 pass |
| E2 全链路 | `go test ./test/integration -run TestDSH -count=1` | 5 pass |
| helper 控制队列 | `go test ./agent/internal/helper -run TestControl` | 3 pass |
| 插件控制语义 | `node --test …/control.test.mjs` | 6 pass |
| 插件 Node | `node --test agent/plugins/deepseek-harness/test/*.test.mjs` | 36 pass |
| Backend dlp | `go test ./backend/internal/dlp` | 48 pass |
| Backend runtime | `go test ./backend/internal/runtime` | 58 pass |
| Backend HTTP | `go test ./backend/internal/transport/http` | 77 pass |
| Backend storage | `go test ./backend/internal/storage/postgres` | 45 pass |
| Frontend 全量 | `npx vitest run` | 22 files / 226 pass |
| 前端类型 | `npx tsc --noEmit` | pass |
| 前端构建 | `npm run build` | pass |
| antd lint | `npx antd lint ./src` | 仅既有告警（install-drawer/login），无新增 |

### 3.1 压测

`TestDSHBridgeConcurrentBatches`：8 并发 × 25 条 = 200 条 bridge/v2 事件经真实 helper 落 spool。

- 实际耗时：**683 ms**（另有 626 ms 一次运行；含进程内 HTTP、策略加载、spool 追加）。
- 断言：全部 accepted；spool 行数 200；唯一 event_id 200。

`TestDSHBridgeConcurrentGates`：64 路并发同步门禁 **718 ms**，全部 would_block，spool 128 行，无丢失/覆盖。

回执并发：`TestDSHReceiptDeduplicatesConcurrentRetries` 8 goroutine 同信封，业务观察身份 1 个、决策身份 1 个，无死锁。回执锁按事件身份分片，不同事件互不阻塞。

### 3.2 已知失败（与本轮改动无关）

- `agent/internal/adapter/{claudecode,cline,codex,cursor,hermes,kilocode,qoder,workbuddy}`、`agent/internal/config`、多个 discovery 包、`agent/internal/integration`（Kilo/Cline 用例）在 Windows 上失败，原因是测试写死了 POSIX 路径/权限假设（`/opt/...`、`/Users/...`、`/tmp`、symlink 权限）。
- `agent/internal/runtime/rulepack` 全量用例中 path 规则同样使用 POSIX 绝对路径；本轮新增用例通过。
- `backend/internal/modelprovider` 在 Windows 上因 `chmod`/symlink 权限语义失败。
- 这些包不在本轮修改范围；未为了通过而删除或放宽用例。是否修复应作为独立的跨平台测试整治任务。
- 已修复一处与本轮告警页相邻的跨平台测试缺陷：`alerts/index.test.tsx` 把截图写到写死的 `/Users/kye/...`，Windows 上必然失败；改为项目相对路径后前端全量 226 项在 Windows 通过。

## 4. 跨平台矩阵

| 目标 | 结果 |
|---|---|
| Agent `linux/amd64` | 构建通过（25.1 MB） |
| Agent `linux/arm64` | 构建通过（23.4 MB） |
| Agent `darwin/amd64` | 构建通过（25.8 MB） |
| Agent `darwin/arm64` | 构建通过（24.2 MB） |
| Agent `windows/amd64` | 构建通过（25.7 MB） |
| Agent `windows/arm64` | 构建通过（23.6 MB） |
| Backend Windows（CGO=1） | 全包构建与**运行时测试**通过 |
| Backend Linux amd64（CGO=1，zig cc） | 交叉构建通过（ELF，含 tree-sitter） |
| Backend Linux arm64（CGO=1，zig cc） | 交叉构建通过（ELF） |
| Linux 运行时（QEMU + Alpine virt 6.18.58） | 8 个包、**579 项 PASS / 0 FAIL**：DSH adapter、discovery、ruleexec、rulepack 全量、DSH 集成、helper（含本地控制队列）、backend dlp、backend runtime |
| Linux Backend 二进制加载 | 静态 musl 产物在 VM 内执行，走到配置错误退出（exit 2），无动态库/加载器错误 |
| Backend macOS amd64/arm64 | 用 TBD 存根 + `-undefined dynamic_lookup` 交叉链接出 Mach-O（26.9/25.5 MB）；**未运行**，需 macOS 主机验证 |
| macOS 测试二进制（arm64，CGO=0） | DSH adapter/discovery/ruleexec/helper 四包 `go test -c` 通过（Mach-O）；**未运行** |
| 真实 DSH Linux（E3） | **通过**：安装、bundle 注册、配置合成、真实会话、fail_closed 预步拒绝、自保护工具门禁、卸载 |
| 真实 DSH Windows（E3） | **通过**：同上全部步骤，含策略 deny（GitHub windows-latest） |
| 真实 DSH macOS（E3） | **通过**：macos-15-intel runner 上安装、bundle 注册、配置合成、真实会话、fail_closed 预步拒绝、自保护工具门禁、策略 deny、卸载 |

## 5. 未完成与限度

1. **E3 状态**：Linux、Windows、macOS 均已在 GitHub 托管 runner（专用一次性 VM）完成真实 Harness 安装、bundle 注册、真实会话、fail_closed 预步拒绝、自保护工具门禁拒绝与卸载。规则级 `RulesUnverified` 仍保持：控制点能实际拒绝已被验证，但每条内置规则在真实 Harness 上的语义尚未逐条验收，因此策略/内置规则继续只产出 would_block。
2. **S14 边界**：参数原地改写仍未实现（参数冻结，只记 would_redact）；单 Session 取消已实现本地协议并标记 `pending_review`，未在真实 Harness 验证；DSH Skill 沙箱未实现（需要独立 Linux runner + runsc）。
3. **完整 MCP 来源**：未修改上游 `mcp-client`；工具来源未知保持 `unassigned`，不创建已确认 server/tool 关系。
4. **Backend 平台证据**：Windows 本机全量测试通过；Linux 在 QEMU 内运行 DSH/后端核心包（579 项）并验证后端二进制加载；macOS 仅产出交叉链接的 Mach-O（TBD 存根 + dynamic lookup），未运行，需 macOS 主机或 CI runner。
5. **运行时指令加载**：只发现静态候选（candidate/loaded=false）；Harness 没有向插件暴露“本轮实际注入了哪些指令”的来源事件，因此不声称已加载。
6. **会话状态锁粒度**：`rulepack-session.json` 是单文件，跨进程锁只能做到全局串行；不同会话的读写没有分片。正确性优先，代价是高并发下的吞吐上限。
7. **规则内置语义**：canonical 只覆盖有源码证据的工具；`pwsh`、`apply_patch`、持久 shell、`run_code` 等记录覆盖缺口，不复用 Bash 规则。
8. **既有 Windows 测试失败**：见 §3.2，未修复。

## 6. 下一步最小动作

1. 在专用 VM（先 Windows Desktop，再 Linux/macOS CLI）执行 S13 的 E3 矩阵：安装、首事件、门禁、卸载。
2. 通过后只对已验证控制点把 `RulesUnverified` 改为 false，并更新能力等级与文档；在此之前不得声称阻断已生效。
3. 用 CI（Linux + macOS）构建 Backend 并跑 `go test ./backend/...`，补上本轮缺失的平台证据。
