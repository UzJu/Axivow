package worker

import (
	"time"

	"github.com/UzJu/Axivow/backend/internal/sandbox/metrics"
)

func (e *Executor) MarkRuntimeVerify(ok bool) {
	if ok {
		e.verifyOK.Add(1)
		return
	}
	e.verifyError.Add(1)
}

func (e *Executor) MarkHeartbeat() {
	e.lastHeartbeat.Store(time.Now().Unix())
}

func (e *Executor) Metrics(active int) string {
	r := metrics.NewRegistry()
	r.Gauge("axivow_sandbox_worker_active", float64(active))
	r.Counter("axivow_sandbox_worker_exec_total", float64(e.execOK.Load()), "result", "ok")
	r.Counter("axivow_sandbox_worker_exec_total", float64(e.execNonZero.Load()), "result", "nonzero")
	r.Counter("axivow_sandbox_worker_exec_total", float64(e.execError.Load()), "result", "error")
	r.Counter("axivow_sandbox_worker_runtime_verify_total", float64(e.verifyOK.Load()), "result", "ok")
	r.Counter("axivow_sandbox_worker_runtime_verify_total", float64(e.verifyError.Load()), "result", "error")
	for name, info := range e.runtimeInfo {
		r.Gauge("axivow_sandbox_worker_runtime_info", 1, "runtime", name, "guest_kernel", info.GuestKernel)
	}
	r.Gauge("axivow_sandbox_worker_last_heartbeat_seconds", float64(e.lastHeartbeat.Load()))
	return r.Text()
}
