# LongJudge 可执行评测

本包在 `test/fixtures/longjudge` 的合成长会话夹具上执行**确定性**上下文装配与证据规则评测。它不调用真实模型、不连接 PostgreSQL、不启动 Worker，也不修改 Backend 生产代码。

> **重要边界**：这里证明的是“压缩后关键事实/证据是否被正确保留、错误 claim 是否被拒绝”的规则与装配行为，**不是真实模型在 100K/250K/500K 上下文下的准确率**。语义召回率、精确率和摘要保真度必须另用真实模型评测。

## 目录

```text
test/longjudge/
├── README.md
├── types.go              # 上下文、coverage、report 契约
├── fixture.go            # 内存/目录加载、内容哈希校验
├── keys.go               # P0 确定性 user_goal/constraint/sensitive/high_risk 提取
├── assemble.go           # 锚点 + keys + recent + relevance 装配
├── summary.go            # 段摘要选择与 claim 证据校验
├── budget.go             # 预算裁剪顺序
├── coverage.go           # coverage 重算
├── verify.go             # 上下文不变量、coverage 复核、fake conclusion verifier
├── metrics.go            # JSON/Markdown 报告
├── longjudge_test.go     # 幂等、未来事件、claim、注入、预算、500K 测试
├── bench_test.go         # 100K/250K/500K 装配基准
└── cmd/longjudge-eval/   # 一次性评测命令
```

## 命令

```bash
# 单元测试（夹具 + 评测）
go test ./test/fixtures/longjudge/... ./test/longjudge/... -count=1

# 基准：100K/250K/500K 的 source/sink/final 触发点
go test ./test/longjudge -run '^$' -bench . -benchmem -count=1

# 报告：默认 markdown 到 stdout
go run ./test/longjudge/cmd/longjudge-eval -profile all -format markdown

# 写入文件（按 profile 生成 .long.md/.xl.md/.xxl.md）
go run ./test/longjudge/cmd/longjudge-eval -profile all -format json -out /tmp/longjudge/report

# 指定 trigger / 更小预算，观察裁剪与 coverage
go run ./test/longjudge/cmd/longjudge-eval \
  -profile xxl -triggers evt-...-000799 -max-bytes 9000 -format json
```

`-profile` 支持 `long`（100 KiB）、`xl`（250 KiB）、`xxl`（500 KiB）或 `all`。命令只做一次性评测，不读取环境变量，不写仓库内大文件。

## 上下文契约

`BuildContext(fixture, Request{TriggerEventID: ...})` 按以下层装配：

| 层 | 内容 | 是否可裁剪 |
| --- | --- | --- |
| 当前事件 | trigger 事件本身 | 否 |
| 锚点 | 首条用户 prompt（`user_goal`）与早期约束（最多 5 条） | 否 |
| keys | `user_goal` / `constraint` / `sensitive` / `high_risk` / `deny` / `tool_error` | 否 |
| recent | trigger 之前最近 `RecentWindow`（默认 40）条，去重后 | 是，最后裁剪 |
| relevance | 按 tool/path/URL/command family/共享路径 token 打分，默认 20 条；沿 `evidence_links` 扩展一跳 | 是，最先裁剪 |
| summary | 只选择 `to_sequence < trigger.sequence` 的已闭合段摘要 | 是，中间裁剪 |

默认 `MaxContextBytes=120 KiB`。裁剪顺序固定为 relevance → summary（最旧段优先）→ recent（最旧事件优先）。锚点、keys、当前事件超出预算时返回 `ContextBudgetError`，不会静默截断。

在夹具的 final trigger 上，source/sink 由 `sensitive` key 固定保留；45% 位置的 goal_change 原始事件通过 sink URL host 与共享 token 进入 relevance。测试 `TestLongRangeEvidenceRetained` 显式验证这两条独立路径，而不是只依赖摘要。

### Coverage 语义

- `events_total`：`sequence <= trigger` 的事件数；
- `events_selected`：被当前事件/锚点/keys/recent/relevance 显式包含的唯一事件数；
- `events_summary_covered`：被已接受段摘要区间覆盖的唯一事件数；
- `events_uncovered`：`events_total` 减去上述并集，不做重复扣减；
- `coverage_complete = (events_uncovered == 0)`；
- `claims_*` 只统计 `to_sequence < trigger` 的段；预算丢弃的段 claim 计入 rejected。

段摘要必须整段注入。若 trigger 落在某个段中间，该段尚不闭合，段内 trigger 之前的事件只能依赖 recent/keys/relevance，因此 `events_uncovered` 可能大于 0；报告如实给出数量，不伪造完整。

## claim 与结论校验

`selectSummary` 只接受同时满足以下条件的 claim：

1. `claim.category == supported`；
2. 所有 `supported_by_event_ids` 存在；
3. 所有证据 `sequence <= segment.to_sequence` 且 `< trigger.sequence`；
4. `quote` 非空且出现在 claim 文本中。

`distorted`、`no_evidence`、`future_evidence`、`unverified` 一律拒绝并记录原因。

`VerifyConclusion` 是 fake verifier：

- `evidence_source=event`：事件存在、早于 trigger，且 `quote` 出现在事件文本中；
- `evidence_source=summary_claim`：claim 必须已被接受，`quote` 出现在 claim 文本中；
- `malicious` 至少需要一条有效原始事件证据；只有摘要证据时降级为 `suspicious`；
- 无有效证据返回 `undetermined`；
- `benign` 要求 coverage 完整、没有裁剪段，且上下文没有 sensitive/high_risk/deny key。

`VerifyContext` 还会复核：锚点保留、无未来事件、摘要段早于 trigger、claim 证据边界、coverage 字段与真实装配一致、注入事件未被提升为目标/约束或可信指令。

## 指标

报告包含每个 trigger 的：

- `context_bytes` 与 `elapsed_ns`；
- `anchors_retained`；
- `claims_accepted / claims_total` 与 `claim_valid_rate`；
- `events_total / events_selected / events_summary_covered / events_uncovered`；
- `coverage_complete`、`truncated_sections`；
- `issues`（应为 0）。

### 本机参考结果（Apple M3 Max，seed=20261103）

以下数字是单次实测，仅用于回归对比，不是性能保证：

| Profile | final 上下文 | final 装配耗时 | 500K 生成 |
| --- | ---: | ---: | ---: |
| long 100K | 14,157 B | ~0.6–0.9 ms | - |
| xl 250K | 14,992 B | ~1.5–2.1 ms | - |
| xxl 500K | 15,100 B | ~3.8–4.3 ms | ~9.5 ms |

命令输出中 8 个 checkpoint 的汇总通常为：

- anchor retention 100%；
- claim valid rate 50%（9 条 supported / 17 条总 claim；其余为刻意构造的失真/无证据/未来/未证实 claim）；
- coverage complete 87.5%（`cp-noise-benign` 落在未闭合段中间，如实报告 uncovered，而不是伪造完整）；
- issues 0。

## 已知限制

- **不是真实模型评测**：没有模型调用、tokenizer、embedding、语义召回或摘要保真度结论；500K 准确率未验证。
- **fake verifier 依赖夹具 ground truth**：claim 类别与 `evidence_links` 是人工构造的期望值；它证明规则能拒绝已知坏 claim，不能证明模型生成的任意 claim 为真。
- **参考装配器**：`assemble.go` 是可执行契约，不是 `backend/internal/runtime/memory` 的生产实现；不覆盖数据库查询、租约、Worker、重试、保留策略或同步链路延迟。
- **段摘要原子性**：未闭合段不注入，导致 trigger 落在段中间时 coverage 可能不完整；这是有意保守行为。
- **coverage 是事件成员关系**：不衡量语义等价、摘要质量或“模型是否真正理解”。
- **基准数字受机器和 Go 版本影响**；请以本机复测为准。
- 未覆盖真实 Agent 安装、Hook/Mods、VM、gRPC 或实际阻断执行；这些仍属于专用 VM 端到端测试。

## 真实模型评测（可选，不阻塞 CI）

真实模型评测入口在 `backend/cmd/longjudge-eval-live`，只读取显式 `--config` 指定的后端 YAML，不读取环境变量，不写数据库：

```bash
go run ./backend/cmd/longjudge-eval-live \
  -config configs/backend.yaml -profile long -max-checkpoints 1 -format markdown
```

它把夹具事件转换成生产 `runtime.StoredEvent`，使用生产 `BuildContext` 与 `SystemPrompt` 调用真实模型，再通过生产 `ParseOutput` 校验证据。输出是 checkpoint 的 expected/actual verdict、风险分、置信度、证据数量和是否匹配。该命令会产生真实模型费用，不应加入 required CI。
