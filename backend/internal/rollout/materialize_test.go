package rollout

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/runtime"
)

func TestMaterializeWaveCreatesUpgradeActions(t *testing.T) {
	svc, store := newTestService(twoEndpoints()...)
	created := createRollout(t, svc)
	if _, err := svc.Start(context.Background(), "org-1", created.ID); err != nil {
		t.Fatalf("Start: %v", err)
	}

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

func TestMaterializeWaveIsIdempotent(t *testing.T) {
	svc, store := newTestService(twoEndpoints()...)
	created := createRollout(t, svc)
	if _, err := svc.Start(context.Background(), "org-1", created.ID); err != nil {
		t.Fatalf("Start: %v", err)
	}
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
	if _, err := svc.Start(context.Background(), "org-1", created.ID); err != nil {
		t.Fatalf("Start: %v", err)
	}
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
