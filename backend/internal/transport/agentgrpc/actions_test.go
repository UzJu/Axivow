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

func TestUninstallResultRequiresDeliveryAndVerification(t *testing.T) {
	cases := []struct {
		name     string
		initial  runtime.ActionStatus
		status   agentv1.ActionStatus
		proof    bool
		reason   string
		want     runtime.ActionStatus
		endpoint inventory.EndpointStatus
	}{
		{"requested", runtime.ActionRequested, agentv1.ActionStatus_ACTION_STATUS_VERIFIED, true, "", runtime.ActionRequested, ""},
		{"agent received", runtime.ActionDispatched, agentv1.ActionStatus_ACTION_STATUS_ACKNOWLEDGED, false, "", runtime.ActionAcknowledged, inventory.EndpointUninstalling},
		{"legacy verification while process runs", runtime.ActionAcknowledged, agentv1.ActionStatus_ACTION_STATUS_VERIFIED, true, "", runtime.ActionPartial, inventory.EndpointUninstallUnconfirmed},
		{"missing postcheck", runtime.ActionAcknowledged, agentv1.ActionStatus_ACTION_STATUS_VERIFIED, false, "", runtime.ActionPartial, inventory.EndpointUninstallUnconfirmed},
		{"legacy success", runtime.ActionExecuting, agentv1.ActionStatus_ACTION_STATUS_SUCCEEDED, false, "", runtime.ActionPartial, inventory.EndpointUninstallUnconfirmed},
		{"pending remediation", runtime.ActionAcknowledged, agentv1.ActionStatus_ACTION_STATUS_PARTIAL, false, "reboot required", runtime.ActionPartial, inventory.EndpointUninstallPartial},
		{"failed", runtime.ActionAcknowledged, agentv1.ActionStatus_ACTION_STATUS_FAILED, false, "service removal failed", runtime.ActionFailed, inventory.EndpointUninstallFailed},
		{"partial failure", runtime.ActionAcknowledged, agentv1.ActionStatus_ACTION_STATUS_FAILED, false, "partial cleanup: hook removal failed", runtime.ActionFailed, inventory.EndpointUninstallPartial},
		{"late ack", runtime.ActionVerified, agentv1.ActionStatus_ACTION_STATUS_ACKNOWLEDGED, false, "", runtime.ActionVerified, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			store := &fakeActionStore{actions: map[string]runtime.Action{
				"cmd-1": {ID: "cmd-1", Type: "uninstall", TargetType: "endpoint", TargetID: "ep-1", Status: tc.initial},
			}}
			srv := NewServer(nil, nil, nil, nil, store, nil)
			result := &agentv1.ActionResult{CommandId: "cmd-1", Status: tc.status, Reason: tc.reason}
			if tc.proof {
				result.DeliveredStatus = agentv1.DeliveredStatus_DELIVERED_STATUS_DELIVERED
				result.EffectStatus = agentv1.EffectStatus_EFFECT_STATUS_VERIFIED
				result.Evidence = &agentv1.ActionEvidence{EvidenceType: "uninstall_postcheck", SubjectType: "endpoint", SubjectId: "ep-1", Verified: true, VerificationSource: "local_os_postcheck"}
			}
			if err := srv.handleActionResult(ctx, endpointInst(), result); err != nil {
				t.Fatal(err)
			}
			action, err := store.GetAction(ctx, "", "cmd-1")
			projected, _ := action.ResultEvidence["endpoint_status"].(string)
			if err != nil || action.Status != tc.want || projected != string(tc.endpoint) {
				t.Fatalf("action=%s projected=%s error=%v, want %s and %s", action.Status, projected, err, tc.want, tc.endpoint)
			}
			if tc.endpoint == inventory.EndpointUninstalled && action.ResultEvidence["verified"] != true {
				t.Fatalf("missing OS post-check in action evidence: %v", action.ResultEvidence)
			}
		})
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
