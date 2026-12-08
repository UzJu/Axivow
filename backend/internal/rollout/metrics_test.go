package rollout

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

// fakeRolloutMetricsStore 是 MetricsStore 的测试替身；snapshot 原样返回，
// 便于断言 Service 层补 0 归一化。
type fakeRolloutMetricsStore struct {
	snapshot MetricsSnapshot
	err      error
}

func (f *fakeRolloutMetricsStore) RolloutMetrics(context.Context) (MetricsSnapshot, error) {
	return f.snapshot, f.err
}

// autoMetricsStore 同时实现 Store 与 MetricsStore，用于验证 NewService 自动注入。
type autoMetricsStore struct {
	*fakeStore
	snapshot MetricsSnapshot
}

func (a autoMetricsStore) RolloutMetrics(context.Context) (MetricsSnapshot, error) {
	return a.snapshot, nil
}

func TestAllStatusSlicesFollowSpecOrder(t *testing.T) {
	wantRollouts := []inventory.RolloutStatus{
		inventory.RolloutActive, inventory.RolloutPaused, inventory.RolloutCompleted,
		inventory.RolloutAborted, inventory.RolloutRolledBack,
	}
	if !slices.Equal(AllRolloutStatuses, wantRollouts) {
		t.Fatalf("AllRolloutStatuses 顺序不符: %v", AllRolloutStatuses)
	}
	wantTargets := []inventory.RolloutTargetStatus{
		inventory.RolloutTargetPending, inventory.RolloutTargetOffered,
		inventory.RolloutTargetAcknowledged, inventory.RolloutTargetDownloading,
		inventory.RolloutTargetApplying, inventory.RolloutTargetRestarted,
		inventory.RolloutTargetVerified, inventory.RolloutTargetFailed,
		inventory.RolloutTargetRolledBack, inventory.RolloutTargetSkipped,
	}
	if !slices.Equal(AllTargetStatuses, wantTargets) {
		t.Fatalf("AllTargetStatuses 顺序不符: %v", AllTargetStatuses)
	}
	wantWaves := []inventory.WaveStatus{
		inventory.WavePending, inventory.WaveActive, inventory.WavePaused,
		inventory.WaveCompleted, inventory.WaveFailed,
	}
	if !slices.Equal(AllWaveStatuses, wantWaves) {
		t.Fatalf("AllWaveStatuses 顺序不符: %v", AllWaveStatuses)
	}
}

func TestServiceMetricsSnapshotFillsMissingStatusesWithZero(t *testing.T) {
	fake := &fakeRolloutMetricsStore{snapshot: MetricsSnapshot{
		Rollouts: map[inventory.RolloutStatus]int64{inventory.RolloutActive: 2},
		Targets:  map[inventory.RolloutTargetStatus]int64{inventory.RolloutTargetFailed: 3},
		Waves:    map[inventory.WaveStatus]int64{inventory.WaveActive: 1},
		Upgrade:  UpgradeDuration{Count: 5, P50Seconds: 1.5, P95Seconds: 9, MaxSeconds: 12},
	}}
	svc := NewService(newFakeStore(), nil, WithMetricsStore(fake))
	snap, err := svc.MetricsSnapshot(context.Background())
	if err != nil {
		t.Fatalf("MetricsSnapshot: %v", err)
	}
	for _, status := range AllRolloutStatuses {
		if _, ok := snap.Rollouts[status]; !ok {
			t.Fatalf("rollout 状态 %q 未补 0: %v", status, snap.Rollouts)
		}
	}
	for _, status := range AllTargetStatuses {
		if _, ok := snap.Targets[status]; !ok {
			t.Fatalf("target 状态 %q 未补 0: %v", status, snap.Targets)
		}
	}
	for _, status := range AllWaveStatuses {
		if _, ok := snap.Waves[status]; !ok {
			t.Fatalf("wave 状态 %q 未补 0: %v", status, snap.Waves)
		}
	}
	if snap.Rollouts[inventory.RolloutActive] != 2 || snap.Targets[inventory.RolloutTargetFailed] != 3 ||
		snap.Waves[inventory.WaveActive] != 1 {
		t.Fatalf("已有计数被改写: %+v", snap)
	}
	if snap.Rollouts[inventory.RolloutPaused] != 0 {
		t.Fatalf("缺失状态应为 0，实际 %d", snap.Rollouts[inventory.RolloutPaused])
	}
	if snap.Pauses == nil {
		t.Fatal("Pauses 不能是 nil map")
	}
	if snap.Upgrade != (UpgradeDuration{Count: 5, P50Seconds: 1.5, P95Seconds: 9, MaxSeconds: 12}) {
		t.Fatalf("耗时统计被改写: %+v", snap.Upgrade)
	}
}

func TestServiceMetricsSnapshotBoundsPauseReasons(t *testing.T) {
	fake := &fakeRolloutMetricsStore{snapshot: MetricsSnapshot{Pauses: map[string]int64{
		PauseReasonFailureRate:   2,
		PauseReasonWindowElapsed: 1,
		// 管理员自定义备注是用户可控文本，必须收敛为 manual 并合并计数。
		"maintenance: 张三's window": 3,
		"":                         1,
		"future_reason":            2,
	}}}
	svc := NewService(newFakeStore(), nil, WithMetricsStore(fake))
	snap, err := svc.MetricsSnapshot(context.Background())
	if err != nil {
		t.Fatalf("MetricsSnapshot: %v", err)
	}
	if snap.Pauses[PauseReasonFailureRate] != 2 || snap.Pauses[PauseReasonWindowElapsed] != 1 {
		t.Fatalf("系统暂停原因应保留原值: %+v", snap.Pauses)
	}
	if snap.Pauses[PauseReasonManual] != 6 {
		t.Fatalf("自定义/空/未知原因应合并为 manual=6，实际 %+v", snap.Pauses)
	}
	if len(snap.Pauses) != 3 {
		t.Fatalf("暂停标签集合必须有界，实际 %+v", snap.Pauses)
	}
	if _, ok := snap.Pauses["maintenance: 张三's window"]; ok {
		t.Fatalf("用户文本不得作为标签进入快照: %+v", snap.Pauses)
	}
}

func TestServiceMetricsSnapshotEmptyDatabase(t *testing.T) {
	fake := &fakeRolloutMetricsStore{}
	svc := NewService(newFakeStore(), nil, WithMetricsStore(fake))
	snap, err := svc.MetricsSnapshot(context.Background())
	if err != nil {
		t.Fatalf("空库快照不应报错: %v", err)
	}
	for _, status := range AllRolloutStatuses {
		if snap.Rollouts[status] != 0 {
			t.Fatalf("空库 rollout 状态 %q 应为 0", status)
		}
	}
	for _, status := range AllTargetStatuses {
		if snap.Targets[status] != 0 {
			t.Fatalf("空库 target 状态 %q 应为 0", status)
		}
	}
	for _, status := range AllWaveStatuses {
		if snap.Waves[status] != 0 {
			t.Fatalf("空库 wave 状态 %q 应为 0", status)
		}
	}
	if len(snap.Pauses) != 0 || snap.Upgrade != (UpgradeDuration{}) {
		t.Fatalf("空库暂停/耗时统计应为零值: %+v", snap)
	}
}

func TestNewServiceAutoInjectsMetricsStore(t *testing.T) {
	store := autoMetricsStore{
		fakeStore: newFakeStore(),
		snapshot:  MetricsSnapshot{Rollouts: map[inventory.RolloutStatus]int64{inventory.RolloutCompleted: 1}},
	}
	svc := NewService(store, nil)
	snap, err := svc.MetricsSnapshot(context.Background())
	if err != nil {
		t.Fatalf("自动注入失败: %v", err)
	}
	if snap.Rollouts[inventory.RolloutCompleted] != 1 {
		t.Fatalf("自动注入后计数不符: %+v", snap)
	}
}

func TestServiceMetricsSnapshotWithoutStoreReturnsSentinel(t *testing.T) {
	svc := NewService(newFakeStore(), nil)
	if _, err := svc.MetricsSnapshot(context.Background()); !errors.Is(err, ErrMetricsUnavailable) {
		t.Fatalf("缺少 MetricsStore 应返回 ErrMetricsUnavailable，实际 %v", err)
	}
}

func TestServiceMetricsSnapshotPropagatesStoreError(t *testing.T) {
	boom := errors.New("db down")
	svc := NewService(newFakeStore(), nil, WithMetricsStore(&fakeRolloutMetricsStore{err: boom}))
	if _, err := svc.MetricsSnapshot(context.Background()); !errors.Is(err, boom) {
		t.Fatalf("存储错误应向上传递，实际 %v", err)
	}
}
