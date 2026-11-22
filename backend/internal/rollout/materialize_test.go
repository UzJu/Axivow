package rollout

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// activateFirstWaveWithoutMaterialize 直接提交波次迁移，用于单独验证
// MaterializeWave 本身的行为（Start 现在会自动物化第一波）。
func activateFirstWaveWithoutMaterialize(t *testing.T, store *fakeStore, rolloutID string) {
	t.Helper()
	ctx := context.Background()
	waves, err := store.ListRolloutWaves(ctx, "org-1", rolloutID)
	if err != nil {
		t.Fatalf("ListRolloutWaves: %v", err)
	}
	now := time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC)
	if err := store.ApplyRolloutTransition(ctx, "org-1", inventory.RolloutTransition{
		RolloutID: rolloutID, From: inventory.RolloutActive, To: inventory.RolloutActive, StartedAt: &now,
		Waves: []inventory.WaveTransition{{WaveID: waves[0].ID, From: inventory.WavePending, To: inventory.WaveActive, StartedAt: &now}},
	}); err != nil {
		t.Fatalf("激活第一波: %v", err)
	}
}

func TestMaterializeWaveCreatesUpgradeActions(t *testing.T) {
	svc, store := newTestService(twoEndpoints()...)
	created := createRollout(t, svc)
	activateFirstWaveWithoutMaterialize(t, store, created.ID)

	result, err := svc.MaterializeWave(context.Background(), "org-1", created.ID)
	if err != nil {
		t.Fatalf("MaterializeWave: %v", err)
	}
	if result.WaveSeq != 1 || result.Created != 1 {
		t.Fatalf("物化结果 = %+v", result)
	}
	waves, _ := store.ListRolloutWaves(context.Background(), "org-1", created.ID)
	targets, _, _ := store.ListRolloutTargets(context.Background(), "org-1", created.ID, inventory.RolloutTargetFilter{WaveID: waves[0].ID})
	if targets[0].Status != inventory.RolloutTargetOffered || targets[0].ActionID == "" {
		t.Fatalf("target 未被标记 offered: %+v", targets[0])
	}
	var action runtime.Action
	for _, a := range store.actions {
		action = a
	}
	if action.Type != "upgrade" || action.TargetType != "endpoint" || action.TargetID != targets[0].EndpointID {
		t.Fatalf("action = %+v", action)
	}
	if action.Reason != "0.5.0" {
		t.Fatalf("action.Reason = %q，期望 0.5.0", action.Reason)
	}
	if !strings.Contains(action.IdempotencyKey, created.ID) || !strings.Contains(action.IdempotencyKey, targets[0].ID) {
		t.Fatalf("幂等键必须包含 rollout/target id: %q", action.IdempotencyKey)
	}
	if action.IdempotencyKey != "upgrade-rollout-"+created.ID+"-"+targets[0].ID {
		t.Fatalf("幂等键格式 = %q", action.IdempotencyKey)
	}
	if action.Parameters["rollout_id"] != created.ID || action.Parameters["rollout_target_id"] != targets[0].ID {
		t.Fatalf("action.Parameters = %+v", action.Parameters)
	}
	// upgrade 是能力上报的引导路径：不得设置能力门禁，否则缺少 agent:upgrade
	// 目录的老 Agent 会被永久饿死（与 agentgrpc/delivery.go 的注释一致）。
	if action.RequiredCapability != "" {
		t.Fatalf("RequiredCapability = %q，upgrade action 不得设置门禁", action.RequiredCapability)
	}
}

// 计划级回滚物化出的 upgrade action 必须带 rollback="true"，否则投递层会按
// 普通升级处理，Agent 的降级策略会拒绝低版本 offer。
func TestMaterializeRollbackPlanSetsRollbackParameter(t *testing.T) {
	svc, store := newTestService(rollbackCandidates()...)
	seedRollbackSource(store, "0.4.6")
	store.rollbackTargets = verifiedRollbackTargets("ep-1")
	created, err := svc.Create(context.Background(), "org-1", "admin", CreateInput{RollbackOf: "src-1"})
	if err != nil {
		t.Fatalf("Create(RollbackOf): %v", err)
	}
	if _, err := svc.Start(context.Background(), "org-1", created.Rollout.ID); err != nil {
		t.Fatalf("Start(rollback): %v", err)
	}
	var action runtime.Action
	for _, a := range store.actions {
		if a.TargetID == "ep-1" {
			action = a
		}
	}
	if action.ID == "" {
		t.Fatalf("回滚计划未物化 upgrade action: %+v", store.actions)
	}
	if action.Parameters["rollback"] != "true" {
		t.Fatalf("回滚 action 缺少 rollback=true: %+v", action.Parameters)
	}
	if action.Reason != "0.4.6" {
		t.Fatalf("action.Reason = %q，期望回滚版本 0.4.6", action.Reason)
	}
}

func TestMaterializeWaveIsIdempotent(t *testing.T) {
	svc, store := newTestService(twoEndpoints()...)
	created := createRollout(t, svc)
	activateFirstWaveWithoutMaterialize(t, store, created.ID)
	if _, err := svc.MaterializeWave(context.Background(), "org-1", created.ID); err != nil {
		t.Fatalf("第一次物化: %v", err)
	}
	actionsAfterFirst := len(store.actions)

	second, err := svc.MaterializeWave(context.Background(), "org-1", created.ID)
	if err != nil {
		t.Fatalf("第二次物化: %v", err)
	}
	if second.Created != 0 {
		t.Fatalf("重复物化不应创建新 action: %+v", second)
	}
	if len(store.actions) != actionsAfterFirst {
		t.Fatalf("action 数量变化: %d -> %d", actionsAfterFirst, len(store.actions))
	}
	waves, _ := store.ListRolloutWaves(context.Background(), "org-1", created.ID)
	targets, _, _ := store.ListRolloutTargets(context.Background(), "org-1", created.ID, inventory.RolloutTargetFilter{WaveID: waves[0].ID})
	if targets[0].Status != inventory.RolloutTargetOffered {
		t.Fatalf("target 状态 = %s", targets[0].Status)
	}
}

func TestMaterializeWaveRecoversCrashedAction(t *testing.T) {
	svc, store := newTestService(twoEndpoints()...)
	created := createRollout(t, svc)
	activateFirstWaveWithoutMaterialize(t, store, created.ID)
	waves, _ := store.ListRolloutWaves(context.Background(), "org-1", created.ID)
	targets, _, _ := store.ListRolloutTargets(context.Background(), "org-1", created.ID, inventory.RolloutTargetFilter{WaveID: waves[0].ID})
	// 模拟崩溃窗口：action 已创建、target.action_id 尚未回写。
	crashed, err := store.CreateAction(context.Background(), "org-1", runtime.Action{
		Type: "upgrade", TargetType: "endpoint", TargetID: targets[0].EndpointID,
		Status:         runtime.ActionRequested,
		Reason:         "0.5.0",
		IdempotencyKey: "upgrade-rollout-" + created.ID + "-" + targets[0].ID,
		Parameters:     map[string]string{"rollout_id": created.ID, "rollout_target_id": targets[0].ID},
	})
	if err != nil {
		t.Fatalf("预置崩溃 action: %v", err)
	}

	result, err := svc.MaterializeWave(context.Background(), "org-1", created.ID)
	if err != nil {
		t.Fatalf("MaterializeWave: %v", err)
	}
	if result.Created != 0 || result.Existing != 1 {
		t.Fatalf("崩溃恢复结果 = %+v，期望 Existing=1", result)
	}
	if len(store.actions) != 1 {
		t.Fatalf("不得重复创建 action，actions = %d", len(store.actions))
	}
	got, err := store.GetRolloutTarget(context.Background(), "org-1", created.ID, targets[0].EndpointID)
	if err != nil {
		t.Fatalf("GetRolloutTarget: %v", err)
	}
	if got.Status != inventory.RolloutTargetOffered || got.ActionID != crashed.ID {
		t.Fatalf("target 未回写既有 action: %+v", got)
	}
}

func TestMaterializeWaveRequiresActiveWave(t *testing.T) {
	svc, _ := newTestService(twoEndpoints()...)
	created := createRollout(t, svc)
	if _, err := svc.MaterializeWave(context.Background(), "org-1", created.ID); !errors.Is(err, ErrNoActiveWave) {
		t.Fatalf("未启动计划物化应返回 ErrNoActiveWave，得到 %v", err)
	}
}

func TestMaterializeWaveRejectsPausedRollout(t *testing.T) {
	svc, _ := newTestService(twoEndpoints()...)
	created := createRollout(t, svc)
	if _, err := svc.Start(context.Background(), "org-1", created.ID); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if _, err := svc.Pause(context.Background(), "org-1", created.ID, "维护"); err != nil {
		t.Fatalf("Pause: %v", err)
	}
	if _, err := svc.MaterializeWave(context.Background(), "org-1", created.ID); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("paused 计划不应物化，得到 %v", err)
	}
}

// waveTargetsForTest 返回某一波的 target 快照。
func waveTargetsForTest(t *testing.T, store *fakeStore, rolloutID string, seq int) []inventory.RolloutTarget {
	t.Helper()
	ctx := context.Background()
	waves, err := store.ListRolloutWaves(ctx, "org-1", rolloutID)
	if err != nil {
		t.Fatalf("ListRolloutWaves: %v", err)
	}
	for _, wave := range waves {
		if wave.Seq == seq {
			targets, _, err := store.ListRolloutTargets(ctx, "org-1", rolloutID, inventory.RolloutTargetFilter{WaveID: wave.ID})
			if err != nil {
				t.Fatalf("ListRolloutTargets: %v", err)
			}
			return targets
		}
	}
	t.Fatalf("找不到波次 %d", seq)
	return nil
}

// assertWaveMaterialized 断言波次内每个 target 已 offered 且有对应 upgrade
// action，action.Parameters 带 rollout_id/rollout_target_id。
func assertWaveMaterialized(t *testing.T, store *fakeStore, rolloutID string, seq int) {
	t.Helper()
	for _, target := range waveTargetsForTest(t, store, rolloutID, seq) {
		if target.Status != inventory.RolloutTargetOffered || target.ActionID == "" {
			t.Fatalf("波次 %d target 未物化: %+v", seq, target)
		}
		key := "upgrade-rollout-" + rolloutID + "-" + target.ID
		action, ok := store.actions[key]
		if !ok {
			t.Fatalf("缺少幂等键 %q 的 action", key)
		}
		if action.ID != target.ActionID {
			t.Fatalf("target.action_id = %q，action = %q", target.ActionID, action.ID)
		}
		if action.Type != "upgrade" || action.TargetType != "endpoint" || action.TargetID != target.EndpointID {
			t.Fatalf("action 目标错误: %+v", action)
		}
		if action.Parameters["rollout_id"] != rolloutID || action.Parameters["rollout_target_id"] != target.ID {
			t.Fatalf("action.Parameters = %+v", action.Parameters)
		}
	}
}

func TestStartMaterializesFirstWave(t *testing.T) {
	svc, store := newTestService(twoEndpoints()...)
	created := createRollout(t, svc)
	if _, err := svc.Start(context.Background(), "org-1", created.ID); err != nil {
		t.Fatalf("Start: %v", err)
	}

	assertWaveMaterialized(t, store, created.ID, 1)
	if len(store.actions) != 1 {
		t.Fatalf("Start 后 action 数 = %d，期望只物化第一波", len(store.actions))
	}
	for _, target := range waveTargetsForTest(t, store, created.ID, 2) {
		if target.Status != inventory.RolloutTargetPending || target.ActionID != "" {
			t.Fatalf("第二波 target 不得被提前物化: %+v", target)
		}
	}
}

func TestPromoteMaterializesNextWave(t *testing.T) {
	svc, store := newTestService(twoEndpoints()...)
	created := createRollout(t, svc)
	if _, err := svc.Start(context.Background(), "org-1", created.ID); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := store.ApplyRolloutTransition(context.Background(), "org-1", inventory.RolloutTransition{
		RolloutID: created.ID, From: inventory.RolloutActive, To: inventory.RolloutActive,
		Targets: []inventory.TargetTransition{{TargetID: waveTargetsForTest(t, store, created.ID, 1)[0].ID,
			From: inventory.RolloutTargetOffered, To: inventory.RolloutTargetSkipped}},
	}); err != nil {
		t.Fatalf("完成第一波: %v", err)
	}
	if _, err := svc.Promote(context.Background(), "org-1", created.ID); err != nil {
		t.Fatalf("Promote: %v", err)
	}
	assertWaveMaterialized(t, store, created.ID, 2)
	if len(store.actions) != 2 {
		t.Fatalf("两波各 1 个 target，action 数 = %d，期望 2", len(store.actions))
	}
}

func TestStartAndPromoteMaterializationIsIdempotent(t *testing.T) {
	svc, store := newTestService(twoEndpoints()...)
	created := createRollout(t, svc)
	ctx := context.Background()
	if _, err := svc.Start(ctx, "org-1", created.ID); err != nil {
		t.Fatalf("Start: %v", err)
	}
	afterStart := len(store.actions)

	// 重复 Start 被状态机拒绝，不会重复物化。
	if _, err := svc.Start(ctx, "org-1", created.ID); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("重复 Start = %v，期望 ErrInvalidTransition", err)
	}
	if len(store.actions) != afterStart {
		t.Fatalf("重复 Start 产生新 action: %d -> %d", afterStart, len(store.actions))
	}
	// 手动重跑物化同样幂等。
	if _, err := svc.MaterializeWave(ctx, "org-1", created.ID); err != nil {
		t.Fatalf("重复 MaterializeWave: %v", err)
	}
	if len(store.actions) != afterStart {
		t.Fatalf("重复物化产生新 action: %d -> %d", afterStart, len(store.actions))
	}

	if err := store.ApplyRolloutTransition(ctx, "org-1", inventory.RolloutTransition{
		RolloutID: created.ID, From: inventory.RolloutActive, To: inventory.RolloutActive,
		Targets: []inventory.TargetTransition{{TargetID: waveTargetsForTest(t, store, created.ID, 1)[0].ID,
			From: inventory.RolloutTargetOffered, To: inventory.RolloutTargetSkipped}},
	}); err != nil {
		t.Fatalf("完成第一波: %v", err)
	}
	if _, err := svc.Promote(ctx, "org-1", created.ID); err != nil {
		t.Fatalf("Promote: %v", err)
	}
	afterPromote := len(store.actions)
	if afterPromote != afterStart+1 {
		t.Fatalf("Promote 后 action 数 = %d，期望 %d", afterPromote, afterStart+1)
	}
	if _, err := svc.MaterializeWave(ctx, "org-1", created.ID); err != nil {
		t.Fatalf("Promote 后重跑物化: %v", err)
	}
	if _, err := svc.Promote(ctx, "org-1", created.ID); !errors.Is(err, ErrWaveNotFinished) {
		t.Fatalf("第二波未完成时 Promote = %v，期望 ErrWaveNotFinished", err)
	}
	if len(store.actions) != afterPromote {
		t.Fatalf("重复 Promote/物化产生新 action: %d -> %d", afterPromote, len(store.actions))
	}
}

func TestPromoteLastWaveCompletesWithoutMaterializeError(t *testing.T) {
	endpoints := twoEndpoints()
	svc, store := newTestService(endpoints...)
	in := testCreateInput()
	in.Waves = []WaveSpec{{Percent: 100}}
	created, err := svc.Create(context.Background(), "org-1", "admin", in)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	ctx := context.Background()
	if _, err := svc.Start(ctx, "org-1", created.Rollout.ID); err != nil {
		t.Fatalf("Start: %v", err)
	}
	afterStart := len(store.actions)
	if afterStart != len(endpoints) {
		t.Fatalf("单波计划 Start 后 action 数 = %d，期望 %d", afterStart, len(endpoints))
	}
	for _, target := range waveTargetsForTest(t, store, created.Rollout.ID, 1) {
		if err := store.ApplyRolloutTransition(ctx, "org-1", inventory.RolloutTransition{
			RolloutID: created.Rollout.ID, From: inventory.RolloutActive, To: inventory.RolloutActive,
			Targets: []inventory.TargetTransition{{TargetID: target.ID,
				From: inventory.RolloutTargetOffered, To: inventory.RolloutTargetSkipped}},
		}); err != nil {
			t.Fatalf("完成 target: %v", err)
		}
	}
	final, err := svc.Promote(ctx, "org-1", created.Rollout.ID)
	if err != nil {
		t.Fatalf("末波 Promote 不得因无 active wave 报错: %v", err)
	}
	if final.Status != inventory.RolloutCompleted {
		t.Fatalf("末波推进后状态 = %s，期望 completed", final.Status)
	}
	if len(store.actions) != afterStart {
		t.Fatalf("完成后不应再物化: %d -> %d", afterStart, len(store.actions))
	}
}

// actionCreateFailStore 模拟 upgrade action 创建失败。
type actionCreateFailStore struct{ *fakeStore }

func (actionCreateFailStore) CreateAction(context.Context, string, runtime.Action) (runtime.Action, error) {
	return runtime.Action{}, errors.New("action store unavailable")
}

func TestStartMaterializeFailureReturnsErrorAndKeepsWaveActive(t *testing.T) {
	base := newFakeStore(twoEndpoints()...)
	svc := NewService(base, testLoader(), WithClock(func() time.Time {
		return time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC)
	}))
	created := createRollout(t, svc)

	failing := NewService(actionCreateFailStore{base}, testLoader())
	started, err := failing.Start(context.Background(), "org-1", created.ID)
	if err == nil {
		t.Fatal("物化失败必须返回错误")
	}
	if started.ID != created.ID || started.StartedAt == nil || started.Status != inventory.RolloutActive {
		t.Fatalf("物化失败不得回滚已提交的波次状态: %+v", started)
	}
	waves, _ := base.ListRolloutWaves(context.Background(), "org-1", created.ID)
	if waves[0].Status != inventory.WaveActive {
		t.Fatalf("第一波状态 = %s，期望 active", waves[0].Status)
	}
	for _, target := range waveTargetsForTest(t, base, created.ID, 1) {
		if target.Status != inventory.RolloutTargetPending {
			t.Fatalf("物化失败时 target 应保持 pending: %+v", target)
		}
	}
}
