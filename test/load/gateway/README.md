# Gateway load tools

## Components

- `mockupstream`: controllable SSE upstream (`-tokens`, `-interval`, `-delay`).
- `loadgen`: open-loop load generator; outputs JSON with p50/p95/p99, TTFT and reuse.

## Baseline

```bash
go run ./test/load/gateway/mockupstream/cmd -addr :9080
go run ./test/load/gateway/loadgen -url http://127.0.0.1:9080/v1/chat/completions -rate 200 -duration 30s
```

This is a **direct-to-mock baseline**, not gateway overhead.

## Gateway overhead

1. Start the gateway with a bundle pointing at the mock upstream.
2. Run the same loadgen command against the gateway address.
3. Compare same-percentile results: `Δ = gateway − direct`.

Record: QPS, p50/p95/p99, TTFT, errors, connection reuse, RSS, GC count/pause.

## Notes

- Do not treat public benchmarks as this system's results; record the host, CPU, Go version and command line.
- Thresholds are set from the measured baseline, not hard-coded in advance.

## Measured soak (local, 2026-11-03)

`go test ./backend/internal/gateway/proxy/ -run TestSoakProxy -v`

- 32 workers, 1s, mock upstream, no inspection.
- 41,645 requests, 0 errors, p50 0.67ms, p99 2.30ms.
- This is a local mock measurement, not a production benchmark and not a
  model-latency comparison.
