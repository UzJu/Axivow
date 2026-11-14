# Agent 短 soak / 混沌编排

`make soak-agent-short` 的真实入口。进程内组装：

```text
eventgen (100 用户, 1–10 ev/s) → transport.Client.Enqueue
  → FileSpool（有界、AES-GCM、按 ACK 清理）
  → transport.Client.Run（真实 gRPC 控制流）
  → bufconn 假 Backend（ACK 模式可切换、可主动断流）
```

运行：

```bash
make soak-agent-short
go run ./test/agent/soak -config test/agent/soak/soak-short.yaml -soak-duration 60s
go test -count=1 ./test/agent/soak/...
```

输出：

- stdout 一行 JSON 摘要（`duration_s`、`events_in/acked/pending/dropped/corrupt`、
  `rss_kb`、`goroutines`、`fd`、增长幅度、`pass`）。
- `out/agent-soak/report.json`、`out/agent-soak/samples.csv`（CI 上传）。

## 混沌注入

| 时间点（默认） | 注入 | 断言 |
| --- | --- | --- |
| 20%–35% | 后端 `AckNone` | 队列增长但不超过上限；不 panic |
| 45%–55% | 后端 `AckBeyondNext`（max+1e6） | 越界 ACK 被 spool 拒绝、计数；后续 ACK 可恢复 |
| 65% | 断开所有流 | 客户端重连并从 `lastAcked` 重放 |
| 结束 | 恢复 `AckMax` | `drain_timeout` 内排空 |

进程不 panic、队列不超过上限、恢复后可排空是硬条件。`FaultFS`/ENOSPC 属于
W1 的 L1 单元覆盖（`spool` 包内注入），soak 使用真实 OSFS，不重复注入。

## 判据

1. **守恒**：`Produced = Acked + Pending + Dropped + CorruptRetired + LostTail +
   WriteFailed + 未解释缺口`。
   - `Dropped` 只计容量淘汰，且必须全部计入 `GapReported`。
   - 未解释缺口为正且超过 `conservation_tolerance × Produced`（默认 0.1%）即失败。
   - 未解释缺口允许为负：Backend 的 max-sequence ACK 会把淘汰/退休但低于 ACK
     游标的序号也当成已确认；负值绝对值不得超过已记录缺口总和。
2. **队列上限**：`max_bytes <= spool_max_bytes + spool_segment_bytes + 64KiB`
   （按字节淘汰只删除旧段，最坏多保留一个活动段）。
3. **资源增长**（仅当总时长 ≥ 30s；更短的 `-soak-duration` 只观察不判定，避免把
   Go runtime 预热当成泄漏）：以 warmup（前 20%）后的样本中位数为基线，尾部 25%
   的中位数——goroutine 增长 > 10、RSS 增长 > 10%、FD 增长 > 5 分别失败；中位数可
   避免单个采样尖峰，持续泄漏仍会被捕获。FD 无法测量时跳过。
4. **panic**：任一生产者/采样/chaos/transport goroutine panic 即失败。
5. **排空**：恢复 ACK 后队列未在 `drain_timeout` 内清空即失败。
