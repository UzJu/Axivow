package manager

import (
	"context"

	"github.com/UzJu/Axivow/backend/internal/sandbox/metrics"
)

func (s *Service) Metrics(ctx context.Context) (string, error) {
	counts, err := s.store.SandboxCounts(ctx)
	if err != nil {
		return "", err
	}
	workers, err := s.store.ListWorkers(ctx)
	if err != nil {
		return "", err
	}
	r := metrics.NewRegistry()
	for typ, states := range counts {
		for state, count := range states {
			r.Gauge("axivow_sandbox_manager_sandboxes", float64(count), "type", string(typ), "state", string(state))
		}
	}
	byState := map[string]int{}
	var active, capacity int
	for _, w := range workers {
		byState[w.State]++
		active += w.ActiveSandboxes
		capacity += w.MaxSandboxes
	}
	for state, count := range byState {
		r.Gauge("axivow_sandbox_manager_workers", float64(count), "state", state)
	}
	r.Gauge("axivow_sandbox_manager_worker_active", float64(active))
	r.Gauge("axivow_sandbox_manager_worker_capacity", float64(capacity))
	r.SetCounter("axivow_sandbox_manager_create_seconds_sum", float64(s.createNanos.Load())/1e9)
	r.SetCounter("axivow_sandbox_manager_create_seconds_count", float64(s.createCount.Load()))
	r.SetCounter("axivow_sandbox_manager_destroy_seconds_sum", float64(s.destroyNanos.Load())/1e9)
	r.SetCounter("axivow_sandbox_manager_destroy_seconds_count", float64(s.destroyCount.Load()))
	r.SetCounter("axivow_sandbox_manager_reconcile_total", float64(s.reconcileOK.Load()), "result", "ok")
	r.SetCounter("axivow_sandbox_manager_reconcile_total", float64(s.reconcileError.Load()), "result", "error")
	return r.Text(), nil
}
