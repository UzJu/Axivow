package postgres

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// 注意：本文件是 PostgreSQL 集成测试，依赖 00069/00070 迁移和共享测试库
// axivow_test。运行会 DROP 并重建 public schema，必须与并行任务串行执行。

func createTestAction(t *testing.T, store *Store, ctx context.Context, orgID, key string, status runtime.ActionStatus) runtime.Action {
	t.Helper()
	action, err := store.CreateAction(ctx, orgID, runtime.Action{
		Type:           "kill_switch",
		TargetType:     "endpoint",
		TargetID:       "00000000-0000-4000-8000-0000000000aa",
		Status:         status,
		Reason:         "test",
		IdempotencyKey: key,
	})
	if err != nil {
		t.Fatalf("CreateAction(%s): %v", key, err)
	}
	return action
}

func bootstrapControlActionOrg(ctx context.Context, t *testing.T, store *Store) string {
	t.Helper()
	orgID := "00000000-0000-4000-8000-0000000000c1"
	bootstrapOrg(ctx, t, store, orgID, "org-control-action", "admin")
	return orgID
}

func TestTransitionActionLifecycleAndEvents(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := bootstrapControlActionOrg(ctx, t, store)
	action := createTestAction(t, store, ctx, orgID, "lifecycle-1", runtime.ActionRequested)

	steps := []struct {
		from runtime.ActionStatus
		to   runtime.ActionStatus
	}{
		{runtime.ActionRequested, runtime.ActionPendingApproval},
		{runtime.ActionPendingApproval, runtime.ActionApproved},
		{runtime.ActionApproved, runtime.ActionDispatched},
		{runtime.ActionDispatched, runtime.ActionAcknowledged},
		{runtime.ActionAcknowledged, runtime.ActionExecuting},
		{runtime.ActionExecuting, runtime.ActionSucceeded},
		{runtime.ActionSucceeded, runtime.ActionVerified},
	}
	for i, step := range steps {
		evidence := map[string]any(nil)
		if step.to == runtime.ActionSucceeded {
			evidence = map[string]any{"exit_code": 0, "effect": "process_stopped"}
		}
		updated, err := store.TransitionAction(ctx, orgID, action.ID, step.from, step.to,
			"user", "00000000-0000-4000-8000-0000000000u1", "step",
			evidence)
		if err != nil {
			t.Fatalf("步骤 %d %s -> %s: %v", i, step.from, step.to, err)
		}
		if updated.Status != step.to {
			t.Fatalf("步骤 %d 状态 = %q，期望 %q", i, updated.Status, step.to)
		}
	}

	final, err := store.GetAction(ctx, orgID, action.ID)
	if err != nil {
		t.Fatalf("GetAction: %v", err)
	}
	if final.Status != runtime.ActionVerified {
		t.Fatalf("最终状态 = %q，期望 verified", final.Status)
	}
	if final.StateVersion != int64(len(steps)) {
		t.Fatalf("state_version = %d，期望 %d", final.StateVersion, len(steps))
	}
	if final.CompletedAt == nil {
		t.Fatal("终态应写入 completed_at")
	}
	if final.DeliveredAt == nil {
		t.Fatal("dispatched 应写入 delivered_at")
	}
	if final.UpdatedAt.Before(final.CreatedAt) {
		t.Fatalf("updated_at %v 早于 created_at %v", final.UpdatedAt, final.CreatedAt)
	}
	if got, _ := final.ResultEvidence["effect"].(string); got != "process_stopped" {
		t.Fatalf("result_evidence = %+v", final.ResultEvidence)
	}

	events, err := store.ListActionEvents(ctx, orgID, action.ID)
	if err != nil {
		t.Fatalf("ListActionEvents: %v", err)
	}
	if len(events) != len(steps) {
		t.Fatalf("事件数 = %d，期望 %d", len(events), len(steps))
	}
	for i, event := range events {
		if event.Seq != int64(i+1) {
			t.Fatalf("事件 %d seq = %d，期望连续 %d", i, event.Seq, i+1)
		}
		if event.EventType != runtime.ActionEventStatusTransition {
			t.Fatalf("事件 %d type = %q", i, event.EventType)
		}
		if event.FromStatus != steps[i].from || event.ToStatus != steps[i].to {
			t.Fatalf("事件 %d = %s -> %s，期望 %s -> %s", i, event.FromStatus, event.ToStatus, steps[i].from, steps[i].to)
		}
		if event.ActorType != "user" || event.ActorID != "00000000-0000-4000-8000-0000000000u1" {
			t.Fatalf("事件 %d actor = %s/%s", i, event.ActorType, event.ActorID)
		}
	}
}

func TestTransitionActionRejectsIllegalAndStale(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := bootstrapControlActionOrg(ctx, t, store)
	action := createTestAction(t, store, ctx, orgID, "illegal-1", runtime.ActionRequested)

	// requested -> succeeded 不在白名单。
	if _, err := store.TransitionAction(ctx, orgID, action.ID,
		runtime.ActionRequested, runtime.ActionSucceeded, "system", "", "skip", nil); !errors.Is(err, runtime.ErrInvalidActionTransition) {
		t.Fatalf("非法转移 err = %v，期望 ErrInvalidActionTransition", err)
	}
	// from 与当前状态不一致。
	if _, err := store.TransitionAction(ctx, orgID, action.ID,
		runtime.ActionApproved, runtime.ActionDispatched, "system", "", "stale", nil); !errors.Is(err, runtime.ErrActionStateConflict) {
		t.Fatalf("状态冲突 err = %v，期望 ErrActionStateConflict", err)
	}

	current, err := store.GetAction(ctx, orgID, action.ID)
	if err != nil {
		t.Fatalf("GetAction: %v", err)
	}
	if current.Status != runtime.ActionRequested || current.StateVersion != 0 {
		t.Fatalf("被拒转移后状态 = %q version=%d，不应变化", current.Status, current.StateVersion)
	}
	events, err := store.ListActionEvents(ctx, orgID, action.ID)
	if err != nil {
		t.Fatalf("ListActionEvents: %v", err)
	}
	if len(events) != 0 {
		t.Fatalf("被拒转移不应产生事件，实际 %d 条", len(events))
	}
}

func TestTransitionActionSameStateIsIdempotent(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := bootstrapControlActionOrg(ctx, t, store)
	action := createTestAction(t, store, ctx, orgID, "idem-1", runtime.ActionRequested)

	got, err := store.TransitionAction(ctx, orgID, action.ID,
		runtime.ActionRequested, runtime.ActionRequested, "agent", "agent-1", "repeat", map[string]any{"ignored": true})
	if err != nil {
		t.Fatalf("重复上报应幂等成功: %v", err)
	}
	if got.Status != runtime.ActionRequested || got.StateVersion != action.StateVersion {
		t.Fatalf("幂等返回 status=%q version=%d", got.Status, got.StateVersion)
	}
	events, err := store.ListActionEvents(ctx, orgID, action.ID)
	if err != nil {
		t.Fatalf("ListActionEvents: %v", err)
	}
	if len(events) != 0 {
		t.Fatalf("幂等上报不应产生事件，实际 %d 条", len(events))
	}
}

func TestTransitionActionTerminalCannotRollBack(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := bootstrapControlActionOrg(ctx, t, store)
	action := createTestAction(t, store, ctx, orgID, "terminal-1", runtime.ActionApproved)

	// approved -> cancelled 是合法转移；cancelled 是终态，迟到结果不能回退。
	if _, err := store.TransitionAction(ctx, orgID, action.ID,
		runtime.ActionApproved, runtime.ActionCancelled, "user", "u1", "cancel", nil); err != nil {
		t.Fatalf("approved -> cancelled: %v", err)
	}
	if _, err := store.TransitionAction(ctx, orgID, action.ID,
		runtime.ActionCancelled, runtime.ActionFailed, "agent", "agent-1", "late", nil); !errors.Is(err, runtime.ErrInvalidActionTransition) {
		t.Fatalf("终态回退 err = %v，期望 ErrInvalidActionTransition", err)
	}
	current, err := store.GetAction(ctx, orgID, action.ID)
	if err != nil {
		t.Fatalf("GetAction: %v", err)
	}
	if current.Status != runtime.ActionCancelled {
		t.Fatalf("终态被改变为 %q", current.Status)
	}
}

func TestTransitionActionConcurrentSingleWinner(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := bootstrapControlActionOrg(ctx, t, store)
	action := createTestAction(t, store, ctx, orgID, "concurrent-1", runtime.ActionRequested)

	start := make(chan struct{})
	errs := make(chan error, 2)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, err := store.TransitionAction(context.Background(), orgID, action.ID,
				runtime.ActionRequested, runtime.ActionApproved, "system", "", "concurrent", nil)
			errs <- err
		}()
	}
	close(start)
	wg.Wait()
	close(errs)

	var success, conflicts int
	for err := range errs {
		switch {
		case err == nil:
			success++
		case errors.Is(err, runtime.ErrActionStateConflict):
			conflicts++
		default:
			t.Fatalf("并发转移返回意外错误: %v", err)
		}
	}
	if success != 1 || conflicts != 1 {
		t.Fatalf("并发结果 success=%d conflicts=%d，期望各 1", success, conflicts)
	}

	current, err := store.GetAction(ctx, orgID, action.ID)
	if err != nil {
		t.Fatalf("GetAction: %v", err)
	}
	if current.Status != runtime.ActionApproved || current.StateVersion != 1 {
		t.Fatalf("并发后状态 = %q version=%d", current.Status, current.StateVersion)
	}
	events, err := store.ListActionEvents(ctx, orgID, action.ID)
	if err != nil {
		t.Fatalf("ListActionEvents: %v", err)
	}
	if len(events) != 1 || events[0].Seq != 1 {
		t.Fatalf("并发后事件 = %+v，期望仅 1 条 seq=1", events)
	}
}

func TestTransitionActionCrossOrganizationIsolated(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgA := bootstrapControlActionOrg(ctx, t, store)
	orgB := "00000000-0000-4000-8000-0000000000c2"
	bootstrapOrg(ctx, t, store, orgB, "org-control-action-b", "admin")
	action := createTestAction(t, store, ctx, orgA, "cross-org-1", runtime.ActionRequested)

	if _, err := store.GetAction(ctx, orgB, action.ID); !errors.Is(err, runtime.ErrNotFound) {
		t.Fatalf("跨组织 GetAction err = %v，期望 ErrNotFound", err)
	}
	if _, err := store.TransitionAction(ctx, orgB, action.ID,
		runtime.ActionRequested, runtime.ActionApproved, "system", "", "cross", nil); !errors.Is(err, runtime.ErrNotFound) {
		t.Fatalf("跨组织 TransitionAction err = %v，期望 ErrNotFound", err)
	}
	events, err := store.ListActionEvents(ctx, orgB, action.ID)
	if err != nil {
		t.Fatalf("ListActionEvents: %v", err)
	}
	if len(events) != 0 {
		t.Fatalf("跨组织事件不可见，实际 %d 条", len(events))
	}
}

func TestTransitionActionExpired(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := bootstrapControlActionOrg(ctx, t, store)
	// timestamptz 只有微秒精度：先截断再比较，避免 ns 余数造成随机失败。
	expiresAt := time.Now().Add(-time.Minute).Truncate(time.Microsecond)
	action, err := store.CreateAction(ctx, orgID, runtime.Action{
		Type:           "uninstall",
		TargetType:     "endpoint",
		TargetID:       "00000000-0000-4000-8000-0000000000aa",
		Status:         runtime.ActionRequested,
		Reason:         "expired test",
		IdempotencyKey: "expired-1",
		ExpiresAt:      &expiresAt,
	})
	if err != nil {
		t.Fatalf("CreateAction: %v", err)
	}
	if action.ExpiresAt == nil || !action.ExpiresAt.Equal(expiresAt) {
		t.Fatalf("expires_at 未落库: %+v", action.ExpiresAt)
	}

	updated, err := store.TransitionAction(ctx, orgID, action.ID,
		runtime.ActionRequested, runtime.ActionExpired, "system", "", "ttl elapsed", nil)
	if err != nil {
		t.Fatalf("requested -> expired: %v", err)
	}
	if updated.Status != runtime.ActionExpired || updated.CompletedAt == nil {
		t.Fatalf("过期后状态 = %q completed_at=%v", updated.Status, updated.CompletedAt)
	}
}

func TestUpdateActionStatusUsesStateMachine(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := bootstrapControlActionOrg(ctx, t, store)
	action := createTestAction(t, store, ctx, orgID, "legacy-update-1", runtime.ActionRequested)

	// requested -> succeeded 不在白名单，旧的无条件 UPDATE 语义必须消失。
	if _, err := store.UpdateActionStatus(ctx, orgID, action.ID, runtime.ActionSucceeded, "skip"); !errors.Is(err, runtime.ErrInvalidActionTransition) {
		t.Fatalf("UpdateActionStatus err = %v，期望 ErrInvalidActionTransition", err)
	}
	updated, err := store.UpdateActionStatus(ctx, orgID, action.ID, runtime.ActionApproved, "approved")
	if err != nil {
		t.Fatalf("requested -> approved: %v", err)
	}
	if updated.Status != runtime.ActionApproved {
		t.Fatalf("状态 = %q，期望 approved", updated.Status)
	}
}

func TestMarkActionDeliveredCAS(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := bootstrapControlActionOrg(ctx, t, store)
	action := createTestAction(t, store, ctx, orgID, "deliver-1", runtime.ActionRequested)

	if err := store.MarkActionDelivered(ctx, orgID, action.ID); err != nil {
		t.Fatalf("MarkActionDelivered: %v", err)
	}
	delivered, err := store.GetAction(ctx, orgID, action.ID)
	if err != nil {
		t.Fatalf("GetAction: %v", err)
	}
	if delivered.Status != runtime.ActionDispatched || delivered.DeliveredAt == nil {
		t.Fatalf("投递后状态 = %q delivered_at=%v", delivered.Status, delivered.DeliveredAt)
	}
	if delivered.StateVersion != 1 {
		t.Fatalf("state_version = %d，期望 1", delivered.StateVersion)
	}
	// Duplicate delivery is a no-op and must not bump the version again.
	if err := store.MarkActionDelivered(ctx, orgID, action.ID); err != nil {
		t.Fatalf("重复 MarkActionDelivered: %v", err)
	}
	again, err := store.GetAction(ctx, orgID, action.ID)
	if err != nil {
		t.Fatalf("GetAction: %v", err)
	}
	if again.StateVersion != delivered.StateVersion {
		t.Fatalf("重复投递改变了 state_version: %d -> %d", delivered.StateVersion, again.StateVersion)
	}

	// A terminal action must never be overwritten by a late delivery.
	if _, err := store.TransitionAction(ctx, orgID, action.ID,
		runtime.ActionDispatched, runtime.ActionFailed, "agent", "agent-1", "failed", nil); err != nil {
		t.Fatalf("dispatched -> failed: %v", err)
	}
	if err := store.MarkActionDelivered(ctx, orgID, action.ID); err != nil {
		t.Fatalf("终态上重复投递: %v", err)
	}
	terminal, err := store.GetAction(ctx, orgID, action.ID)
	if err != nil {
		t.Fatalf("GetAction: %v", err)
	}
	if terminal.Status != runtime.ActionFailed {
		t.Fatalf("终态被投递覆盖为 %q", terminal.Status)
	}
}

func TestPendingActionsExcludesPendingApproval(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := bootstrapControlActionOrg(ctx, t, store)
	endpointID := "00000000-0000-4000-8000-0000000000aa"
	for i, spec := range []struct {
		key    string
		status runtime.ActionStatus
	}{
		{"pending-requested", runtime.ActionRequested},
		{"pending-authorized", runtime.ActionAuthorized},
		{"pending-approved", runtime.ActionApproved},
		{"pending-approval", runtime.ActionPendingApproval},
	} {
		if _, err := store.CreateAction(ctx, orgID, runtime.Action{
			Type:           "kill_switch",
			TargetType:     "endpoint",
			TargetID:       endpointID,
			Status:         spec.status,
			Reason:         "pending test",
			IdempotencyKey: spec.key,
		}); err != nil {
			t.Fatalf("CreateAction %d: %v", i, err)
		}
	}
	actions, err := store.PendingActionsForEndpoint(ctx, orgID, endpointID)
	if err != nil {
		t.Fatalf("PendingActionsForEndpoint: %v", err)
	}
	if len(actions) != 3 {
		t.Fatalf("待投递动作数 = %d，期望 3（不含 pending_approval）", len(actions))
	}
	for _, action := range actions {
		if action.Status == runtime.ActionPendingApproval {
			t.Fatal("pending_approval 不应出现在待投递列表")
		}
	}
}

func createExpiringAction(t *testing.T, store *Store, ctx context.Context, orgID, key string, status runtime.ActionStatus, expiresAt *time.Time) runtime.Action {
	t.Helper()
	action, err := store.CreateAction(ctx, orgID, runtime.Action{
		Type:           "kill_switch",
		TargetType:     "endpoint",
		TargetID:       "00000000-0000-4000-8000-0000000000aa",
		Status:         status,
		Reason:         "expiry test",
		IdempotencyKey: key,
		ExpiresAt:      expiresAt,
	})
	if err != nil {
		t.Fatalf("CreateAction(%s): %v", key, err)
	}
	return action
}

func TestExpireDueActionsExpiresPreDispatchStates(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := bootstrapControlActionOrg(ctx, t, store)
	past := time.Now().UTC().Add(-time.Minute)

	specs := []struct {
		key    string
		status runtime.ActionStatus
	}{
		{"expire-requested", runtime.ActionRequested},
		{"expire-pending-approval", runtime.ActionPendingApproval},
		{"expire-approved", runtime.ActionApproved},
	}
	byID := make(map[string]runtime.ActionStatus, len(specs))
	for _, spec := range specs {
		action := createExpiringAction(t, store, ctx, orgID, spec.key, spec.status, &past)
		byID[action.ID] = spec.status
	}

	n, err := store.ExpireDueActions(ctx, orgID, time.Now().UTC(), 100)
	if err != nil {
		t.Fatalf("ExpireDueActions: %v", err)
	}
	if n != int64(len(specs)) {
		t.Fatalf("过期数 = %d，期望 %d", n, len(specs))
	}

	for actionID, from := range byID {
		action, err := store.GetAction(ctx, orgID, actionID)
		if err != nil {
			t.Fatalf("GetAction(%s): %v", actionID, err)
		}
		if action.Status != runtime.ActionExpired {
			t.Fatalf("动作 %s 状态 = %q，期望 expired", actionID, action.Status)
		}
		if action.StateVersion != 1 {
			t.Fatalf("动作 %s state_version = %d，期望 1", actionID, action.StateVersion)
		}
		if action.CompletedAt == nil {
			t.Fatalf("动作 %s 过期后应写入 completed_at", actionID)
		}

		events, err := store.ListActionEvents(ctx, orgID, actionID)
		if err != nil {
			t.Fatalf("ListActionEvents(%s): %v", actionID, err)
		}
		if len(events) != 1 {
			t.Fatalf("动作 %s 事件数 = %d，期望 1", actionID, len(events))
		}
		event := events[0]
		if event.Seq != 1 {
			t.Fatalf("动作 %s 事件 seq = %d，期望 1", actionID, event.Seq)
		}
		if event.EventType != runtime.ActionEventStatusTransition {
			t.Fatalf("动作 %s 事件类型 = %q", actionID, event.EventType)
		}
		if event.FromStatus != from || event.ToStatus != runtime.ActionExpired {
			t.Fatalf("动作 %s 事件 = %s -> %s，期望 %s -> expired",
				actionID, event.FromStatus, event.ToStatus, from)
		}
		if event.ActorType != "system" {
			t.Fatalf("动作 %s 事件 actor_type = %q，期望 system", actionID, event.ActorType)
		}
		if event.Reason != "deadline_exceeded" {
			t.Fatalf("动作 %s 事件 reason = %q，期望 deadline_exceeded", actionID, event.Reason)
		}
	}
}

func TestExpireDueActionsLeavesDispatchedExecutingAndTerminal(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := bootstrapControlActionOrg(ctx, t, store)
	past := time.Now().UTC().Add(-time.Minute)

	specs := []struct {
		key    string
		status runtime.ActionStatus
	}{
		{"keep-dispatched", runtime.ActionDispatched},
		{"keep-executing", runtime.ActionExecuting},
		{"keep-succeeded", runtime.ActionSucceeded},
	}
	created := make(map[string]runtime.Action, len(specs))
	for _, spec := range specs {
		action := createExpiringAction(t, store, ctx, orgID, spec.key, spec.status, &past)
		created[action.ID] = action
	}

	n, err := store.ExpireDueActions(ctx, orgID, time.Now().UTC(), 100)
	if err != nil {
		t.Fatalf("ExpireDueActions: %v", err)
	}
	if n != 0 {
		t.Fatalf("过期数 = %d，期望 0（已下发/执行中/终态不因离线过期改写）", n)
	}
	for actionID, before := range created {
		action, err := store.GetAction(ctx, orgID, actionID)
		if err != nil {
			t.Fatalf("GetAction(%s): %v", actionID, err)
		}
		if action.Status != before.Status {
			t.Fatalf("动作 %s 状态被改为 %q，期望保持 %q", actionID, action.Status, before.Status)
		}
		if action.StateVersion != before.StateVersion {
			t.Fatalf("动作 %s state_version = %d，期望保持 %d",
				actionID, action.StateVersion, before.StateVersion)
		}
		events, err := store.ListActionEvents(ctx, orgID, actionID)
		if err != nil {
			t.Fatalf("ListActionEvents(%s): %v", actionID, err)
		}
		if len(events) != 0 {
			t.Fatalf("动作 %s 不应产生过期事件，实际 %d 条", actionID, len(events))
		}
	}
}

func TestExpireDueActionsIgnoresFutureAndMissingDeadline(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := bootstrapControlActionOrg(ctx, t, store)
	future := time.Now().UTC().Add(time.Hour)

	createExpiringAction(t, store, ctx, orgID, "future-expiry", runtime.ActionRequested, &future)
	createExpiringAction(t, store, ctx, orgID, "no-expiry", runtime.ActionApproved, nil)

	n, err := store.ExpireDueActions(ctx, orgID, time.Now().UTC(), 100)
	if err != nil {
		t.Fatalf("ExpireDueActions: %v", err)
	}
	if n != 0 {
		t.Fatalf("过期数 = %d，期望 0（未来截止与无截止的动作不应过期）", n)
	}
}

func TestExpireDueActionsCrossOrganizationIsolated(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgA := bootstrapControlActionOrg(ctx, t, store)
	orgB := "00000000-0000-4000-8000-0000000000c3"
	bootstrapOrg(ctx, t, store, orgB, "org-control-action-expiry-b", "admin")
	past := time.Now().UTC().Add(-time.Minute)

	actionA := createExpiringAction(t, store, ctx, orgA, "cross-expire-a", runtime.ActionRequested, &past)
	actionB := createExpiringAction(t, store, ctx, orgB, "cross-expire-b", runtime.ActionApproved, &past)

	n, err := store.ExpireDueActions(ctx, orgA, time.Now().UTC(), 100)
	if err != nil {
		t.Fatalf("ExpireDueActions(orgA): %v", err)
	}
	if n != 1 {
		t.Fatalf("orgA 过期数 = %d，期望 1", n)
	}
	gotA, err := store.GetAction(ctx, orgA, actionA.ID)
	if err != nil {
		t.Fatalf("GetAction(orgA): %v", err)
	}
	if gotA.Status != runtime.ActionExpired {
		t.Fatalf("orgA 动作状态 = %q，期望 expired", gotA.Status)
	}
	gotB, err := store.GetAction(ctx, orgB, actionB.ID)
	if err != nil {
		t.Fatalf("GetAction(orgB): %v", err)
	}
	if gotB.Status != runtime.ActionApproved {
		t.Fatalf("orgB 动作被跨组织改写为 %q", gotB.Status)
	}

	n, err = store.ExpireDueActionsAll(ctx, time.Now().UTC())
	if err != nil {
		t.Fatalf("ExpireDueActionsAll: %v", err)
	}
	if n != 1 {
		t.Fatalf("跨组织过期数 = %d，期望 1（仅 orgB 剩余到期动作）", n)
	}
	gotB, err = store.GetAction(ctx, orgB, actionB.ID)
	if err != nil {
		t.Fatalf("GetAction(orgB): %v", err)
	}
	if gotB.Status != runtime.ActionExpired {
		t.Fatalf("orgB 动作状态 = %q，期望 expired", gotB.Status)
	}
}

func TestExpireDueActionsIdempotentAndEventSeqContinues(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := bootstrapControlActionOrg(ctx, t, store)
	past := time.Now().UTC().Add(-time.Minute)
	action := createExpiringAction(t, store, ctx, orgID, "idempotent-expiry", runtime.ActionPendingApproval, &past)

	if n, err := store.ExpireDueActions(ctx, orgID, time.Now().UTC(), 100); err != nil || n != 1 {
		t.Fatalf("首次过期 n=%d err=%v，期望 1/nil", n, err)
	}
	if n, err := store.ExpireDueActions(ctx, orgID, time.Now().UTC(), 100); err != nil || n != 0 {
		t.Fatalf("重复过期 n=%d err=%v，期望 0/nil", n, err)
	}

	current, err := store.GetAction(ctx, orgID, action.ID)
	if err != nil {
		t.Fatalf("GetAction: %v", err)
	}
	if current.Status != runtime.ActionExpired || current.StateVersion != 1 {
		t.Fatalf("重复过期后 status=%q version=%d，期望 expired/1", current.Status, current.StateVersion)
	}
	events, err := store.ListActionEvents(ctx, orgID, action.ID)
	if err != nil {
		t.Fatalf("ListActionEvents: %v", err)
	}
	if len(events) != 1 || events[0].Seq != 1 {
		t.Fatalf("重复过期后事件 = %+v，期望仅 1 条 seq=1", events)
	}

	// 过期后进入恢复流程时，事件 seq 必须延续而不是从 1 重新开始。
	if _, err := store.TransitionAction(ctx, orgID, action.ID,
		runtime.ActionExpired, runtime.ActionRecoveryRequested, "user", "u1", "recover", nil); err != nil {
		t.Fatalf("expired -> recovery_requested: %v", err)
	}
	events, err = store.ListActionEvents(ctx, orgID, action.ID)
	if err != nil {
		t.Fatalf("ListActionEvents: %v", err)
	}
	if len(events) != 2 || events[1].Seq != 2 {
		t.Fatalf("恢复事件 = %+v，期望 seq 连续到 2", events)
	}
	if events[1].FromStatus != runtime.ActionExpired || events[1].ToStatus != runtime.ActionRecoveryRequested {
		t.Fatalf("恢复事件 = %s -> %s", events[1].FromStatus, events[1].ToStatus)
	}
}

func TestExpireDueActionsProcessesAllBatches(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := bootstrapControlActionOrg(ctx, t, store)
	past := time.Now().UTC().Add(-time.Minute)

	for i := 0; i < 3; i++ {
		createExpiringAction(t, store, ctx, orgID, "batch-expire-"+string(rune('a'+i)), runtime.ActionRequested, &past)
	}

	// limit 小于到期数量时仍应在单次调用内分批处理完，避免积压。
	n, err := store.ExpireDueActions(ctx, orgID, time.Now().UTC(), 2)
	if err != nil {
		t.Fatalf("ExpireDueActions: %v", err)
	}
	if n != 3 {
		t.Fatalf("过期数 = %d，期望 3", n)
	}
}

// --- P2.4 target expansion and delivery queries ---

func insertActionTestInstallation(t *testing.T, store *Store, orgID, endpointID, installationID string) {
	t.Helper()
	if _, err := store.pool.Exec(context.Background(), `
INSERT INTO agent_installations (organization_id, endpoint_id, installation_id)
VALUES ($1, $2, $3)`, orgID, endpointID, installationID); err != nil {
		t.Fatalf("插入 installation %s: %v", installationID, err)
	}
}

func insertActionTestGroup(t *testing.T, store *Store, orgID, name string, endpointIDs ...string) string {
	t.Helper()
	var groupID string
	if err := store.pool.QueryRow(context.Background(), `
INSERT INTO endpoint_groups (organization_id, name) VALUES ($1, $2) RETURNING id::text`,
		orgID, name).Scan(&groupID); err != nil {
		t.Fatalf("插入 endpoint group %s: %v", name, err)
	}
	for _, endpointID := range endpointIDs {
		if _, err := store.pool.Exec(context.Background(), `
UPDATE endpoints SET group_id = $1 WHERE organization_id = $2 AND id::text = $3`,
			groupID, orgID, endpointID); err != nil {
			t.Fatalf("把端点 %s 加入组: %v", endpointID, err)
		}
	}
	return groupID
}

// TestPendingActionsIncludesSessionAndAgentTargets proves delivery is scoped by
// resolved ownership: endpoint, session and agent targets are returned only for
// the endpoint that owns them, and another organization's rows never leak in.
func TestPendingActionsIncludesSessionAndAgentTargets(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := bootstrapControlActionOrg(ctx, t, store)
	endpointA := insertRiskTestEndpoint(t, store, orgID, "host-a")
	endpointB := insertRiskTestEndpoint(t, store, orgID, "host-b")
	sessionA := insertRiskTestSession(t, store, orgID, endpointA, "native-a", time.Now().UTC())
	sessionB := insertRiskTestSession(t, store, orgID, endpointB, "native-b", time.Now().UTC())
	insertActionTestInstallation(t, store, orgID, endpointA, "inst-a")
	insertActionTestInstallation(t, store, orgID, endpointB, "inst-b")

	specs := []runtime.Action{
		{Type: "kill_switch", TargetType: "endpoint", TargetID: endpointA, IdempotencyKey: "dlv-ep-a"},
		{Type: "kill_switch", TargetType: "session", TargetID: sessionA, IdempotencyKey: "dlv-sess-a",
			Parameters: map[string]string{"native_session_id": "native-a", "product": "claude-code"}},
		{Type: "kill_switch", TargetType: "agent", TargetID: "inst-a", IdempotencyKey: "dlv-agent-a"},
		{Type: "kill_switch", TargetType: "agent", TargetID: "claude-instance-a", IdempotencyKey: "dlv-agent-native",
			Parameters: map[string]string{"agent_installation_id": "inst-a"}},
		{Type: "kill_switch", TargetType: "endpoint", TargetID: endpointB, IdempotencyKey: "dlv-ep-b"},
		{Type: "kill_switch", TargetType: "session", TargetID: sessionB, IdempotencyKey: "dlv-sess-b"},
		{Type: "kill_switch", TargetType: "agent", TargetID: "inst-b", IdempotencyKey: "dlv-agent-b"},
	}
	for i := range specs {
		specs[i].Status = runtime.ActionApproved
		specs[i].Reason = "delivery scope test"
		if _, err := store.CreateAction(ctx, orgID, specs[i]); err != nil {
			t.Fatalf("CreateAction(%s): %v", specs[i].IdempotencyKey, err)
		}
	}

	// Another organization's action targeting endpoint A must never be returned
	// for org-1 delivery.
	otherOrg := "00000000-0000-4000-8000-0000000000c2"
	bootstrapOrg(ctx, t, store, otherOrg, "org-other-control", "admin")
	if _, err := store.CreateAction(ctx, otherOrg, runtime.Action{
		Type: "kill_switch", TargetType: "endpoint", TargetID: endpointA,
		Status: runtime.ActionApproved, Reason: "other org", IdempotencyKey: "dlv-other-org",
	}); err != nil {
		t.Fatalf("CreateAction(other org): %v", err)
	}

	actionsA, err := store.PendingActionsForEndpoint(ctx, orgID, endpointA)
	if err != nil {
		t.Fatalf("PendingActionsForEndpoint(A): %v", err)
	}
	if len(actionsA) != 4 {
		t.Fatalf("端点 A 待投递数 = %d，期望 4（endpoint/session/agent/agent-native）", len(actionsA))
	}
	for _, action := range actionsA {
		if action.OrganizationID != orgID {
			t.Fatalf("返回了其他组织的动作：%+v", action)
		}
		switch action.TargetType {
		case "endpoint":
			if action.TargetID != endpointA {
				t.Fatalf("端点目标 = %q，期望只返回 %q", action.TargetID, endpointA)
			}
		case "session":
			if action.TargetID != sessionA {
				t.Fatalf("会话目标 = %q，期望只返回 %q", action.TargetID, sessionA)
			}
		case "agent":
			if action.TargetID != "inst-a" && action.Parameters["agent_installation_id"] != "inst-a" {
				t.Fatalf("Agent 目标未解析到端点 A：%+v", action)
			}
		default:
			t.Fatalf("未知目标类型 %q", action.TargetType)
		}
	}

	actionsB, err := store.PendingActionsForEndpoint(ctx, orgID, endpointB)
	if err != nil {
		t.Fatalf("PendingActionsForEndpoint(B): %v", err)
	}
	if len(actionsB) != 3 {
		t.Fatalf("端点 B 待投递数 = %d，期望 3", len(actionsB))
	}
}

func TestCreateActionBatchPersistsParentAndChildren(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := bootstrapControlActionOrg(ctx, t, store)
	endpointA := insertRiskTestEndpoint(t, store, orgID, "host-a")
	endpointB := insertRiskTestEndpoint(t, store, orgID, "host-b")

	batch := runtime.ActionBatch{
		ActionType: "kill_switch", TargetType: "endpoint_group", TargetCount: 2,
		Status: string(runtime.ActionPendingApproval), CreatedBy: "user-1",
	}
	children := []runtime.Action{
		{Type: "kill_switch", TargetType: "endpoint", TargetID: endpointA,
			Status: runtime.ActionPendingApproval, Reason: "batch", IdempotencyKey: "batch-a"},
		{Type: "kill_switch", TargetType: "endpoint", TargetID: endpointB,
			Status: runtime.ActionPendingApproval, Reason: "batch", IdempotencyKey: "batch-b"},
	}
	createdBatch, createdActions, err := store.CreateActionBatch(ctx, orgID, batch, children)
	if err != nil {
		t.Fatalf("CreateActionBatch: %v", err)
	}
	if createdBatch.ID == "" || createdBatch.TargetCount != 2 {
		t.Fatalf("batch = %+v", createdBatch)
	}
	if len(createdActions) != 2 {
		t.Fatalf("子 action 数 = %d，期望 2", len(createdActions))
	}
	for _, action := range createdActions {
		if action.ParentBatchID != createdBatch.ID {
			t.Fatalf("parent_batch_id = %q，期望 %q", action.ParentBatchID, createdBatch.ID)
		}
		reloaded, err := store.GetAction(ctx, orgID, action.ID)
		if err != nil {
			t.Fatalf("GetAction: %v", err)
		}
		if reloaded.ParentBatchID != createdBatch.ID {
			t.Fatalf("重新读取的 parent_batch_id = %q", reloaded.ParentBatchID)
		}
	}

	// A retried batch must roll back completely: no second batch row and no
	// duplicate children.
	if _, _, err := store.CreateActionBatch(ctx, orgID, batch, children); err == nil {
		t.Fatal("重复幂等键的批次必须失败")
	}
	var batchCount int
	if err := store.pool.QueryRow(ctx, `SELECT COUNT(*) FROM control_action_batches WHERE organization_id = $1`, orgID).Scan(&batchCount); err != nil {
		t.Fatalf("统计批次数: %v", err)
	}
	if batchCount != 1 {
		t.Fatalf("批次数 = %d，期望 1", batchCount)
	}
}

func TestRemainingBatchActionsCountsOnlyQueuedSiblings(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := bootstrapControlActionOrg(ctx, t, store)
	endpointA := insertRiskTestEndpoint(t, store, orgID, "host-a")
	endpointB := insertRiskTestEndpoint(t, store, orgID, "host-b")
	createdBatch, createdActions, err := store.CreateActionBatch(ctx, orgID, runtime.ActionBatch{
		ActionType: "kill_switch", TargetType: "endpoint_group", TargetCount: 2, Status: "approved",
	}, []runtime.Action{
		{Type: "kill_switch", TargetType: "endpoint", TargetID: endpointA,
			Status: runtime.ActionApproved, Reason: "batch", IdempotencyKey: "rem-a"},
		{Type: "kill_switch", TargetType: "endpoint", TargetID: endpointB,
			Status: runtime.ActionApproved, Reason: "batch", IdempotencyKey: "rem-b"},
	})
	if err != nil {
		t.Fatalf("CreateActionBatch: %v", err)
	}
	remaining, err := store.RemainingBatchActions(ctx, orgID, createdBatch.ID, createdActions[0].ID)
	if err != nil {
		t.Fatalf("RemainingBatchActions: %v", err)
	}
	if remaining != 1 {
		t.Fatalf("remaining = %d，期望 1", remaining)
	}
	if err := store.MarkActionDelivered(ctx, orgID, createdActions[1].ID); err != nil {
		t.Fatalf("MarkActionDelivered: %v", err)
	}
	remaining, err = store.RemainingBatchActions(ctx, orgID, createdBatch.ID, createdActions[0].ID)
	if err != nil {
		t.Fatalf("RemainingBatchActions: %v", err)
	}
	if remaining != 0 {
		t.Fatalf("已投递的兄弟动作不应再持有共享 grant，remaining = %d", remaining)
	}
}
