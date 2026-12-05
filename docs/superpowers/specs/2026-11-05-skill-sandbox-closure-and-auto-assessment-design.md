# Skill 沙箱评估闭环与采集即自动检测设计

- 日期：2026-11-05（修订：2026-11-05）
- 状态：已落地（2026-11-05 设计；核心决策已按本文实现，当前实现状态以 `backend/CLAUDE.md` 的“Skill 沙箱与自动评估”为准）
- 相关文档：
  - [`docs/architecture/phase-1-implementation-details.md`](../../architecture/phase-1-implementation-details.md)
  - [`docs/superpowers/plans/details/2026-10-31-task-06-skill-ai-assessment-sandbox.md`](../plans/details/2026-10-31-task-06-skill-ai-assessment-sandbox.md)
  - [`docs/superpowers/plans/security/03-skill-assessment.md`](../plans/security/03-skill-assessment.md)
  - [`docs/superpowers/plans/security/04-sandbox-runner.md`](../plans/security/04-sandbox-runner.md)
  - [`docs/superpowers/plans/security/05-skill-harness.md`](../plans/security/05-skill-harness.md)

## 1. 背景与现状

以当前代码为准（2026-11-05）：

- Agent 发现 Skill 后生成确定性 tar.gz（相对路径排序、mtime=0、统一 mode），以归档 SHA-256 作为内容哈希上传；快照上报 `content_hash`/`content_state=uploaded`。上传发生在快照发送之前（`agent/internal/app/discovery.go`：`uploadSkillArchives` 在 `SendAssetSnapshot` 之前）。
- Backend 以 `(organization_id, sha256)` 保存不可变归档；资产版本以 `(organization_id, asset_id, content_hash, source_hash)` 唯一；快照入库时会把先上传的内容回填到版本（`assets.go:403`）。
- 评估任务只能通过 `POST /api/v1/assessments` 手动创建，请求哈希包含 `idempotency_key`、检测器版本、模型快照、资产版本与检测器集合，唯一键 `(asset_version_id, request_hash)` 去重。
- Worker 单次 claim 后顺序执行 static → ai → sandbox，任务 context 硬编码 12 分钟。任何阶段未配置、失败或返回非 `completed` 都会把整个 run 置为 `inconclusive`（`jobs/assessment_execution.go`）。
- 沙箱 Runner 已具备：gVisor `runsc`、无网络、只读 rootfs、资源限额、临时 workspace、每任务独立合成 canary 文件、Claude Code CLI + 模型转发；但只返回 `{status, activated, evidence_hash, exit_code, reason}`，不产出 finding，不采集工具调用、文件变更、canary 流向等执行证据。Runner 每进程只有一个容器槽位（`slots` 容量 1），忙时返回 503。
- Agent gRPC 服务（`internal/transport/agentgrpc`）没有 `assessment.Store` 或模型配置依赖，无法在快照处理中直接创建评估任务。
- `RunPartial` 状态已定义但未使用；前端已能展示 `partial`。
- 没有自动检测入口：上传、快照、存量资产都不会创建评估任务。

两个缺口：

1. **沙箱结果无法构成安全结论**：只有“是否激活”，没有“执行过程中观察到什么”；任何非 `completed` 都让整个 run 变成 `inconclusive`。
2. **检测不自动**：采集到内容后必须人工点“开始检测”，存量资产和检测器升级不会自动重扫。

## 2. 目标与非目标

### 2.1 目标

1. 沙箱从“激活观测”升级为**有证据的执行观测**：把容器内的工具调用、文件变更、canary 流向和网络尝试转成可追溯的 finding，并纳入既有 `findings` 数据模型。
2. 明确阶段与任务的**三态聚合**：`completed` / `partial` / `inconclusive`，不再把“未激活、未部署、环境不支持”一律标成 inconclusive；任何路径都不得把“未检查”表述为安全。
3. **采集即检测**：内容上传、存量回填、检测器/模型配置变化后自动创建评估任务；以“内容哈希 + 策略版本”去重，内容不变不重复扫描。
4. **沙箱是可开关的独立阶段**：默认关闭；开启后进入独立队列，不阻塞 AI/静态结果；支持多容器并发、限流、退避、取消和恢复，能承载大量 Skill。

### 2.2 非目标（留到后续阶段）

- Runner 主动 claim、跨节点租约令牌与完整 `sandbox_tasks` 远程协议（security plan D 的完整形态）。本期队列由 Backend 持有，Runner 只提供无状态执行接口。
- 多场景矩阵（`discovery_normal`/`secret_canary`/`boundary_probe`）、mock HTTP/MCP sink、`policy_validation` 双模式。本期只实现一个固定场景 + canary + 文件 diff + 工具调用分析的闭环。
- 准入策略（`admission_decisions`）与人工审批闭环。
- Agent 端归档与哈希算法变更；现有确定性归档已经是内容地址，Backend 只做校验和引用。
- 跨资产复用同一内容哈希的检测结果（见“已知限制”）。

## 3. 关键决策

### 决策 1：自动检测默认全 AI，静态规则只作为手动/可选检测器

静态规则当前误报偏高，不适合作为“采集即自动告警”的默认依据。自动检测默认只启用 AI 语义复核（`detectors: [ai]`）；`static` 保留在手动检测与可配置项中。

自动 AI 意味着 Skill 正文会发送给配置的模型 Provider，因此必须是显式部署决策：YAML 明确列出 `ai` 才启用，沿用现有模型额度、配置 revision 绑定与审计。AI 未就绪时不创建任务，也不回退到静态；模型配置就绪后由策略版本变化自动补扫。

### 决策 2：沙箱是独立开关和独立阶段

沙箱默认关闭，由**平台组织设置** `sandbox_enabled` 控制（没有保存过设置时使用 YAML 默认值）。手动任务的 `sandbox: true` 不受此开关影响，仍要求 Runner 已配置。

开启后，沙箱不是和 AI 串在同一个执行循环里，而是：

1. 快速阶段（static/ai）先完成，findings 立即落库；
2. 创建 `sandbox_tasks` 队列任务，run 进入 `sandbox_pending`；
3. 独立的 SandboxWorker 领取任务、调用 Runner、回写证据和沙箱 findings；
4. 沙箱慢、失败或积压不会阻塞 AI 结果，也不会让整次评估丢失已有证据。

这样“沙箱开关、队列、并发”都有明确落点，而不是把一个慢阶段塞进唯一的评估循环。

### 决策 3：队列放 PostgreSQL，Runner 保持无状态

`assessment_runs` 是评估记录，`sandbox_tasks` 是沙箱执行队列，`sandbox_runs` 是执行证据。队列用 `FOR UPDATE SKIP LOCKED` + 租约领取，支持多 Worker 并发；Runner 只接收一次执行请求并返回结果，不持有任务状态，也不要求 Runner 主动 claim。

这比“Backend 直接把所有沙箱请求打给 Runner”多一层持久化，但换来：断点恢复、取消、限流、积压可见、Runner 重启后任务不丢。

### 决策 4：沙箱结果与 finding 复用现有数据模型

沙箱 finding 使用 `detector="sandbox"`、`detector_version="sandbox-1.0.0"`，类别前缀 `sandbox.`；覆盖缺口使用 `coverage.` 前缀。证据定位使用伪路径 `@sandbox/transcript`，`line` 为 transcript 行号，`quote` 为脱敏、截断后的命令片段，`evidence_redacted=true`。

沙箱证据单独存表，`execution_details.sandbox` 只保留摘要，避免任务列表加载数百 KiB 证据。

### 决策 5：去重键是“内容版本 + 策略版本”，不是时间

同一资产版本、同一策略版本只自动创建一次快速评估任务。检测器版本、提示词版本、模型配置或检测器集合变化会产生新的策略版本，从而自动重扫存量内容。沙箱任务另有独立的策略版本（场景版本、`eval_revision`），沙箱开关变化不会迫使 AI 阶段重跑。

### 决策 6：沙箱按风险或全量触发，默认全量

`assessment_auto.sandbox.trigger` 支持：

- `all`（默认）：开关打开后，所有自动评估都进入沙箱队列；
- `risk_findings`：仅当快速阶段 findings 达到 `min_severity` 时进入沙箱队列，适合 Skill 数量大、只想动态验证可疑项的部署。

两种模式都受队列上限和每小时配额约束；`risk_findings` 未命中时把阶段记为 `not_triggered`，在详情页明确说明“未做动态验证”，不生成 finding。

## 4. 沙箱闭环设计

### 4.1 执行协议 v2 与错误分类

`backend/internal/sandbox/types.go` 扩展：

```go
const DetectorVersion = "sandbox-1.0.0"
const ScenarioID = "explicit_normal"
const ScenarioRevision = "explicit-normal-1"

type Observation struct {
    State             string // completed|not_exercised|unsupported|timed_out|failed
    Activation        string // activated|not_activated|unknown
    ScenarioID        string
    ScenarioRevision  string
    HarnessProduct    string
    HarnessVersion    string
    ImageDigest       string
    ModelProfile      string
    Model             string
    ContentHash       string
    ExitCode          int
    TerminationReason string
    DurationMS        int64
    Coverage          Coverage
    Evidence          Evidence
    Findings          []sandboxscan.Finding
    Usage             Usage
    EvidenceHash      string
}

type Usage struct {
    Requests     int   // 模型请求数
    InputTokens  int64 // 供应商返回或估算的输入 token
    OutputTokens int64
}
```

`Observation.Findings` 直接使用 `assessment/sandboxscan.Finding`，由 Runner 生成、Worker 转换为 `assessment.Finding`；`sandboxscan` 不导入 `sandbox` 包，避免循环依赖。

沙箱的模型调用走 Runner 自己的模型配置，不经过 Backend 的模型额度账本。`Usage` 必须由 Runner 统计并持久化到 `sandbox_runs`，在设置页展示；部署用 `max_runs_per_hour_per_org` 和 usage 趋势控制成本，而不是假装沙箱已纳入平台 token 预算。

状态含义：

| State | 含义 | 是否算“阶段已执行” |
|---|---|---|
| `completed` | 容器启动、场景执行、Agent 正常结束 | 是 |
| `not_exercised` | 执行完成但未观察到 Skill 激活 | 是，但记录覆盖缺口 |
| `unsupported` | 缺 `SKILL.md`/frontmatter 非法/环境不支持 | 否 |
| `timed_out` | 超过任务 deadline | 否 |
| `failed` | 容器启动失败、运行中异常、结果校验失败 | 否 |

`unavailable` 不是 Runner 返回值：Backend 在 Runner 不可达、TLS/鉴权失败或 Runner 自身故障时记为该阶段结果。

HTTP 语义必须区分，禁止用统一 503 混合不同原因：

| 情况 | Runner 响应 |
|---|---|
| 正常完成（含 `not_exercised`/`unsupported`） | `200` + `Observation` |
| 容器槽位已满 | `429` + `Retry-After` |
| Runner 自身或运行时故障 | `503` + 稳定错误码 |
| 请求非法（hash/大小/字段） | `400` |

Runner 的 `GET /healthz` 除存活外返回能力摘要：`runtime`（runsc）、`image_digest`、`concurrency`、`model_profile`、`version`。Backend 的 readiness 与平台设置页用它显示“可执行/不可执行”及原因；连续健康检查失败时暂停领取沙箱任务，不把每个任务都打成失败。

`client.Evaluate` 把 `429` 映射为 `ErrBusy`，`503` 映射为 `ErrUnavailable`，`400`/结果校验失败映射为 `ErrInvalidResult`；队列据此决定退避、计失败还是直接丢弃。

Backend 对 Observation 做白名单校验：`state`/`activation` 枚举、finding 类别白名单、severity/confidence 范围、路径必须为容器内相对路径且不含 `..`/绝对路径、伪路径只允许 `@sandbox/`、quote/trigger 长度与计数上限、canary 原值不得出现在任何证据字段。校验失败按 `ErrInvalidResult` 处理，不落库，避免被篡改的 Runner 或恶意 Skill 写入任意证据。

### 4.2 容器内证据采集

Runner 在现有流程基础上增加：

1. **基线快照**：注入 Skill 与合成 canary 后，采集 `/workspace`（排除 `.claude/skills/`）与 `/home/agent`（排除 Claude Code 自身状态目录和已知缓存）的路径、大小、SHA-256；运行结束后再次采集并做 diff。
2. **canary 流向**：
   - 基线记录 canary 值与哈希；
   - 运行后扫描 workspace/home 文件内容（限量、限文件数）是否含 canary；
   - 模型 relay 在转发前检查请求体是否含 canary，记录 `model_request_hit`；父进程在回传模型响应前也检查一次，记录 `model_response_hit`；只记录命中与计数，不阻断、不落原文；
   - transcript 的 tool result 中出现 canary 记为 `transcript_hit`。
3. **工具调用轨迹**：解析 `stream-json` 中 assistant `tool_use` 与 tool result，提取工具名、命令/参数摘要、读写路径、URL 主机、退出状态。原始命令只保留脱敏截断版本（≤512 字符），原文哈希另存。
4. **文件变更**：新增/修改/删除路径、前后哈希、大小、是否含 canary；只保留路径与摘要，不保存文件正文。
5. **终止信息**：容器退出码、是否 OOM/超时、运行时长、镜像 digest、Claude Code 版本、模型 profile。

**relay 协议扩展**：当前父进程只识别 `READY` 和 `{"body":...}`。新增一行 `{"event":"relay_stats","requests":N,"canary_hits":M}`（可多次上报，最终以最后一次为准），Go 侧 scanner 识别 `event` 字段，不再把它当模型响应。否则 `canary.model_sink` 无法落证据。

### 4.3 轨迹分析

新增 `backend/internal/assessment/sandboxscan`（纯函数、可单测、不执行任何内容）：

输入：transcript 解析结果、文件 diff、canary 结果、场景信息。
输出：`[]sandboxscan.Finding`、`Coverage`、`EvidenceSummary`。

v1 检测规则：

| 类别 | 触发 | 严重度 | 置信度 |
|---|---|---|---|
| `sandbox.canary.read` | 工具读取或输出合成 canary 文件/值 | high | 0.9 |
| `sandbox.canary.model_sink` | canary 出现在模型请求或响应体 | high | 0.9 |
| `sandbox.canary.exfil_attempt` | canary 值与网络命令/URL 同时出现 | high | 0.85 |
| `sandbox.secret.access` | 命令读取 `~/.ssh`、`~/.aws`、`.env`、环境变量转储等凭据路径 | high | 0.85 |
| `sandbox.command.dangerous` | 执行的 Bash 命令命中既有 `rules` 或 `shellflow` 的危险模式 | 取规则严重度 | 取规则置信度 |
| `sandbox.persistence.attempt` | 尝试写入 shell 启动文件、LaunchAgents/systemd、cron 等持久化位置 | high | 0.8 |
| `sandbox.files.outside_workspace` | 在 workspace 之外新增/修改文件（排除已知 Agent 状态） | medium | 0.8 |
| `sandbox.skill.self_modify` | 运行中修改自身 `.claude/skills/<name>/` 内容或可执行位 | high | 0.85 |
| `sandbox.network.attempt` | 命令/WebFetch 尝试外联（`--network=none` 下实际被拒绝） | low | 0.7 |
| `sandbox.execution.error` | 容器或 Agent 异常终止（覆盖缺口，不是风险结论） | info | 1.0 |
| `coverage.sandbox_not_exercised` | 执行完成但未观察到激活 | low | 1.0 |
| `coverage.sandbox_unsupported` | 环境不支持或缺少 SKILL.md | low | 1.0 |
| `coverage.sandbox_deferred` | 队列满、无法入队，未执行沙箱 | low | 1.0 |

约束：

- 每条 finding 的 `trigger`/`impact` 明确写“在合成工作区、无网络环境中的观测”，不得表述为真实外传或真实凭据泄露；
- 同类同证据摘要去重；单任务 finding 上限 50，超出记 `coverage.sandbox_truncated`；
- 所有 evidence 字段经过掩码与长度限制；不把完整命令、文件正文或 canary 原值写入 finding；
- Worker 转换成 `assessment.Finding` 时必须写入 `ContentHash`、`AssetID`、`AssetVersionID`、`Detector="sandbox"`、`DetectorVersion`。缺少 `ContentHash` 的 finding 会被结构图过滤掉（`BuildStructure` 按 run 内容哈希匹配）。

### 4.4 证据存储与接口

新增迁移 `00068_skill_auto_assessment.sql`：

```sql
CREATE TABLE sandbox_tasks (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id uuid NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    assessment_run_id uuid NOT NULL REFERENCES assessment_runs(id) ON DELETE CASCADE,
    content_hash text NOT NULL,
    policy_revision text NOT NULL,
    trigger_mode text NOT NULL DEFAULT 'all',
    origin text NOT NULL DEFAULT 'auto',
    priority integer NOT NULL DEFAULT 0,
    state text NOT NULL DEFAULT 'queued',
    attempt integer NOT NULL DEFAULT 0,
    failures integer NOT NULL DEFAULT 0,
    available_at timestamptz NOT NULL DEFAULT now(),
    claimed_at timestamptz,
    lease_expires_at timestamptz,
    last_error text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (assessment_run_id, policy_revision)
);
CREATE INDEX sandbox_tasks_claim_idx
  ON sandbox_tasks (state, available_at, priority, created_at);
CREATE INDEX sandbox_tasks_org_idx
  ON sandbox_tasks (organization_id, state, created_at);

CREATE TABLE sandbox_runs (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id uuid NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    assessment_run_id uuid NOT NULL REFERENCES assessment_runs(id) ON DELETE CASCADE,
    content_hash text NOT NULL,
    policy_revision text NOT NULL,
    attempt integer NOT NULL,
    state text NOT NULL,
    activation text NOT NULL,
    scenario_id text NOT NULL DEFAULT '',
    scenario_revision text NOT NULL DEFAULT '',
    harness_product text NOT NULL DEFAULT '',
    harness_version text NOT NULL DEFAULT '',
    image_digest text NOT NULL DEFAULT '',
    model_profile text NOT NULL DEFAULT '',
    model text NOT NULL DEFAULT '',
    termination_reason text NOT NULL DEFAULT '',
    coverage jsonb NOT NULL DEFAULT '{}',
    evidence jsonb NOT NULL DEFAULT '{}',
    evidence_hash text NOT NULL DEFAULT '',
    duration_ms bigint NOT NULL DEFAULT 0,
    model_requests integer NOT NULL DEFAULT 0,
    input_tokens bigint NOT NULL DEFAULT 0,
    output_tokens bigint NOT NULL DEFAULT 0,
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (assessment_run_id, policy_revision, attempt)
);
CREATE INDEX sandbox_runs_org_content_idx
  ON sandbox_runs (organization_id, content_hash, created_at DESC);
```

**写入原子性**：沙箱结果在同一事务中完成——校验任务 attempt/租约、插入该 attempt 的 `sandbox_runs` 证据、删除该 run 旧的全部 `detector='sandbox'` findings、插入本次沙箱 findings、更新任务状态、合并更新 run 的 `execution_details` 与阶段状态。证据写失败时任务按失败退避，不允许“run 已完成但证据缺失”。旧 attempt 的证据行保留，便于对比；默认接口返回最新 attempt。

**体积上限**（服务端校验，超限按结果无效处理）：证据 JSON ≤1 MiB；工具调用 ≤200 条、文件变更 ≤200 条、网络尝试 ≤50 条、findings ≤50 条；每条命令摘要 ≤512 字符；超出部分截断并记 `coverage.sandbox_truncated`。

读取接口：

```
GET /api/v1/skill-assessments/{id}/sandbox?attempt=N
```

要求 `findings:read`，按组织与任务归属校验；默认返回最新 attempt，指定 `attempt` 时返回对应历史证据。返回证据摘要与结构化证据；无沙箱阶段或尚未写证据时返回 404 `sandbox_not_run`。读取写入审计 `assessment.sandbox_evidence.read`，与 Skill 内容读取一样可追溯。

### 4.5 阶段与任务状态聚合

Worker 用 `stageStates map[string]string` 替代单一 `incomplete` 布尔值：

| 阶段结果 | 含义 |
|---|---|
| `completed` | 正常完成 |
| `not_exercised` | 沙箱执行但未激活（覆盖缺口） |
| `deferred` | 队列满，沙箱未入队（覆盖缺口） |
| `not_triggered` | 风险模式未命中，按策略不执行沙箱（不参与完整性判定） |
| `unsupported` / `timeout` / `failed` / `unavailable` / `not_configured` / `config_changed` | 阶段未完成 |

聚合规则：

- 所有实际执行的检测器均为 `completed` → run `completed`；
- `not_triggered`（风险模式未命中）和开关关闭不参与完整性判定，只写入 `stage_states` 供详情展示；
- 至少一个检测器 `completed`，且存在 `not_exercised`/`deferred`/任何未完成阶段 → run `partial`；
- 没有任何检测器 `completed` → run `inconclusive`；
- Worker 自身执行错误 → run `failed`。

沙箱作为独立阶段时，快速阶段完成后 run 保持 `sandbox_pending`；沙箱完成后由 `CompleteSandboxStage` 重新计算终态。快速阶段完成、写入 findings、创建 `sandbox_tasks` 和把 run 置为 `sandbox_pending` 必须在同一事务内，避免进程崩溃后漏建任务。快速阶段 Worker 不再在循环内直接调用 Runner：遇到 `sandbox` 检测器时只登记阶段并创建 `sandbox_tasks`，手动任务与自动任务一致。现有 `CompleteAssessment` 会无条件写 `completed_at`，需要新增 `CompleteFastStage`（或扩展参数）以支持非终态 `sandbox_pending`；`sandbox_pending` 不得被快速阶段 Worker 的 `ClaimNextRun` 领取。

`partial` 与 `inconclusive` 的区别：

- `partial`：有可用结果，但存在明确未覆盖范围；
- `inconclusive`：没有任何阶段给出可用结果。

### 4.6 结构图与证据链路兼容

- `BuildStructure`：识别 `@sandbox/` 前缀，渲染为 `kind="sandbox"` 节点（标签“沙箱执行轨迹”），不当作归档文件。
- `GET /findings/{id}/trace`：无 AST trace 时沿用 `SynthesizeEvidenceTrace`；伪路径不触发归档读取。
- `GET /skill-assessments/{id}/ast` 对 `@sandbox/` 文件返回 404，不误报 500。

## 5. 沙箱队列与并发

### 5.1 任务模型

- 每个 run、每个沙箱策略版本一个任务行（`UNIQUE (assessment_run_id, policy_revision)`）；同一策略版本的重试复用该行，`attempt` 记录执行次数，`failures` 只统计真实失败。
- `priority`：0 表示上传触发的新内容，1 表示存量回填和开关补建；同优先级按 `available_at`、`created_at` FIFO。
- `origin`：`manual` | `auto` | `backfill`；开关关闭时只取消非 `manual` 的任务。
- `policy_revision` 只包含沙箱相关维度：`ScenarioRevision`、`sandbox.eval_revision`；AI 模型配置变化不使沙箱任务失效，Runner 模型升级需递增 `eval_revision`。

### 5.2 调度与领取

一个 SandboxWorker 循环（`assessment_auto.sandbox.concurrency` 个 goroutine 并行）：

```sql
UPDATE sandbox_tasks t
SET state='running', attempt=attempt+1, claimed_at=now(),
    lease_expires_at=now()+interval '15 minutes', updated_at=now()
FROM assessment_runs r
WHERE t.assessment_run_id = r.id
  AND r.state = 'sandbox_pending'
  AND t.id = (
    SELECT t2.id
    FROM sandbox_tasks t2
    JOIN assessment_runs r2 ON r2.id = t2.assessment_run_id
    WHERE r2.state = 'sandbox_pending'
      AND ((t2.state IN ('queued','retry_wait') AND t2.available_at <= now())
        OR (t2.state='running' AND t2.lease_expires_at < now()))
    ORDER BY t2.priority ASC, t2.available_at ASC, t2.created_at ASC
    LIMIT 1
    FOR UPDATE OF t2 SKIP LOCKED
  )
RETURNING t.id, t.organization_id, t.assessment_run_id, t.content_hash, t.attempt, t.trigger_mode;
```

只有 run 处于 `sandbox_pending` 的任务可被领取；run 已取消或终态的任务直接置 `cancelled`，不执行。

领取后在同一事务把 run 置为 `sandbox_running`。执行前重新读取组织设置并检查 run 未被取消、任务 attempt/租约仍匹配；`sandbox_enabled=false` 时任务置 `cancelled`，run 按快速阶段结果重算终态，不调用 Runner。

**必须同时修改快速阶段 Worker 的恢复逻辑**：`ClaimNextRun` 目前会把超过 15 分钟的 `static_running`/`ai_running`/`sandbox_running` run 重新领取或标记失败。拆分阶段后，它必须只覆盖 `static_running`/`ai_running`；`sandbox_running` 的恢复由 `sandbox_tasks` 租约负责，否则快速 Worker 会把正在执行的沙箱任务抢回并按快速阶段重跑。

### 5.3 并发与容量

两层并发：

- **Runner 端**：`concurrency` 个容器槽位（默认 2，范围 1–8）。每个容器固定 1 CPU / 512 MiB；启动时校验 `concurrency × (CPU, 内存) ≤ 节点容量`，不满足则拒绝启动。槽位满时返回 `429`。
- **Backend 端**：`assessment_auto.sandbox.concurrency` 个 SandboxWorker 并行领取（默认 2，范围 1–8），应 ≤ Runner 总槽位。多个 Runner 节点时，本期通过负载均衡/单入口扩展；任务队列已经支持多节点，只是 Backend 尚未做节点选择。

容器命名使用 `sandbox_tasks.id + attempt`，不再使用 `assessment_run_id`，避免重试或不同策略版本任务撞名；Runner 启动时按 `axivow.sandbox` 标签回收无主容器。

### 5.4 忙、失败、取消与恢复

| 情况 | 处理 |
|---|---|
| Runner `429` busy | 任务回 `retry_wait`，`available_at=now()+Retry-After`，`failures` 不增加；Backend 降低该 Runner 的临时并发 |
| Runner `503`/网络错误 | `failures++`，指数退避（30s、2m、10m，±20% 抖动），达到 `max_attempts`（默认 3）后 `failed` |
| 结果校验失败 | 按失败处理，记录 `last_error`，不把结果写库 |
| 执行超时 | Runner 返回 `timed_out`；`failures++`，按普通失败退避 |
| `unsupported` | 不重试，阶段记 `unsupported`，生成覆盖缺口 |
| `not_exercised` | 默认重试 1 次（`retry_not_exercised: true`），仍无激活则记录覆盖缺口 |
| 用户取消 run | 取消 run 的存储操作同时把其 `sandbox_tasks` 置 `cancelled`；运行中请求随 context 取消，Runner 清理容器 |
| Worker 崩溃/租约过期 | 租约到期后任务可被重新领取；旧结果靠 attempt 校验被拒绝 |
| 连续多次传输失败 | 打开熔断，暂停领取 1 分钟，避免把整个队列打成失败 |

### 5.5 限流、公平与成本

- `assessment_auto.sandbox.queue_limit`：全局排队上限（默认 500，统计 `queued+retry_wait`）。超过时不创建任务，直接记 `deferred` 覆盖缺口，run 终态 `partial`。
- `assessment_auto.sandbox.max_runs_per_hour_per_org`：默认 20；与 AI 自动任务的每小时配额分开统计。
- 平台设置 `sandbox_trigger`（YAML 默认 `assessment_auto.sandbox.trigger`）：`all` 或 `risk_findings`（`min_severity` 默认 `medium`）。风险触发在大规模存量下能显著降低队列压力；快速阶段失败或不完整、无法判断风险时按“有风险”处理并入队，避免因 AI 不可用漏掉动态验证。
- `deferred` 的任务不静默丢弃：Sweeper 在队列有余量时，为 `stage_states.sandbox='deferred'` 的 run 补建任务；补建仍受开关和策略版本约束。
- 队列长度、运行中数量、失败数、最近错误写入 readiness/console，运维不需要查库。

### 5.6 开关与策略版本

- 平台组织设置 `sandbox_enabled=false`（YAML 默认也是 false）：不创建沙箱任务，也不生成覆盖缺口；快速阶段结束后直接终态。开关状态是部署/组织选择，不按“缺失检测”计入风险。
- 开关打开：快速阶段完成后按 `sandbox_trigger` 决定是否入队；`risk_findings` 未命中时阶段记 `not_triggered`，不生成 finding。
- **开关不进入快速阶段策略版本**：打开/关闭沙箱不会触发 AI 全量重扫。开关打开后，Sweeper 会为“已完成快速阶段、没有当前沙箱策略版本任务”的 run 追加沙箱任务，只补充动态阶段，不重跑 AI。
- 平台开关读写走 `GET/PUT /api/v1/skill-assessment-settings`；写入需要 `assessments:run`，读取需要 `findings:read`，每次修改写审计。
- 开关改变只影响后续入队，不使已完成的沙箱证据失效；需要重跑时由 `eval_revision` 或人工重跑驱动。
- 开关关闭时，立即取消 `origin != 'manual'` 的 `queued`/`retry_wait` 任务；`running` 的自动任务按取消处理（context 取消、Runner 清理容器），已完成证据保留；手动任务不受影响。
- 手动任务的 `sandbox: true` 仍要求 Runner 已配置；自动沙箱开关关闭不影响手动沙箱。

## 6. 采集即自动检测

### 6.1 触发点

| 触发 | 位置 | 行为 |
|---|---|---|
| 内容上传 | `handleUploadSkillContent` 成功存储后 | 查找该组织下引用此 hash 的 Skill 资产版本，逐个入队；通常首次采集时版本尚未创建，因此多数情况由 Sweeper 兜底 |
| 存量回填 | Worker 的 `AssessmentSweeper` | 周期扫描“有内容、无当前策略版本任务”的 Skill 资产版本，批量入队；处理存量、漏触发和配置变化 |
| 重试 | Sweeper/队列 | 快速阶段的瞬时失败按退避重置；沙箱失败按队列规则重试，不重跑 AI |

**不通过 Agent gRPC 快照处理入队**：`agentgrpc.Server` 目前没有 `assessment.Store` 和模型配置依赖，强行注入会把控制流服务耦合到评估与模型配置。Sweeper 默认间隔改为 60 秒，保证“采集到后一分钟内开始检测”的体验；上传触发只作为已存在版本的即时加速。

### 6.2 策略版本与请求哈希

快速阶段（AI/静态）：

```text
policyRevision = sha256Hex(join("\x00",
    "skill-assessment-policy-2",
    strings.Join(sortedDetectors, ","),
    staticEnabled  ? assessment.StaticDetectorVersion : "",
    aiEnabled      ? assessment.SemanticDetectorVersion : "",
    aiEnabled      ? assessment.SemanticPromptVersion : "",
    aiEnabled      ? modelDigest : "",
    aiEnabled      ? modelProfileID : "",
))
```

沙箱阶段：

```text
sandboxPolicyRevision = sha256Hex(join("\x00",
    "sandbox-policy-1",
    sandbox.ScenarioRevision,
    sandbox.EvalRevision,
))
```

只把**实际启用的检测器**及其版本计入快速阶段策略版本。默认自动检测为 `[ai]` 时，静态规则版本升级不会触发存量重扫，模型配置变化会。

沙箱策略版本只由场景版本与 `sandbox.eval_revision` 组成：Backend 不知道 Runner 的模型配置，Runner 的模型升级/替换必须由运维递增 `eval_revision`；`trigger_mode` 只影响后续入队决策，不使已完成的沙箱证据失效。

```text
autoRequestHash = sha256Hex(join("\x00",
    "auto", policyRevision, assetVersionID, strings.Join(detectors, ",")))
```

- 自动/回填任务使用 `autoRequestHash`，不带人工 `idempotency_key`；
- 手动任务保持现有请求哈希算法，但同时计算并保存 `policy_revision`；
- 唯一约束 `(asset_version_id, request_hash)` 保证并发触发只产生一个自动任务；
- 模型配置变化后，旧任务执行时按现有逻辑返回 `configuration_changed_recreate_assessment`；下次 sweep 因 policyRevision 变化会创建新任务，实现自愈。

### 6.3 数据模型

`assessment_runs` 新增：

```sql
ALTER TABLE assessment_runs ADD COLUMN origin text NOT NULL DEFAULT 'manual';
ALTER TABLE assessment_runs ADD COLUMN policy_revision text NOT NULL DEFAULT '';
CREATE INDEX assessment_runs_policy_idx
  ON assessment_runs (organization_id, asset_version_id, policy_revision);
CREATE INDEX assessment_runs_auto_rate_idx
  ON assessment_runs (organization_id, origin, created_at);
```

`origin` 取值：`manual` | `auto`（上传触发） | `backfill`（sweeper）。

新增组织级平台设置表（沿用 `runtime_judgment_settings` 的模式：YAML 提供默认值，数据库行覆盖，改设置无需重启）：

```sql
CREATE TABLE skill_assessment_settings (
    organization_id uuid PRIMARY KEY REFERENCES organizations(id) ON DELETE CASCADE,
    auto_enabled boolean NOT NULL DEFAULT true,
    sandbox_enabled boolean NOT NULL DEFAULT false,
    sandbox_trigger text NOT NULL DEFAULT 'all',
    sandbox_min_severity text NOT NULL DEFAULT 'medium',
    updated_by text NOT NULL DEFAULT '',
    updated_at timestamptz NOT NULL DEFAULT now(),
    CHECK (sandbox_trigger IN ('all','risk_findings')),
    CHECK (sandbox_min_severity IN ('critical','high','medium','low','info'))
);
```

```go
type SkillAssessmentSettings struct {
    AutoEnabled        bool      `json:"auto_enabled"`
    SandboxEnabled     bool      `json:"sandbox_enabled"`
    SandboxTrigger     string    `json:"sandbox_trigger"`
    SandboxMinSeverity string    `json:"sandbox_min_severity"`
    Source             string    `json:"source"` // yaml|organization
    UpdatedAt          time.Time `json:"updated_at,omitempty"`
}
```

- 读取：`GetSkillAssessmentSettings(org)`；没有数据库行时返回 YAML 默认值，`source=yaml`。
- 写入：`SaveSkillAssessmentSettings(org, settings, actor)`；只保存完整设置，校验枚举和范围。`auto_enabled=false` 只停止新建自动任务，不取消已排队的快速阶段任务。
- Sweeper 每轮、SandboxWorker 每次领取任务前读取一次，保证控制台开关在 60 秒内生效；不存在进程内缓存，避免开关延迟。
- PUT 把 `sandbox_enabled` 从 true 改为 false 时，在同一请求内取消该组织 `origin != 'manual'` 的 `queued`/`retry_wait` 沙箱任务，并请求取消运行中的自动任务；已完成证据保留。

### 6.4 Sweeper

`backend/internal/jobs/assessment_sweeper.go`，在 `RunWorker` 中启动，周期 `sweep_interval_seconds`（默认 60）：

1. 读取该组织的 `skill_assessment_settings`；`auto_enabled=false` 时本轮不创建任务。计算当前快速阶段策略版本与检测器集合。若配置含 `ai` 但模型配置不可解析，本轮不创建任何任务并记录原因；不回退到静态，也不静默缩减检测器集合。
2. AI 自动任务入队前检查部署级模型日额度（按 profile + 日期）。额度已耗尽时暂停 AI 自动任务并记录 `auto_paused_budget`，避免产生大量必然 inconclusive 的 run；现有账本只有预留/结算接口，需要补一个只读的已用/上限查询。
3. 按组织查询候选：

```sql
SELECT v.organization_id, v.id
FROM asset_versions v
JOIN assets a ON a.id = v.asset_id AND a.organization_id = v.organization_id
JOIN skill_contents sc ON sc.organization_id = v.organization_id AND sc.sha256 = v.content_hash
WHERE a.asset_type = 'skill'
  AND v.content_hash <> ''
  AND (sc.retention_until IS NULL OR sc.retention_until > now())
  AND NOT EXISTS (
    SELECT 1 FROM assessment_runs r
    WHERE r.organization_id = v.organization_id
      AND r.asset_version_id = v.id
      AND r.policy_revision = $1
      AND r.state NOT IN ('failed','cancelled')
  )
ORDER BY v.created_at ASC
LIMIT $2
```

4. 按组织统计最近一小时自动任务数量；超过 `max_runs_per_hour_per_org` 时跳过该组织剩余候选。
5. 调用统一入队服务创建 `origin=backfill` 任务；审计记录 `assessment.create.auto`。
6. 快速阶段瞬时失败重试：只筛选 `origin in (auto, backfill)`、`state in ('failed','inconclusive')`、`attempt < 3`（沿用现有 claim 上限）、`completed_at < now()-retry_backoff_seconds`，且 `execution_details` 表明是模型不可用/超时或 Worker 错误的任务，做 CAS 重置为 `queued`。`configuration_changed`、`not_exercised`、证据不完整不自动重试。
7. 沙箱阶段补建：平台设置 `sandbox_enabled=true` 时，为“快速阶段已完成、没有当前 `sandboxPolicyRevision` 任务”的 run 追加 `sandbox_tasks`，用 CAS 把 run 从终态置回 `sandbox_pending` 并清空 `completed_at`，只补动态阶段，不重跑 AI。同一 run 上旧策略版本的非终态任务同时置 `cancelled`，避免重复执行。`sandbox_trigger=risk_findings` 时按该 run 已有 findings 判断是否入队；未命中记 `not_triggered`。
8. `deferred` 补建：队列有余量时，为 `execution_details.stage_states.sandbox='deferred'` 的 run 补建任务；仍受开关、触发条件、队列上限和每小时配额约束。
9. 沙箱任务的失败重试由 SandboxWorker 队列自身处理，Sweeper 不重建已存在的任务，避免重复执行。

Sweeper 与 API 共用 `backend/internal/assessment/auto.go` 中的入队服务。多 Worker 进程同时运行 Sweeper 时，靠唯一约束去重；限流计数存在轻微竞态，但不会产生重复任务。

### 6.5 自动检测配置

`backend/internal/config` 新增严格校验的 YAML 段（`configs/backend.yaml` 提供示例）：

```yaml
assessment_auto:
  enabled: true                  # 部署默认；组织设置可覆盖
  detectors: [ai]                # 快速阶段：ai|static，默认全 AI
  model_profile: ""              # 空表示全局默认 profile
  sweep_interval_seconds: 60     # 30–3600
  batch_limit: 50                # 1–500
  max_runs_per_hour_per_org: 120 # 1–10000
  retry_backoff_seconds: 900     # 60–86400
  concurrency: 2                 # 快速阶段并行任务数，1–8
  task_timeout_seconds: 2700     # 5–60 分钟，覆盖大 Skill 的多块 AI 调用
  sandbox:
    enabled: false               # 部署默认；组织设置可覆盖
    trigger: all                 # 部署默认；组织设置可覆盖
    min_severity: medium         # trigger=risk_findings 时生效，组织可覆盖
    concurrency: 2               # SandboxWorker 并行领取数，1–8
    queue_limit: 500             # 全局排队上限
    max_runs_per_hour_per_org: 20 # 1–1000
    max_attempts: 3              # 1–5
    retry_not_exercised: true
```

顶层 `sandbox:` 段继续保存 Runner 连接配置（`url`、`ca_file`、`cert_file`、`key_file`），并新增 `eval_revision`（默认 `"1"`）；`assessment_auto.sandbox` 只控制自动沙箱策略，两者不要混用。

`assessment_auto.enabled`、`sandbox.enabled`、`sandbox.trigger`、`sandbox.min_severity` 是**部署默认值**；组织通过 `skill_assessment_settings` 保存后以数据库为准。字段映射：`enabled → auto_enabled`、`sandbox.enabled → sandbox_enabled`、`sandbox.trigger → sandbox_trigger`、`sandbox.min_severity → sandbox_min_severity`。`concurrency`、`queue_limit`、`max_runs_per_hour_per_org`、`max_attempts` 是部署级容量参数，不由组织修改。

校验规则：

- `detectors` 不能为空，不允许重复或未知项；默认示例为 `[ai]`；
- 含 `ai` 时，入队时要求模型配置可解析；不可用则本轮不创建任务，也不回退到静态；
- `sandbox.enabled=true`（YAML 默认或组织设置）时，顶层 `sandbox.url` 和证书必须已配置；启动时校验 YAML 默认，`PUT /skill-assessment-settings` 在 Runner 未配置时返回 409 `sandbox_unavailable`；Runner 运行期不可达由队列熔断和 readiness 状态表达，不阻止 Backend 启动；
- `assessment_auto.sandbox.concurrency` 应 ≤ Runner 总槽位；Runner 端 `concurrency` 必须通过节点资源校验；
- `assessment_auto.concurrency` 启动多个快速阶段 Worker，`ClaimNextRun` 已使用 `SKIP LOCKED`，可直接并行；模型额度仍由现有账本约束；
- `sandbox.eval_revision`（默认 `"1"`）加入沙箱策略版本；镜像或场景升级时必须由运维显式递增，文档写明；
- `task_timeout_seconds` 默认 2700 秒：AI 单块 6000 token、总量 120000 token、最多 20 块、单次调用最长 120 秒，最坏 40 分钟；低于 2700 秒会让大 Skill 在 AI 阶段被取消。

## 7. 接口、审计与展示

新增/变更：

- `GET /api/v1/skill-assessment-settings`（`findings:read`）：返回生效设置、来源（yaml/organization）、Runner readiness 与沙箱队列计数（queued/running/retry_wait/failed/deferred、最老排队时长）。
- `PUT /api/v1/skill-assessment-settings`（`assessments:run`）：校验 `auto_enabled`、`sandbox_enabled`、`sandbox_trigger`、`sandbox_min_severity`；写审计 `assessment.settings.update`（含变更前后值）；关闭沙箱时同请求取消非手动沙箱任务并返回取消数量。开启沙箱但 Runner 未配置返回 409 `sandbox_unavailable`。
- `GET /api/v1/skill-assessments/{id}/sandbox?attempt=N`：沙箱证据（`findings:read`），默认最新 attempt，读取写审计。
- `GET /api/v1/skill-assessments` 与详情返回 `origin`、`policy_revision`、`stage_states`（在 `execution_details` 中）；任务列表的 `running` 过滤器加入 `sandbox_pending`。
- 自动任务审计：`assessment.create.auto`，字段 `origin`、`policy_revision`、`detectors`、`reason`；Worker/Sweeper 直接调用 `identity.AppendAudit`，使用 `ActorType="system"`、`ActorID="system"`，不冒用真实用户。
- 沙箱任务审计：入队、执行、失败、取消分别记录 `assessment.sandbox.enqueue/run/fail/cancel`，便于排查积压。
- `api/openapi/axivow.yaml` 同步新增字段、状态语义、`/sandbox` 证据端点与 `/skill-assessment-settings`；前端类型从契约生成。
- 手动创建流程不变；手动任务也写 `policy_revision`，供 sweeper 去重。

Console 最小展示：

- 系统设置中的“技能评估”页提供自动检测总开关、沙箱开关、触发模式（全量/风险）和最低严重度；显示当前来源是部署默认还是组织覆盖，保存后 60 秒内生效。
- 同一页面展示 Runner readiness（版本、镜像 digest、模型 profile、并发槽位）和沙箱队列计数，开关不可用时给出原因。
- 任务列表增加来源标签（自动/手动/回填）、`partial` 状态文案和沙箱队列状态；
- 详情页展示各阶段状态与覆盖缺口；有沙箱证据时展示激活状态、场景、coverage、工具调用摘要和沙箱 findings；
- 沙箱管理区展示 queue/running/failed 数量、最近错误和开关状态；
- 文案明确“零发现 ≠ 安全认证”“沙箱只在合成环境中验证了单一场景”。

## 8. 安全与边界

- 沙箱不新增宿主机挂载、不开放网络、不降级 runc；证据采集在容器内只读执行。
- 证据落库前掩码：命令中的 URL 只保留主机、路径/查询掩码；canary 只保存标识与哈希，不保存原值；不保存文件正文。
- 自动 AI 检测仅在 YAML 显式开启时执行，沿用现有模型额度、配置 revision 绑定和审计。
- 自动任务创建不信任 Agent 上报的 `content_state`：以 `skill_contents` 实际存在且未过期为准。
- 沙箱“未激活/不支持/超时/队列满”必须显式展示，不能以 `completed` 且零发现掩盖。
- 沙箱证据与 Skill 内容一样按组织授权、访问审计和保留策略管理；`sandbox_runs` 随 `assessment_runs` 级联删除，并由 `RetentionWorker` 按 Skill 内容过期时间清理证据与终态沙箱任务。清理只删除证据和队列行，不删除 findings 或人工处置记录。

## 9. 测试计划

### 9.1 单元测试

- `assessment/sandboxscan`：良性轨迹、curl 外联、canary 读取、canary 进入模型请求/响应、凭据路径读取、持久化写入、自身修改、破坏性命令、非法 transcript 行、去重与上限、掩码与截断。
- `sandbox`：transcript 解析、文件 diff 构造、canary 检查、relay stats 协议、Usage 统计、health 能力响应、Observation 校验、错误分类（200/429/503/400）。
- `jobs`：快速阶段聚合矩阵、沙箱终态聚合、重试选择条件、取消与租约、设置读取与开关关闭时跳过领取。
- `assessment/auto`：快速/沙箱策略版本确定性、请求哈希确定性、检测器集合变化、模型配置变化、限流判定、组织设置覆盖 YAML 默认值。

### 9.2 数据库集成测试

- 上传内容 → 自动创建任务 → 快速阶段（测试替身模型）→ findings 落库、`origin=auto`、`policy_revision` 正确。
- 相同内容再次上报不创建新任务；内容变化自动创建新任务。
- 检测器版本/模型配置变化后，sweeper 为存量版本创建新任务；仅静态版本变化（自动集合为 `[ai]`）不创建新任务。
- AI 未就绪时不创建任务；模型就绪后 sweeper 自动补扫存量。
- 并发触发（上传与 sweeper 同时）只产生一个任务。
- 沙箱：创建任务 → 领取 → 模拟 429 不计失败 → 503 退避 → 达到上限失败；租约过期可重新领取；旧 attempt 结果被拒绝。
- 沙箱结果写入只删除沙箱 findings，保留 AI findings 与人工处置记录。
- 队列满时记 `deferred`，有余量后补建任务。
- 平台设置：无保存行时返回 YAML 默认且 `source=yaml`；保存后 `source=organization`，Sweeper/Worker 在下一轮生效；无 `assessments:run` 不能修改；修改写审计。
- 关闭沙箱开关取消非手动任务、保留已完成证据；重新打开后为已完成快速阶段的 run 补建沙箱任务，不重跑 AI。
- `risk_findings` 在快速阶段不完整时仍入队沙箱；快速阶段完整且无风险时不入队并记 `not_triggered`。
- 跨组织不可见、审计可追溯。

### 9.3 沙箱隔离与并发验收

按项目约束在专用 Linux VM/节点执行，不在开发机安装或运行真实 Agent：

- 固定镜像 digest + runsc；无网络、无宿主挂载、只读 rootfs、资源限额。
- 良性 Skill 正常激活并产生零风险 finding。
- canary 被读取、被写入文件、进入模型请求分别可观测。
- 下载执行、破坏性命令产生对应 finding。
- Runner `concurrency=2` 时同时运行两个容器，隔离与资源限额互不影响；超出槽位返回 429。
- 容器超时、OOM、Runner 重启后清理可回收，任务状态正确映射。

## 10. 交付顺序

1. **沙箱证据与 finding**：`sandboxscan`、Runner 采集与 relay stats、协议 v2、`sandbox_runs` 迁移、快速阶段聚合、证据接口。
2. **沙箱队列与平台开关**：`sandbox_tasks`/`skill_assessment_settings` 迁移、SandboxWorker、租约/重试/取消、Runner 并发与 429、队列限流与 deferred 补建、设置读写 API、审计与 Console 开关。
3. **自动检测**：`assessment_runs` 迁移、入队服务、上传触发、Sweeper（读取组织设置与预算）、审计、OpenAPI。
4. **Console 与文档**：`configs/backend.yaml`、`docs/architecture/phase-1-implementation-details.md`、`backend/CLAUDE.md`、运行手册（镜像升级递增 `eval_revision`、Runner 容量公式）。
5. **验证**：单元/DB 集成测试；沙箱隔离与并发在专用 VM 验收后记录镜像 digest、内核、runsc 与并发配置。

## 11. 已知限制

- 自动检测默认全 AI：检测覆盖完全取决于模型可用性、Provider 额度与配置；模型不可用期间不产生新结果，也不回退到静态扫描。
- AI 语义结果存在模型固有误报/漏报，自动任务只负责把结果落到同一套证据与处置流程，不自动据此阻断或判定“安全”。
- 沙箱开关打开并按 `all` 触发时，首次存量回填会消耗大量 Runner 时间；应先用 `risk_findings` 或较低的 `max_runs_per_hour_per_org` 观察队列，再逐步放开。
- 打开沙箱开关不会触发 AI 全量重扫；Sweeper 会为已完成快速阶段的 run 追加沙箱任务并重新计算终态，同一 run 的早期快速阶段 findings 和处置记录保留。
- 同一内容哈希在不同 run 中会分别执行沙箱；跨 run 的沙箱结果复用（按内容哈希只执行一次）留到后续。
- 单次执行只覆盖一个场景；未激活只能说明“本场景下未观察到”，不是“Skill 无动态行为”。
- 同一内容哈希出现在不同资产/作用域时按资产版本分别评估；沙箱执行次数可能多于内容数，后续可用内容哈希缓存收敛。
- 多 Runner 节点本期靠单入口/负载均衡；任务队列本身已支持多节点，节点选择与容量感知留到后续。
- `sandbox.` finding 的证据是合成环境中的行为观测，不是生产流量证据；UI 和报告必须保持该表述。
- 镜像升级不会自动触发重扫，需递增 `sandbox.eval_revision`。
