# Axivow Agent Hook 同步决策路径修复 Implementation Plan（W2）

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 让端点 Agent 的同步 Hook 决策路径做到：预算严格小于产品客户端超时、失败语义由配置与 policy 唯一决定、每个阻断/降级都有审计、超大输入显式声明未检查、冷启动开销移出同步路径。

**Architecture:** 以「客户端 Hook 超时」为唯一预算根，在 `agent/internal/helper` 新增预算推导（`budget.go`）、失败语义矩阵（`failure.go`）、统一审计（`audit.go`），CLI Hook 子命令只负责按产品读取预算、转发截止时间、按矩阵输出产品原生决策；helper 内部授权/研判预算全部由请求预算派生，不再有独立常量。策略读取改为带 mtime/size/version 指纹的进程内缓存；冷启动会话 PID 解析从 Hook 同步路径移到 helper 后台。DLP 分类只定义长度上限与 coverage 接口，具体优化归 W3。

**Tech Stack:** Go 1.26（根 `go.mod` 声明 `go 1.26.0` + `toolchain go1.26.10`）、标准库 `net/http`/`os`/`time`、`go.yaml.in/yaml/v3`（仅配置解析）、现有 `judgebridge` loopback IPC、`go test -race`。

**Spec:** 本计划的「背景：已实测问题」「目标不变量」「设计决策」章节（源自 2026-11-13 W2 任务简报）+ `docs/architecture/phase-1-implementation-details.md`。本计划只写方案，不改源码。

## Global Constraints

- 语言与沟通：面向用户文档、计划、提交说明用中文；协议字段、代码标识符、产品专有名词保留原文。
- Go 1.26.10 工具链；优先标准库；本计划不新增任何第三方依赖。
- 配置只来自 YAML 文件；禁止 `os.Getenv`/`os.LookupEnv`、环境变量覆盖、dotenv、`${VAR}` 插值；业务配置不得通过 CLI flags 提供。
- 所有新配置字段必须同时更新 Go 类型、`configs/agent.yaml`、严格字段/范围校验、安装/升级行为和 `agent/CLAUDE.md`；`config.go` 的实际修改统一由配置整合任务执行，本计划只给出精确字段与校验规则。
- 禁止使用 git worktree / EnterWorktree / ExitWorktree；所有工作在当前工作目录完成。
- 不修改与任务无关的代码；每个任务只触碰「文件结构」中分配给它的文件。
- 阻断、观察、降级必须可区分：观察不得标成阻断；阻断必须有 `AxivowPolicyDecision` 记录；「未检查」必须写 `AxivowCoverageGap`，不得伪装成 allow。
- 涉及在端点安装/运行 AI Agent 的端到端验证必须在专用 VM（`10.211.55.9`）执行；单元测试与构建可在开发机执行。

## 非目标（明确边界）

- 不优化 DLP 内部算法与成本（W3）。
- 不修改 `install`/`uninstall`/`purge` 子命令与安装脚本（W5）。
- 不修改 `helper/server.go` 的 judgment-risk 存储上限、`loadJudgmentRisk`/`saveJudgmentRisk`（W6）。
- 不修改 Backend 与 `api/` 协议源文件；如需后端消费新字段，作为契约要求转交。
- 不改 `agent/internal/config/config.go` 的字段实现（配置整合任务执行；本计划给出规格）。

---

## 背景：已实测问题与证据（只读核实）

| # | 问题 | 证据位置 |
| --- | --- | --- |
| 1 | 预算倒挂：CLI 200ms 等待，helper 授权 500ms；300ms 健康后端被 hook 误拒 | `agent/cmd/axivow-agent/main.go:44` `hookDecisionTimeout = 200ms`；`agent/internal/helper/tool_authorize.go:21` `toolAuthorizeTimeout = 500ms` |
| 2 | helper 离线无条件 fail-closed，不读 policy 模式 / `fail_closed` / offline | `agent/internal/helper/fallback.go:18-38`；`agent/cmd/axivow-agent/main.go:241-248` |
| 3 | deny 无审计；judge 失败 `failure_mode=open` 静默返回 nil | `agent/internal/helper/tool_authorize.go:174-179`；`agent/internal/helper/fallback.go`；`agent/internal/helper/server.go:382-386` |
| 4 | stdin > 1 MiB 写 `{}`（无意见=放行）；Kilo 240KB 自行截断绕过大内容检查 | `agent/cmd/axivow-agent/main.go:190-199`；`agent/mods/kilocode/plugin.js:37,160-161` |
| 5 | 冷启动首个事件在同步预算内枚举进程表（70ms vs 热 13ms） | `agent/internal/runtime/sessionmap.go:122-187`；`agent/cmd/axivow-agent/main.go:379-388` |
| 6 | 超时契约不一致：policy 可把 CLI 等待抬到 60s；Kilo 1.5s 超时后再 spawn CLI，同一请求处理两次 | `agent/cmd/axivow-agent/main.go:304-332`；`agent/mods/kilocode/plugin.js:412-413,317` |
| 7 | 每次 Hook 固定开销：进程启动 8.6ms、重读 YAML、重读策略缓存、DetectorSet key 序列化 | `main.go:142`；`server.go:160,945`；`runtime/detectors.go:497-505` |
| 8 | Linux helper 由 systemd `Restart=on-failure` + `RestartSec=3` 托管，重启窗口内所有非只读工具被拒 | `backend/internal/transport/http/install_script_sh.go:355-372` |

## 目标不变量

1. Claude Code `PreToolUse` 小 payload 端到端（含进程启动）≤ 150ms；任产品内部等待严格小于客户端 Hook 超时，禁止「探针预算 < 客户端 budget」导致误拒。
2. 失败语义唯一来源：policy `mode`/`failure_mode` + 产品 `integrations.<product>.fail_closed` + `backend.offline`。observe 模式绝不改写行为；`fail_closed` 只在显式配置且已验证同步控制点生效。
3. 每个阻断写 `AxivowPolicyDecision`（action/execution_status/reason/trigger）；每个「未检查/降级」写 `AxivowCoverageGap`；两者去重且有风暴上限。
4. 超大/截断输入必须显式记录「未检查」；客户端看到的决策只能是：产品原生 deny（fail_closed）或显式无意见 + 缺口，不得静默当作已检查。
5. 冷启动进程表解析不占同步决策预算；策略缓存按版本/指纹复用，不每个请求解析。

---

## 设计决策

### (a) 统一预算模型

**备选：**

1. 只把 `toolAuthorizeTimeout` 调到 150ms、CLI 调到 400ms —— 治标，产品间仍不一致（Kilo 1.5s、Codex 10s），且 150ms 授权预算对慢后端仍误拒。
2. 每个产品在 adapter 内各自硬编码 —— 分散、无法随安装超时联动，违反「配置唯一来源」。
3. **按客户端 Hook 超时单向派生三层预算（推荐）**：
   - `ClientMS`：产品客户端实际 Hook 超时。来源：`integrations.<product>.hook_timeout_seconds*1000` / `hook_timeout_ms`；Claude Code/Cline 未写入超时 → 固定目标预算 `2000ms`（客户端允许更长，2000ms 是探针自设上限）。
   - `WaitMS = min(ClientMS - reserve, 15000)`，`reserve = clamp(ClientMS/10, 20, 200)`，保证 `WaitMS < ClientMS`。
   - `AuthMS = clamp(WaitMS*2/5, 50, 500)`（helper 单次 ToolGrant 授权）。
   - `JudgeMS = WaitMS - AuthMS - storeReserve(50)`，不足 50ms 时置 0 并记缺口 `judge_budget_insufficient`。
   - 观察事件：`ObserveMS = min(200, WaitMS)`。

**推荐理由：** 只有一个预算根，任何产品都不可能「探针等得比客户端久」；300ms 授权后端在 Kilo 默认 1500ms 下得到 `AuthMS=500`，必然成功。CLI 不再因 policy `sync.timeout_ms` 抬升等待（删除 `judgmentSyncTimeout` 对 CLI deadline 的覆盖），policy 的超时只在 helper 内部按剩余预算截断。

**新增配置（由配置整合任务实现，字段名/默认/范围固定）：**

```yaml
runtime:
  hook:
    decision_budget_ms: 0     # 0 = 按产品推导；否则 300..60000
    observe_budget_ms: 200    # 50..5000；显式值时须 < 推导出的 WaitMS
    authorize_max_ms: 500     # 50..5000；AuthMS 的上限
    response_reserve_ms: 100  # 20..2000；CLI 侧预留（进程启动/传输/序列化）
    defer_pid_resolution: true # 冷启动解析移出同步路径
```

校验规则（精确）：

- `decision_budget_ms` 仅允许 `0` 或 `300..60000`；非 0 时覆盖产品推导的 `ClientMS`。
- `observe_budget_ms` 范围 `50..5000`；`decision_budget_ms>0` 时必须 `< decision_budget_ms`。
- `authorize_max_ms` 范围 `50..5000`；`decision_budget_ms>0` 时必须 `< decision_budget_ms - response_reserve_ms`。
- `response_reserve_ms` 范围 `20..2000`。
- 跨字段：若 `defer_pid_resolution=false`，不改变预算，仅保留旧行为（用于回滚）。

**向后兼容：** 缺省全部为 0/默认值；已有安装无需改配置即可获得新预算（Claude Code 2000ms、Codex 10000ms、Cursor 10000ms、Qoder/Qoder-CN 10000ms、WorkBuddy 10000ms、Hermes 10000ms、OpenClaw 5000ms、DSH 5000ms、Kilo `hook_timeout_ms`、Cline 10000ms）。

### (b) 失败语义分层

**备选：**

1. 保持无条件 fail-closed —— 违反「observe 绝不改写行为」，helper 重启 3s 即全拒。
2. 全部 fail-open —— 放弃 tool authorization 的安全价值。
3. **按 (trigger × mode × fail_closed × offline × syncEvent) 查表（推荐）**：

| Trigger | observe / 策略缺失 | block + fail_closed=true + 已验证同步点 | block + fail_closed=false | `backend.offline=true` |
| --- | --- | --- | --- | --- |
| `helper_unavailable` / `helper_restart` | allow + gap | deny + decision | allow + gap `*_fail_open` | allow + gap `offline_no_control_plane` |
| `tool_authorization_timeout` / `authorization_unavailable` | allow + gap | deny + decision（只读白名单工具除外） | allow + gap | allow + gap |
| `judge_timeout` / `judge_bridge_unavailable` | allow + gap（shadow 只记录） | 由 policy `sync.failure_mode` 决定：closed → deny + decision；open → allow + gap `judge_failure_fail_open` | 同左（policy 优先） | allow + gap |
| `hook_input_unchecked`（>1MiB / 上游截断） | allow 原生产品无意见 + gap | deny + decision（事件名未知时无法构造原生 deny → gap 并保持无意见） | allow + gap | allow + gap |
| `config_unreadable` | allow + gap `config_unreadable`（fail_closed 无法确认） | 同左（配置不可读 ⇒ fail_closed 视为 false） | 同左 | 同左 |
| `helper_rejected`（HTTP 非 200） | 按现有语义：stderr + exit 1，不伪造决策 | 同左 | 同左 | 同左 |

**推荐理由：** 把「谁有资格拒绝」限制为「显式 fail_closed + 已验证同步控制点」，其余场景只做诚实降级记录；离线模式显式声明「无控制面」而不是假装检查过。`fail_closed` 新增到尚未提供的产品（`claude_code`、`codex`、`kilocode`、`openclaw`、`qoder`、`qoder_cn`、`workbuddy`、`cline`），默认 `false`；`hermes`、`cursor`、`deepseek_harness` 已有同名字段，沿用。

**配置字段（追加）：** `integrations.<product>.fail_closed`（bool，默认 false）。语义固定为「仅在该产品的已验证同步控制点生效」。

### (c) deny 与 gap 的统一记录

**备选：**

1. 每条 deny 只写 stderr —— 控制台不可见，已证明不可接受。
2. 每个请求都写一条 decision —— allow 风暴，事件量爆炸。
3. **只对「Axivow 产生处置」的事件写 decision；未检查/降级写 gap；两层去重（推荐）**：
   - `AxivowPolicyDecision`：实际写出 deny（`action=denied`）、observe 下本会阻断（`action=would_block`, `execution_status=not_applied`）。
   - `AxivowCoverageGap`：未检查、超时、降级、输入截断。`reason` 使用固定枚举（见 failure 表）。
   - decision 去重键 `target_event_id|action|reason`，TTL 5 分钟，上限 8192 条（覆盖 Kilo 双路径重复处理）。
   - gap 去重键 `product|session|event|reason`，窗口 10 秒，上限 4096 条；窗口内抑制数量在窗口结束后第一条记录中写 `suppressed_count`。
   - 只读白名单工具在授权不可用时放行：写 gap，不写 decision（没有处置动作）。

**推荐理由：** 与 Backend 现有 `runtime.go` 摄取字段（`action`/`execution_status`/`reason`/`target_event_id`/`alert_id`）完全兼容，只新增可忽略字段 `failure_trigger`、`data_classes_coverage`、`suppressed_count`；「观察」与「阻断」用 `action` 区分，绝不混用。

### (d) 大输入

**备选：**

1. 保持 `{}` —— 静默放行，不可接受。
2. 一律 deny —— 违反 observe 语义，且大工具参数（如长 diff）会误伤。
3. **显式未检查 + 按 fail_closed 决定是否原生 deny（推荐）**：
   - stdin > `maxHookInput`（1 MiB）：先 drain，再写 gap `hook_input_unchecked`（detail 只含字节数与原因，绝不含原文）；`fail_closed && syncEvent && !observe` 时输出产品原生 deny（`PreToolUse` 等事件名已知时），否则输出 `{}`（WorkBuddy 合法 JSON）并以 exit 1 结束（Claude Code/Codex 视为非阻断错误）。
   - 上游截断（Kilo `truncated=true` + `payloadChars`）：`Envelope` 新增 `Truncated`/`PayloadChars`；helper 记录 `tool_data_classification_truncated` 与 `input_truncated` 缺口，`resource_json.data_classes_coverage="truncated"`，绝不声称已检查全部内容。
   - 事件名未知时无法构造产品原生 deny：保持 `{}` + gap，`fail_closed` 不生效（不猜测事件）。

### (e) 冷启动解析移出关键路径

**备选：**

1. 保留现状（每次冷启动枚举进程表）。
2. 完全删除 PID 记录 —— Kill Switch 退化。
3. **两段式：Hook 只记 hook PID，helper 响应后异步解析（推荐）**：
   - `runtime.RecordHookSessionPID`：只写 `{pid, kind:"hook", observed_at}`，不枚举进程表（O(1) 追加）。
   - helper 在写出响应后 `go runtime.ResolveSessionClientPID(...)`，单飞去重、2s 超时、失败写负缓存 `LastResolveFailedAt`；已有新鲜 client 记录时直接跳过。
   - Kill Switch 命中 `kind=hook` 记录时，在处置时做一次解析（处置路径可承担枚举成本）。

### (f) 每请求策略缓存

**备选：**

1. 每次请求 `LoadPolicyBundle`（现状）。
2. 只在 helper 启动时读一次 —— 策略更新滞后到重启。
3. **指纹缓存 + 30s 强制刷新（推荐）**：`runtime.PolicyCache` 以 `size+mtimeNsec+inode`（Windows 用 `size+mtime`）判断变更；变更时重读并比较 `bundle.Version`；无变更直接复用解析结果与 `DetectorSet`（消除 `detectorSetKey` 序列化）。每 30s 强制重读一次，兜底 mtime 粒度问题。

**W4 契约：** 策略发布必须原子 rename（现状已满足）；每次发布会递增 `PolicyBundle.Version`；helper 以「指纹变化 → 重读 → 版本变化」为权威；若 30s 强制重读发现版本变化而指纹未变，仍必须切换。`DetectorSet` 缓存挂在 bundle 上，策略版本不变时不再序列化 key。

**CLI 侧 YAML 重读：** 由 W4 额外发布 `<policy cache dir>/hook-context.json`（见 W4 契约），CLI 优先读取该快照；缺失/过期（早于 `agent.yaml` mtime）时回退 `config.Load`。这保持 YAML 是唯一配置源，快照只是派生投影。

---

## 接口契约（跨工作流）

### W2 → W3：DLP 分类接口（W3 实现，W2 消费）

W3 在 `agent/internal/runtime` 提供：

```go
// ClassificationLimit 限定一次工具输入分类的字节与时间预算。
type ClassificationLimit struct {
	MaxBytes int       // 默认 64 KiB；W2 不自行扩大
	Deadline time.Time // 热路径硬截止；超时返回 State="pending"
}

// ClassificationCoverage 描述「检查了多少」，不是「是否安全」。
type ClassificationCoverage struct {
	State           string // "full" | "truncated" | "unavailable" | "pending"
	InspectedBytes  int
	TotalBytes      int
	UpstreamDropped bool // 上游 envelope 已截断（Kilo compact）
	BudgetExceeded  bool
}

type InputClassification struct {
	Classes  []string
	Coverage ClassificationCoverage
}

func ClassifyToolInput(input map[string]any, detectors DetectorSet, limit ClassificationLimit) InputClassification
```

W2 承诺：`toolResourceJSON` 只消费该接口；分类等待不超过 `Budget.AuthMS/4`（默认 ≤125ms）；`State != "full"` 时记录对应 gap 并在 `resource_json` 写 `data_classes_coverage`。W3 未落地前，W2 用现有 `classifyToolDataClasses` 包装为 `State=full|truncated` 的 stub，不新增 DLP 逻辑。W3 不得把 `truncated/pending` 报成 full；后端消费该字段属于 Backend 协议变更，不在 W2。

### W2 → W4：策略下发接口

- 原子 rename 发布 `PolicyBundle`；每次发布递增 `Version`。
- 同一目录发布 `hook-context.json`（`0644`，原子 rename，schema 固定）：

```json
{
  "schema": "axivow.hook-context/v1",
  "policy_version": "<bundle version>",
  "updated_at": "2026-11-13T08:00:00Z",
  "offline": false,
  "fail_closed": {"claude-code": false, "codex": false},
  "budgets_ms": {"claude-code": 2000, "codex": 10000, "kilocode": 1500}
}
```

- 字段来源只能是 YAML（`integrations.*.fail_closed`、`hook_timeout_*`、`runtime.hook.*`、`backend.offline`）。
- 发布顺序：先策略 bundle，后 hook-context；读者遇到版本不一致时忽略快照并回退 `config.Load`。
- `UpdatedAt` 用于 CLI 判断快照是否早于 `agent.yaml`。

### W2 → W5：安装/卸载接口

- W2 不改 `install`/`uninstall`/`purge`；W5 必须：重新渲染 Kilo 插件模板（含 `--no-helper` 与 request id 头）；`purge` 删除 `hook-context.json`；安装时对 `hook_timeout_ms` < 800ms 给出警告（不阻断，保持 200ms 合法下限）；插件模板增加版本常量，旧模板在下次 `install` 时被替换。
- W5 写入的产品超时是 W2 预算的唯一来源；任何新产品接入必须同时提供客户端超时，否则按 2000ms 目标预算处理并记录「客户端超时未知」。

### W2 → W6：helper 存储边界

- W2 不修改 `loadJudgmentRisk`/`saveJudgmentRisk`/`judgmentRiskMu` 及其文件格式。
- W6 可对 `judgment-risk.json` 增加条数/字节上限，但不得改变 `judgeSync` 的读取调用点；若签名变化，W6 负责同步更新调用处并在 PR 中标注 W2 文件冲突。
- W2 只改 `server.go` 的 `handleHook`/`handleEvents`/审计相关代码；与 W6 的合并顺序：W2 先合入，W6 rebase。

---

## 文件结构（W2 改动面）

**新建：**

| 文件 | 职责 |
| --- | --- |
| `agent/internal/helper/budget.go` | 预算推导、header 解析、Duration 辅助 |
| `agent/internal/helper/failure.go` | 失败语义矩阵（纯函数，无 I/O） |
| `agent/internal/helper/audit.go` | decision/gap 统一写入与去重、风暴上限 |
| `agent/internal/runtime/policy_cache.go` | 指纹策略缓存 + DetectorSet 复用 |
| `agent/cmd/axivow-agent/hookbudget.go` | 产品 → 客户端预算映射、`fail_closed` 映射 |
| `agent/cmd/axivow-agent/hookcontext.go` | `hook-context.json` 读取与 YAML 回退 |
| `agent/cmd/axivow-agent/hook_input.go` | 超限/截断输入决策（从 `main.go` 拆出） |

**修改（精确边界）：**

| 文件 | 只改这些位置 |
| --- | --- |
| `agent/cmd/axivow-agent/main.go` | `runHookCommand` 及其私有辅助（预算、fail_closed 读取、超限分支、PID 记录）；`install`/`purge`/`run`/`helper`/`enroll` 不动 |
| `agent/internal/helper/helper.go` | `Evaluate` 增加 budget header；新增 `EvaluateBudget`；`PostEvents` 不变 |
| `agent/internal/helper/server.go` | `Options` 新字段、`handleHook` 预算/deadline/缓存/后台 PID、`handleEvents` 使用缓存；judgment-risk 函数不动 |
| `agent/internal/helper/tool_authorize.go` | 接受预算参数；deny/gap 走 `audit.go` |
| `agent/internal/helper/fallback.go` | 重写为失败矩阵调用 |
| `agent/internal/helper/risk_decision.go` | 复用 `audit.go` 的写入器，字段不变 |
| `agent/internal/helper/ingress.go` | `Envelope` 增加 `Truncated`/`PayloadChars` |
| `agent/internal/helper/dlp_classify.go` | 包装为 W3 接口的 stub，不新增检测逻辑 |
| `agent/internal/runtime/sessionmap.go` | 拆分 `RecordHookSessionPID`/`ResolveSessionClientPID`；`RecordSessionPID` 保持兼容 |
| `agent/mods/kilocode/plugin.js` | spawn 参数加 `--no-helper`；请求头加 `x-axivow-request-id` |

**不改：** `agent/internal/config/config.go`（配置整合任务）、`agent/internal/helper/block.go`（只调用）、`backend/`、`api/`。

---

## Task 1: 预算推导模型

**Files:**
- Create: `agent/internal/helper/budget.go`
- Test: `agent/internal/helper/budget_test.go`

**Interfaces:**
- Produces: `helper.Budget{ClientMS, WaitMS, AuthMS, JudgeMS, ObserveMS, ReserveMS int; JudgeClamped bool}`；`helper.DeriveBudget(clientMS int) Budget`；`helper.BudgetFromWaitMS(waitMS int) Budget`（helper 从 header 收到的是 WaitMS，不是 ClientMS）；`helper.Budget.WaitDuration()/AuthDuration()/JudgeDuration() time.Duration`；`helper.Budget.WithPolicyJudge(policyMS int) Budget`；常量 `MinClientBudgetMS=200`、`MaxWaitMS=15000`、`storeReserveMS=50`、`minAuthorizeMS=50`、`minJudgeMS=50`。

- [ ] **Step 1: 写失败测试**

```go
package helper

import "testing"

func TestDeriveBudgetKeepsProbeInsideClientBudget(t *testing.T) {
	for client := MinClientBudgetMS; client <= 60000; client += 10 {
		b := DeriveBudget(client)
		if b.WaitMS >= client {
			t.Fatalf("client=%dms wait=%dms：探针等待必须严格小于客户端预算", client, b.WaitMS)
		}
		if b.AuthMS+b.JudgeMS+storeReserveMS > b.WaitMS {
			t.Fatalf("client=%dms auth=%d judge=%d reserve=%d wait=%d：内部预算之和超限",
				client, b.AuthMS, b.JudgeMS, storeReserveMS, b.WaitMS)
		}
		if b.AuthMS < minAuthorizeMS || b.JudgeMS < minJudgeMS {
			t.Fatalf("client=%dms 预算过小: %+v", client, b)
		}
	}
}

func TestDeriveBudgetKiloDefaultFitsSlowAuthorization(t *testing.T) {
	b := DeriveBudget(1500)
	if b.AuthMS < 350 {
		t.Fatalf("Kilo 默认 1500ms 必须覆盖 300ms 授权后端，AuthMS=%d", b.AuthMS)
	}
	if b.WaitMS >= 1500 {
		t.Fatalf("WaitMS=%d 必须小于客户端 1500ms", b.WaitMS)
	}
}

func TestBudgetWithPolicyJudgeClamps(t *testing.T) {
	b := DeriveBudget(1500).WithPolicyJudge(5000)
	if b.JudgeClamped != true || b.JudgeMS > b.WaitMS {
		t.Fatalf("policy 超时必须被截断: %+v", b)
	}
}

func TestParseBudgetHeader(t *testing.T) {
	if ms, ok := parseBudgetHeader("1350"); !ok || ms != 1350 {
		t.Fatalf("合法 header 解析失败: %d %v", ms, ok)
	}
	// header 携带的是 WaitMS（已扣除客户端预留），200ms 客户端对应 180ms Wait。
	if ms, ok := parseBudgetHeader("180"); !ok || ms != 180 {
		t.Fatalf("WaitMS=180 必须合法: %d %v", ms, ok)
	}
	for _, raw := range []string{"", "abc", "-1", "49", "999999"} {
		if _, ok := parseBudgetHeader(raw); ok {
			t.Fatalf("非法 header %q 不应通过", raw)
		}
	}
}

func TestBudgetFromWaitMSKeepsSubBudgetsInsideWait(t *testing.T) {
	for wait := minWaitMS; wait <= MaxWaitMS; wait += 10 {
		b := BudgetFromWaitMS(wait)
		if b.AuthMS+b.JudgeMS+storeReserveMS > wait {
			t.Fatalf("wait=%d 内部预算超限: %+v", wait, b)
		}
	}
}
```

- [ ] **Step 2: 运行确认失败**

Run: `go test ./agent/internal/helper/ -run 'TestDeriveBudget|TestBudgetWithPolicyJudge|TestParseBudgetHeader' -v`
Expected: `undefined: DeriveBudget` 等编译失败。

- [ ] **Step 3: 实现预算模型**

```go
package helper

import (
	"strconv"
	"strings"
	"time"
)

const (
	MinClientBudgetMS = 200
	MaxWaitMS         = 15000
	minWaitMS         = 50
	minAuthorizeMS    = 50
	minJudgeMS        = 50
	storeReserveMS    = 50
	defaultObserveMS  = 200
	maxAuthorizeMS    = 500
)

// Budget 是一个同步 Hook 决策的三层时间预算，单位毫秒。
// ClientMS 来自产品客户端超时；WaitMS 是 CLI 等待 helper 的上限；
// AuthMS/JudgeMS 是 helper 内部两段同步调用的上限。
type Budget struct {
	ClientMS     int
	WaitMS       int
	AuthMS       int
	JudgeMS      int
	ObserveMS    int
	ReserveMS    int
	JudgeClamped bool
}

func DeriveBudget(clientMS int) Budget {
	return deriveBudget(clientMS, maxAuthorizeMS)
}

func deriveBudget(clientMS, authorizeMaxMS int) Budget {
	if clientMS < MinClientBudgetMS {
		clientMS = MinClientBudgetMS
	}
	reserve := clientMS / 10
	if reserve < 20 {
		reserve = 20
	}
	if reserve > 200 {
		reserve = 200
	}
	wait := clientMS - reserve
	if wait > MaxWaitMS {
		wait = MaxWaitMS
	}
	auth := wait * 2 / 5
	if auth < minAuthorizeMS {
		auth = minAuthorizeMS
	}
	if auth > authorizeMaxMS {
		auth = authorizeMaxMS
	}
	judge := wait - auth - storeReserveMS
	if judge < minJudgeMS {
		judge = minJudgeMS
	}
	observe := defaultObserveMS
	if observe > wait {
		observe = wait
	}
	return Budget{ClientMS: clientMS, WaitMS: wait, AuthMS: auth, JudgeMS: judge, ObserveMS: observe, ReserveMS: reserve}
}

// BudgetFromWaitMS builds the helper-internal budget from a caller-provided
// WaitMS. The CLI already reserved process/transport time, so no second
// client-side reserve is applied; only storeReserveMS is kept free.
func BudgetFromWaitMS(waitMS int) Budget {
	if waitMS < minWaitMS {
		waitMS = minWaitMS
	}
	if waitMS > MaxWaitMS {
		waitMS = MaxWaitMS
	}
	auth := waitMS * 2 / 5
	if auth < minAuthorizeMS {
		auth = minAuthorizeMS
	}
	if auth > maxAuthorizeMS {
		auth = maxAuthorizeMS
	}
	judge := waitMS - auth - storeReserveMS
	if judge < minJudgeMS {
		judge = minJudgeMS
	}
	observe := defaultObserveMS
	if observe > waitMS {
		observe = waitMS
	}
	return Budget{ClientMS: waitMS, WaitMS: waitMS, AuthMS: auth, JudgeMS: judge, ObserveMS: observe}
}

// WithPolicyJudge 把 policy 声明的研判超时截断到剩余预算。
func (b Budget) WithPolicyJudge(policyMS int) Budget {
	if policyMS <= 0 {
		policyMS = 2000
	}
	if policyMS > b.JudgeMS {
		b.JudgeClamped = true
		return b
	}
	b.JudgeMS = policyMS
	return b
}

func (b Budget) WaitDuration() time.Duration  { return time.Duration(b.WaitMS) * time.Millisecond }
func (b Budget) AuthDuration() time.Duration  { return time.Duration(b.AuthMS) * time.Millisecond }
func (b Budget) JudgeDuration() time.Duration { return time.Duration(b.JudgeMS) * time.Millisecond }

// parseBudgetHeader validates the WaitMS carried by x-axivow-budget-ms.
func parseBudgetHeader(raw string) (int, bool) {
	raw = strings.TrimSpace(raw)
	ms, err := strconv.Atoi(raw)
	if err != nil || ms < minWaitMS || ms > MaxWaitMS {
		return 0, false
	}
	return ms, true
}
```

- [ ] **Step 4: 运行确认通过**

Run: `go test ./agent/internal/helper/ -run 'TestDeriveBudget|TestBudgetWithPolicyJudge|TestParseBudgetHeader' -v -race`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
git add agent/internal/helper/budget.go agent/internal/helper/budget_test.go
git commit -m "feat(agent): 按客户端 Hook 超时推导三层同步决策预算"
```

## Task 2: CLI 预算接线与慢授权回归

**Files:**
- Create: `agent/cmd/axivow-agent/hookbudget.go`
- Create: `agent/internal/helper/budget_regression_test.go`
- Modify: `agent/cmd/axivow-agent/main.go:213-236`（helper 调用块）、`agent/internal/helper/helper.go:165-174`
- Test: `agent/cmd/axivow-agent/hookbudget_test.go`

**Interfaces:**
- Consumes: Task 1 `DeriveBudget`、`Budget`。
- Produces: `main.clientBudgetMS(cfg *config.Config, id adapter.ProductID) int`；`main.hookBudget(cfg *config.Config, id adapter.ProductID, event string) helper.Budget`；`helper.EvaluateBudget(statePath string, product adapter.ProductID, payload []byte, b Budget) ([]byte, error)`；`helper.Evaluate` 保留签名并写 `x-axivow-budget-ms`。

- [ ] **Step 1: 写失败测试（假授权服务 300ms → 必须 allow）**

```go
package helper

import (
	"context"
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/judgebridge"
)

func TestSlowAuthorizationWithinClientBudgetStillAllows(t *testing.T) {
	home := startToolAuthorizeBridge(t, func(ctx context.Context, _ judgebridge.AuthorizeRequest) (judgebridge.AuthorizeResponse, error) {
		select {
		case <-time.After(300 * time.Millisecond):
			return judgebridge.AuthorizeResponse{Effect: "allow"}, nil
		case <-ctx.Done():
			return judgebridge.AuthorizeResponse{}, ctx.Err()
		}
	})
	// hookTestAdapter 不写确定性决策，确保测试真正走到授权路径。
	handled := []string{}
	_, statePath := startTestHelper(t, Options{Home: home, Adapter: &hookTestAdapter{handled: &handled}})
	payload := []byte(`{"hook_event_name":"PreToolUse","session_id":"s1","tool_name":"Bash","tool_input":{"command":"echo hi"}}`)
	out, err := EvaluateBudget(statePath, "claude-code", payload, DeriveBudget(1500))
	if err != nil {
		t.Fatalf("300ms 授权后端在 1500ms 客户端预算内必须成功: %v", err)
	}
	if deterministicOutputHeld(out) {
		t.Fatalf("健康授权被误拒: %s", out)
	}
}

func TestEvaluateWithoutBudgetHeaderKeepsLegacyPath(t *testing.T) {
	_, statePath := startTestHelper(t, Options{})
	if _, err := Evaluate(statePath, "claude-code", []byte(`{"hook_event_name":"PreToolUse"}`), time.Second); err != nil {
		t.Fatalf("旧签名 Evaluate 必须继续可用: %v", err)
	}
}

var _ = adapter.ProductID("claude-code")
```

- [ ] **Step 2: 运行确认失败**

Run: `go test ./agent/internal/helper/ -run 'TestSlowAuthorizationWithinClientBudget|TestEvaluateWithoutBudgetHeader' -v`
Expected: `undefined: EvaluateBudget`。

- [ ] **Step 3: 实现预算接线**

`agent/internal/helper/helper.go`：

```go
// postHelper sends one authenticated POST to the helper and returns the body
// for a 200 response. budgetMS > 0 adds the caller's WaitMS so the helper can
// bound its own authorization/judgment calls inside the same window.
func postHelper(state State, path string, product adapter.ProductID, payload []byte, timeout time.Duration, budgetMS int) ([]byte, error) {
	client := &http.Client{Timeout: timeout}
	req, err := http.NewRequest(http.MethodPost, state.URL+path, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-axivow-capability", state.Capability)
	if product != "" {
		req.Header.Set("x-axivow-agent-product", string(product))
	}
	if budgetMS > 0 {
		req.Header.Set("x-axivow-budget-ms", strconv.Itoa(budgetMS))
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, &StatusError{Code: resp.StatusCode, Body: strings.TrimSpace(string(body))}
	}
	return body, nil
}

// EvaluateBudget sends one hook payload with an explicit budget. The HTTP
// timeout is slightly larger than the helper's deadline so the helper's
// decision wins over a transport timeout.
func EvaluateBudget(statePath string, product adapter.ProductID, payload []byte, b Budget) ([]byte, error) {
	state, err := readyState(statePath)
	if err != nil {
		return nil, err
	}
	return postHelper(state, "/v1/hook", product, payload, b.WaitDuration()+25*time.Millisecond, b.WaitMS)
}

// Evaluate keeps the legacy signature and forwards the timeout as WaitMS.
func Evaluate(statePath string, product adapter.ProductID, payload []byte, timeout time.Duration) ([]byte, error) {
	state, err := readyState(statePath)
	if err != nil {
		return nil, err
	}
	return postHelper(state, "/v1/hook", product, payload, timeout, int(timeout/time.Millisecond))
}
```

`PostEvents` 改为调用 `postHelper(..., 0)`（不携带预算 header，观察路径由 CLI 自己的超时约束）。

`agent/cmd/axivow-agent/hookbudget.go`：

```go
package main

import (
	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/config"
	"github.com/UzJu/Axivow/agent/internal/helper"
)

// clientBudgetMS maps a product to the timeout the AI client enforces around
// its hook command. Products whose installer does not write a timeout use the
// probe's own target budget, which is deliberately far below the client's.
func clientBudgetMS(cfg *config.Config, id adapter.ProductID) int {
	if cfg == nil {
		return 2000
	}
	switch id {
	case adapter.ProductID("claude-code"), adapter.ProductID("cline"):
		return 2000
	case adapter.ProductID("codex"):
		return cfg.Integrations.Codex.HookTimeoutSeconds * 1000
	case adapter.ProductID("cursor"):
		return cfg.Integrations.Cursor.TimeoutSeconds() * 1000
	case adapter.ProductID("kilocode"):
		return cfg.Integrations.Kilocode.HookTimeoutMS
	case adapter.ProductID("openclaw"):
		return cfg.Integrations.OpenClaw.HookTimeoutSeconds * 1000
	case adapter.ProductID("qoder"):
		return cfg.Integrations.Qoder.HookTimeoutSeconds * 1000
	case adapter.ProductID("qoder-cn"):
		return cfg.Integrations.QoderCN.HookTimeoutSeconds * 1000
	case adapter.ProductID("workbuddy"):
		return cfg.Integrations.WorkBuddy.HookTimeoutSeconds * 1000
	case adapter.ProductID("hermes"):
		return cfg.Integrations.Hermes.HookTimeoutSeconds * 1000
	case adapter.ProductID("deepseek-harness"):
		return cfg.Integrations.DeepSeekHarness.HookTimeoutSeconds * 1000
	default:
		return 2000
	}
}

func hookBudget(clientMS int) helper.Budget {
	return helper.DeriveBudget(clientMS)
}
```

`main.go` 中把 `deadline := hookDeadline(...)` 与 `judgmentSyncTimeout` 覆盖块替换为：

```go
		clientMS := clientBudgetMS(cfg, agentAdapter.Descriptor().ID)
		if cfg != nil && cfg.Runtime.Hook.DecisionBudgetMS > 0 {
			clientMS = cfg.Runtime.Hook.DecisionBudgetMS
		}
		budget := hookBudget(clientMS)
		resp, err := helper.EvaluateBudget(helper.StatePath(spoolPath), agentAdapter.Descriptor().ID, data, budget)
```

删除 `hookDecisionTimeout`/`hookSyncModelTimeout`；`hookObserveTimeout` 保留但由 `budget.ObserveMS` 替代（`runObserveEvent` 接受 `observeMS` 参数）。删除 `hookDeadline`/`judgmentSyncTimeout` 及其旧测试，新增 `hookBudget` 测试。

- [ ] **Step 4: 运行**

Run: `go test ./agent/internal/helper/ -run 'TestSlowAuthorizationWithinClientBudget|TestEvaluateWithoutBudgetHeader' -v -race`
Run: `go test ./agent/cmd/axivow-agent/ -run 'TestHookBudget|TestHookTimeouts' -v`
Expected: PASS；每个产品的 `hookBudget().WaitMS` 均小于 `clientBudgetMS`。

- [ ] **Step 5: 提交**

```bash
git add agent/cmd/axivow-agent/main.go agent/cmd/axivow-agent/hookbudget.go agent/cmd/axivow-agent/hookbudget_test.go \
  agent/internal/helper/helper.go agent/internal/helper/budget_regression_test.go
git commit -m "fix(agent): Hook CLI 按客户端超时派生 helper 预算，消除 200ms 倒挂"
```

## Task 3: helper 内部预算执行与研判截断

**Files:**
- Modify: `agent/internal/helper/server.go`（`handleHook` 与 `handleEvents` 的 policy 读取、`judgeSync` 超时计算）、`agent/internal/helper/tool_authorize.go:94-172`
- Test: `agent/internal/helper/budget_server_test.go`

**Interfaces:**
- Consumes: `Budget`、`parseBudgetHeader`。
- Produces: `requestBudget(r *http.Request) Budget`（header 缺失 → `BudgetFromWaitMS(1800)`）；`toolAuthorizeSyncWithBudget(ctx, ..., b Budget) []byte`；`judgeBudgetFor(sync runtime.JudgmentSync, b Budget) (time.Duration, bool)`。

- [ ] **Step 1: 写失败测试**

```go
package helper

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/judgebridge"
)

func TestHandleHookHonorsRequestBudget(t *testing.T) {
	home := startToolAuthorizeBridge(t, func(ctx context.Context, _ judgebridge.AuthorizeRequest) (judgebridge.AuthorizeResponse, error) {
		<-ctx.Done()
		return judgebridge.AuthorizeResponse{}, ctx.Err()
	})
	srv, _ := startTestHelper(t, Options{Home: home, Adapter: &hookTestAdapter{handled: new([]string)}})
	req := httptest.NewRequest(http.MethodPost, "/v1/hook",
		strings.NewReader(`{"hook_event_name":"PreToolUse","session_id":"s1","tool_name":"Bash","tool_input":{"command":"echo hi"}}`))
	req.Header.Set("x-axivow-capability", srv.Capability())
	req.Header.Set("x-axivow-budget-ms", "400")
	start := time.Now()
	rec := httptest.NewRecorder()
	srv.http.Handler.ServeHTTP(rec, req)
	if elapsed := time.Since(start); elapsed > 400*time.Millisecond {
		t.Fatalf("helper 必须在请求预算内返回，实际 %v", elapsed)
	}
}

func TestJudgeBudgetClampRecordsGap(t *testing.T) {
	b := DeriveBudget(1500)
	judge, clamped := judgeBudgetFor(runtime.JudgmentSync{Enabled: true, TimeoutMS: 5000}, b)
	if !clamped || judge > b.JudgeDuration() {
		t.Fatalf("policy 5000ms 研判必须被截断到 %v，实际 %v clamped=%v", b.JudgeDuration(), judge, clamped)
	}
}
```

- [ ] **Step 2: 运行确认失败**

Run: `go test ./agent/internal/helper/ -run 'TestHandleHookHonorsRequestBudget|TestJudgeBudgetClamp' -v`
Expected: 编译失败（`requestBudget`/`judgeBudgetFor` 未定义）。

- [ ] **Step 3: 实现**

```go
// requestBudget derives the helper's internal budget from the CLI-provided
// header. The header carries WaitMS (process/transport reserve already
// deducted by the CLI); the helper keeps only storeReserveMS free.
func requestBudget(r *http.Request) Budget {
	if ms, ok := parseBudgetHeader(r.Header.Get("x-axivow-budget-ms")); ok {
		return BudgetFromWaitMS(ms)
	}
	return BudgetFromWaitMS(1800)
}
```

`handleHook` 中：

```go
	budget := requestBudget(r)
	ctx, cancel := context.WithTimeout(r.Context(), budget.WaitDuration()-storeReserveMS*time.Millisecond)
	defer cancel()
```

- `toolAuthorizeSync` 增加 budget 参数，使用 `budget.AuthDuration()`；`ctx` 同时携带 deadline。
- `judgeSync` 把 `timeout := time.Duration(sync.TimeoutMS) * time.Millisecond` 替换为 `judgeBudgetFor(sync, budget)`；被截断时 `recordDegradedGap(..., "judge_budget_clamped", ...)`（Task 5 的写入器；Task 3 先写 `runtime.RecordCoverageGap`，Task 5 收口）。
- `handleEvents` 使用 `Budget.ObserveMS`（header 缺失时 200ms）。

- [ ] **Step 4: 运行**

Run: `go test ./agent/internal/helper/ -run 'TestHandleHookHonorsRequestBudget|TestJudgeBudgetClamp' -v -race`
Run: `go test ./agent/internal/helper/ -race`
Expected: PASS，现有 helper 测试不回归。

- [ ] **Step 5: 提交**

```bash
git add agent/internal/helper/server.go agent/internal/helper/tool_authorize.go agent/internal/helper/budget_server_test.go agent/internal/helper/budget.go
git commit -m "fix(agent): helper 授权与研判预算由请求预算派生并截断"
```

## Task 4: 失败语义矩阵与 fallback 重写

**Files:**
- Create: `agent/internal/helper/failure.go`
- Modify: `agent/internal/helper/fallback.go`、`agent/internal/helper/server.go`（`Options` 增字段）、`agent/cmd/axivow-agent/main.go`（fallback 调用与 `runHelperCommand` 装配）、`agent/cmd/axivow-agent/hookbudget.go`（`failClosedFor`）
- Test: `agent/internal/helper/failure_test.go`、`agent/internal/helper/fallback_test.go`

**Interfaces:**
- Produces: `FailureTrigger`（`helper_unavailable`、`tool_authorization_timeout`、`judge_failure_fail_open`、`judge_failure_fail_closed`、`hook_input_unchecked`、`config_unreadable`、`offline_no_control_plane`、`authorization_denied`）；`FailurePolicy{Observe, FailClosed, Offline, SyncEvent bool}`；`DecideFailure(trigger FailureTrigger, p FailurePolicy) FailureOutcome{Deny bool; Reason, GapReason, Detail string}`；`Options.FailClosed map[adapter.ProductID]bool`、`Options.Offline bool`；`FailClosedFallback` 签名不变。
- Consumes: `runtime.LoadPolicyBundle`（经 Task 8 缓存，Task 4 先直读）。

- [ ] **Step 1: 写失败测试**

```go
package helper

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/adapter"
)

func fallbackOpts(t *testing.T, policyJSON string, failClosed bool, offline bool) Options {
	t.Helper()
	dir := t.TempDir()
	policy := filepath.Join(dir, "policy.json")
	if err := os.WriteFile(policy, []byte(policyJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	return Options{
		PolicyPath: policy,
		SpoolPath:  filepath.Join(dir, "events.jsonl"),
		FailClosed: map[adapter.ProductID]bool{"claude-code": failClosed},
		Offline:    offline,
	}
}

var bashPayload = []byte(`{"hook_event_name":"PreToolUse","session_id":"s1","tool_name":"Bash","tool_input":{"command":"rm -rf /tmp/x"}}`)

func TestFailClosedFallbackObserveModeNeverDenies(t *testing.T) {
	out := FailClosedFallback(fallbackOpts(t, `{"version":"v1","mode":"observe"}`, true, false), "claude-code", bashPayload, "inst")
	if len(out) != 0 {
		t.Fatalf("observe 模式 helper 离线不得改写行为: %s", out)
	}
}

func TestFailClosedFallbackExplicitFailClosedDenies(t *testing.T) {
	out := FailClosedFallback(fallbackOpts(t, `{"version":"v1","mode":"block"}`, true, false), "claude-code", bashPayload, "inst")
	if len(out) == 0 || !containsAll(string(out), "deny", "helper unavailable") {
		t.Fatalf("显式 fail_closed 必须拒绝: %s", out)
	}
}

func TestFailClosedFallbackBlockWithoutFailClosedAllowsWithGap(t *testing.T) {
	opts := fallbackOpts(t, `{"version":"v1","mode":"block"}`, false, false)
	out := FailClosedFallback(opts, "claude-code", bashPayload, "inst")
	if len(out) != 0 {
		t.Fatalf("未显式 fail_closed 时 helper 离线不得无条件拒绝: %s", out)
	}
	recs := readSpoolRecords(t, opts.SpoolPath)
	if !hasGapReason(recs, "helper_unavailable_fail_open") {
		t.Fatalf("降级放行必须记录缺口: %+v", recs)
	}
}

func TestFailClosedFallbackOfflineModeIsExplicit(t *testing.T) {
	out := FailClosedFallback(fallbackOpts(t, `{"version":"v1","mode":"block"}`, true, true), "claude-code", bashPayload, "inst")
	if len(out) != 0 {
		t.Fatalf("backend.offline 下不得把「无控制面」伪装成阻断: %s", out)
	}
}
```

（`readSpoolRecords`/`hasGapReason` 为测试辅助：`runtime.ReadEventRecords` + 字段断言。）

- [ ] **Step 2: 运行确认失败**

Run: `go test ./agent/internal/helper/ -run 'TestFailClosedFallback' -v`
Expected: observe 与 block-without-fail-closed 用例 FAIL（当前无条件 deny）。

- [ ] **Step 3: 实现矩阵**

```go
package helper

// FailureTrigger 是同步路径失败的唯一分类。reason 枚举直接写入事件字段。
type FailureTrigger string

const (
	FailureHelperUnavailable   FailureTrigger = "helper_unavailable"
	FailureAuthorizeTimeout    FailureTrigger = "tool_authorization_timeout"
	FailureAuthorizeDenied     FailureTrigger = "authorization_denied"
	FailureJudgeFailOpen       FailureTrigger = "judge_failure_fail_open"
	FailureJudgeFailClosed     FailureTrigger = "judge_failure_fail_closed"
	FailureInputUnchecked      FailureTrigger = "hook_input_unchecked"
	FailureConfigUnreadable    FailureTrigger = "config_unreadable"
	FailureOfflineMode         FailureTrigger = "offline_no_control_plane"
)

type FailurePolicy struct {
	Observe    bool // policy 缺失/过期/observe/非法 → true
	FailClosed bool // integrations.<product>.fail_closed
	Offline    bool // backend.offline
	SyncEvent  bool // runtime.IsSynchronousEvent(product, event)
}

type FailureOutcome struct {
	Deny      bool
	Reason    string
	GapReason string
	Detail    string
}

func DecideFailure(trigger FailureTrigger, p FailurePolicy) FailureOutcome {
	switch trigger {
	case FailureConfigUnreadable:
		return FailureOutcome{GapReason: "config_unreadable", Detail: "配置不可读，fail_closed 无法确认，按 fail-open 记录缺口"}
	case FailureInputUnchecked:
		if p.Observe || p.Offline || !p.FailClosed || !p.SyncEvent {
			return FailureOutcome{GapReason: "hook_input_unchecked", Detail: "输入超限或已截断，本次未检查"}
		}
		return FailureOutcome{Deny: true, Reason: "hook input exceeds limit; blocked because fail_closed is enabled",
			GapReason: "hook_input_unchecked", Detail: "输入超限，按 fail_closed 拒绝"}
	case FailureHelperUnavailable, FailureAuthorizeTimeout:
		if p.Observe {
			return FailureOutcome{GapReason: string(trigger) + "_observe", Detail: "observe 模式，未取得后端判定，行为不变"}
		}
		if p.Offline {
			return FailureOutcome{GapReason: "offline_no_control_plane", Detail: "backend.offline：无控制面，未执行工具授权"}
		}
		if !p.FailClosed || !p.SyncEvent {
			return FailureOutcome{GapReason: string(trigger) + "_fail_open", Detail: "未显式 fail_closed，授权不可用时放行并记录缺口"}
		}
		return FailureOutcome{Deny: true, Reason: "tool authorization unavailable (fail closed)", GapReason: string(trigger)}
	case FailureJudgeFailOpen:
		return FailureOutcome{GapReason: "judge_failure_fail_open", Detail: "研判不可用，failure_mode=open，放行并记录缺口"}
	case FailureJudgeFailClosed:
		return FailureOutcome{Deny: true, Reason: "contextual judgment unavailable (fail closed)"}
	case FailureAuthorizeDenied:
		return FailureOutcome{Deny: true, Reason: "tool authorization denied"}
	default:
		return FailureOutcome{GapReason: "unknown_failure", Detail: "未知失败分类，未改变行为"}
	}
}
```

`fallback.go` 重写为：`normalizePayload` → `persistentBlockDecision`（保持优先）→ 非工具事件/无工具名/只读白名单 → 读策略 bundle 得 `Observe`（`Mode != block` 或 `Status != active`）→ `DecideFailure(FailureHelperUnavailable, ...)` → 需要时 `judgeDenyFor`。只读工具在所有场景放行并写 gap。

- [ ] **Step 4: 运行**

Run: `go test ./agent/internal/helper/ -run 'TestFailClosedFallback|TestDecideFailure' -v -race`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
git add agent/internal/helper/failure.go agent/internal/helper/fallback.go agent/internal/helper/failure_test.go \
  agent/internal/helper/fallback_test.go agent/internal/helper/server.go \
  agent/cmd/axivow-agent/main.go agent/cmd/axivow-agent/hookbudget.go
git commit -m "fix(agent): helper 离线按 policy/fail_closed/offline 分层，不再无条件拒绝"
```

## Task 5: 统一审计（decision + gap 去重）

**Files:**
- Create: `agent/internal/helper/audit.go`
- Modify: `agent/internal/helper/tool_authorize.go`、`agent/internal/helper/fallback.go`、`agent/internal/helper/server.go`（`judgeSync` 失败分支、`sessionRiskBlock` 已有记录复用）、`agent/internal/helper/risk_decision.go`
- Test: `agent/internal/helper/audit_test.go`

**Interfaces:**
- Produces: `DecisionAudit{Product, EventName, SessionID, InstanceID, Reason, RuleID, AlertID string; Trigger FailureTrigger; DataClassesCoverage string; Action, ExecutionStatus string}`；`recordDenyDecision(opts Options, audit DecisionAudit, payload []byte)`；`recordWouldBlockDecision(...)`；`recordDegradedGap(opts Options, product, eventName, sessionID, instanceID, reason, detail string)`；`auditDeduper`（`allow(key string, now time.Time) (write bool, suppressed int)`），`var auditNow = time.Now` 供测试注入。
- 事件字段：沿用 `action`/`execution_status`/`rule_id`/`alert_id`/`policy_version`/`control_point`/`reason`/`target_event_id`；新增 `failure_trigger`、`data_classes_coverage`；聚合记录新增 `suppressed_count`。

- [ ] **Step 1: 写失败测试**

```go
package helper

import (
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
)

func TestDenyDecisionIsWrittenOncePerTarget(t *testing.T) {
	opts, recs := auditTestOptions(t)
	audit := DecisionAudit{Product: "claude-code", EventName: "PreToolUse", SessionID: "s1",
		InstanceID: "inst", Reason: "tool authorization denied", Trigger: FailureAuthorizeDenied}
	recordDenyDecision(opts, audit, bashPayload)
	recordDenyDecision(opts, audit, bashPayload)
	got := filterName(recs(), "AxivowPolicyDecision")
	if len(got) != 1 {
		t.Fatalf("同一目标只允许一条决策记录，实际 %d", len(got))
	}
	fields := got[0].Fields
	if fields["action"] != "denied" || fields["execution_status"] != "enforced" {
		t.Fatalf("Claude Code deny 字段错误: %+v", fields)
	}
	if fields["failure_trigger"] != "authorization_denied" {
		t.Fatalf("failure_trigger 缺失: %+v", fields)
	}
}

func TestGapStormIsAggregated(t *testing.T) {
	opts, recs := auditTestOptions(t)
	base := time.Unix(1700000000, 0)
	auditNow = func() time.Time { return base }
	defer func() { auditNow = time.Now }()
	for i := 0; i < 50; i++ {
		recordDegradedGap(opts, "claude-code", "PreToolUse", "s1", "inst", "judge_failure_fail_open", "x")
	}
	auditNow = func() time.Time { return base.Add(11 * time.Second) }
	recordDegradedGap(opts, "claude-code", "PreToolUse", "s1", "inst", "judge_failure_fail_open", "x")
	gaps := filterName(recs(), "AxivowCoverageGap")
	if len(gaps) != 2 {
		t.Fatalf("10s 窗口应聚合为 2 条（首条 + 窗口结束），实际 %d", len(gaps))
	}
	if got := gaps[1].Fields["suppressed_count"]; got != float64(49) && got != 49 {
		t.Fatalf("suppressed_count=%v 期望 49", got)
	}
}

var _ = adapter.ProductID("claude-code")

// auditTestOptions 提供临时 spool 与策略路径，recs 每次读取当前 spool 记录。
func auditTestOptions(t *testing.T) (Options, func() []runtime.EventRecord) {
	t.Helper()
	dir := t.TempDir()
	spool := filepath.Join(dir, "events.jsonl")
	opts := Options{PolicyPath: filepath.Join(dir, "policy.json"), SpoolPath: spool}
	return opts, func() []runtime.EventRecord {
		recs, _, err := runtime.ReadEventRecords(spool, 0)
		if err != nil {
			t.Fatal(err)
		}
		return recs
	}
}

func filterName(recs []runtime.EventRecord, name string) []runtime.EventRecord {
	out := make([]runtime.EventRecord, 0, len(recs))
	for _, rec := range recs {
		if rec.NativeEventName == name {
			out = append(out, rec)
		}
	}
	return out
}
```

- [ ] **Step 2: 运行确认失败**

Run: `go test ./agent/internal/helper/ -run 'TestDenyDecision|TestGapStorm' -v`
Expected: 编译失败。

- [ ] **Step 3: 实现**

```go
package helper

import (
	"sync"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

var auditNow = time.Now

// auditDeduper bounds repeated records. Entries expire after TTL and the map is
// capped; suppression counts are reported on the next write.
type auditDeduper struct {
	mu        sync.Mutex
	ttl       time.Duration
	max       int
	seen      map[string]auditEntry
	suppressed map[string]int
}

type auditEntry struct {
	first time.Time
	count int
}

func newAuditDeduper(ttl time.Duration, max int) *auditDeduper {
	return &auditDeduper{ttl: ttl, max: max, seen: map[string]auditEntry{}, suppressed: map[string]int{}}
}

// allow reports whether the key may be written now. When the entry is older
// than ttl, the previous suppression count is returned for aggregation.
func (d *auditDeduper) allow(key string, now time.Time) (bool, int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if entry, ok := d.seen[key]; ok {
		if now.Sub(entry.first) < d.ttl {
			d.suppressed[key]++
			return false, 0
		}
		suppressed := d.suppressed[key]
		delete(d.suppressed, key)
		d.seen[key] = auditEntry{first: now, count: entry.count + 1}
		return true, suppressed
	}
	if len(d.seen) >= d.max {
		for k := range d.seen {
			delete(d.seen, k)
			delete(d.suppressed, k)
			break
		}
	}
	d.seen[key] = auditEntry{first: now, count: 1}
	return true, 0
}

func recordDenyDecision(opts Options, audit DecisionAudit, payload []byte) {
	audit.Action, audit.ExecutionStatus = runtime.DecisionLabelsFor(string(audit.Product), runtime.Decision{Action: runtime.ActionDeny})
	if ok, _ := decisionDeduper.allow(audit.targetKey(payload), auditNow()); !ok {
		return
	}
	writePolicyDecision(opts, audit, payload)
}

func recordWouldBlockDecision(opts Options, audit DecisionAudit, payload []byte) {
	audit.Action, audit.ExecutionStatus = runtime.DecisionLabelsFor(string(audit.Product), runtime.Decision{WouldAction: runtime.ActionDeny})
	// would_block 以 target_event_id 去重，不按 reason 去重：不同控制点必须分别可见。
	if ok, _ := decisionDeduper.allow(audit.targetKey(payload), auditNow()); !ok {
		return
	}
	writePolicyDecision(opts, audit, payload)
}

// 包级去重器：decision 5 分钟 / 8192 条；gap 10 秒窗口 / 4096 条。
var (
	decisionDeduper = newAuditDeduper(5*time.Minute, 8192)
	gapDeduper      = newAuditDeduper(10*time.Second, 4096)
)

func recordDegradedGap(opts Options, product adapter.ProductID, eventName, sessionID, instanceID, reason, detail string) {
	if opts.SpoolPath == "" {
		return
	}
	key := string(product) + "|" + sessionID + "|" + eventName + "|" + reason
	ok, suppressed := gapDeduper.allow(key, auditNow())
	if !ok {
		return
	}
	_ = runtime.RecordCoverageGapDetail(opts.SpoolPath, string(product), "", instanceID, reason, detail, suppressed)
}
```

`DecisionAudit` 结构（与上文的 Produces 一致）：

```go
type DecisionAudit struct {
	Product             adapter.ProductID
	EventName           string
	SessionID           string
	InstanceID          string
	Reason              string
	RuleID              string
	AlertID             string
	Trigger             FailureTrigger
	DataClassesCoverage string
	// Action/ExecutionStatus 由 runtime.DecisionLabelsFor 派生，不手工填写。
	Action          string
	ExecutionStatus string
}

func (a DecisionAudit) targetKey(payload []byte) string {
	return hashPayload(payload) + "|" + a.Action + "|" + a.Reason
}
```

（`writePolicyDecision` 复用 `risk_decision.go` 的记录构造并写入 `failure_trigger`/`data_classes_coverage`；`runtime.RecordCoverageGapDetail` 为 `RecordCoverageGap` 的扩展版本，在 `Fields` 写 `suppressed_count`；`gapDeduper`/`decisionDeduper` 为包级实例。`emission_status` 一律由 `runtime.DecisionLabelsFor` 派生，禁止手写 `enforced`。）

接线：`tool_authorize.go` 的 `deny`/`invalid_response`/`require_approval` 分支调用 `recordDenyDecision`；`fallback.go` 的 deny 调用同一函数（`Trigger=helper_unavailable`）；`server.go` 的 `judgeSync` 错误分支按 `sync.FailureMode` 写 `FailureJudgeFailOpen/Closed`；`persistentBlockDecision` 命中写 deny decision（`rule_id=""`，`reason=persistent_block`）。`risk_decision.go` 改为调用 `writePolicyDecision`，字段保持。

- [ ] **Step 4: 运行**

Run: `go test ./agent/internal/helper/ -run 'TestDenyDecision|TestGapStorm|TestFailClosed|TestToolAuthorize' -v -race`
Expected: PASS；既有 `risk_decision_test.go` 不回归。

- [ ] **Step 5: 提交**

```bash
git add agent/internal/helper/audit.go agent/internal/helper/audit_test.go \
  agent/internal/helper/tool_authorize.go agent/internal/helper/fallback.go \
  agent/internal/helper/server.go agent/internal/helper/risk_decision.go agent/internal/runtime/eventlog.go
git commit -m "feat(agent): 阻断与降级统一写决策/缺口事件并去重"
```

## Task 6: 超大与截断输入的显式未检查

**Files:**
- Create: `agent/cmd/axivow-agent/hook_input.go`
- Modify: `agent/cmd/axivow-agent/main.go:181-199`、`agent/internal/helper/ingress.go`、`agent/internal/helper/dlp_classify.go`
- Test: `agent/cmd/axivow-agent/hook_input_test.go`、`agent/internal/helper/ingress_test.go`

**Interfaces:**
- Produces: `Envelope.Truncated bool`、`Envelope.PayloadChars int`；`agent/cmd/axivow-agent/hook_input.go` 中 `oversizeDecision(product adapter.ProductID, eventName string, failClosed bool, policyMode runtime.Mode, spoolPath, instanceID string, n int64) (out []byte, exitCode int)`；`helper.NativeDeny(product adapter.ProductID, eventName, reason string) []byte`（`judgeDenyFor` 的导出包装）。
- Consumes: Task 4 `DecideFailure`、Task 5 `recordDegradedGap`（CLI 侧直接用 `runtime.RecordCoverageGap`）。

- [ ] **Step 1: 写失败测试**

```go
package main

func TestOversizeInputWithFailClosedWritesNativeDeny(t *testing.T) {
	configPath, spoolPath := writeHookTestConfig(t)
	discardStdout(t)
	replaceStdin(t, bytes.Repeat([]byte("s"), 1<<20+1))
	// 在 YAML 中显式打开 claude-code 的 fail_closed 与 block 策略缓存
	writeFailClosedConfig(t, configPath, "claude-code", true)
	writeBlockPolicy(t, filepath.Join(filepath.Dir(configPath), "policy.json"))

	code := runHookCommand([]string{"--agent", "claude-code", "--event", "PreToolUse", "--config", configPath})
	if code != 0 {
		t.Fatalf("fail_closed 超限输入应输出原生 deny 并退出 0，实际 %d", code)
	}
	records, _, _ := runtime.ReadEventRecords(spoolPath, 0)
	assertDecision(t, records, "denied", "hook_input_unchecked")
}

func TestOversizeInputObserveKeepsNoOpinion(t *testing.T) {
	configPath, spoolPath := writeHookTestConfig(t)
	discardStdout(t)
	replaceStdin(t, bytes.Repeat([]byte("a"), 1<<20+1))
	if code := runHookCommand([]string{"--agent", "codex", "--config", configPath}); code != 1 {
		t.Fatalf("observe/未配置 fail_closed 应保持 exit 1，实际 %d", code)
	}
	records, _, _ := runtime.ReadEventRecords(spoolPath, 0)
	assertGap(t, records, "hook_input_unchecked")
	for _, rec := range records {
		if rec.NativeEventName == "AxivowPolicyDecision" {
			t.Fatalf("未检查不得伪装成决策: %+v", rec)
		}
	}
}
```

测试辅助（同文件内，全部真实实现）：

```go
func writeFailClosedConfig(t *testing.T, configPath, product string, enabled bool) {
	t.Helper()
	key := strings.ReplaceAll(product, "-", "_")
	append := fmt.Sprintf("integrations:\n  %s:\n    fail_closed: %t\n", key, enabled)
	f, err := os.OpenFile(configPath, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(append); err != nil {
		t.Fatal(err)
	}
}

func writeBlockPolicy(t *testing.T, path string) {
	t.Helper()
	body := `{"version":"v1","runtime":{"version":"v1","mode":"block"},"sensitive":{"version":"v1","mode":"observe"}}`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func assertDecision(t *testing.T, recs []runtime.EventRecord, action, trigger string) {
	t.Helper()
	for _, rec := range recs {
		if rec.NativeEventName != "AxivowPolicyDecision" {
			continue
		}
		if rec.Fields["action"] != action || rec.Fields["failure_trigger"] != trigger {
			t.Fatalf("决策字段错误: %+v", rec.Fields)
		}
		return
	}
	t.Fatalf("缺少决策记录 action=%s trigger=%s", action, trigger)
}

func assertGap(t *testing.T, recs []runtime.EventRecord, reason string) {
	t.Helper()
	for _, rec := range recs {
		if rec.NativeEventName == runtime.CoverageGapEventName && rec.Fields["reason"] == reason {
			return
		}
	}
	t.Fatalf("缺少缺口记录 reason=%s: %+v", reason, recs)
}
```

- [ ] **Step 2: 运行确认失败**

Run: `go test ./agent/cmd/axivow-agent/ -run 'TestOversizeInput' -v`
Expected: fail_closed 用例 FAIL（当前只写 `{}` 并 exit 1）。

- [ ] **Step 3: 实现**

```go
// hook_input.go
func oversizeDecision(product adapter.ProductID, eventName string, failClosed bool, policyMode runtime.Mode,
	spoolPath, instanceID string, n int64) ([]byte, int) {
	if failClosed && policyMode == runtime.ModeBlock && eventName != "" {
		reason := "hook input exceeds 1 MiB limit; unchecked and denied because fail_closed is enabled"
		deny := helper.NativeDeny(product, eventName, reason) // 导出 judgeDenyFor
		if len(deny) > 0 {
			recordUncheckedDeny(spoolPath, string(product), eventName, instanceID, n)
			return deny, 0
		}
	}
	recordUncheckedGap(spoolPath, string(product), eventName, instanceID, n)
	return []byte("{}\n"), 1
}
```

`main.go` 超限分支改为 `out, code := oversizeDecision(...); os.Stdout.Write(out); return code`。`Envelope` 读取 `truncated`/`payloadChars`；helper 在工具授权路径对 `Truncated` 记录 `tool_data_classification_truncated` 且 `data_classes_coverage="truncated"`。

- [ ] **Step 4: 运行**

Run: `go test ./agent/cmd/axivow-agent/ -run 'TestOversize|TestRunHookCommandOversize' -v -race`
Run: `go test ./agent/internal/helper/ -run 'TestIngress|TestTruncated' -v`
Expected: PASS（既有 oversize 测试更新为新语义）。

- [ ] **Step 5: 提交**

```bash
git add agent/cmd/axivow-agent/hook_input.go agent/cmd/axivow-agent/hook_input_test.go \
  agent/cmd/axivow-agent/main.go agent/internal/helper/ingress.go agent/internal/helper/ingress_test.go \
  agent/internal/helper/dlp_classify.go
git commit -m "fix(agent): 超大/截断输入显式记录未检查，按 fail_closed 输出原生决策"
```

## Task 7: 冷启动 PID 解析移出同步路径

**Files:**
- Modify: `agent/internal/runtime/sessionmap.go`、`agent/cmd/axivow-agent/main.go:379-388`、`agent/internal/helper/server.go`（响应后后台解析）
- Test: `agent/internal/runtime/sessionmap_test.go`、`agent/internal/helper/watch_test.go`

**Interfaces:**
- Produces: `runtime.RecordHookSessionPID(spoolPath, sessionID, product string, pid int) error`（不枚举）；`runtime.ResolveSessionClientPID(spoolPath, sessionID, product string) error`；`runtime.ResolveSessionClientPIDContext(ctx context.Context, spoolPath, sessionID, product string) error`（枚举受 ctx 约束）；`RecordSessionPID` 保留并改为两者组合。
- Consumes: `enumerateSessionProcesses` 测试注入点保持不变。

- [ ] **Step 1: 写失败测试**

```go
func TestRecordHookSessionPIDDoesNotEnumerate(t *testing.T) {
	calls := fakeProcessEnumeration(t, []platform.Process{testProc(4242, 1, "node")})
	dir := t.TempDir()
	spool := filepath.Join(dir, "events.jsonl")
	if err := RecordHookSessionPID(spool, "s1", "claude-code", 4242); err != nil {
		t.Fatal(err)
	}
	if *calls != 0 {
		t.Fatalf("Hook 同步路径不得枚举进程表，实际 %d 次", *calls)
	}
	rec, err := LoadSessionPID(dir, "s1")
	if err != nil || rec.PID != 4242 || rec.PIDKind != PIDKindHook {
		t.Fatalf("记录错误: %+v err=%v", rec, err)
	}
}

func TestResolveSessionClientPIDWalksOnce(t *testing.T) {
	calls := fakeProcessEnumeration(t, []platform.Process{
		testProc(4242, 1, "node"),
		testProc(1, 0, "claude"),
	})
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	if err := RecordHookSessionPID(spool, "s1", "claude-code", 4242); err != nil {
		t.Fatal(err)
	}
	if err := ResolveSessionClientPID(spool, "s1", "claude-code"); err != nil {
		t.Fatal(err)
	}
	if *calls != 1 {
		t.Fatalf("后台解析应枚举一次，实际 %d", *calls)
	}
}
```

- [ ] **Step 2: 运行确认失败**

Run: `go test ./agent/internal/runtime/ -run 'TestRecordHookSessionPIDDoesNotEnumerate|TestResolveSessionClientPID' -v`
Expected: 编译失败。

- [ ] **Step 3: 实现**

把现有 `RecordSessionPID` 的枚举块拆出：

```go
func RecordHookSessionPID(spoolPath, sessionID, product string, pid int) error {
	return writeSessionPID(spoolPath, SessionPID{SessionID: sessionID, Product: normalizeSessionProduct(product), PID: pid, PIDKind: PIDKindHook, ObservedAt: time.Now().UTC()})
}

func ResolveSessionClientPID(spoolPath, sessionID, product string) error {
	baseDir := filepath.Dir(spoolPath)
	existing, err := LoadSessionPID(baseDir, sessionID)
	if err == nil && existing.EffectivePIDKind() == PIDKindClient && time.Since(existing.ObservedAt) <= SessionPIDMaxAge {
		return nil
	}
	if err == nil && existing.LastResolveFailedAt != nil && time.Since(*existing.LastResolveFailedAt) <= SessionPIDMaxAge {
		return nil
	}
	procs, enumErr := enumerateSessionProcesses()
	rec := SessionPID{SessionID: sessionID, Product: normalizeSessionProduct(product), PID: existing.PID, PIDKind: PIDKindHook, ObservedAt: time.Now().UTC()}
	if enumErr == nil {
		if client, ok := ResolveProductProcess(procs, rec.PID, rec.Product, SessionPIDMaxDepth); ok && client.PID > 0 {
			rec.PID, rec.PIDKind = client.PID, PIDKindClient
		}
	}
	if rec.PIDKind == PIDKindHook {
		failedAt := time.Now().UTC()
		rec.LastResolveFailedAt = &failedAt
	}
	return writeSessionPID(spoolPath, rec)
}
```

`RecordSessionPID` 改为 `writeSessionPID` + 原有即时解析语义（保留兼容）。`main.go` 的 `recordHookSessionPID` 改调 `RecordHookSessionPID`。helper 在 `handleHook` 写响应后：

```go
	if envelope.SessionID != "" && opts.SpoolPath != "" && opts.DeferPIDResolution {
		go func(sessionID string) {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			_ = runtime.ResolveSessionClientPIDContext(ctx, opts.SpoolPath, sessionID, string(product))
		}(envelope.SessionID)
	}
```

（`ResolveSessionClientPIDContext` 用 `context` 约束枚举；单飞 map 在 helper 内按 `product|session` 去重。）

- [ ] **Step 4: 运行**

Run: `go test ./agent/internal/runtime/ -run 'SessionPID' -v -race`
Run: `go test ./agent/internal/helper/ -run 'TestHookDecisionDoesNotEnumerate' -v`
Expected: PASS；基准测试见验收。

- [ ] **Step 5: 提交**

```bash
git add agent/internal/runtime/sessionmap.go agent/internal/runtime/sessionmap_test.go \
  agent/cmd/axivow-agent/main.go agent/internal/helper/server.go agent/internal/helper/watch_test.go
git commit -m "perf(agent): 冷启动进程表解析移出 Hook 同步决策路径"
```

## Task 8: 进程内策略缓存与 DetectorSet 复用

**Files:**
- Create: `agent/internal/runtime/policy_cache.go`
- Test: `agent/internal/runtime/policy_cache_test.go`
- Modify: `agent/internal/helper/server.go`（`Options.PolicyCache`、`handleHook`/`handleEvents`）、`agent/cmd/axivow-agent/main.go`（`runHelperCommand` 创建缓存）

**Interfaces:**
- Produces:

```go
type PolicyCache struct{ /* ... */ }
func NewPolicyCache(path string) *PolicyCache
func (c *PolicyCache) Bundle() PolicyBundle
func (c *PolicyCache) Detectors() DetectorSet
func (c *PolicyCache) Version() string
func (c *PolicyCache) RefreshIfChanged() (changed bool)
```

- 指纹：`size + mtimeNsec + inode`（Windows 退化为 `size + mtime`）；`maxAge = 30s` 强制重读。

- [ ] **Step 1: 写失败测试**

```go
func TestPolicyCacheReloadsOnVersionChange(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "policy.json")
	writeBundle(t, path, `{"version":"v1","runtime":{"version":"v1","mode":"observe"},"sensitive":{"version":"v1","mode":"observe"}}`)
	c := NewPolicyCache(path)
	if c.Version() != "v1" {
		t.Fatalf("首次读取版本 = %q", c.Version())
	}
	writeBundle(t, path, `{"version":"v2","runtime":{"version":"v2","mode":"block"},"sensitive":{"version":"v2","mode":"block"}}`)
	if c.Bundle().Version == "v1" {
		t.Fatalf("版本变化后必须重读")
	}
}

// writeBundle 写入缓存并用 Chtimes 保证 mtime 前进（规避文件系统秒级粒度）。
func writeBundle(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	next := time.Now().Add(time.Duration(len(body)) * time.Millisecond)
	if err := os.Chtimes(path, next, next); err != nil {
		t.Fatal(err)
	}
}

func TestPolicyCacheKeepsDetectorsForSameVersion(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "policy.json")
	writeBundle(t, path, `{"version":"v1","runtime":{"version":"v1","mode":"observe"},"sensitive":{"version":"v1","mode":"observe"}}`)
	c := NewPolicyCache(path)
	first := c.Detectors()
	for i := 0; i < 100; i++ {
		if got := c.Detectors(); len(got.Categories()) != len(first.Categories()) {
			t.Fatalf("同一版本 DetectorSet 不应变化")
		}
	}
	if c.reloads.Load() > 1 {
		t.Fatalf("30s 内同一指纹不应重复解析，reloads=%d", c.reloads.Load())
	}
}
```

- [ ] **Step 2: 运行确认失败**

Run: `go test ./agent/internal/runtime/ -run 'TestPolicyCache' -v`
Expected: 编译失败。

- [ ] **Step 3: 实现**

```go
package runtime

import (
	"os"
	"sync"
	"sync/atomic"
	"time"
)

const policyCacheMaxAge = 30 * time.Second

type PolicyCache struct {
	path string

	mu        sync.RWMutex
	fp        policyFingerprint
	bundle    PolicyBundle
	detectors DetectorSet
	loadedAt  time.Time

	reloads atomic.Int64
}

func NewPolicyCache(path string) *PolicyCache { return &PolicyCache{path: path} }

func (c *PolicyCache) Bundle() PolicyBundle {
	c.mu.RLock()
	fresh := !c.loadedAt.IsZero() && time.Since(c.loadedAt) < policyCacheMaxAge
	bundle := c.bundle
	c.mu.RUnlock()
	if fresh && bundle.Version != "" {
		return bundle
	}
	return c.reload()
}

func (c *PolicyCache) reload() PolicyBundle {
	c.mu.Lock()
	defer c.mu.Unlock()
	info, err := os.Stat(c.path)
	if err == nil {
		fp := fingerprintOf(info)
		if fp == c.fp && !c.loadedAt.IsZero() && time.Since(c.loadedAt) < policyCacheMaxAge {
			c.loadedAt = time.Now()
			return c.bundle
		}
		c.fp = fp
	}
	c.bundle = LoadPolicyBundle(c.path)
	c.detectors = c.bundle.Sensitive.DetectorSet()
	c.loadedAt = time.Now()
	c.reloads.Add(1)
	return c.bundle
}
```

`server.go`：`Options.PolicyCache *runtime.PolicyCache`；`handleHook`/`handleEvents` 用 `policy := opts.policyBundle()`（nil 缓存时回退 `LoadPolicyBundle`）。`runHelperCommand` 创建 `runtime.NewPolicyCache(cfg.PolicyCachePath())` 并传入。

- [ ] **Step 4: 运行**

Run: `go test ./agent/internal/runtime/ -run 'TestPolicyCache' -v -race`
Run: `go test ./agent/internal/helper/ -race`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
git add agent/internal/runtime/policy_cache.go agent/internal/runtime/policy_cache_test.go \
  agent/internal/helper/server.go agent/cmd/axivow-agent/main.go
git commit -m "perf(agent): helper 按指纹缓存策略与 DetectorSet，避免每请求解析"
```

## Task 9: Hook 上下文快照（W4 接口）

**Files:**
- Create: `agent/cmd/axivow-agent/hookcontext.go`
- Test: `agent/cmd/axivow-agent/hookcontext_test.go`
- Modify: `agent/cmd/axivow-agent/main.go`（`runHookCommand` 配置读取，优先快照）、`agent/cmd/axivow-agent/hookbudget.go`（从快照取预算/fail_closed）

**Interfaces:**
- Produces:

```go
type hookContext struct {
	Schema        string          `json:"schema"`
	PolicyVersion string          `json:"policy_version"`
	UpdatedAt     string          `json:"updated_at"`
	Offline       bool            `json:"offline"`
	FailClosed    map[string]bool `json:"fail_closed"`
	BudgetsMS     map[string]int  `json:"budgets_ms"`
}
func hookContextPath(policyCachePath string) string
func loadHookContext(path string) (hookContext, bool)
func effectiveHookSettings(configPath, policyCachePath string) (hookContext, bool) // false = 回退 YAML
```

- [ ] **Step 1: 写失败测试**

```go
func TestHookContextSnapshotAvoidsYAMLRead(t *testing.T) {
	dir := t.TempDir()
	ctxPath := hookContextPath(filepath.Join(dir, "policy.json"))
	writeJSON(t, ctxPath, `{"schema":"axivow.hook-context/v1","policy_version":"v1","offline":true,
		"fail_closed":{"claude-code":false},"budgets_ms":{"claude-code":2000}}`)
	loads := 0
	old := configLoader
	configLoader = func(string) (config.Config, error) { loads++; return config.Config{}, errors.New("should not load") }
	defer func() { configLoader = old }()

	hc, ok := effectiveHookSettings(filepath.Join(dir, "agent.yaml"), filepath.Join(dir, "policy.json"))
	if !ok || hc.BudgetsMS["claude-code"] != 2000 || loads != 0 {
		t.Fatalf("合法快照必须避免 YAML 解析: ok=%v loads=%d %+v", ok, loads, hc)
	}
}

func TestStaleHookContextFallsBackToYAML(t *testing.T) {
	// 快照 mtime 早于 agent.yaml → 必须回退 config.Load
}
```

- [ ] **Step 2: 运行确认失败**

Run: `go test ./agent/cmd/axivow-agent/ -run 'TestHookContext' -v`
Expected: 编译失败。

- [ ] **Step 3: 实现**

```go
var configLoader = config.Load

func effectiveHookSettings(configPath, policyCachePath string) (hookContext, bool) {
	path := hookContextPath(policyCachePath)
	hc, ok := loadHookContext(path)
	if !ok {
		return hookContext{}, false
	}
	snapshotInfo, err := os.Stat(path)
	if err != nil {
		return hookContext{}, false
	}
	if cfgInfo, err := os.Stat(configPath); err == nil && snapshotInfo.ModTime().Before(cfgInfo.ModTime()) {
		return hookContext{}, false
	}
	return hc, true
}
```

`main.go` 的 `runHookCommand`：先尝试快照；成功时用 `hc.BudgetsMS`/`hc.FailClosed`/`hc.Offline`，不再调用 `config.Load`；失败时走现有 YAML 路径。`hookBudget` 接受显式 `clientMS`，避免依赖 `*config.Config`。

- [ ] **Step 4: 运行**

Run: `go test ./agent/cmd/axivow-agent/ -run 'TestHookContext|TestStaleHookContext' -v -race`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
git add agent/cmd/axivow-agent/hookcontext.go agent/cmd/axivow-agent/hookcontext_test.go \
  agent/cmd/axivow-agent/main.go agent/cmd/axivow-agent/hookbudget.go
git commit -m "perf(agent): Hook 读取 W4 发布的配置快照，缺失时回退 YAML"
```

## Task 10: Kilo 双路径去重与超时契约

**Files:**
- Modify: `agent/mods/kilocode/plugin.js`（`fallbackCli` spawn 参数、`sendHookRequest` 请求头）、`agent/internal/helper/server.go`（读 `x-axivow-request-id`，decision 去重复用 Task 5）
- Test: `agent/internal/helper/request_dedup_test.go`、`agent/test/integration/kilocode_hook_test.go`

**Interfaces:**
- Consumes: `auditDeduper`、`Options`。
- Produces: helper 识别请求头 `x-axivow-request-id`（缺省用 `hashPayload(payload)`）；同 id 的决策写入与授权结果在 5 分钟内只处置一次；插件 fallback 调用 CLI 时带 `--no-helper`。

- [ ] **Step 1: 写失败测试**

```go
func TestDuplicateRequestIDProducesSingleDecision(t *testing.T) {
	// helper 收到两次相同 x-axivow-request-id 的 deny 请求；
	// spool 中 AxivowPolicyDecision 恰好 1 条，且两次 HTTP 响应仍都是 deny。
}

func TestKiloFallbackPassesNoHelper(t *testing.T) {
	// 读取 agent/mods/kilocode/plugin.js 源文本或执行导出测试，
	// 断言 spawn 参数包含 "--no-helper"。
}
```

- [ ] **Step 2: 运行确认失败**

Run: `go test ./agent/internal/helper/ -run 'TestDuplicateRequestID' -v`
Expected: FAIL（当前两条决策）。

- [ ] **Step 3: 实现**

插件：

```js
child = spawn(EXE_PATH, [
  "hook", "--agent", PRODUCT, "--event", envelope.event,
  "--config", CONFIG_PATH, "--no-helper",
], { stdio: ["pipe", "pipe", "ignore"] });
```

`sendHookRequest` 增加：

```js
const requestID = envelope.call_id || envelope.session_id + ":" + envelope.event + ":" + envelope.observed_at;
headers["x-axivow-request-id"] = requestID;
```

helper：`requestIDFor(r, payload)`，deduper TTL 5min；授权前检查 `allow`，被抑制时仍返回缓存的决策字节（进程内 LRU 存 `requestID → decision []byte`，上限 1024，TTL 5min），不重复调用授权/研判。

- [ ] **Step 4: 运行**

Run: `go test ./agent/internal/helper/ -run 'TestDuplicateRequestID' -v -race`
Run: `node --check agent/mods/kilocode/plugin.js`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
git add agent/mods/kilocode/plugin.js agent/internal/helper/server.go agent/internal/helper/request_dedup_test.go agent/test/integration/kilocode_hook_test.go
git commit -m "fix(agent): Kilo fallback 不再二次调用 helper，按 request-id 去重决策"
```

## Task 11: 配置规格交接、文档与验收

**Files:**
- Modify: `agent/CLAUDE.md`（W2 行为与配置说明）、`docs/architecture/agent-distribution-and-hooks.md`（预算/失败语义/审计契约）
- Modify（由配置整合任务执行，W2 只提交规格）：`agent/internal/config/config.go`、`configs/agent.yaml`
- Test: `agent/internal/config/config_test.go`（配置任务编写）

**Interfaces:**
- 提交精确 YAML 字段、默认值、校验规则（见设计决策 a/b）与 `integrationConfigKey` 映射（`claude_code` → `claude-code`）。
- 配置任务必须实现：`Runtime.Hook` 结构、`IntegrationsConfig` 各产品 `FailClosed`、`applyDefaults`、`Validate`（未知字段拒绝保持不变）。

- [ ] **Step 1: 写配置测试（交由配置任务执行，本任务只落规格与示例）**

```go
func TestRuntimeHookBudgetValidation(t *testing.T) {
	cfg := mustParse(t, `runtime: {hook: {decision_budget_ms: 500, observe_budget_ms: 600}}`)
	if err := cfg.Validate(); err == nil {
		t.Fatalf("observe_budget_ms 必须小于 decision_budget_ms")
	}
}
```

- [ ] **Step 2: 更新文档**

`agent/CLAUDE.md` 增加：三层预算推导、失败语义表、审计字段、`hook-context.json`、`runtime.hook.*` 与 `integrations.<product>.fail_closed`、W3/W4 接口指针。

- [ ] **Step 3: 运行配置测试（配置任务合入后）**

Run: `go test ./agent/internal/config/ -race`
Expected: PASS。

- [ ] **Step 4: 提交**

```bash
git add agent/CLAUDE.md docs/architecture/agent-distribution-and-hooks.md
git commit -m "docs(agent): W2 Hook 预算、失败语义与审计契约"
```

---

## 迁移与兼容

1. **旧配置**：无 `runtime.hook.*` 时全部取默认（`decision_budget_ms=0` 按产品推导；`observe_budget_ms=200`；`authorize_max_ms=500`；`response_reserve_ms=100`；`defer_pid_resolution=true`）。无 `integrations.<product>.fail_closed` 时视为 false。
2. **行为变化**：helper 离线且未显式 `fail_closed` 时，从「无条件 deny」变为「放行 + 缺口」。需要在发布说明中明确，并建议对高安全部署设置 `fail_closed: true`。observe 部署行为不变（本来就不应阻断）。
3. **hook-context 缺失**：CLI 回退 `config.Load`，功能完整，只是多一次 YAML 解析；W4 上线后自动生效。
4. **产品超时写入**：Claude Code/Cline 未写入客户端超时，使用 2000ms 目标预算；其他产品沿用现有 `hook_timeout_*`。若运维把 Kilo `hook_timeout_ms` 调到 200–799ms，仍可运行但研判预算会被压到下限并记录 `judge_budget_insufficient`；W5 安装时警告。
5. **Kilo 插件**：旧插件（未带 `--no-helper`）在新 helper 下仍可工作（请求去重兜底）；执行一次 `axivow-agent install --agent kilocode` 后完全生效。
6. **回滚**：设置 `runtime.hook.defer_pid_resolution: false` 恢复旧 PID 解析路径；回滚到旧二进制时新配置字段会被严格解析拒绝——必须先回滚配置再回滚二进制（发布说明注明）。

## 验收门槛

```bash
cd /Users/kye/Desktop/code/Axivow
gofmt -l agent                      # 必须无输出
go vet ./agent/...
go test ./agent/... -race -count=1
go build ./agent/cmd/axivow-agent
```

专项：

```bash
go test ./agent/internal/helper/ -run 'TestDeriveBudget|TestSlowAuthorization|TestDecideFailure|TestFailClosedFallback|TestDenyDecision|TestGapStorm|TestHandleHookHonorsRequestBudget|TestPolicyCache|TestDuplicateRequestID' -race -v
go test ./agent/cmd/axivow-agent/ -run 'TestHookBudget|TestHookContext|TestOversize' -race -v
go test ./agent/internal/runtime/ -run 'TestPolicyCache|TestSessionPID|TestRecordHookSessionPID' -race -v
```

断言：

- 慢授权回归：300ms 授权后端 + 1500ms 客户端预算 → 空决策（allow），无 gap；300ms 后端 + 400ms 预算 + observe → 放行 + `tool_authorization_timeout_observe` gap。
- observe helper 离线：stdout 无 deny，spool 无 `AxivowPolicyDecision`，有 gap。
- fail_closed helper 离线：stdout 为产品原生 deny，spool 恰好 1 条 decision（`action=denied`、`execution_status=enforced`（claude-code）/`emitted_deny`（其他））。
- 超限未检查：observe → `{}` + gap；fail_closed → 原生 deny + decision；两种都不得出现「无记录」。
- 去重：重复 request-id / 重复 gap 在窗口内只落一条；聚合记录带 `suppressed_count`。

性能（VM 实测，非单元基准）：

- Claude Code `PreToolUse` 小 payload 端到端 p95 ≤ 150ms（含进程启动）；helper 热路径 p99 ≤ 30ms。
- 新会话首个事件不再触发进程表枚举（`recordHookSessionPID` 后 spool session 记录 `pid_kind=hook`，helper 后台更新为 `client`）。
- 单元基准：`BenchmarkDeriveBudget` < 1µs；`BenchmarkPolicyCacheHit` < 5µs。

## 风险与需 VM 验证项

| 风险 | 影响 | 缓解/验证 |
| --- | --- | --- |
| Claude Code 对 exit 1 与 deny JSON 的组合行为 | 超限/错误路径可能显示误导性提示 | VM 实测 `PreToolUse` 退出码 1 + `{}`、退出码 0 + deny JSON |
| Kilo 插件 `--no-helper` 后失去 helper 的 Block 授权 | fallback 只在 helper 不可用时发生，且 gap 审计 | 集成测试模拟 helper 不可达 + fail_closed 两态 |
| helper 3s 重启窗口 + fail_closed=true | 每次重启可能短暂拒绝全部工具 | 文档建议默认 false；VM 用 `systemctl restart` 压测窗口行为 |
| 策略缓存 mtime 粒度 | 策略更新最长 30s 滞后 | W4 契约要求版本递增；30s 强制重读兜底 |
| 配置任务未合入前字段缺失 | 当前代码读取零值 | 所有读取带默认；Task 11 单独交付 |
| W3 分类接口未落地 | coverage 可能被误报 full | W2 stub 只返回 full/truncated，truncated 必写 gap |
| Windows inode/文件锁差异 | 指纹失效 | 指纹退化为 size+mtime；仅单元与 VM Windows 冒烟 |
| 去重缓存内存 | 长会话内存增长 | 上限 4096/8192 + TTL；`-race` 覆盖并发 |
| Backend 不消费 `data_classes_coverage` | 后端仍可能低估覆盖率 | 作为契约转交 Backend；W2 至少保证本地 gap 与字段存在 |

需在 VM（`10.211.55.9`）验证：真实 Claude Code/Codex 客户端的 Hook 超时与退出码语义、helper 重启窗口、Kilo 插件 fallback、超大 payload 客户端行为（1 MiB 边界）、冷启动首事件延迟。开发机只跑单元测试与构建。

## 自检

- 规格覆盖：预算（Task 1–3）、失败语义（Task 4）、审计（Task 5）、大输入（Task 6）、冷启动（Task 7）、策略缓存（Task 8）、W4 接口（Task 9）、超时契约与双处理（Task 10）、配置/文档（Task 11）、W3/W5/W6 契约（接口契约章节）。
- 占位符扫描：无 TBD/TODO；每个任务含 Files/Interfaces/测试代码/运行命令/提交命令。
- 类型一致性：`Budget`、`FailureTrigger`、`DecisionAudit`、`PolicyCache`、`hookContext` 在后续任务中名称与签名一致。
