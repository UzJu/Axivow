package app

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/UzJu/Axivow/agent/internal/runtime/observe"
	"github.com/UzJu/Axivow/agent/internal/spool"
)

// defaultHealthInterval is the health snapshot cadence. It matches the frozen
// axivow.agent_health/v1 contract in agent/internal/runtime/observe.
const defaultHealthInterval = 30 * time.Second

// reconnectCountingRunner counts control-stream attempts. The first Run is the
// initial connection; every later Run is a reconnect cycle. The transport
// package does not expose a reconnect counter, so the App owns this one.
type reconnectCountingRunner struct {
	inner      runner
	runs       *atomic.Uint64
	reconnects *atomic.Uint64
}

func (r reconnectCountingRunner) Run(ctx context.Context) error {
	if r.runs != nil && r.runs.Add(1) > 1 && r.reconnects != nil {
		r.reconnects.Add(1)
	}
	return r.inner.Run(ctx)
}

// setStatus records the self-check status and forwards it to the control
// client when one exists. The health snapshot uses the recorded value.
func (a *App) setStatus(status string) {
	a.statusMu.Lock()
	a.status = status
	a.statusMu.Unlock()
	if a.client != nil {
		a.client.SetStatus(status)
	}
}

func (a *App) currentStatus() string {
	a.statusMu.Lock()
	defer a.statusMu.Unlock()
	return a.status
}

// startMaintenance launches the W6b maintenance loop. It is separate from Run
// so tests can verify the wiring without a Backend connection.
func (a *App) startMaintenance(ctx context.Context) {
	go a.runMaintenance(ctx)
}

// runHealthLoop writes one snapshot immediately, then every healthInterval.
// The spool baseline is captured once before the first write: all counters in
// the snapshot are deltas for this run, not migrated historical sequence
// numbers from a previous installation. Write failures are logged and never
// stop the loop.
func (a *App) runHealthLoop(ctx context.Context) {
	interval := a.healthInterval
	if interval <= 0 {
		interval = defaultHealthInterval
	}
	baseline := a.spoolStats()
	a.writeHealthSnapshot(baseline)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			a.writeHealthSnapshot(baseline)
		}
	}
}

// healthPath resolves state.health_file, deriving <policy cache dir>/health.json
// when the YAML field is empty. An unset policy cache path yields "" so the
// caller never writes to an unrelated system directory.
func (a *App) healthPath() string {
	if path := strings.TrimSpace(a.config.State.HealthFile); path != "" {
		return path
	}
	cache := strings.TrimSpace(a.config.PolicyCachePath())
	if cache == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(cache), "health.json")
}

func (a *App) spoolStats() spool.Stats {
	if a.healthStats != nil {
		return a.healthStats()
	}
	if a.client != nil {
		return a.client.QueueStats()
	}
	return spool.Stats{}
}

// sentEvents reports events written to the control stream since process start.
// It stays 0 before the client exists (offline/startup).
func (a *App) sentEvents() uint64 {
	if a.client == nil {
		return 0
	}
	return a.client.SentCount()
}

// healthDelta is the per-run increment of the spool counters. Historical
// totals (including a migrated NextSequence/LastAcked and a previous unclean
// shutdown) must not make the current endpoint look permanently unhealthy.
type healthDelta struct {
	appended    uint64
	acked       uint64
	dropped     uint64
	writeErrors uint64
	corrupt     uint64
	lostTail    uint64
	ackRejected uint64
}

// counterDelta subtracts baseline, treating a rollback (spool recreated
// during the run) as zero instead of underflowing.
func counterDelta(current, baseline uint64) uint64 {
	if current < baseline {
		return 0
	}
	return current - baseline
}

func healthDeltas(current, baseline spool.Stats) healthDelta {
	return healthDelta{
		appended:    counterDelta(current.NextSequence, baseline.NextSequence),
		acked:       counterDelta(current.LastAcked, baseline.LastAcked),
		dropped:     counterDelta(current.CapacityDropped, baseline.CapacityDropped),
		writeErrors: counterDelta(current.WriteFailed, baseline.WriteFailed),
		corrupt:     counterDelta(current.CorruptRetired, baseline.CorruptRetired),
		lostTail:    counterDelta(current.LostTail, baseline.LostTail),
		ackRejected: counterDelta(current.AckRejected, baseline.AckRejected),
	}
}

// healthSnapshot builds the frozen health contract from this run's counters.
// Hook and DLP counters live in the per-user helper/CLI processes and are not
// daemon-readable, so they stay at zero instead of being fabricated.
func (a *App) healthSnapshot(baseline spool.Stats) observe.Snapshot {
	st := a.spoolStats()
	delta := healthDeltas(st, baseline)
	counters := observe.Counters{
		SpoolAppended:       delta.appended,
		SpoolAcked:          delta.acked,
		SpoolDropped:        delta.dropped,
		SpoolWriteErrors:    delta.writeErrors,
		SpoolCorruptRecords: delta.corrupt,
		EventsEnqueued:      delta.appended,
		EventsSent:          a.sentEvents(),
		EventsAcked:         delta.acked,
		TransportReconnects: a.transportReconnects.Load(),
		DLPScanned:          0,
		DLPHits:             0,
		DLPTruncated:        0,
		HookDecisions:       0,
		HookFallbacks:       0,
		HookTimeouts:        0,
		HelperRestarts:      0,
		CoverageGaps:        delta.dropped + delta.corrupt + delta.lostTail + delta.writeErrors + delta.ackRejected,
	}
	reasons := a.healthReasons(delta)
	return observe.Snapshot{
		Schema:      observe.Schema,
		CollectedAt: time.Now().UTC(),
		PID:         os.Getpid(),
		Counters:    counters,
		SpoolDepth:  nonNegativeUint64(int64(st.Depth)),
		SpoolBytes:  nonNegativeUint64(st.Bytes),
		Healthy:     len(reasons) == 0,
		Reasons:     reasons,
	}
}

// healthReasons reports only current-run degradation. Stats.Unclean is a
// historical fact already reported as a startup coverage gap by W1, so it is
// deliberately not a health reason.
func (a *App) healthReasons(delta healthDelta) []string {
	var reasons []string
	if delta.writeErrors > 0 {
		reasons = append(reasons, "spool_write_failed")
	}
	if delta.corrupt > 0 {
		reasons = append(reasons, "spool_corrupt_records")
	}
	if delta.dropped > 0 {
		reasons = append(reasons, "spool_capacity_dropped")
	}
	if a.currentStatus() == "degraded" {
		reasons = append(reasons, "transport_degraded")
	}
	if a.configPath != "" {
		if _, err := os.Stat(a.configPath); err != nil {
			reasons = append(reasons, "config_missing")
		}
	}
	return reasons
}

func (a *App) writeHealthSnapshot(baseline spool.Stats) {
	if a.healthStopped.Load() {
		return
	}
	path := a.healthPath()
	if path == "" {
		a.healthLog().Warn("健康快照路径不可用：未配置 state.health_file 且策略缓存路径为空")
		return
	}
	if err := observe.Write(path, a.healthSnapshot(baseline)); err != nil {
		a.healthLog().Warn("写入健康快照失败", "path", path, "error", err)
	}
}

func (a *App) healthLog() *slog.Logger {
	if a.logger != nil {
		return a.logger
	}
	return slog.Default()
}

func nonNegativeUint64(v int64) uint64 {
	if v <= 0 {
		return 0
	}
	return uint64(v)
}
