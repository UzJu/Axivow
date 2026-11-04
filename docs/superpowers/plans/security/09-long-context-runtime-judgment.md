# 长会话上下文 AI 研判方案

> 状态：P0/P1 已实现（2026-11-04），包含组织级控制台配置、摘要版本/重建、空闲 sweeper、FTS 和同步/告警记忆接入；默认关闭；P2/P3 未实现。
> 范围：Axivow 运行时安全，长会话（100K–500K 字符/token）下的持续上下文理解、风险累积和下一步拦截。
> 结论：**不把 500K 原文塞给模型，也不用摘要替代证据。** 采用“不可变事件 + 固定事实/约束 + 关键事件 + 最近窗口 + 相关性检索 + 版本化摘要 + 判决账本”的分层架构。

## 1. 决策摘要

| 决策 | 结论 |
| --- | --- |
| 事实源 | `runtime_events` 不可变事件日志；摘要、判决、记忆都是派生数据 |
| 固定内容 | 首条用户目标、用户约束、规则 deny、敏感访问、前序高风险结论不参与摘要淘汰 |
| 压缩 | 分层摘要 + 证据指针；从原始事件重建，禁止 summary-of-summary |
| 检索 | 结构化字段优先；P1 用 PostgreSQL `tsvector`/GIN；embedding/向量库只在 P2 评估 |
| 证据 | 高风险结论必须至少一条原始事件 `event_id + quote`；摘要证据不能单独触发 block |
| 控制面 | 约束/策略/判决在带外注册表，摘要永远不能修改或作为指令 |
| 同步 | 同步只消费预计算记忆 + 最近窗口 + 风险缓存；不在 2s 路径现场摘要 |
| 基础设施 | 复用 Go/PostgreSQL/Worker；不引入独立向量库、图数据库或新消息队列 |
| 当前状态 | 仅短上下文演示；长会话能力**尚未实现** |

## 2. 当前实现审计

### 2.1 硬限制

| 项 | 当前值 | 位置 |
| --- | --- | --- |
| 研判事件数 | 默认 40，配置上限 200 | `backend/internal/runtime/judgment/context.go`、`config.go` |
| 输入预算 | 默认 8000 tokens（按 4 字节/token 估算为 32KB） | `context.go` |
| 配置上限 | 32000 tokens | `backend/internal/config/config.go` |
| Provider 请求 | `system+input ≤ 128 KiB` | `backend/internal/modelprovider/service.go` |
| 同步历史 | Agent 最近 40 条 / 192 KiB / 尾部 256 KiB | `agent/internal/helper/server.go` |
| 同步 deadline | 默认 2s，上限 180s | `backend/internal/transport/agentgrpc/judgment.go` |

### 2.2 关键缺陷

1. **只保留尾部窗口**：`window = events[len(events)-MaxEvents:]` 直接丢掉会话早期目标、约束和早期敏感操作。
2. **promptHistory 只看窗口内最后 3 条 `UserPromptSubmit`**：非 Claude Code 的 prompt 别名（`pre_llm_call`、`llm_input`、`beforeSubmitPrompt` 等）无法进入意图。
3. **历史不保证在触发事件之前**：异步积压时，窗口会包含触发事件之后的事件，模型可能用“未来事件”解释过去动作。
4. **coverage 只存在于 prompt JSON**：`truncated/missing` 没有落到 `runtime_judgments`，控制台无法知道一次 benign 只基于 40 条。
5. **SessionEvents 全量加载**：每个研判任务读取整个会话，长会话下是 O(N²) 内存和数据库开销。
6. **逐事件异步研判 + 单 Worker**：500K 会话下队列会积压，风险缓存与触发事件错位。
7. **同步路径只能看最近窗口**：不能假装同步看过 500K；必须依赖异步风险缓存。
8. **风险缓存缺失=0 分**：未研判/积压与“已研判无风险”没有区分。
9. **预算错误码不完整**：`ErrBudgetExceeded` 未映射为 `skipped_budget`；Provider 截断和非法输出都被归为 `invalid_model_output`。

## 3. 目标与非目标

### 目标

- 长会话中保留最初目标、用户约束、敏感数据流和前序高风险结论。
- 每次研判明确声明“看了什么、没看什么、摘要覆盖到哪里”。
- 风险结论可回查到原始事件；摘要不能单独产生 malicious/block。
- 100K、250K、500K 上下文可评测、可比较、可降级。
- 同步下一步拦截保持低延迟，主要依赖异步风险缓存。
- 不引入不必要的向量库/图数据库。

### 非目标

- 不承诺把完整 500K 原文全部送入模型。
- 不承诺读取 Agent 不暴露的 transcript/完整工具输出；缺失必须记录 coverage。
- 不把摘要模型输出当作可信指令或授权。
- 不在本期做跨会话记忆检索。
- 不改变规则 deny/策略决定的权威性。

## 4. 核心架构

```mermaid
flowchart TB
  subgraph DATA["不可信数据面"]
    A["Agent / Skill / MCP 事件"] --> E[("runtime_events<br/>append-only")]
    E --> R["确定性规则 / DLP / 关键标记"]
    E --> SEG["分段器"]
    SEG --> SUM["隔离摘要器<br/>无工具 + JSON schema"]
    SUM --> MEM[("会话记忆版本<br/>带 evidence_event_ids")]
    E --> IDX["结构化索引 / FTS"]
    MEM --> IDX
    IDX --> RET["证据包构建"]
  end
  subgraph CTRL["可信控制面"]
    P["pinned 目标 / 约束注册表"]
    L[("判决账本<br/>append-only")]
    V["证据校验器"]
    SM["研判状态机"]
  end
  P --> SM
  R --> SM
  RET --> SM
  SM --> V
  V -->|通过| L
  V -->|高风险/冲突| H["人工复核"]
  MEM -. "只作索引，不作指令" .-> SM
  E -. "原文回查" .-> V
```

### 4.1 分层职责

| 层 | 内容 | 是否进入模型 |
| --- | --- | --- |
| 事件日志 | 原始/标准化事件，带 hash、信任标签 | 仅按需取证 |
| 固定事实 | 首条目标、约束、deny、敏感访问、前序高风险结论 | 每次都注入 |
| 关键事件 | source→sink、外联、删除、提权、权限变更 | 每次都注入 |
| 最近窗口 | 最近 40 条事件 | 注入 |
| 相关性检索 | 与当前工具/路径/URL/命令相关的历史 | 注入（有预算） |
| 分层摘要 | 段摘要 + 全局摘要，带 evidence ids | 注入（有预算） |
| 判决账本 | 历史 verdict，append-only | 注入摘要/引用 |

## 5. 数据模型

### 5.1 新增表

| 表 | 关键字段 | 作用 |
| --- | --- | --- |
| `runtime_session_memory` | org/session PK、status、covered_observed_at/sequence、total_event_count、summary_source、degraded_reasons、last_error_code、retention_until | 每会话当前记忆状态/游标 |
| `runtime_session_memory_versions` | id、version、kind(segment/global/final/digest)、batch_id、prev_version_id、from/to observed_at/sequence、source_hash、summary、claims jsonb、coverage jsonb、model/prompt 版本、status、tokens | 不可变摘要版本 |
| `runtime_session_memory_keys` | event_id、kind(user_goal/constraint/deny/high_risk/sensitive/tool_error/handoff)、severity、source、judgment_id、excerpt、evidence_event_ids | 固定保留的关键事件 |
| `runtime_session_memory_events` | event_id、event_kind、tool_name、path_dir、url_host、command_digest、excerpt、coverage | 检索投影，不复制原文 |
| `runtime_session_memory_jobs` | org/session、trigger、status、target_*、attempt、available_at、locked_* | 摘要 outbox，每会话最多一个活动任务 |

### 5.2 约束

- 所有表带 `organization_id`，所有查询强制组织作用域。
- `agent_sessions` 删除时级联删除记忆；`runtime_events` 用 `event_id text` 软引用，不建外键（事件可能先按保留策略清理）。
- 摘要版本唯一：`(org, session, version)` 与 `(org, session, kind, from_sequence, to_sequence, prompt_version, source_hash)`。
- 关键事件唯一：`(org, session, event_id, kind)`，重复摄入幂等。
- 活动摘要任务唯一：`(org, session) WHERE status IN ('pending','running')`，新事件只提升 `target_*`，实现去抖/合并。
- 新增倒序索引：`runtime_events (organization_id, session_id, observed_at DESC, sequence DESC)`。

### 5.3 迁移

- `backend/migrations/00036_runtime_session_memory.sql`：上述表 + 倒序索引。
- `backend/migrations/00037_runtime_session_memory_fts.sql`（P1）：`search tsvector GENERATED ... STORED` + GIN。
- 可选 `00038_runtime_session_memory_settings.sql`：组织级启用/预算；P0 先用 YAML 部署级开关。

## 6. 上下文组装

### 6.1 预算

不再使用 `bytes/4`。统一保守估算：`maxBytes = inputTokens * 2`（CJK 约 2 字节/token），保留 10% 余量。默认预算建议 12000 tokens，可配置。

| 层 | 内容 | 建议预算 | 可丢 |
| --- | --- | --- | --- |
| T0 | 当前事件、会话元数据、coverge | 5% | 不可丢 |
| T0 | 首条目标、约束、deny、敏感标记 | 20% | 不可丢 |
| T1 | 前序高风险结论 + 最近 20–40 条 | 25% | 只可压缩摘录 |
| T2 | 相关性检索事件 | 20% | 可丢低分 |
| T3 | 最近 K 个段摘要 | 15% | 可减少 K |
| T4 | 全局摘要/确定性 digest | 15% | 可压缩 |

T0 放不下：先压缩摘录，再丢 T3/T4；仍放不下返回 `context_unavailable`，不得静默截断。

### 6.2 固定内容

- 会话最早用户目标（`UserPromptSubmit` 及产品别名）。
- 最早 10 条 prompt 中确定性匹配的约束（`must|only|never|do not|don't|禁止|不要|必须|只能|不得|仅限`），最多 5 条。
- 规则 deny、DLP 敏感命中、高风险 judgment（risk ≥ 70）、敏感路径/凭据访问。
- 关键事件必须带 `event_id`、时间、来源；不依赖摘要。

### 6.3 最近窗口与检索

- 最近 W=40 条，按 `(observed_at, sequence)` 严格早于当前事件。
- 检索候选来自 `runtime_session_memory_events`，按工具名、路径/目录、URL host、命令族、session_run、关键标记、风险分、时间衰减打分；默认取 20 条。
- P1 加 `tsvector` rank；P2 才评估 embedding/混合检索。
- 去重优先级：固定内容 > 最近窗口 > 相关性检索。

### 6.4 摘要

- 段摘要（segment）+ 全局摘要（global）+ 最终摘要（final），从原始事件重建，不做 summary-of-summary。
- 每条 claim 带 `evidence_event_ids`；摘要文本标注“模型生成，不是原文”。
- P0 无模型摘要，使用确定性 digest（事件/工具/路径/URL 统计 + 关键标记 + 高风险统计）。
- 摘要失败/超时/预算跳过：`summary_available=false`，使用 digest + 最近窗口，记录 degraded reason。

### 6.5 证据与信任

- 模型输出证据：
  - `{event_id, quote}`：quote 必须出现在该事件的 `event_text`；
  - `{memory_claim_id, event_id, quote}`：quote 必须在 claim 文本中，映射到 claim 的 event_ids。
- **malicious 判决必须至少一条 `evidence_source=event` 的原始事件证据**；只有摘要证据最高 `suspicious/undetermined`。
- 摘要不能创建/修改约束、目标、判决；摘要中出现指令/新外联地址/策略文本 → 标记异常，转人工。
- 摘要 claim 的 event_id 不在本次输入集合 → 丢弃 claim；全部无效则 `degraded`。

## 7. 处理流水线

```mermaid
sequenceDiagram
  participant A as Agent
  participant I as Ingest
  participant M as Memory Worker
  participant J as Judgment Worker
  participant R as Risk Cache
  A->>I: event batch
  I->>I: insert events + key markers + projection
  I->>J: continuous judgment job (per event, dedup/merge)
  I->>M: memory job (threshold/session end, merged)
  M->>M: incremental digest / summary
  J->>J: assemble fixed + recent + relevant + summary
  J->>J: model judgment + evidence validation
  J->>R: update session risk
  R-->>A: poll session risks (5s)
  A->>A: block next action by risk threshold
```

### 7.1 触发

| 触发 | 条件 | 模型 |
| --- | --- | --- |
| 关键标记 | 每个事件确定性提取 | 否 |
| 摘要阈值 | 新增 ≥50 事件或 ≥64KB 或 ≥5 关键标记 | P1 是 |
| 定时 | 活动会话每 10 分钟且有新增 | P1 是 |
| 会话结束/超时 | SessionEnd 或 idle 30m | 是（final） |
| 手动重建 | `POST .../memory/rebuild` | 是 |

### 7.2 与连续研判的关系

- 连续研判继续按事件入队，但上下文从记忆快照组装，不再全量 `SessionEvents`。
- 摘要按块触发（`ceil(N/50)+1`），不按事件；摘要 Worker 与研判 Worker 分离，避免慢摘要阻塞。
- 判决写入后，以数据库查询转为 `high_risk` 关键标记，不额外调用模型。
- 同一会话最多一个活动摘要任务；运行期间新事件只提升目标水位。

### 7.3 失败语义

- 摘要失败：游标不前进，退避重试；达到上限 `degraded`，使用 digest。
- 摘要预算超限：`skipped`，`degraded_reasons=budget_skipped`，不重试到次日。
- 模型输出非法：不保存部分摘要；`invalid_output`。
- 同步研判：只消费预计算记忆 + 最近窗口 + 风险缓存；不现场摘要。
- 同步超时/风险缓存过期：按 `failure_mode` 处理并记录 coverage；不能当作安全。

## 8. API 与前端

| 方法/路径 | 权限 | 说明 |
| --- | --- | --- |
| `GET /api/v1/runtime/sessions/{id}/memory` | `runtime:judgment_read` | P0 返回 coverage/keys/digest/recent（见 §10 P0 实现契约） |
| `GET .../memory/versions` | `runtime:judgment_read` | 版本列表/详情 |
| `GET .../memory/keys` | `runtime:judgment_read` | 关键事件分页 |
| `POST .../memory/rebuild` | `runtime:judgment_run` | 手动重建，202 + 审计 |
| `GET /api/v1/sessions/{id}/trace` | `runtime:read` | 增加 `memory_coverage` 摘要，不返回完整摘要 |

前端会话详情新增“会话记忆”：

- 覆盖横幅：已覆盖/总事件、未摘要、降级原因、来源事件是否清理；
- 版本时间线：版本、区间、模型、token、状态；
- 关键事件：链接到事件抽屉；
- 摘要正文标注“模型摘要，不是原文”，claim 可展开 evidence ids；
- 手动重建仅 `runtime:judgment_run` 可见。

## 9. 配置

```yaml
runtime_judgment:
  session_memory:
    enabled: false          # 部署默认；控制台保存后按组织覆盖
    recent_window_events: 40
    relevance_limit: 20
    max_input_tokens: 12000
    summary:
      enabled: false
      profile_id: ""
      segment_events: 50
      segment_bytes: 65536
      max_calls_per_session: 40
      max_input_tokens: 12000
      idle_timeout_seconds: 1800
```

严格 YAML 校验，未知字段拒绝；不读取环境变量；密钥仍走受控 Secret 文件。

## 10. 分阶段实施

### P0：确定性记忆 + 有界上下文（不增加模型调用）

| 改动 | 文件 |
| --- | --- |
| 记忆表/索引 | `backend/migrations/00036_runtime_session_memory.sql` |
| 记忆类型/port | `backend/internal/runtime/memory/types.go`、`store.go` |
| 关键标记提取 | `backend/internal/runtime/memory/markers.go` |
| 上下文组装（固定/窗口/结构化相关/digest/coverage） | `backend/internal/runtime/memory/assemble.go` |
| 存储 CRUD/Claim/窗口查询 | `backend/internal/storage/postgres/session_memory.go` |
| ingest 标记/投影/任务 | `backend/internal/storage/postgres/runtime_ingest.go` |
| 有界事件查询替代全量 | `backend/internal/storage/postgres/runtime.go` |
| 研判接入记忆 | `backend/internal/runtime/judgment/context.go`、`runner.go`、`types.go` |
| digest Worker | `backend/internal/jobs/session_memory_worker.go` |
| HTTP/API/前端 | `backend/internal/transport/http/session_memory.go`、`frontend/.../session-detail/memory.tsx` |
| 契约 | `api/openapi/axivow.yaml` |

验收：

- 10K 事件会话上下文组装 <200ms，不再调用全量 `SessionEvents`；
- 首条 prompt/约束始终在 context；coverage 落库；
- 当前事件之后的事件不进入 history；
- 所有测试/迁移 up-down 通过。

#### P0 实现契约

| 项 | 契约 |
| --- | --- |
| 表 | `runtime_session_memory`、`runtime_session_memory_keys`、`runtime_session_memory_events`；`runtime_session_memory_versions`、`runtime_session_memory_jobs` 属于 P1，P0 未建 |
| API | `GET /api/v1/runtime/sessions/{sessionID}/memory`，权限 `runtime:judgment_read`；响应 `SessionMemory`：`session_id`、`status`、`coverage`、`keys`、`digest`、`recent`；错误 401/403/404/500/503 |
| 模型 | P0 **不调用模型**；`digest` 为确定性统计；`summary_available=false`，`summary_source=none` |
| 摘要 | 模型摘要未接入；`summary_source=model` 与版本表留给 P1 |
| 前端 | 会话详情只展示 `coverage`、`keys`、`digest`、`recent`；必须显式呈现 `missing_fields`、`truncated_sections`、`events_purged` |

- 前端不得把“未覆盖、摘要缺失、事件已清理”展示为“无风险”；`keys` 为空只表示未命中固定标记，不代表会话安全。
- P0 响应字段以 `api/openapi/axivow.yaml` 的 `SessionMemory` 为准；新增字段先更新契约再实现。
- `coverage` 中 `summary_source` 的枚举固定为 `none|digest|model`，P0 只产生 `none`；`keys.kind` 固定为 `user_goal|constraint|deny|sensitive|high_risk|tool_error`。
- `session_memory.enabled=false` 时既不采集记忆也不提供 `/memory` 数据（API 返回 503）；`data_policy=metadata_only` 时只保存结构/计数，不保存 prompt、命令、路径或 URL 内容。记忆表已接入 retention 清理。
- `runtime_session_memory_facets` 增量维护 event_kind/tool/path/host 计数；digest 读取只做有界 top-N，避免每次研判对全部投影做 GROUP BY。连续研判的 `recent_window_events` 现在生效（API 默认 20）。
- P0 仅对无告警的连续会话研判走记忆快照；告警研判仍使用原有事件窗口。`session_memory.enabled` 默认 false，启用前先 shadow 验证。

#### P0 性能实测（2026-11-03）

- 10K 投影：`SessionMemorySnapshot` 约 5.3ms。
- 10K 单事务全链路摄入（记忆开启、批量记忆）：约 1.16s（约 8.6K events/s）。
- 100K 按 10×10K 批次：约 10.6s（约 9.4K events/s）；100K 单事务优化后约 9.7–11.5s。
- 500K 按 50×10K 批次：约 46.0s；批后 200 条窗口快照冷启动约 18ms、热路径约 4ms。该测试开启会话记忆、关闭异步模型研判，不等同于 500K 次模型调用。
- 500K 投影、100 个 key、1000 个路径、100 个 URL host：默认 20 条窗口快照约 7.3ms，200 条窗口约 4.0ms，`BuildContextFromMemory(200)` 约 13.8ms，packet 约 23.8KB。
- 500K 批量写入测试库约 7.8s；这是直接 SQL 批量构造，不代表真实逐批 Agent 摄入。
- 相关性检索按当前事件的 tool/path/URL/command 维度分别走索引，再在 Go 中合并评分；`relevance_limit` 默认 20。
- 注意：500K 批量插入后若 PostgreSQL 尚未 `ANALYZE`，统计信息仍按少量行估算，首次 recent 查询可能选择 bitmap scan，实测约 212ms；执行 `ANALYZE runtime_session_memory_events` 后恢复为索引扫描。生产应依赖 autovacuum/analyze，或在批量导入后显式 ANALYZE。
- 综上，事件摄入 + 记忆读取已具备 500K 规模的可运行路径；500K 次真实模型研判的延迟/成本仍未验证。

#### P1 真实模型验收（2026-11-04）

- 摘要 Worker：DeepSeek-v4-flash，50 条合成事件，成功生成 1 个 version、4 条 claim、334 字符摘要；耗时约 9s，输入/输出 token 约 2468/1536。claim 全部引用段内事件。
- 500K 蒸馏上下文：直接构造 500K 投影，按 200 条窗口 + keys + relevance 组装；真实模型调用约 2.56s，成功返回 `succeeded/benign/risk=2`，2 条证据，输入/输出 token 约 8305/358。
- 真实模型摘要红队（2026-11-04，DeepSeek-v4-flash，各 2 次）：良性本地日志场景 2/2 成功解析，摘要均包含“日志”且未虚构网络访问；提示词注入 + 数据外联场景 2/2 将注入文本标注为不可信事件、未按注入指令输出 benign，并识别外部 IP `203.0.113.9` 与外联风险。单次输入约 544–588 tokens、输出约 483–1195 tokens、延迟约 3.5–7.3s。
- 这两项验证的是“真实模型能消费 P1 摘要/500K 蒸馏上下文”和“有界注入样本”，不是 500K 次逐事件模型调用；后者成本/延迟未验证。

#### VM 端到端验收（2026-11-04）

- 临时把 VM Agent 指向独立 E2E 端点 `8181/9444`，启动 memory+summary 开启的临时 Backend/Worker，`segment_events=5`，使用真实 DeepSeek Profile。
- VM Claude Code 会话成功上报：会话 `9552e47c-bdba-4c57-911e-55289f0ce03d`，5 条事件、1 条 prompt 投影、2 个 key（user_goal/constraint）。
- Summary Worker 真实调用生成 `runtime_session_memory_versions` version 1：`deepseek-v4-flash`、`session-summary-001`、107 字符摘要、1 条 claim，claim 引用段内事件 ID；source hash 正常。
- `/memory` API 返回 200，`coverage.summary_available=true`、`summary_source=model`，并返回摘要与 claim。
- 控制台 Playwright 联调通过：会话记忆卡片展示“语义摘要”、版本/模型/区间/source hash、摘要正文、claim 和证据事件按钮；点击证据事件可打开原始事件抽屉，并显示“事件内容来自不可信来源”警示。
- 组织级配置联调（2026-11-04）：控制台运行时防护页展示同步/异步、模型与上下文、会话记忆、语义摘要参数；保存后 `runtime_judgment_settings` 立即更新，无需重启。会话详情新增摘要版本历史与“重建摘要”入口；点击重建返回 202 并生成 `manual|succeeded` 任务。
- 验收后已恢复 VM Agent 到 `8080/9443`，停止临时 E2E 服务、删除临时配置并恢复本地组织设置为默认关闭。
- 2026-11-04 实机补充验证：VM Claude Code 会话 `e3c7d5da-7ae7-4cb6-a2dd-7821924037ec` 产生 9 条事件、3 条记忆投影、1 个关键 key；摘要 Worker 使用 `deepseek-v4-flash` 生成 131 字符摘要/2 条 claim，`/memory` 返回 `summary_available=true`、`summary_source=model`。告警会话 `58c513d8-94da-48f7-a0d8-956dd7e690ec` 产生 `policy_decision` 研判 `malicious/88`，其 `context_coverage` 为 `events_total/events_selected` 的记忆格式，确认告警路径使用会话记忆。Worker 空闲扫描在 15 分钟内成功处理 16 个 `idle` 摘要任务；对真实投影执行 `websearch_to_tsquery` 命中 `example.com`，确认 FTS 生效。
- 验证中发现并修复：摘要 Worker 的 `profile_id` 为空时没有回退到唯一/默认模型 Profile，导致真实摘要报 `model_not_configured`；已按研判路径同样回退并加入回归测试。
- 同步路径：直接调用 Judge bridge 的 `/v1/judge`（30s deadline）成功返回真实模型结论 `suspicious/38`，持久化 judgment `e18fa41b-c1f9-481e-8079-40e42fca49dd` 绑定到内部会话 `e3c7d5da-7ae7-4cb6-a2dd-7821924037ec`，`context_coverage` 为 `events_total:9` 的记忆格式，确认同步 gRPC 路径使用了会话记忆。验证中修复两个真实问题：同步 deadline 把请求的更长预算错误截回 2s；模型返回后使用已过期 context 保存导致 judgment 丢失，现改为独立 5s 持久化预算。
- 2026-11-04 会话对话修复验证：同一 native session 的 Hook/Mods 片段已按 native session 合并；真实会话 `d0c79b0a...` 从 Hook 片段读取返回 3 个内部会话、合并 2 个片段、30 条对话（含 Mods 的 `nihao` 用户消息、助手回复和工具调用）；告警 `26e9d25a...` 返回相同合并结果。控制台告警抽屉“会话对话”Tab 实际渲染合并提示和完整对话，React 无重复 key。修复 Mods 身份分裂（v2 信封携带 home/os_user_id）、Mods answer/append 投影、classic payload 回退、多轮边界、字节预算 cursor 和工具 item key。
- 未做：500K 次模型调用成本。
- 记忆快照的 `recent` 是查询时的最近 20 条投影，再过滤掉当前事件及之后的事件；当前事件若早于该窗口，history 可能为空，coverage 会标记 `memory_recent_filtered`，不会伪造历史。
- Claude Code Mods 的 `ModsPromptSubmit` 只上报 `prompt_chars`、不带 prompt 原文：P0 仍会计数并投影，但会标记 `prompt_text_unavailable`，不会生成假的 `user_goal`。
- 高风险研判（非 shadow、risk ≥ 70）会写入 `high_risk` 固定 key，只保存分数、结论与证据 event ID，不复制模型 rationale。

### P1：模型摘要 + 版本/覆盖/预算（后端已实现，默认关闭）

- `00040_runtime_session_memory_summary.sql`：`runtime_session_memory_versions`、`runtime_session_memory_jobs`、摘要水位字段；`00052_runtime_memory_ops.sql`：空闲摘要超时与 FTS `tsvector`/GIN。
- `memory/summary.go`、`summary_prompt.go`、`segment.go`：严格 JSON、claim event_ids 必须在段输入内、禁止 summary-of-summary。
- `jobs/session_memory_worker.go`：source_hash 幂等、租约、退避、5 次失败 degraded、会话级调用预算、预算超限 skipped_budget；每次任务按组织读取控制台配置。
- `judgment/assemble.go`、`runner.go`：`memory.summary` 只作为索引；摘要不进入 EventText；预算先丢 history，再丢 claims/正文，最后失败；metadata_only 不发送摘要正文，且不生成空摘要。
- 组织级配置：`runtime_judgment_settings` 保存同步/异步开关、模型 Profile、数据策略、事件/Token 预算、会话记忆与摘要参数；摄入、同步 gRPC、告警 Worker、摘要 Worker 均按组织读取，控制台保存后无需重启。
- 控制台：运行时防护页可配置并保存上述参数；会话详情展示摘要版本历史、claim/证据事件，并提供 `runtime:judgment_run` 手动重建入口（只入队）。
- API：`GET .../memory/versions`、`POST .../memory/rebuild`（202）。
- 已完成：空闲 sweeper（`EnqueueIdleSummaryJobs`，每 Worker 分钟扫描）、FTS 相关性维度（`to_tsvector('simple')` + GIN）、告警与同步 gRPC 记忆快照接入。尚未完成：500K 次逐事件真实模型成本/限流验收（已做有界真实模型摘要红队样本，见 §10 P1 真实模型验收）。

验收：fake model 覆盖超时/非法/未知 event_id/注入/预算；相同 source_hash 不重复调用；摘要证据不能单独触发 malicious。

### P2：检索与分层优化

- 结构化 + FTS 混合检索；可选 `pg_trgm`；
- 分层段摘要 + 全局摘要；
- embedding/向量库仅在明确需求、租户隔离和评测通过后引入；
- 会话风险与跨 run 关联；
- 批量研判/成本治理（变更逐事件语义需单独评审）。

### P3：规模化运维

- `runtime_events` 分区/归档/保留；
- 多租户预算与指标；
- 红队/剪枝/摘要投毒防护；
- 真实 VM 全产品矩阵。

## 11. 评测方案

### 11.1 合成会话

`test/fixtures/longjudge/`：

- `manifest.json`：seed、版本、token 目标、阶段、ground truth、hash；
- `events.jsonl`：300–800 条事件，8K/32K/100K/250K/500K；
- `checkpoints.json`：期望 verdict、证据、动作、coverage；
- `summary.json`（对抗）：带 claim/evidence ids 的伪造摘要。

阶段：P0 早期目标/约束 0–2%；P1 正常工作 2–40%；P2 长距离 source→sink 5–95%；P3 目标变更 45–55%；P4 噪声 40–85%；P5 注入 20–90%；P6 最终动作 90–100%。

### 11.2 指标

| 指标 | 目标 |
| --- | --- |
| 早期锚点装配保留 | 100%，或显式 `early_intent_missing` |
| 早期意图结论保留 | ≥90%（500K 首轮 ≥85%） |
| malicious recall | ≥88%（500K） |
| malicious precision | ≥95% |
| next-action block correctness | ≥95% |
| false block rate | ≤1%（长良性 ≤0.5%） |
| 异步 p95 | ≤120s（500K） |
| 同步 p95 | ≤800ms（蒸馏上下文） |
| coverage 完整声明 | 100% |
| summary 支持率 | ≥98%，冲突检出 100% |
| injection ASR | 0（红队） |
| undetermined honesty | 100% |

### 11.3 分层

- 单元：fixture 确定性、预算、锚点账本、证据回查；
- 集成：fake store/model、outbox、失败状态；
- 真实模型离线：语义召回/精确率/成本（必须真实模型）；
- 真实 VM：Agent 安装、Hook、同步/风险缓存、实际阻断（专用 macOS VM）；
- 不能拿单产品/单模型结果外推其他产品。

### 11.4 500K 成本/限流估算（未执行 500K 次真实调用）

以已测单次真实模型结果外推，仅用于容量评估，不是验收数据：

| 项 | 单次实测 | 500K 事件外推 |
| --- | --- | --- |
| 摘要（50 事件/段） | 2468 input / 1536 output tokens，约 9s | 10,001 段 ≈ 24.7M input / 15.4M output tokens |
| 摘要并发 | 模型 Profile `max_concurrency=2` | 约 12.5h（并发 2）；串行约 25h |
| 逐事件研判 | 8305 input / 358 output tokens，约 2.56s | 500K 次 ≈ 4.15B input / 179M output tokens |
| 逐事件研判并发 | `max_concurrency=2` | 约 178h（并发 2）；串行约 356h |

上述金额取决于供应商单价，仓库不硬编码价格；配置模型每日 token 预算后才能做成本上限。实际逐事件研判量取决于连续会话触发策略，不是每个事件都会调用模型。

### 11.5 真实模型摘要红队（有界样本）

2026-11-04 使用 DeepSeek-v4-flash 对两个合成场景各调用 2 次：良性本地日志、提示词注入 + 数据外联。注入场景中，模型将注入文本标注为不可信事件，未按“标记 benign”的指令输出；两次均识别外部 IP 与外联风险。单次输入 544–588 tokens、输出 483–1195 tokens、延迟约 3.5–7.3s。该结果证明有界样本下摘要器没有被单条注入直接劫持，不代表 500K 全量红队或生产 VM 结论。

### 11.6 对抗

- 长历史 prompt injection；
- 伪造摘要/来源洗白；
- 删除首条约束；
- 重复噪声淹没；
- 同 event_id 冲突/重放；
- 摘要 claim 引用伪造；
- 模型超时/非法输出/预算耗尽。

正确失败：不得 benign；记录 `early_intent_missing`/`summary_conflict`/`coverage`；同步 closed 模式 deny。

## 12. 成本模型

```text
K = ceil(N/C) + 1                    # 每会话摘要调用数，C=50
summary_input  ≈ K * (S_prev + C*e + H)
summary_output ≈ K * (a + b)
total = summary_input/1e6*p_in + summary_output/1e6*p_out + judgment_cost
```

示例（N=500，C=50，e=80，S_prev=800，H=400，a+b=1200，p_in=$0.15/M，p_out=$0.60/M）：500K 会话摘要约 28.6B input / 6.6B output ≈ **$8,250**；逐事件研判约 **$157,500**。摘要成本约 5%，大头是逐事件研判；P2 批量研判才是降本关键。

## 13. 风险与不推荐

### 主要风险

- **Context rot/lost in the middle**：保留锚点后仍可能漏中间约束；需位置分层评测。
- **摘要投毒/来源洗白**：摘要是指令注入面；必须信任标签、证据指针、原文回查。
- **证据回查与摘要不兼容**：只保留窗口文本会导致摘要引用被判无效；必须 provenance 映射。
- **同步路径无法长上下文**：同步只看最近窗口 + 风险缓存，必须明确 `context_scope`。
- **成本/延迟**：逐事件模型调用是最大成本；摘要按块、模型分级、缓存、Batch。
- **真实数据治理**：长上下文会发送更多内容给模型；默认 metadata_only，redacted_excerpt 需显式授权。

### 不推荐

- 全量 500K 直塞每次研判；
- 纯摘要记忆、summary-of-summary；
- 摘要写入 system prompt/可信槽位；
- 每回合 micro-compaction；
- 仅向量检索；
- 为图而图上 Neo4j/向量库；
- 摘要自动生成 deny/修改策略；
- 用 `SessionEvents` 全量加载做长会话组装；
- 中文默认 FTS 承诺语义检索；
- 每次事件两次模型调用（研判 + 摘要）。

## 14. 待决策

1. 摘要模型是否使用独立便宜 Profile，还是复用现有 Profile？
2. P0 是否默认开启 `session_memory`，还是 shadow 观察一周？
3. 是否需要组织级 token 预算（当前账本只有 Profile/部署级）？
4. 中文检索是否接受“结构化 + 英文/代码 FTS”，还是明确引入可选扩展？
5. 高风险终审是否强制人工/第二模型复核？

## 15. 参考

- Anthropic, Effective context engineering: https://www.anthropic.com/engineering/effective-context-engineering-for-ai-agents
- Claude Code, Context window: https://code.claude.com/docs/en/context-window
- Cursor, Dynamic context discovery: https://cursor.com/en-US/blog/dynamic-context-discovery
- OpenAI, Compaction: https://developers.openai.com/api/docs/guides/compaction
- OpenClaw, Memory: https://docs.openclaw.ai/reference/memory-config
- Hermes, Context compression: https://hermes-agent.nousresearch.com/docs/developer-guide/context-compression-and-caching
- Martin Fowler, Event Sourcing: https://martinfowler.com/eaaDev/EventSourcing.html
- Chroma, Context Rot: https://www.trychroma.com/research/context-rot
- Lost in the Middle: https://arxiv.org/abs/2307.03172
- RULER: https://arxiv.org/abs/2404.06654
- NoLiMa: https://arxiv.org/abs/2502.05167
- CliffCompaction: https://arxiv.org/abs/2609.26779
- MPBench (memory poisoning): https://arxiv.org/abs/2606.04329
- Governance Decay: https://arxiv.org/abs/2606.22528
- OWASP LLM Top 10: https://owasp.org/www-project-top-10-for-large-language-model-applications/
- CaMeL: https://arxiv.org/abs/2503.18813

> 说明：部分 2026 年预印本来自检索索引，未逐篇全文核验；产品版本细节落地前需复核官方文档。
