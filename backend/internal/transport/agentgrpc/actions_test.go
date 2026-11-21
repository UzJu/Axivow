package agentgrpc

import (
	"context"
	"testing"

	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/runtime"
)

func TestMapActionResultStatus(t *testing.T) {
	cases := []struct {
		in   agentv1.ActionStatus
		want runtime.ActionStatus
		ok   bool
	}{
		{agentv1.ActionStatus_ACTION_STATUS_ACKNOWLEDGED, runtime.ActionAcknowledged, true},
		{agentv1.ActionStatus_ACTION_STATUS_EXECUTING, runtime.ActionExecuting, true},
		{agentv1.ActionStatus_ACTION_STATUS_SUCCEEDED, runtime.ActionSucceeded, true},
		{agentv1.ActionStatus_ACTION_STATUS_FAILED, runtime.ActionFailed, true},
		{agentv1.ActionStatus_ACTION_STATUS_UNSUPPORTED, runtime.ActionUnsupported, true},
		{agentv1.ActionStatus_ACTION_STATUS_RECOVERED, runtime.ActionRecovered, true},
		{agentv1.ActionStatus_ACTION_STATUS_UNSPECIFIED, "", false},
	}
	for _, tc := range cases {
		got, ok := mapActionResultStatus(tc.in)
		if ok != tc.ok || got != tc.want {
			t.Fatalf("mapActionResultStatus(%v) = (%q, %v), want (%q, %v)", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}

func TestMapUpgradeOutcome(t *testing.T) {
	cases := []struct {
		in   agentv1.UpgradeOutcome
		want runtime.ActionStatus
		ok   bool
	}{
		{agentv1.UpgradeOutcome_UPGRADE_OUTCOME_SUCCEEDED, runtime.ActionSucceeded, true},
		{agentv1.UpgradeOutcome_UPGRADE_OUTCOME_FAILED, runtime.ActionFailed, true},
		{agentv1.UpgradeOutcome_UPGRADE_OUTCOME_ROLLED_BACK, runtime.ActionRolledBack, true},
		{agentv1.UpgradeOutcome_UPGRADE_OUTCOME_EXPIRED, runtime.ActionExpired, true},
		{agentv1.UpgradeOutcome_UPGRADE_OUTCOME_UNSPECIFIED, "", false},
	}
	for _, tc := range cases {
		got, ok := mapUpgradeOutcome(tc.in)
		if ok != tc.ok || got != tc.want {
			t.Fatalf("mapUpgradeOutcome(%v) = (%q, %v), want (%q, %v)", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}

func TestActionResultRecordsStatus(t *testing.T) {
	store := &fakeActionStore{actions: map[string]runtime.Action{
		"cmd-1": {ID: "cmd-1", Type: "kill_switch", TargetType: "endpoint", TargetID: "ep-1"},
	}}
	srv := NewServer(nil, &fakeStatusStore{}, nil, nil, store, nil)
	if err := srv.handleActionResult(context.Background(), endpointInst(), &agentv1.ActionResult{
		CommandId: "cmd-1",
		Status:    agentv1.ActionStatus_ACTION_STATUS_EXECUTING,
		Reason:    "stopping",
	}); err != nil {
		t.Fatalf("handleActionResult: %v", err)
	}
	updates := store.updateLog()
	if len(updates) != 1 || updates[0].status != runtime.ActionExecuting || updates[0].reason != "stopping" {
		t.Fatalf("updates = %+v", updates)
	}
}

func TestActionResultIgnoresActionAssignedToAnotherEndpoint(t *testing.T) {
	store := &fakeActionStore{actions: map[string]runtime.Action{
		"cmd-1": {ID: "cmd-1", Type: "uninstall", TargetType: "endpoint", TargetID: "ep-other"},
	}}
	inv := &fakeStatusStore{}
	srv := NewServer(nil, inv, nil, nil, store, nil)
	if err := srv.handleActionResult(context.Background(), endpointInst(), &agentv1.ActionResult{
		CommandId: "cmd-1",
		Status:    agentv1.ActionStatus_ACTION_STATUS_SUCCEEDED,
	}); err != nil {
		t.Fatalf("handleActionResult: %v", err)
	}
	if got := store.updateLog(); len(got) != 0 {
		t.Fatalf("不应更新其他端点的动作，updates = %+v", got)
	}
	if got := inv.recordedStatuses(); len(got) != 0 {
		t.Fatalf("不应修改其他端点状态，statuses = %+v", got)
	}
}

func TestUninstallSucceededMarksEndpointUninstalled(t *testing.T) {
	store := &fakeActionStore{actions: map[string]runtime.Action{
		"cmd-1": {ID: "cmd-1", Type: "uninstall", TargetType: "endpoint", TargetID: "ep-1"},
	}}
	inv := &fakeStatusStore{}
	srv := NewServer(nil, inv, nil, nil, store, nil)
	if err := srv.handleActionResult(context.Background(), endpointInst(), &agentv1.ActionResult{
		CommandId: "cmd-1",
		Status:    agentv1.ActionStatus_ACTION_STATUS_SUCCEEDED,
	}); err != nil {
		t.Fatalf("handleActionResult: %v", err)
	}
	updates := store.updateLog()
	if len(updates) != 1 || updates[0].status != runtime.ActionSucceeded {
		t.Fatalf("action updates = %+v", updates)
	}
	// SetEndpointStatus(uninstalled) is also what clears the installation token.
	statuses := inv.recordedStatuses()
	if len(statuses) != 1 || statuses[0] != inventory.EndpointUninstalled {
		t.Fatalf("endpoint statuses = %+v, want [uninstalled]", statuses)
	}
}

func TestUninstallAcknowledgedMarksUninstalling(t *testing.T) {
	store := &fakeActionStore{actions: map[string]runtime.Action{
		"cmd-1": {ID: "cmd-1", Type: "uninstall", TargetType: "endpoint", TargetID: "ep-1", Status: runtime.ActionSent},
	}}
	inv := &fakeStatusStore{}
	srv := NewServer(nil, inv, nil, nil, store, nil)
	if err := srv.handleActionResult(context.Background(), endpointInst(), &agentv1.ActionResult{
		CommandId: "cmd-1",
		Status:    agentv1.ActionStatus_ACTION_STATUS_ACKNOWLEDGED,
	}); err != nil {
		t.Fatalf("handleActionResult: %v", err)
	}
	// 受理只代表开始清理：端点显示 uninstalling，绝不显示 uninstalled。
	if got := inv.recordedStatuses(); len(got) != 1 || got[0] != inventory.EndpointUninstalling {
		t.Fatalf("endpoint statuses = %+v, want [uninstalling]", got)
	}
}

func TestUninstallFollowUpAfterAcknowledgeMarksUninstalled(t *testing.T) {
	store := &fakeActionStore{actions: map[string]runtime.Action{
		"cmd-1": {ID: "cmd-1", Type: "uninstall", TargetType: "endpoint", TargetID: "ep-1", Status: runtime.ActionAcknowledged},
	}}
	inv := &fakeStatusStore{}
	srv := NewServer(nil, inv, nil, nil, store, nil)
	for _, status := range []agentv1.ActionStatus{
		agentv1.ActionStatus_ACTION_STATUS_EXECUTING,
		agentv1.ActionStatus_ACTION_STATUS_SUCCEEDED,
	} {
		if err := srv.handleActionResult(context.Background(), endpointInst(), &agentv1.ActionResult{
			CommandId: "cmd-1",
			Status:    status,
			Reason:    "卸载清理已完成",
		}); err != nil {
			t.Fatalf("handleActionResult(%s): %v", status, err)
		}
	}
	if got := inv.recordedStatuses(); len(got) != 1 || got[0] != inventory.EndpointUninstalled {
		t.Fatalf("endpoint statuses = %+v, want [uninstalled]", got)
	}
	action, err := store.GetAction(context.Background(), "", "cmd-1")
	if err != nil || action.Status != runtime.ActionSucceeded {
		t.Fatalf("action = %+v err=%v，最终应为 succeeded", action, err)
	}
}

func TestUninstallExecutingStaysPending(t *testing.T) {
	store := &fakeActionStore{actions: map[string]runtime.Action{
		"cmd-1": {ID: "cmd-1", Type: "uninstall", TargetType: "endpoint", TargetID: "ep-1", Status: runtime.ActionSent},
	}}
	inv := &fakeStatusStore{}
	srv := NewServer(nil, inv, nil, nil, store, nil)
	if err := srv.handleActionResult(context.Background(), endpointInst(), &agentv1.ActionResult{
		CommandId: "cmd-1",
		Status:    agentv1.ActionStatus_ACTION_STATUS_EXECUTING,
	}); err != nil {
		t.Fatalf("handleActionResult: %v", err)
	}
	if got := inv.recordedStatuses(); len(got) != 0 {
		t.Fatalf("执行中不得改变端点状态，statuses=%+v", got)
	}
}

func TestUninstallFailedNeverMarksUninstalled(t *testing.T) {
	cases := []struct {
		reason string
		want   inventory.EndpointStatus
	}{
		{reason: "helper cleanup failed", want: inventory.EndpointUninstallFailed},
		{reason: "partial cleanup: hook removal failed", want: inventory.EndpointUninstallPartial},
	}
	for _, tc := range cases {
		store := &fakeActionStore{actions: map[string]runtime.Action{
			"cmd-1": {ID: "cmd-1", Type: "uninstall", TargetType: "endpoint", TargetID: "ep-1"},
		}}
		inv := &fakeStatusStore{}
		srv := NewServer(nil, inv, nil, nil, store, nil)
		if err := srv.handleActionResult(context.Background(), endpointInst(), &agentv1.ActionResult{
			CommandId: "cmd-1",
			Status:    agentv1.ActionStatus_ACTION_STATUS_FAILED,
			Reason:    tc.reason,
		}); err != nil {
			t.Fatalf("handleActionResult: %v", err)
		}
		statuses := inv.recordedStatuses()
		if len(statuses) != 1 || statuses[0] != tc.want {
			t.Fatalf("reason %q: statuses = %+v, want [%s]", tc.reason, statuses, tc.want)
		}
	}
}

func TestUpgradeResultOnlySuccessIsSuccess(t *testing.T) {
	cases := []struct {
		outcome agentv1.UpgradeOutcome
		want    runtime.ActionStatus
	}{
		{agentv1.UpgradeOutcome_UPGRADE_OUTCOME_SUCCEEDED, runtime.ActionSucceeded},
		{agentv1.UpgradeOutcome_UPGRADE_OUTCOME_FAILED, runtime.ActionFailed},
		{agentv1.UpgradeOutcome_UPGRADE_OUTCOME_ROLLED_BACK, runtime.ActionRolledBack},
		{agentv1.UpgradeOutcome_UPGRADE_OUTCOME_EXPIRED, runtime.ActionExpired},
	}
	for _, tc := range cases {
		store := &fakeActionStore{actions: map[string]runtime.Action{
			"job-1": {ID: "job-1", Type: "upgrade", TargetType: "endpoint", TargetID: "ep-1"},
		}}
		srv := NewServer(nil, &fakeStatusStore{}, nil, nil, store, nil)
		if err := srv.handleUpgradeResult(context.Background(), endpointInst(), &agentv1.UpgradeResult{
			JobId:   "job-1",
			Outcome: tc.outcome,
			Reason:  "reported",
		}); err != nil {
			t.Fatalf("handleUpgradeResult: %v", err)
		}
		updates := store.updateLog()
		if len(updates) != 1 || updates[0].status != tc.want || updates[0].reason != "reported" {
			t.Fatalf("outcome %v: updates = %+v, want %s", tc.outcome, updates, tc.want)
		}
	}
}

func TestActionResultCannotSucceedAnUpgrade(t *testing.T) {
	// Upgrades must report through UpgradeResult; an ActionResult must not be
	// able to mark them successful.
	store := &fakeActionStore{actions: map[string]runtime.Action{
		"job-1": {ID: "job-1", Type: "upgrade", TargetType: "endpoint", TargetID: "ep-1"},
	}}
	srv := NewServer(nil, &fakeStatusStore{}, nil, nil, store, nil)
	if err := srv.handleActionResult(context.Background(), endpointInst(), &agentv1.ActionResult{
		CommandId: "job-1",
		Status:    agentv1.ActionStatus_ACTION_STATUS_SUCCEEDED,
	}); err != nil {
		t.Fatalf("handleActionResult: %v", err)
	}
	if got := store.updateLog(); len(got) != 0 {
		t.Fatalf("Upgrade 不应经 ActionResult 改变状态，updates = %+v", got)
	}
}

func TestRecoverPartialMarksOriginalRecoveredWithPartialEvidence(t *testing.T) {
	store := &fakeActionStore{actions: map[string]runtime.Action{
		"cmd-rec": {
			ID: "cmd-rec", Type: "recover", TargetType: "endpoint", TargetID: "ep-1",
			Status:     runtime.ActionExecuting,
			Parameters: map[string]string{"original_action_id": "act-orig"},
		},
		"act-orig": {
			ID: "act-orig", Type: "kill_switch", TargetType: "endpoint", TargetID: "ep-1",
			Status: runtime.ActionRecoveryRequested,
		},
	}}
	srv := NewServer(nil, &fakeStatusStore{}, nil, nil, store, nil)
	if err := srv.handleActionResult(context.Background(), endpointInst(), &agentv1.ActionResult{
		CommandId: "cmd-rec",
		Status:    agentv1.ActionStatus_ACTION_STATUS_PARTIAL,
		Reason:    "已清理 1 个本地软风险缓存；被终止进程需用户重启",
	}); err != nil {
		t.Fatalf("handleActionResult: %v", err)
	}
	if got := store.actions["act-orig"].Status; got != runtime.ActionRecovered {
		t.Fatalf("原动作状态 = %s，期望 recovered", got)
	}
	events := store.events["act-orig"]
	if len(events) != 2 {
		t.Fatalf("原动作事件数 = %d，期望 recovery_requested->recovering->recovered", len(events))
	}
	last := events[len(events)-1]
	if last.FromStatus != runtime.ActionRecovering || last.ToStatus != runtime.ActionRecovered {
		t.Fatalf("最后事件 = %s -> %s", last.FromStatus, last.ToStatus)
	}
	if partial, _ := last.Payload["partial"].(bool); !partial {
		t.Fatalf("证据未标记 partial: %+v", last.Payload)
	}
	if verified, ok := last.Payload["verified"].(bool); !ok || verified {
		t.Fatalf("证据 verified 必须为 false: %+v", last.Payload)
	}
	if last.Payload["recovery_status"] != string(runtime.ActionPartial) {
		t.Fatalf("recovery_status = %v", last.Payload["recovery_status"])
	}
}

func TestRecoverUnsupportedKeepsOriginalRecoveryRequested(t *testing.T) {
	store := &fakeActionStore{actions: map[string]runtime.Action{
		"cmd-rec": {
			ID: "cmd-rec", Type: "recover", TargetType: "endpoint", TargetID: "ep-1",
			Status:     runtime.ActionApproved,
			Parameters: map[string]string{"original_action_id": "act-orig"},
		},
		"act-orig": {
			ID: "act-orig", Type: "kill_switch", TargetType: "endpoint", TargetID: "ep-1",
			Status: runtime.ActionRecoveryRequested,
		},
	}}
	srv := NewServer(nil, &fakeStatusStore{}, nil, nil, store, nil)
	if err := srv.handleActionResult(context.Background(), endpointInst(), &agentv1.ActionResult{
		CommandId: "cmd-rec",
		Status:    agentv1.ActionStatus_ACTION_STATUS_UNSUPPORTED,
		Reason:    "未发现可恢复的本地软状态",
	}); err != nil {
		t.Fatalf("handleActionResult: %v", err)
	}
	if got := store.actions["act-orig"].Status; got != runtime.ActionRecoveryRequested {
		t.Fatalf("原动作状态 = %s，期望保持 recovery_requested，不得伪造 recovered", got)
	}
	if events := store.events["act-orig"]; len(events) != 0 {
		t.Fatalf("unsupported 不得推进原动作，events = %+v", events)
	}
}

func TestRecoverLateResultForRecoveredOriginalIsIgnored(t *testing.T) {
	store := &fakeActionStore{actions: map[string]runtime.Action{
		"cmd-rec": {
			ID: "cmd-rec", Type: "recover", TargetType: "endpoint", TargetID: "ep-1",
			Status:     runtime.ActionExecuting,
			Parameters: map[string]string{"original_action_id": "act-orig"},
		},
		"act-orig": {
			ID: "act-orig", Type: "kill_switch", TargetType: "endpoint", TargetID: "ep-1",
			Status: runtime.ActionRecovered,
		},
	}}
	srv := NewServer(nil, &fakeStatusStore{}, nil, nil, store, nil)
	if err := srv.handleActionResult(context.Background(), endpointInst(), &agentv1.ActionResult{
		CommandId: "cmd-rec",
		Status:    agentv1.ActionStatus_ACTION_STATUS_PARTIAL,
	}); err != nil {
		t.Fatalf("handleActionResult: %v", err)
	}
	if got := store.actions["act-orig"].Status; got != runtime.ActionRecovered {
		t.Fatalf("终态原动作不得回退，当前 %s", got)
	}
	if events := store.events["act-orig"]; len(events) != 0 {
		t.Fatalf("迟到结果不得追加原动作事件，events = %+v", events)
	}
}

func TestRecoverResultWithoutOriginalActionIDIsIgnored(t *testing.T) {
	store := &fakeActionStore{actions: map[string]runtime.Action{
		"cmd-rec": {
			ID: "cmd-rec", Type: "recover", TargetType: "endpoint", TargetID: "ep-1",
			Status: runtime.ActionExecuting,
		},
	}}
	srv := NewServer(nil, &fakeStatusStore{}, nil, nil, store, nil)
	if err := srv.handleActionResult(context.Background(), endpointInst(), &agentv1.ActionResult{
		CommandId: "cmd-rec",
		Status:    agentv1.ActionStatus_ACTION_STATUS_PARTIAL,
	}); err != nil {
		t.Fatalf("handleActionResult: %v", err)
	}
	if updates := store.updateLog(); len(updates) != 1 || updates[0].status != runtime.ActionPartial {
		t.Fatalf("recover action 自身结果仍应记录，updates = %+v", updates)
	}
}

func TestUpgradeResultIntermediateStageIsIgnored(t *testing.T) {
	store := &fakeActionStore{actions: map[string]runtime.Action{
		"job-1": {ID: "job-1", Type: "upgrade", TargetType: "endpoint", TargetID: "ep-1"},
	}}
	srv := NewServer(nil, &fakeStatusStore{}, nil, nil, store, nil)
	if err := srv.handleUpgradeResult(context.Background(), endpointInst(), &agentv1.UpgradeResult{
		JobId: "job-1",
		Stage: agentv1.UpgradeStage_UPGRADE_STAGE_DOWNLOADING,
	}); err != nil {
		t.Fatalf("handleUpgradeResult: %v", err)
	}
	if got := store.updateLog(); len(got) != 0 {
		t.Fatalf("中间阶段不应改变最终状态，updates = %+v", got)
	}
}
