package agentgrpc

import (
	"context"
	"sync"
	"testing"
	"time"

	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// fakeActionStore implements just the runtime.Store methods the control
// server uses, so tests can assert delivery and status transitions.
type fakeActionStore struct {
	runtime.Store
	mu        sync.Mutex
	pending   []runtime.Action
	actions   map[string]runtime.Action
	delivered []string
	updates   []actionUpdate
	pushErr   error
}

type actionUpdate struct {
	id     string
	status runtime.ActionStatus
	reason string
}

func (f *fakeActionStore) PendingActionsForEndpoint(_ context.Context, _, _ string) ([]runtime.Action, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.pushErr != nil {
		return nil, f.pushErr
	}
	return append([]runtime.Action(nil), f.pending...), nil
}

func (f *fakeActionStore) setPending(actions ...runtime.Action) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pending = append([]runtime.Action(nil), actions...)
}

func (f *fakeActionStore) MarkActionDelivered(_ context.Context, _, actionID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.delivered = append(f.delivered, actionID)
	// Mirror the real store: a delivered action leaves the pending set.
	remaining := f.pending[:0]
	for _, a := range f.pending {
		if a.ID != actionID {
			remaining = append(remaining, a)
		}
	}
	f.pending = remaining
	return nil
}

func (f *fakeActionStore) GetAction(_ context.Context, _, actionID string) (runtime.Action, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	a, ok := f.actions[actionID]
	if !ok {
		return runtime.Action{}, runtime.ErrNotFound
	}
	return a, nil
}

func (f *fakeActionStore) UpdateActionStatus(_ context.Context, _, actionID string, status runtime.ActionStatus, reason string) (runtime.Action, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.updates = append(f.updates, actionUpdate{id: actionID, status: status, reason: reason})
	a, ok := f.actions[actionID]
	if !ok {
		return runtime.Action{}, runtime.ErrNotFound
	}
	a.Status = status
	a.Reason = reason
	f.actions[actionID] = a
	return a, nil
}

func (f *fakeActionStore) deliveredIDs() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.delivered...)
}

func (f *fakeActionStore) updateLog() []actionUpdate {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]actionUpdate(nil), f.updates...)
}

// fakeStatusStore records endpoint status transitions.
type fakeStatusStore struct {
	inventory.Store
	mu       sync.Mutex
	statuses []inventory.EndpointStatus
}

func (f *fakeStatusStore) SetEndpointStatus(_ context.Context, _, _ string, status inventory.EndpointStatus) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.statuses = append(f.statuses, status)
	return nil
}

func (f *fakeStatusStore) recordedStatuses() []inventory.EndpointStatus {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]inventory.EndpointStatus(nil), f.statuses...)
}

func endpointInst() inventory.AgentInstallation {
	return inventory.AgentInstallation{InstallationID: "inst-1", OrganizationID: "org-1", EndpointID: "ep-1"}
}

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

func TestUninstallUnconfirmedStaysPending(t *testing.T) {
	for _, status := range []agentv1.ActionStatus{
		agentv1.ActionStatus_ACTION_STATUS_ACKNOWLEDGED,
		agentv1.ActionStatus_ACTION_STATUS_EXECUTING,
	} {
		store := &fakeActionStore{actions: map[string]runtime.Action{
			"cmd-1": {ID: "cmd-1", Type: "uninstall", TargetType: "endpoint", TargetID: "ep-1", Status: runtime.ActionSent},
		}}
		inv := &fakeStatusStore{}
		srv := NewServer(nil, inv, nil, nil, store, nil)
		if err := srv.handleActionResult(context.Background(), endpointInst(), &agentv1.ActionResult{
			CommandId: "cmd-1",
			Status:    status,
		}); err != nil {
			t.Fatalf("handleActionResult(%v): %v", status, err)
		}
		if got := inv.recordedStatuses(); len(got) != 0 {
			t.Fatalf("未确认卸载不得改变端点状态，status=%v statuses=%+v", status, got)
		}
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

func upgradeAction() runtime.Action {
	return runtime.Action{
		ID:         "job-1",
		Type:       "upgrade",
		TargetType: "endpoint",
		TargetID:   "ep-1",
		Status:     runtime.ActionRequested,
		Reason:     "1.2.3",
	}
}

func TestUpgradeOfferMatchesReleaseIndex(t *testing.T) {
	store := &fakeActionStore{
		pending: []runtime.Action{upgradeAction()},
		actions: map[string]runtime.Action{"job-1": upgradeAction()},
	}
	srv := NewServer(nil, &fakeStatusStore{}, nil, nil, store, nil)
	srv.releaseLoader = func() ([]inventory.AgentRelease, error) {
		return []inventory.AgentRelease{{
			Version: "1.2.3", OS: "darwin", Arch: "arm64", Artifact: "axivow-agent.tar.gz", FileSHA256: "sha-1.2.3",
		}}, nil
	}
	stream := &fakeStream{ctx: context.Background()}
	out := &sendQueue{stream: stream}
	if err := srv.deliverPending(context.Background(), out, endpointInst(), "darwin", "arm64"); err != nil {
		t.Fatalf("deliverPending: %v", err)
	}
	frames := stream.sentFrames()
	if len(frames) != 1 {
		t.Fatalf("sent %d frames, want 1", len(frames))
	}
	offer := frames[0].GetUpgradeOffer()
	if offer == nil {
		t.Fatalf("frame = %+v, want UpgradeOffer", frames[0])
	}
	if offer.JobId != "job-1" || offer.Version != "1.2.3" || offer.Os != "darwin" ||
		offer.Architecture != "arm64" || offer.ArtifactSha256 != "sha-1.2.3" {
		t.Fatalf("offer = %+v", offer)
	}
	if offer.DeadlineUnixNano <= time.Now().UnixNano() {
		t.Fatalf("deadline 应晚于当前时间，得到 %d", offer.DeadlineUnixNano)
	}
	if delivered := store.deliveredIDs(); len(delivered) != 1 || delivered[0] != "job-1" {
		t.Fatalf("delivered = %+v, want [job-1]", delivered)
	}
}

func TestUpgradeOfferWithoutMatchingReleaseStaysPending(t *testing.T) {
	cases := []struct {
		name    string
		osName  string
		arch    string
		release inventory.AgentRelease
	}{
		{
			name: "version not in index", osName: "darwin", arch: "arm64",
			release: inventory.AgentRelease{Version: "9.9.9", OS: "darwin", Arch: "arm64", FileSHA256: "sha"},
		},
		{
			name: "os mismatch", osName: "linux", arch: "arm64",
			release: inventory.AgentRelease{Version: "1.2.3", OS: "darwin", Arch: "arm64", FileSHA256: "sha"},
		},
		{
			name: "arch mismatch", osName: "darwin", arch: "amd64",
			release: inventory.AgentRelease{Version: "1.2.3", OS: "darwin", Arch: "arm64", FileSHA256: "sha"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := &fakeActionStore{
				pending: []runtime.Action{upgradeAction()},
				actions: map[string]runtime.Action{"job-1": upgradeAction()},
			}
			srv := NewServer(nil, &fakeStatusStore{}, nil, nil, store, nil)
			srv.releaseLoader = func() ([]inventory.AgentRelease, error) {
				return []inventory.AgentRelease{tc.release}, nil
			}
			stream := &fakeStream{ctx: context.Background()}
			if err := srv.deliverPending(context.Background(), &sendQueue{stream: stream}, endpointInst(), tc.osName, tc.arch); err != nil {
				t.Fatalf("deliverPending: %v", err)
			}
			if frames := stream.sentFrames(); len(frames) != 0 {
				t.Fatalf("无匹配制品不应发送 offer，frames = %+v", frames)
			}
			if delivered := store.deliveredIDs(); len(delivered) != 0 {
				t.Fatalf("无匹配制品应保留 pending，delivered = %+v", delivered)
			}
			// The action is still queryable/pending.
			if a, ok := store.actions["job-1"]; !ok || a.Status != runtime.ActionRequested {
				t.Fatalf("action = %+v, want requested", a)
			}
		})
	}
}

func TestConnectOffersAuthorizedUpgrade(t *testing.T) {
	inv := &tokenStore{inst: inventory.AgentInstallation{
		InstallationID: "inst-1", OrganizationID: "org-1", EndpointID: "ep-1",
	}}
	store := &fakeActionStore{
		pending: []runtime.Action{upgradeAction()},
		actions: map[string]runtime.Action{"job-1": upgradeAction()},
	}
	srv := NewServer(nil, inv, nil, nil, store, nil)
	srv.releaseLoader = func() ([]inventory.AgentRelease, error) {
		return []inventory.AgentRelease{{
			Version: "1.2.3", OS: "darwin", Arch: "arm64", FileSHA256: "sha-1.2.3",
		}}, nil
	}
	ctx := authenticatedContext(t, srv, "tok-1")
	stream := &fakeStream{ctx: ctx, incoming: []*agentv1.AgentMessage{
		{Body: &agentv1.AgentMessage_Hello{Hello: &agentv1.AgentHello{
			InstallationId: "inst-1", Os: "darwin", Architecture: "arm64",
		}}},
	}}
	if err := srv.Connect(stream); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	var offered bool
	for _, frame := range stream.sentFrames() {
		if offer := frame.GetUpgradeOffer(); offer != nil && offer.JobId == "job-1" {
			offered = true
		}
	}
	if !offered {
		t.Fatalf("连接建立时应下发 UpgradeOffer，frames = %+v", stream.sentFrames())
	}
	if delivered := store.deliveredIDs(); len(delivered) != 1 || delivered[0] != "job-1" {
		t.Fatalf("delivered = %+v", delivered)
	}
}

func TestPushPendingDeliversActionsQueuedAfterConnect(t *testing.T) {
	store := &fakeActionStore{actions: map[string]runtime.Action{
		"cmd-1": {ID: "cmd-1", Type: "kill_switch", TargetType: "endpoint", TargetID: "ep-1", Status: runtime.ActionRequested},
	}}
	srv := NewServer(nil, &fakeStatusStore{}, nil, nil, store, nil)
	srv.pushInterval = 5 * time.Millisecond
	stream := &fakeStream{ctx: context.Background()}
	out := &sendQueue{stream: stream}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		srv.pushPending(ctx, out, endpointInst(), "darwin", "arm64")
		close(done)
	}()

	store.setPending(store.actions["cmd-1"])
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if len(stream.sentFrames()) > 0 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	<-done

	frames := stream.sentFrames()
	if len(frames) != 1 {
		t.Fatalf("sent %d frames, want 1", len(frames))
	}
	cmd := frames[0].GetCommand()
	if cmd == nil || cmd.CommandId != "cmd-1" || cmd.Action != agentv1.ControlAction_CONTROL_ACTION_KILL_SWITCH {
		t.Fatalf("command = %+v", cmd)
	}
}
