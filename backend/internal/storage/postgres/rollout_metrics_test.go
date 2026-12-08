package postgres

import (
	"context"
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/rollout"
)

// 编译期断言：*Store 实现 rollout.MetricsStore 端口。
var _ rollout.MetricsStore = (*Store)(nil)

func insertMetricsRollout(t *testing.T, store *Store, ctx context.Context, orgID, status, pauseReason string) string {
	t.Helper()
	var id string
	if err := store.pool.QueryRow(ctx, `
INSERT INTO agent_rollouts (organization_id, target_version, status, scope, failure_threshold, pause_reason)
VALUES ($1, '0.5.0', $2, '{"type":"group","group_ids":[]}'::jsonb, 0.1, $3)
RETURNING id`, orgID, status, pauseReason).Scan(&id); err != nil {
		t.Fatalf("插入 rollout(%s/%s): %v", status, pauseReason, err)
	}
	return id
}

func insertMetricsWave(t *testing.T, store *Store, ctx context.Context, rolloutID, status string, seq int) string {
	t.Helper()
	var id string
	if err := store.pool.QueryRow(ctx, `
INSERT INTO agent_rollout_waves (rollout_id, seq, percent, status)
VALUES ($1, $2, 100, $3) RETURNING id`, rolloutID, seq, status).Scan(&id); err != nil {
		t.Fatalf("插入 wave(%s): %v", status, err)
	}
	return id
}

func insertMetricsTarget(t *testing.T, store *Store, ctx context.Context, rolloutID, waveID, endpointID, status string, offeredAt, verifiedAt *time.Time) {
	t.Helper()
	if _, err := store.pool.Exec(ctx, `
INSERT INTO agent_rollout_targets
  (rollout_id, wave_id, endpoint_id, os, arch, from_version, status, offered_at, verified_at)
VALUES ($1, $2, $3, 'darwin', 'arm64', '0.4.6', $4, $5, $6)`,
		rolloutID, waveID, endpointID, status, offeredAt, verifiedAt); err != nil {
		t.Fatalf("插入 target(%s): %v", status, err)
	}
}

func metricsTime(t time.Time) *time.Time { return &t }

func TestRolloutMetricsEmptyDatabase(t *testing.T) {
	store := newTestStore(t)
	snap, err := store.RolloutMetrics(context.Background())
	if err != nil {
		t.Fatalf("空库聚合不应报错: %v", err)
	}
	if len(snap.Rollouts) != 0 || len(snap.Targets) != 0 || len(snap.Waves) != 0 || len(snap.Pauses) != 0 {
		t.Fatalf("空库计数应为空: %+v", snap)
	}
	if snap.Upgrade.Count != 0 || snap.Upgrade.P50Seconds != 0 || snap.Upgrade.P95Seconds != 0 || snap.Upgrade.MaxSeconds != 0 {
		t.Fatalf("空库耗时统计应为零值: %+v", snap.Upgrade)
	}
	if snap.Rollouts[inventory.RolloutActive] != 0 {
		t.Fatal("空库缺失状态读取应为 0")
	}
}

func TestRolloutMetricsAggregatesCountsAndPercentiles(t *testing.T) {
	store, ctx, orgID := agentRolloutTestSetup(t)

	active := insertMetricsRollout(t, store, ctx, orgID, "active", "")
	pausedA := insertMetricsRollout(t, store, ctx, orgID, "paused", "failure_threshold_exceeded")
	pausedB := insertMetricsRollout(t, store, ctx, orgID, "paused", "failure_threshold_exceeded")
	pausedNoReason := insertMetricsRollout(t, store, ctx, orgID, "paused", "")
	completed := insertMetricsRollout(t, store, ctx, orgID, "completed", "")

	pendingWave := insertMetricsWave(t, store, ctx, active, "pending", 1)
	insertMetricsWave(t, store, ctx, pausedA, "active", 1)
	insertMetricsWave(t, store, ctx, pausedB, "completed", 1)
	insertMetricsWave(t, store, ctx, pausedNoReason, "failed", 1)
	insertMetricsWave(t, store, ctx, completed, "completed", 1)

	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	durations := []time.Duration{10 * time.Second, 20 * time.Second, 30 * time.Second, 100 * time.Second}
	for i, d := range durations {
		endpointID := seedRolloutEndpoint(t, store, ctx, orgID, fmt.Sprintf("metrics-verified-%d", i), "darwin", "arm64", "0.4.6")
		insertMetricsTarget(t, store, ctx, active, pendingWave, endpointID,
			"verified", metricsTime(base), metricsTime(base.Add(d)))
	}
	// verified 但缺少 offered_at 的 target 不计入耗时统计。
	noOfferEndpoint := seedRolloutEndpoint(t, store, ctx, orgID, "metrics-no-offer", "darwin", "arm64", "0.4.6")
	insertMetricsTarget(t, store, ctx, active, pendingWave, noOfferEndpoint, "verified", nil, metricsTime(base))
	// 失败 target 只计入状态计数，不计入耗时。
	failedEndpoint := seedRolloutEndpoint(t, store, ctx, orgID, "metrics-failed", "linux", "amd64", "0.4.6")
	insertMetricsTarget(t, store, ctx, active, pendingWave, failedEndpoint, "failed", metricsTime(base), nil)

	snap, err := store.RolloutMetrics(ctx)
	if err != nil {
		t.Fatalf("RolloutMetrics: %v", err)
	}

	if snap.Rollouts[inventory.RolloutActive] != 1 ||
		snap.Rollouts[inventory.RolloutPaused] != 3 ||
		snap.Rollouts[inventory.RolloutCompleted] != 1 ||
		snap.Rollouts[inventory.RolloutAborted] != 0 {
		t.Fatalf("rollout 状态计数不符: %+v", snap.Rollouts)
	}
	if len(snap.Pauses) != 1 || snap.Pauses["failure_threshold_exceeded"] != 2 {
		t.Fatalf("暂停原因计数不符（空原因应排除）: %+v", snap.Pauses)
	}
	if snap.Waves[inventory.WavePending] != 1 || snap.Waves[inventory.WaveActive] != 1 ||
		snap.Waves[inventory.WaveCompleted] != 2 || snap.Waves[inventory.WaveFailed] != 1 {
		t.Fatalf("wave 状态计数不符: %+v", snap.Waves)
	}
	if snap.Targets[inventory.RolloutTargetVerified] != 5 || snap.Targets[inventory.RolloutTargetFailed] != 1 {
		t.Fatalf("target 状态计数不符: %+v", snap.Targets)
	}

	up := snap.Upgrade
	if up.Count != 4 {
		t.Fatalf("verified 耗时样本数 = %d，期望 4", up.Count)
	}
	if math.Abs(up.P50Seconds-25) > 0.01 {
		t.Fatalf("P50 = %v，期望 25", up.P50Seconds)
	}
	if math.Abs(up.P95Seconds-89.5) > 0.01 {
		t.Fatalf("P95 = %v，期望 89.5", up.P95Seconds)
	}
	if math.Abs(up.MaxSeconds-100) > 0.01 {
		t.Fatalf("Max = %v，期望 100", up.MaxSeconds)
	}
}
