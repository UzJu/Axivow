# 运行时检测灰度与回滚 Runbook

本文是 `docs/superpowers/plans/security/19-runtime-protection-completion-plan.md` P5.4/P5.5 中**运行时检测灰度与回滚部分**的运维执行说明。该计划中的审批中心（`ApprovalRequest`/`ApprovalGrant`）、工具与数据授权（`ToolGrant`）和 `AuthorizeRuntimeAction` 未实施且已于 2026-12-05 退役，不属于本文范围；运行时研判、Kill Switch、灰度与审计账本的现行契约以 `backend/CLAUDE.md` 和 [`runtime-detection-implementation-status.md`](runtime-detection-implementation-status.md) 为准。本文描述**如何**在真实环境按 S1–S4 放量，不代表已经完成生产灰度；实际放量必须在目标部署上按本文门禁逐阶段执行并留档。

## 1. 前置条件

- API/Worker/Gateway 已部署同一版本，迁移 `00068`–`00076` 已应用。
- `audit.export_dir` 在 API 与 Worker 共享卷上可写；`policy_signing.key_file` 两者一致。
- 至少一个已启用语义检测的组织，且 `runtime_judgment_settings.semantic_detection_enabled=true`。
- 已配置模型 profile；`detection_plan.mode` 初始为 `shadow`。
- 已启用 `runtime_detection_rollouts` 实验（见第 2 节）。
- 告警/审计保留策略已确认；灰度期间不要缩短审计保留期。

## 2. 实验与 arm

每个实验使用独立 `experiment_id`，按稳定键分桶：

```text
bucket = sha256(org_id + "\x00" + native_session_id + "\x00" + experiment_id) % 100
```

不要用 event ID 分桶。推荐范围：

| scope_kind | scope_value | 用途 |
|---|---|---|
| organization | 空 | 全组织对照 |
| agent_product | claude-code 等 | 单产品放量 |
| endpoint | endpoint UUID | 单端点诊断 |
| session_bucket | 0–99 | 精确桶 |

arm 语义：

| arm | findings | 告警 | 执行 |
|---|---|---|---|
| control_no_alert | 落库并标记 | 否 | 否 |
| shadow | 落库 | count_only / off，`shadow=true` | 否 |
| canary | 落库 | 按 projection | 按 bucket < percentage |
| primary | 落库 | 按 projection | 是 |

同一 experiment/scope 下可以有多条 arm 行，唯一键为
`(organization_id, experiment_id, scope_kind, scope_value, arm)`。每条 arm 必须用
`bucket_start`/`bucket_end`（0–99，含端点）划分会话；范围重叠会返回 409，
不能靠“后写覆盖”。例如 S1 的 control/shadow 并行对照：

| arm | bucket_start | bucket_end | percentage |
|---|---:|---:|---:|
| control_no_alert | 0 | 49 | 0 |
| shadow | 50 | 99 | 0 |

canary 的 `percentage` 仍是全局 bucket 比例，不是 arm 范围的一部分。若 canary
范围从 50 开始且 `percentage=25`，该 arm 的会话永远不会执行阻断；配置时必须
让 `percentage` 与 bucket 范围一起核对。

创建实验：

```bash
curl -sS -b cookies -H "X-CSRF-Token: $CSRF" \
  -H 'Content-Type: application/json' \
  -d '{"experiment_id":"runtime-exp-1","scope_kind":"organization","scope_value":"","arm":"control_no_alert","bucket_start":0,"bucket_end":49,"percentage":0,"alert_projection":"off","enabled":true}' \
  https://console.example/api/v1/runtime/detection-rollouts
```

## 3. 阶段门禁

### S1：control_no_alert vs shadow（建议 ≥ 2 周）

- control_no_alert 告警数必须为 0；shadow 只产生 `count_only`/`shadow=true` 记录，不得阻断。
- 每日核对：
  - `GET /api/v1/runtime/detection-quality?experiment=runtime-exp-1&arm=control_no_alert`
  - `GET /api/v1/runtime/detection-quality?experiment=runtime-exp-1&arm=shadow`
  - `GET /api/v1/runtime/detection-rollouts?experiment_id=runtime-exp-1`
- 通过条件：
  - control 告警数 = 0；
  - shadow 的 `would_block` 比例与人工复核一致；
  - 运行错误 = 0，低置信度高危 = 0；
  - 审计链 `GET /api/v1/audit/verify` 通过；
  - 抽样复核 evidence 逐字匹配 facts，无伪造证据。
- 未通过：修复检测/投影问题，保持 control/shadow，不进入 canary。

### S2：canary 5% → 10% → 25%

- 每次只调整 `percentage`，保持 `arm=canary`、`alert_projection=on`。
- 每档至少观察 24–72 小时，核对：
  - 实际阻断数与 `bucket < percentage` 一致；
  - 误报率（人工确认 false positive / 告警数）在预算内；
  - 告警量、模型 token、p95 延迟在预算内；
  - 未命中 bucket 的会话 `enforceable=false`。
- 任一门禁失败：将 `percentage` 降回上一档；必要时改 `arm=shadow`。

### S3：50% → 100% primary

- 50% 稳定后再到 100%；100% 前确认回滚脚本和 on-call 已就绪。
- 100% 后保留实验标记，至少一个保留周期；不要立即删除 rollout 行。

### S4：多产品

- 先按 `agent_product` scope 单产品放量（建议顺序：claude-code → codex → cursor/qoder → hermes → kilocode/cline/openclaw/deepseek-harness）。
- 每个产品必须已有 VM 阻断矩阵证据；`capabilities.pending_review` 的产品不得进入 canary。
- 单产品失败只回滚该产品 scope，不影响其他产品。

## 4. 回滚

按代价从低到高：

1. **降级 arm**：`arm=shadow` 或 `control_no_alert`，`percentage=0`；立即停止告警/执行。
2. **取消排队动作**：`POST /api/v1/actions/{id}/cancel`；已下发动作以 Agent 结果为准，不能伪报取消。
3. **关闭异步/同步检测**：组织设置 `semantic_detection_enabled=false` 或 `detection_plan.mode=shadow`；保留 findings 历史。
4. **全局回退**：发布上一版本策略/配置；不要删除审计事件。

回滚后必须：

- 记录 `experiment_id`/`arm`/时间/原因到变更单；
- `GET /api/v1/audit/verify` 校验链；
- 对实验态告警按 `experiment_id` 过滤，避免污染非实验统计；
- 复核 control 组告警仍为 0。

## 5. 验收记录

每次阶段变更至少保存：

- rollout 配置快照（GET 响应）；
- detection-quality 报告（按 arm/experiment/product）；
- 告警量、误报、token、p95 延迟；
- 审计链校验结果；
- 回滚演练记录（至少一次 arm 降级 + 一次 queued action 取消）。

没有这些记录，不得声称灰度通过。
