package app

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/config"
	"github.com/UzJu/Axivow/agent/internal/modsbridge"
	agentruntime "github.com/UzJu/Axivow/agent/internal/runtime"
	"github.com/UzJu/Axivow/agent/internal/runtime/observe"
	"github.com/UzJu/Axivow/agent/internal/spool"
)

func newHealthTestApp(t *testing.T) *App {
	t.Helper()
	return &App{logger: slog.New(slog.DiscardHandler)}
}

func TestHealthPathDerivedFromPolicyCache(t *testing.T) {
	dir := t.TempDir()
	a := newHealthTestApp(t)
	a.config.State.PolicyCacheFile = filepath.Join(dir, "policy-cache.json")
	if got, want := a.healthPath(), filepath.Join(dir, "health.json"); got != want {
		t.Fatalf("healthPath = %q, want %q", got, want)
	}

	custom := filepath.Join(dir, "custom-health.json")
	a.config.State.HealthFile = custom
	if got := a.healthPath(); got != custom {
		t.Fatalf("显式 health_file 被忽略: %q", got)
	}

	a.config.State.HealthFile = ""
	a.config.State.PolicyCacheFile = ""
	if got := a.healthPath(); got != "" {
		t.Fatalf("缺少策略缓存路径时不应推导出路径，得到 %q", got)
	}
}

func TestWriteHealthSnapshotFields(t *testing.T) {
	dir := t.TempDir()
	a := newHealthTestApp(t)
	a.config.State.PolicyCacheFile = filepath.Join(dir, "policy-cache.json")
	a.healthStats = func() spool.Stats {
		return spool.Stats{
			Depth:           3,
			Bytes:           4096,
			NextSequence:    11,
			LastAcked:       7,
			CapacityDropped: 2,
			WriteFailed:     1,
			CorruptRetired:  1,
			LostTail:        1,
			AckRejected:     1,
			Unclean:         true,
		}
	}
	a.transportReconnects.Store(4)
	a.setStatus("degraded")

	// 基线 nextSeq=1 表示本次运行从空队列开始；历史迁移序号不应计入增量。
	a.writeHealthSnapshot(spool.Stats{NextSequence: 1})

	snap, err := observe.Read(filepath.Join(dir, "health.json"))
	if err != nil {
		t.Fatalf("读取健康快照: %v", err)
	}
	if err := snap.Validate(); err != nil {
		t.Fatalf("校验健康快照: %v", err)
	}
	if snap.Counters.SpoolAppended != 10 || snap.Counters.EventsEnqueued != 10 {
		t.Fatalf("spool_appended/events_enqueued = %d/%d, want 10/10", snap.Counters.SpoolAppended, snap.Counters.EventsEnqueued)
	}
	if snap.Counters.SpoolAcked != 7 || snap.Counters.EventsAcked != 7 {
		t.Fatalf("spool_acked/events_acked = %d/%d, want 7/7", snap.Counters.SpoolAcked, snap.Counters.EventsAcked)
	}
	if snap.Counters.SpoolDropped != 2 || snap.Counters.SpoolWriteErrors != 1 || snap.Counters.SpoolCorruptRecords != 1 {
		t.Fatalf("spool 缺口计数 = %+v", snap.Counters)
	}
	if snap.Counters.CoverageGaps != 6 {
		t.Fatalf("coverage_gaps = %d, want 6", snap.Counters.CoverageGaps)
	}
	if snap.Counters.TransportReconnects != 4 {
		t.Fatalf("transport_reconnects = %d, want 4", snap.Counters.TransportReconnects)
	}
	if snap.SpoolDepth != 3 || snap.SpoolBytes != 4096 {
		t.Fatalf("spool_depth/bytes = %d/%d", snap.SpoolDepth, snap.SpoolBytes)
	}
	if snap.Healthy {
		t.Fatalf("存在缺口与 degraded 时不应 healthy: %v", snap.Reasons)
	}
	want := []string{"spool_write_failed", "spool_corrupt_records", "spool_capacity_dropped", "transport_degraded"}
	for _, reason := range want {
		if !slices.Contains(snap.Reasons, reason) {
			t.Fatalf("reasons = %v, 缺少 %q", snap.Reasons, reason)
		}
	}
	if slices.Contains(snap.Reasons, "spool_unclean_shutdown") {
		t.Fatalf("历史 unclean 不应成为健康原因: %v", snap.Reasons)
	}
	// Hook/DLP 计数当前不可从 daemon 读到，必须保持 0 而不是伪造。
	if snap.Counters.HookDecisions != 0 || snap.Counters.DLPScanned != 0 {
		t.Fatalf("hook/dlp 计数应保持 0: %+v", snap.Counters)
	}
}

func TestRunHealthLoopWritesPeriodically(t *testing.T) {
	dir := t.TempDir()
	a := newHealthTestApp(t)
	a.config.State.HealthFile = filepath.Join(dir, "health.json")
	a.healthInterval = 10 * time.Millisecond
	var calls atomic.Int64
	a.healthStats = func() spool.Stats {
		calls.Add(1)
		return spool.Stats{}
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		a.runHealthLoop(ctx)
	}()

	deadline := time.Now().Add(2 * time.Second)
	for calls.Load() < 2 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	<-done
	if calls.Load() < 2 {
		t.Fatalf("健康快照只写了 %d 次，周期循环未运行", calls.Load())
	}
	if _, err := observe.Read(filepath.Join(dir, "health.json")); err != nil {
		t.Fatalf("读取周期写入的健康快照: %v", err)
	}
}

// TestStartMaintenanceLaunchesCleanup 证明 App.Run 调用的 startMaintenance 确实
// 启动了 W6b 清理器：过期 session 记录在启动后立即被删除。
func TestStartMaintenanceLaunchesCleanup(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	stateDir := filepath.Join(t.TempDir(), "state")
	sessions := filepath.Join(stateDir, "sessions")
	if err := os.MkdirAll(sessions, 0o700); err != nil {
		t.Fatal(err)
	}
	expired := filepath.Join(sessions, sessionRecordNameForTest("expired"))
	rec := agentruntime.SessionPID{
		SessionID:  "expired",
		Product:    agentruntime.ProductClaudeCode,
		PID:        1,
		PIDKind:    agentruntime.PIDKindClient,
		ObservedAt: time.Now().UTC().Add(-48 * time.Hour),
	}
	data, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(expired, data, 0o600); err != nil {
		t.Fatal(err)
	}

	disabled := false
	cfg := config.Config{
		State: config.StateConfig{
			EventSpoolFile:          filepath.Join(stateDir, "events.jsonl"),
			SessionRecordTTLHours:   24,
			SessionRecordMaxPerUser: 1024,
		},
		Runtime:   config.RuntimeConfig{MaintenanceIntervalSeconds: 3600},
		Discovery: config.DiscoveryConfig{EnumerateUserHomes: &disabled},
	}
	a := &App{logger: slog.New(slog.DiscardHandler), config: cfg}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a.startMaintenance(ctx)

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(expired); os.IsNotExist(err) {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("startMaintenance 未触发清理：过期 session 记录仍存在")
}

func TestModsBridgeOptionsUseConfiguredQueueLimit(t *testing.T) {
	a := newHealthTestApp(t)
	a.config.Runtime.ModsQueueMaxBytes = 8 << 20
	opts := a.modsBridgeOptions(modsbridge.State{Capability: "cap-test"})
	if opts.QueueMaxBytes != 8<<20 {
		t.Fatalf("QueueMaxBytes = %d, want %d", opts.QueueMaxBytes, int64(8<<20))
	}
	if opts.Capability == "" {
		t.Fatal("bridge options 丢失 capability")
	}
}

// TestHealthSnapshotCountersAreRunDeltas 验证迁移过来的历史序号不进入快照；
// 计数器只反映本次运行从基线起的增量。
func TestHealthSnapshotCountersAreRunDeltas(t *testing.T) {
	a := newHealthTestApp(t)
	baseline := spool.Stats{NextSequence: 1_000_000, LastAcked: 999_999}
	current := baseline
	current.NextSequence++
	current.LastAcked++
	a.healthStats = func() spool.Stats { return current }

	snap := a.healthSnapshot(baseline)
	if snap.Counters.SpoolAppended != 1 || snap.Counters.EventsEnqueued != 1 {
		t.Fatalf("appended = %d/%d, want 1/1", snap.Counters.SpoolAppended, snap.Counters.EventsEnqueued)
	}
	if snap.Counters.SpoolAcked != 1 || snap.Counters.EventsAcked != 1 {
		t.Fatalf("acked = %d/%d, want 1/1", snap.Counters.SpoolAcked, snap.Counters.EventsAcked)
	}
	if snap.Counters.CoverageGaps != 0 {
		t.Fatalf("coverage_gaps = %d, want 0", snap.Counters.CoverageGaps)
	}
	if !snap.Healthy {
		t.Fatalf("无本次运行缺口时应 healthy: %v", snap.Reasons)
	}

	// 计数回退（运行中队列被重建）按 0 处理，不能下溢成巨大值。
	underflow := a.healthSnapshot(spool.Stats{
		NextSequence: current.NextSequence + 10,
		LastAcked:    current.LastAcked + 10,
	})
	if underflow.Counters.SpoolAppended != 0 || underflow.Counters.SpoolAcked != 0 {
		t.Fatalf("回退时应为 0: %+v", underflow.Counters)
	}
}

// TestHealthSnapshotHistoricalUncleanDoesNotMarkUnhealthy 验证上次关机不干净
// 只是历史事实，由启动覆盖缺口上报，不应让本次运行永久 unhealthy。
func TestHealthSnapshotHistoricalUncleanDoesNotMarkUnhealthy(t *testing.T) {
	a := newHealthTestApp(t)
	baseline := spool.Stats{NextSequence: 10}
	current := baseline
	current.Unclean = true
	a.healthStats = func() spool.Stats { return current }

	snap := a.healthSnapshot(baseline)
	if !snap.Healthy {
		t.Fatalf("历史 unclean 不应导致 unhealthy: %v", snap.Reasons)
	}
	if slices.Contains(snap.Reasons, "spool_unclean_shutdown") {
		t.Fatalf("reasons 不应包含 spool_unclean_shutdown: %v", snap.Reasons)
	}
}

// TestHealthSnapshotWriteFailureDeltaMarksUnhealthy 验证只有本次运行新增的
// 写失败才把端点标记为 unhealthy。
func TestHealthSnapshotWriteFailureDeltaMarksUnhealthy(t *testing.T) {
	a := newHealthTestApp(t)
	baseline := spool.Stats{WriteFailed: 2}
	current := baseline
	current.WriteFailed = 3
	a.healthStats = func() spool.Stats { return current }

	snap := a.healthSnapshot(baseline)
	if snap.Counters.SpoolWriteErrors != 1 {
		t.Fatalf("spool_write_errors = %d, want 1", snap.Counters.SpoolWriteErrors)
	}
	if snap.Healthy {
		t.Fatal("本次运行新增写失败时应 unhealthy")
	}
	if !slices.Contains(snap.Reasons, "spool_write_failed") {
		t.Fatalf("reasons = %v, 缺少 spool_write_failed", snap.Reasons)
	}
}
