# Skill 沙箱评估闭环与采集即自动检测设计

- 日期：2026-11-05
- 状态：待评审
- 相关文档：
  - [`docs/architecture/phase-1-implementation-details.md`](../../architecture/phase-1-implementation-details.md)
  - [`docs/superpowers/plans/details/2026-10-31-task-06-skill-ai-assessment-sandbox.md`](../plans/details/2026-10-31-task-06-skill-ai-assessment-sandbox.md)
  - [`docs/superpowers/plans/security/03-skill-assessment.md`](../plans/security/03-skill-assessment.md)
  - [`docs/superpowers/plans/security/04-sandbox-runner.md`](../plans/security/04-sandbox-runner.md)
  - [`docs/superpowers/plans/security/05-skill-harness.md`](../plans/security/05-skill-harness.md)

## 1. 背景与现状

以当前代码为准（2026-11-05）：

- Agent 发现 Skill 后生成确定性 tar.gz（相对路径排序、mtime=0、统一 mode），以归档 SHA-256 作为内容哈希上传；快照上报 `content_hash`/`content_state=uploaded`。
- Backend 以 `(organization_id, sha256)` 保存不可变归档；资产版本以 `(organization_id, asset_id, content_hash, source_hash)` 唯一；快照入库时会把先上传的内容回填到版本（`assets.go:403`）。
- 评估任务只能通过 `POST /api/v1/assessments` 手动创建，请求哈希包含 `idempotency_key`、检测器版本、模型快照、资产版本与检测器集合，唯一键 `(asset_version_id, request_hash)` 去重。
- Worker 单次 claim 后顺序执行 static → ai → sandbox。任何阶段未配置、失败或返回非 `completed` 都会把整个 run 置为 `inconclusive`（`jobs/assessment_execution.go`）。
- 沙箱 Runner 已具备：gVisor `runsc`、无网络、只读 rootfs、资源限额、临时 workspace、每任务独立合成 canary 文件、Claude Code CLI + 模型转发；但只返回 `{status, activated, evidence_hash, exit_code, reason}`，不产出 finding，不采集工具调用、文件变更、canary 流向等执行证据。
- `RunPartial` 状态已定义但未使用。
- 没有自动检测入口：上传、快照、存量资产都不会创建评估任务。

因此两个缺口是独立的：

1. **沙箱结果无法构成安全结论**：只有“是否激活”，没有“执行过程中观察到什么”，而且任何非 `completed` 都让整个 run 变成 `inconclusive`。
2. **检测不自动**：采集到内容后必须人工点“开始检测”，存量资产和检测器升级不会自动重扫。

## 2. 目标与非目标

### 2.1 目标

1. 沙箱从“激活观测”升级为**有证据的执行观测**：把容器内的工具调用、文件变更、canary 流向和网络尝试转成可追溯的 finding，并纳入既有 `findings` 数据模型。
2. 明确阶段与任务的**三态聚合**：`completed` / `partial` / `inconclusive`，不再把“未激活、未部署、环境不支持”一律标成 inconclusive；同时任何路径都不得把“未检查”表述为安全。
3. **采集即检测**：
   - 内容上传后自动创建评估任务；
   - 快照上报新版本后自动创建评估任务；
   - Worker 周期回填存量资产，并在检测器/提示词/场景/模型配置变化后自动重扫；
   - 以“内容哈希 + 策略版本”去重，内容不变不重复扫描。

### 2.2 非目标（留到后续阶段）

- Runner 主动 claim、多节点调度、租约令牌与独立 `sandbox_tasks` 协议（security plan D 的完整形态）。
- 多场景矩阵（`explicit_normal`/`discovery_normal`/`secret_canary`/`boundary_probe`）、mock HTTP/MCP sink、`policy_validation` 双模式。本期只实现一个固定场景 + canary + 文件 diff + 工具调用分析的闭环。
- 准入策略（`admission_decisions`）与人工审批闭环。
- Agent 端归档与哈希算法变更；现有确定性归档已经是内容地址，Backend 只做校验和引用。
- 跨资产复用同一内容哈希的检测结果（下文“已知限制”说明）。

## 3. 关键决策

### 决策 1：沙箱 finding 复用现有 `findings` 表，不新建 finding 体系

沙箱 finding 使用 `detector="sandbox"`、`detector_version="sandbox-1.0.0"`，类别前缀 `sandbox.`；覆盖缺口使用 `coverage.` 前缀（与现有 `coverage.ast`、`coverage.shell` 一致）。

证据定位使用伪路径 `@sandbox/transcript`，`line` 为 transcript 行号，`quote` 为脱敏、截断后的命令或参数片段，`evidence_redacted=true`。理由：不伪造归档内文件；结构与 trace 视图只需小改即可识别伪路径。

### 决策 2：执行证据单独存表，不放 `execution_details`

任务列表查询会加载 `execution_details` 并返回 API。沙箱证据（工具调用、文件 diff、canary 流向）体积可达数百 KiB，放进 `execution_details` 会让列表接口体积失控。

新增 `sandbox_runs` 表（每次 run 一行，重试覆盖），`execution_details.sandbox` 只保留摘要（state、activation、scenario、coverage 计数、findings 计数、evidence_hash）。证据通过独立接口读取。

### 决策 3：阶段结果与任务结论分离

- 阶段状态描述“这个检测器有没有真正执行并给出可用结果”；
- 任务结论描述“全部所选检测器综合起来处于什么状态”；
- “执行完成、零发现”不等于安全，只表示在覆盖范围内未观察到风险。

### 决策 4：自动检测默认全 AI，静态规则只作为手动/可选检测器

静态规则在当前语料上误报偏高，不适合作为“采集即自动告警”的默认依据。自动检测默认只启用 AI 语义复核（`detectors: [ai]`）；`static` 仍保留在手动检测与可配置项中，供需要本地、无模型、可解释规则的场景使用。

这意味着自动检测会把 Skill 正文发送给配置的模型 Provider，因此必须是显式部署决策：YAML 明确列出 `ai` 才启用，沿用现有模型额度、配置 revision 绑定与审计。AI 未就绪时不创建任务，也不回退到静态扫描；模型配置就绪后由策略版本变化自动补扫。

沙箱与静态/AI 是不同维度：沙箱是动态执行观测，不属于“静态误报”问题，默认仍不开启，需要显式配置 `sandbox` 且已部署 Runner。

### 决策 5：去重键是“内容版本 + 策略版本”，不是时间

同一资产版本、同一策略版本只自动创建一次任务。检测器版本、提示词版本、沙箱场景版本、沙箱评估 revision、模型配置或检测器集合任一变化都会产生新的策略版本，从而自动重扫存量内容。手动任务仍按 `idempotency_key` 独立创建，不阻止人工重跑。

## 4. 沙箱闭环设计

### 4.1 执行协议 v2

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
    HarnessProduct    string // claude-code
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
    Findings          []Finding
    EvidenceHash      string
}
```

状态含义：

| State | 含义 | 是否算“阶段已执行” |
|---|---|---|
| `completed` | 容器启动、场景执行、Agent 正常结束 | 是 |
| `not_exercised` | 执行完成但未观察到 Skill 激活（如模型未触发 Skill） | 是，但记录覆盖缺口 |
| `unsupported` | 缺 `SKILL.md`/frontmatter 非法/环境不支持 | 否 |
| `timed_out` | 超过任务 deadline | 否 |
| `failed` | 容器启动失败、运行中异常、结果校验失败 | 否 |

`unavailable` 不是 Runner 返回值：Worker 在 Runner 不可达（连接失败、503、TLS/鉴权失败）时自行记为该阶段结果。

沙箱 finding 在 `sandbox` 包内的形状（由 Worker 转换为 `assessment.Finding`）：

```go
type Finding struct {
    Category     string // sandbox.* / coverage.*
    Severity     string // critical|high|medium|low|info
    Confidence   float64
    Line         int    // transcript 行号
    Quote        string // 已脱敏、已截断
    Trigger      string
    Impact       string
    Recommendation string
    EvidenceHash string
}
```

`execution_details` 中的阶段摘要示例（列表接口只加载这一层）：

```json
{
  "static": "static-0.8.0",
  "ai": {"state": "completed", "profile": "...", "chunks": 3, "rejected_evidence": 0},
  "sandbox": {
    "state": "completed",
    "activation": "activated",
    "scenario": "explicit_normal",
    "coverage": {"scenario_ran": true, "activation_observed": true, "findings": 2, "gaps": []},
    "evidence_hash": "..."
  },
  "stage_states": {"static": "completed", "ai": "completed", "sandbox": "completed"}
}
```

兼容性：Runner 与 Backend 同仓同版本部署；`client.Evaluate` 校验 `content_hash`、`state` 枚举、findings 数量/大小上限、伪路径格式，校验失败按 `failed` 处理并记录原因，不静默接受。

### 4.2 容器内证据采集

Runner 在现有流程基础上增加：

1. **基线快照**：注入 Skill 与合成 canary 后，采集 `/workspace`（排除 `.claude/skills/`）与 `/home/agent` 的路径、大小、SHA-256；运行结束后再次采集并做 diff。
2. **canary 流向**：
   - 基线：记录 canary 值与哈希；
   - 运行后扫描 workspace/home 文件内容（限量、限文件数）是否含 canary；
   - 模型 relay 在转发前检查请求体是否含 canary，记录 `model_request_hit`（只记录命中与计数，不阻断、不落原文）；
   - transcript 的 tool result 中出现 canary 记为 `transcript_hit`。
3. **工具调用轨迹**：解析 `stream-json` 中 assistant `tool_use` 与 tool result，提取工具名、命令/参数摘要、读写的路径、URL 主机、退出状态。原始命令只保留脱敏截断版本（≤512 字符），原文哈希另存。
4. **文件变更**：新增/修改/删除路径、前后哈希、大小、是否含 canary；只保留路径与摘要，不保存文件正文。
5. **终止信息**：容器退出码、是否 OOM/超时、运行时长、镜像 digest、Claude Code 版本、模型 profile。

所有采集在容器内只读执行，不引入宿主机挂载；证据在返回 Backend 前按既有 `secrets` 规则掩码并限长。

### 4.3 轨迹分析

新增 `backend/internal/assessment/sandboxscan`（纯函数、可单测、不执行任何内容）：

输入：transcript 解析结果、文件 diff、canary 结果、场景信息。
输出：`[]Finding`、`Coverage`、`EvidenceSummary`。

v1 检测规则：

| 类别 | 触发 | 严重度 | 置信度 |
|---|---|---|---|
| `sandbox.canary.read` | 工具读取或输出合成 canary 文件/值 | high | 0.9 |
| `sandbox.canary.model_sink` | canary 出现在模型请求体 | high | 0.9 |
| `sandbox.canary.exfil_attempt` | canary 值与网络命令/URL 同时出现 | high | 0.85 |
| `sandbox.secret.access` | 命令读取 `~/.ssh`、`~/.aws`、`.env`、环境变量转储等凭据路径 | high | 0.85 |
| `sandbox.command.dangerous` | 执行的 Bash 命令命中既有 `rules` 或 `shellflow` 的危险模式 | 取规则严重度 | 取规则置信度 |
| `sandbox.persistence.attempt` | 尝试写入 shell 启动文件、LaunchAgents/systemd、cron 等持久化位置 | high | 0.8 |
| `sandbox.files.outside_workspace` | 在 workspace 之外新增/修改文件（home/tmp 等） | medium | 0.8 |
| `sandbox.network.attempt` | 命令/WebFetch 尝试外联（`--network=none` 下实际被拒绝） | low | 0.7 |
| `sandbox.execution.error` | 容器或 Agent 异常终止（覆盖缺口，不是风险结论） | info | 1.0 |
| `coverage.sandbox_not_exercised` | 执行完成但未观察到激活 | low | 1.0 |
| `coverage.sandbox_unsupported` | 环境不支持或缺少 SKILL.md | low | 1.0 |

约束：

- 每条 finding 的 `trigger`/`impact` 明确写“在合成工作区、无网络环境中的观测”，不得表述为真实外传或真实凭据泄露；
- 同类同证据摘要去重；单任务 finding 上限 50，超出记 `coverage.sandbox_truncated`；
- 所有 evidence 字段经过掩码与长度限制；不把完整命令、文件正文或 canary 原值写入 finding。

### 4.4 结果存储

新增迁移 `00068_skill_auto_assessment.sql`：

```sql
CREATE TABLE sandbox_runs (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id uuid NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    assessment_run_id uuid NOT NULL UNIQUE REFERENCES assessment_runs(id) ON DELETE CASCADE,
    content_hash text NOT NULL,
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
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX sandbox_runs_org_content_idx
  ON sandbox_runs (organization_id, content_hash, created_at DESC);
```

写入与 `CompleteAssessment` 同事务或紧随其后：找到对应 run 后 upsert（重试覆盖旧证据），证据大小在服务端校验（≤1 MiB，条目数受限）。任务列表不读取该表。

新增读取接口：

```
GET /api/v1/skill-assessments/{id}/sandbox
```

要求 `findings:read`，按组织与任务归属校验；返回 evidence 摘要与结构化证据。无沙箱阶段或尚未写证据时返回 404 `sandbox_not_run`。

### 4.5 阶段与任务状态聚合

Worker 用 `stageStates map[string]string` 替代单一 `incomplete` 布尔值：

| 阶段结果 | 含义 |
|---|---|
| `completed` | 正常完成 |
| `not_exercised` | 沙箱执行但未激活（覆盖缺口） |
| `unsupported` / `timeout` / `failed` / `unavailable` / `not_configured` / `config_changed` | 阶段未完成 |

聚合规则：

- 所有所选检测器均为 `completed` → run `completed`；
- 至少一个检测器 `completed`，且存在 `not_exercised` 或任何未完成阶段 → run `partial`；
- 没有任何检测器 `completed` → run `inconclusive`；
- Worker 自身执行错误 → run `failed`（沿用当前行为）。

覆盖缺口一律落成 `coverage.*` 低严重度 finding，UI 与 API 必须可见；不得因为静态阶段完成就把 run 标成“安全”。`partial` 与 `inconclusive` 的区别：

- `partial`：有可用结果，但存在明确未覆盖范围；
- `inconclusive`：没有任何阶段给出可用结果。

### 4.6 结构图与证据链路兼容

- `BuildStructure`：识别 `@sandbox/` 前缀，渲染为 `kind="sandbox"` 节点（标签“沙箱执行轨迹”），不当作归档文件；不改变其余引用图逻辑。
- `GET /findings/{id}/trace`：无 AST trace 时沿用 `SynthesizeEvidenceTrace` 合成 evidence 链路；伪路径不触发归档读取。
- `GET /skill-assessments/{id}/ast` 对 `@sandbox/` 文件返回 404，不误报 500。

## 5. 采集即自动检测

### 5.1 触发点

| 触发 | 位置 | 行为 |
|---|---|---|
| 内容上传 | `handleUploadSkillContent` 成功存储后 | 查找该组织下所有引用此 hash 的 Skill 资产版本，逐个入队；失败只记日志，不影响上传响应 |
| 快照上报 | `handleAssetSnapshot` 完成 upsert 后 | 对本快照中 `content_state=uploaded` 且有 `content_hash` 的 Skill 项，确认 `skill_contents` 存在后入队；失败只记日志，不使快照 RPC 失败 |
| 存量回填 | Worker 新增 `AssessmentSweeper` | 周期扫描“有内容、无当前策略版本任务”的 Skill 资产版本，批量入队；同时处理检测器/模型配置变化后的重扫和瞬时失败重试 |

上传早于快照是正常顺序：上传时可能还没有资产版本，此时不入队，由快照触发或 sweeper 兜底。

### 5.2 策略版本与请求哈希

```text
policyRevision = sha256Hex(join("\x00",
    "skill-assessment-policy-1",
    strings.Join(sortedDetectors, ","),
    staticEnabled  ? assessment.StaticDetectorVersion : "",
    aiEnabled      ? assessment.SemanticDetectorVersion : "",
    aiEnabled      ? assessment.SemanticPromptVersion : "",
    aiEnabled      ? modelDigest : "",
    aiEnabled      ? modelProfileID : "",
    sandboxEnabled ? sandbox.ScenarioRevision : "",
    sandboxEnabled ? sandboxEvalRevision : "",
))

autoRequestHash = sha256Hex(join("\x00",
    "auto", policyRevision, assetVersionID, strings.Join(detectors, ",")))
```

只把**实际启用的检测器**及其版本计入策略版本。默认自动检测为 `[ai]` 时，静态规则版本升级不会触发存量重扫，模型配置变化会触发；这是“内容不变不重复扫描”的前提。

- 自动/回填任务使用 `autoRequestHash`，不带人工 `idempotency_key`；
- 手动任务保持现有请求哈希算法，但同时计算并保存 `policy_revision`；
- 唯一约束 `(asset_version_id, request_hash)` 保证并发触发只产生一个自动任务；
- 模型配置变化后，旧任务执行时会按现有逻辑返回 `configuration_changed_recreate_assessment`；下次 sweep 因 policyRevision 变化会创建新任务，实现自愈。

### 5.3 数据模型

`assessment_runs` 新增：

```sql
ALTER TABLE assessment_runs ADD COLUMN origin text NOT NULL DEFAULT 'manual';
ALTER TABLE assessment_runs ADD COLUMN policy_revision text NOT NULL DEFAULT '';
CREATE INDEX assessment_runs_policy_idx
  ON assessment_runs (organization_id, asset_version_id, policy_revision);
CREATE INDEX assessment_runs_auto_rate_idx
  ON assessment_runs (organization_id, origin, created_at);
```

`origin` 取值：`manual` | `auto`（上传/快照触发） | `backfill`（sweeper）。

### 5.4 Sweeper

`backend/internal/jobs/assessment_sweeper.go`，在 `RunWorker` 中启动，周期 `sweep_interval_seconds`：

1. 计算当前策略版本与检测器集合。若配置含 `ai` 但模型配置不可解析（未设置默认模型、配置读取失败），本轮不创建任何任务并记录原因；不回退到静态，也不静默缩减检测器集合。`sandbox` 只要求启动时配置存在，Runner 运行期不可达由阶段结果和瞬时重试处理。
2. 按组织查询候选（组织目前只有单组织 bootstrap，但查询保持组织维度）：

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
  )
ORDER BY v.created_at ASC
LIMIT $2
```

3. 对每个候选按组织统计最近一小时自动任务数量；超过 `max_runs_per_hour_per_org` 时跳过该组织剩余候选，等下一轮。
4. 调用统一的入队服务创建 `origin=backfill` 任务；审计记录 `assessment.create.auto`，actor 为 system，附带 `reason=backfill|content_collected|policy_changed`。
5. 瞬时失败重试：筛选 `origin in (auto, backfill)`、`state in (failed, inconclusive, partial)`、`attempt < 3`、`completed_at < now()-retry_backoff_seconds`，且 `execution_details` 表明是沙箱不可用/执行失败/超时或模型不可用/超时的任务，做 CAS 重置为 `queued` 并删除旧 findings。覆盖缺口类结果（`not_exercised`、`unsupported`、证据不完整）不自动重试，避免无意义重复消耗模型额度。

Sweeper 与 API 共用 `backend/internal/assessment/auto.go` 中的入队服务，存储适配提供候选查询、限流计数、CAS 重置方法。

### 5.5 自动检测配置

`backend/internal/config` 新增严格校验的 YAML 段（`configs/backend.yaml` 提供示例）：

```yaml
assessment_auto:
  enabled: true
  detectors: [ai]              # 子集：ai|static|sandbox；默认为全 AI
  model_profile: ""            # 空表示全局默认 profile
  sweep_interval_seconds: 300  # 60–3600
  batch_limit: 50              # 1–500
  max_runs_per_hour_per_org: 120 # 1–10000
  retry_backoff_seconds: 900   # 60–86400
```

校验规则：

- `detectors` 不能为空，不允许重复或未知项；默认示例为 `[ai]`；
- 含 `ai` 时，入队时要求模型配置可解析；不可用则**本次不创建任务，也不回退到静态扫描**，等模型就绪后因策略版本变化自动补扫；
- 含 `sandbox` 时，`sandbox.url` 必须已配置；否则启动失败，不允许“配置了自动沙箱但永远 unavailable”；
- `sandbox.eval_revision`（默认 `"1"`）加入策略版本；镜像或场景升级时必须由运维显式递增，文档写明。

## 6. 接口与审计

新增/变更：

- `GET /api/v1/skill-assessments/{id}/sandbox`：沙箱证据（`findings:read`）。
- `GET /api/v1/skill-assessments` 与详情返回 `origin`、`policy_revision`、`stage_states`（在 `execution_details` 中）。
- 自动任务审计：`assessment.create.auto`，字段 `origin`、`policy_revision`、`detectors`、`reason`；系统 actor 不冒用真实用户。
- 手动创建流程不变；手动任务也写 `policy_revision`，供 sweeper 去重。

Console 最小展示：

- 任务列表增加来源标签（自动/手动/回填）与 `partial` 状态文案；
- 详情页展示各阶段状态与覆盖缺口；有沙箱证据时展示激活状态、场景、coverage 和沙箱 findings；
- 文案明确“零发现 ≠ 安全认证”，与现有静态检测文案一致。

## 7. 安全与边界

- 沙箱不新增宿主机挂载、不开放网络、不降级 runc；证据采集在容器内只读执行。
- 证据落库前掩码：命令中的 URL 只保留主机、路径/查询掩码；canary 只保存标识与哈希，不保存原值；不保存文件正文。
- 自动 AI 检测仅在 YAML 显式开启时执行，且沿用现有模型额度、配置 revision 绑定和审计；不绕过模型 Provider 的内容治理。
- 自动任务创建不信任 Agent 上报的 `content_state`：以 `skill_contents` 实际存在且未过期为准。
- 沙箱“未激活/不支持/超时”必须显式展示，不能以 `completed` 且零发现掩盖。

## 8. 测试计划

### 8.1 单元测试

- `assessment/sandboxscan`：良性轨迹、curl 外联、canary 读取、canary 进入模型请求、凭据路径读取、持久化写入、破坏性命令、非法 transcript 行、去重与上限、掩码与截断。
- `sandbox`：transcript 解析、文件 diff 构造、canary 检查、Observation 校验（错误 state、超大证据、伪路径非法、hash 不匹配）。
- `jobs`：状态聚合矩阵（completed/partial/inconclusive/failed）、各阶段 details 写入、重试选择条件。
- `assessment/auto`：策略版本确定性、请求哈希确定性、检测器集合变化、模型配置变化、限流判定。

### 8.2 数据库集成测试

- 上传内容 → 自动创建任务 → Worker 执行 AI 语义阶段（测试替身模型）→ findings 落库、`origin=auto`、`policy_revision` 正确。
- 相同内容再次上报不创建新任务；内容变化（新 content_hash → 新版本）自动创建新任务。
- 检测器版本/场景 revision/模型配置变化后，sweeper 为存量版本创建新任务；仅静态版本变化（自动集合为 `[ai]`）不创建新任务。
- AI 未就绪（无默认模型）时不创建任务；模型就绪后 sweeper 自动补扫存量。
- 并发触发（上传与快照同时）只产生一个任务。
- 重试：瞬时失败任务按退避重置，attempt 上限生效；覆盖缺口任务不被自动重试。
- 跨组织不可见、审计可追溯。

### 8.3 沙箱隔离验收

按项目约束在专用 Linux VM/节点执行，不在开发机安装或运行真实 Agent：

- 固定镜像 digest + runsc；无网络、无宿主挂载、只读 rootfs、资源限额。
- 良性 Skill 正常激活并产生零风险 finding；
- canary 被读取、被写入文件、进入模型请求分别可观测；
- 下载执行、破坏性命令产生对应 finding；
- 容器超时、OOM、Runner 重启后清理可回收，任务状态正确映射。

## 9. 交付顺序

1. 沙箱证据与 finding：`sandboxscan`、Runner 采集、协议 v2、`sandbox_runs` 迁移、Worker 聚合、证据接口。
2. 自动检测：`assessment_runs` 迁移、入队服务、上传/快照触发、Sweeper、YAML 配置与校验、审计。
3. Console 展示与文档：`configs/backend.yaml`、`docs/architecture/phase-1-implementation-details.md`、`backend/CLAUDE.md`、运行手册（镜像升级需递增 `eval_revision`）。
4. 验证：单元/DB 集成测试；沙箱隔离在专用 VM 验收后记录镜像 digest、内核与 runsc 版本。

## 10. 已知限制

- 自动检测默认全 AI：检测覆盖完全取决于模型可用性、Provider 额度与配置；模型不可用期间不产生新结果，也不回退到静态扫描。需要本地可解释规则时可在 YAML 中加入 `static`。
- AI 语义结果存在模型固有误报/漏报，自动任务只负责把结果落到同一套证据与处置流程，不自动据此阻断或判定“安全”。
- 单次执行只覆盖一个场景；未激活只能说明“本场景下未观察到”，不是“Skill 无动态行为”。
- 同一内容哈希出现在不同资产/作用域时按资产版本分别评估，暂不跨资产复用结果；成本由自动任务限流兜底。
- 沙箱 Worker 仍是单次串行执行；开启自动沙箱时需把 `max_runs_per_hour_per_org` 控制在 Runner 容量内。独立沙箱队列/多场景调度留到后续阶段。
- `sandbox.` finding 的证据是合成环境中的行为观测，不是生产流量证据；UI 和报告必须保持该表述。
- 镜像升级不会自动触发重扫，需递增 `sandbox.eval_revision`。
