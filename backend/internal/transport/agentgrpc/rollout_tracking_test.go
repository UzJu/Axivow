package agentgrpc

import (
	"context"
	"strings"
	"sync"
	"testing"

	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/rollout"
	"github.com/UzJu/Axivow/backend/internal/runtime"
)

type fakeRolloutTracker struct {
	mu       sync.Mutex
	tracked  map[string]bool // actionID -> belongs to a rollout
	offered  []string
	progress []rolloutProgressCall
	verified []verifyCall
}

type rolloutProgressCall struct {
	orgID    string
	actionID string
	p        rollout.TargetProgress
}

type verifyCall struct {
	orgID, endpointID, agentVersion string
}

func (f *fakeRolloutTracker) MarkTargetOffered(_ context.Context, orgID, actionID string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.tracked[actionID] {
		return false, nil
	}
	f.offered = append(f.offered, actionID)
	return true, nil
}

func (f *fakeRolloutTracker) RecordTargetResultByAction(_ context.Context, orgID, actionID string, p rollout.TargetProgress) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.tracked[actionID] {
		return false, nil
	}
	f.progress = append(f.progress, rolloutProgressCall{orgID: orgID, actionID: actionID, p: p})
	return true, nil
}

func (f *fakeRolloutTracker) ConfirmTargetVerifiedByEndpoint(_ context.Context, orgID, endpointID, agentVersion string) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.verified = append(f.verified, verifyCall{orgID: orgID, endpointID: endpointID, agentVersion: agentVersion})
	return 1, nil
}

func (f *fakeRolloutTracker) snapshot() (offered []string, progress []rolloutProgressCall, verified []verifyCall) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.offered...),
		append([]rolloutProgressCall(nil), f.progress...),
		append([]verifyCall(nil), f.verified...)
}

func upgradeResultServer(t *testing.T, tracked bool) (*Server, *fakeActionStore, *fakeStatusStore, *fakeRolloutTracker) {
	t.Helper()
	store := &fakeActionStore{
		pending: []runtime.Action{upgradeAction()},
		actions: map[string]runtime.Action{"job-1": upgradeAction()},
	}
	statuses := &fakeStatusStore{}
	tracker := &fakeRolloutTracker{tracked: map[string]bool{"job-1": tracked}}
	srv := NewServer(nil, statuses, nil, nil, store, nil, WithRolloutTracking(tracker))
	return srv, store, statuses, tracker
}

func TestUpgradeResultMapsOutcomeToTargetAndEndpoint(t *testing.T) {
	cases := []struct {
		name       string
		outcome    agentv1.UpgradeOutcome
		stage      agentv1.UpgradeStage
		wantTarget string
		wantStage  string
		wantCode   string
		wantStatus inventory.EndpointStatus
	}{
		{"succeeded", agentv1.UpgradeOutcome_UPGRADE_OUTCOME_SUCCEEDED, agentv1.UpgradeStage_UPGRADE_STAGE_APPLYING, "restarted", "applying", "", inventory.EndpointUpgrading},
		{"failed", agentv1.UpgradeOutcome_UPGRADE_OUTCOME_FAILED, agentv1.UpgradeStage_UPGRADE_STAGE_VERIFYING, "failed", "verifying", "upgrade_failed", inventory.EndpointUpgradeFailed},
		{"rolled_back", agentv1.UpgradeOutcome_UPGRADE_OUTCOME_ROLLED_BACK, agentv1.UpgradeStage_UPGRADE_STAGE_APPLYING, "rolled_back", "applying", "upgrade_failed", inventory.EndpointRollback},
		{"expired", agentv1.UpgradeOutcome_UPGRADE_OUTCOME_EXPIRED, agentv1.UpgradeStage_UPGRADE_STAGE_OFFERED, "failed", "offered", "offer_expired", inventory.EndpointUpgradeFailed},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv, _, statuses, tracker := upgradeResultServer(t, true)
			err := srv.handleUpgradeResult(context.Background(), endpointInst(), &agentv1.UpgradeResult{
				JobId: "job-1", Stage: tc.stage, Outcome: tc.outcome, Reason: "agent reason",
			})
			if err != nil {
				t.Fatalf("handleUpgradeResult: %v", err)
			}
			_, progress, _ := tracker.snapshot()
			if len(progress) != 1 {
				t.Fatalf("progress = %+v, want 1", progress)
			}
			got := progress[0].p
			if got.Status != tc.wantTarget || got.Stage != tc.wantStage || got.ErrorCode != tc.wantCode {
				t.Fatalf("target progress = %+v, want %s/%s/%s", got, tc.wantTarget, tc.wantStage, tc.wantCode)
			}
			if got := statuses.recordedStatuses(); len(got) != 1 || got[0] != tc.wantStatus {
				t.Fatalf("endpoint status = %v, want [%s]", got, tc.wantStatus)
			}
		})
	}
}

func TestUpgradeResultPromotesStableAgentErrorCodes(t *testing.T) {
	cases := []struct {
		name    string
		outcome agentv1.UpgradeOutcome
		reason  string
		want    string
	}{
		{"failed below min source", agentv1.UpgradeOutcome_UPGRADE_OUTCOME_FAILED, "below_min_source_version", "below_min_source_version"},
		{"failed downgrade", agentv1.UpgradeOutcome_UPGRADE_OUTCOME_FAILED, "downgrade_rejected", "downgrade_rejected"},
		{"failed signature", agentv1.UpgradeOutcome_UPGRADE_OUTCOME_FAILED, "signature_invalid", "signature_invalid"},
		{"failed offer expired", agentv1.UpgradeOutcome_UPGRADE_OUTCOME_FAILED, "offer_expired", "offer_expired"},
		{"failed digest", agentv1.UpgradeOutcome_UPGRADE_OUTCOME_FAILED, "artifact_digest_mismatch", "artifact_digest_mismatch"},
		{"failed free text", agentv1.UpgradeOutcome_UPGRADE_OUTCOME_FAILED, "artifact digest mismatch", "upgrade_failed"},
		{"rolled back digest", agentv1.UpgradeOutcome_UPGRADE_OUTCOME_ROLLED_BACK, "artifact_digest_mismatch", "artifact_digest_mismatch"},
		{"rolled back free text", agentv1.UpgradeOutcome_UPGRADE_OUTCOME_ROLLED_BACK, "agent local rollback", "upgrade_failed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv, _, _, tracker := upgradeResultServer(t, true)
			if err := srv.handleUpgradeResult(context.Background(), endpointInst(), &agentv1.UpgradeResult{
				JobId: "job-1", Stage: agentv1.UpgradeStage_UPGRADE_STAGE_APPLYING,
				Outcome: tc.outcome, Reason: tc.reason,
			}); err != nil {
				t.Fatalf("handleUpgradeResult: %v", err)
			}
			_, progress, _ := tracker.snapshot()
			if len(progress) != 1 || progress[0].p.ErrorCode != tc.want {
				t.Fatalf("progress = %+v，期望 error_code %q", progress, tc.want)
			}
			// 原文始终保留在 error_detail，便于排障。
			if progress[0].p.ErrorDetail != tc.reason {
				t.Fatalf("error_detail = %q，期望保留原文 %q", progress[0].p.ErrorDetail, tc.reason)
			}
		})
	}
}

func TestUpgradeResultMapsIntermediateStages(t *testing.T) {
	cases := []struct {
		stage      agentv1.UpgradeStage
		wantStatus string
		wantStage  string
	}{
		{agentv1.UpgradeStage_UPGRADE_STAGE_OFFERED, "acknowledged", "offered"},
		{agentv1.UpgradeStage_UPGRADE_STAGE_DOWNLOADING, "downloading", "downloading"},
		{agentv1.UpgradeStage_UPGRADE_STAGE_VERIFYING, "applying", "verifying"},
		{agentv1.UpgradeStage_UPGRADE_STAGE_APPLYING, "applying", "applying"},
	}
	for _, tc := range cases {
		srv, _, statuses, tracker := upgradeResultServer(t, true)
		if err := srv.handleUpgradeResult(context.Background(), endpointInst(), &agentv1.UpgradeResult{
			JobId: "job-1", Stage: tc.stage,
		}); err != nil {
			t.Fatalf("handleUpgradeResult: %v", err)
		}
		_, progress, _ := tracker.snapshot()
		if len(progress) != 1 || progress[0].p.Status != tc.wantStatus || progress[0].p.Stage != tc.wantStage {
			t.Fatalf("stage %v progress = %+v, want %s/%s", tc.stage, progress, tc.wantStatus, tc.wantStage)
		}
		if len(statuses.recordedStatuses()) != 0 {
			t.Fatalf("中间阶段不得修改端点状态: %v", statuses.recordedStatuses())
		}
	}
}

func TestUpgradeResultOutsideRolloutKeepsLegacyBehavior(t *testing.T) {
	srv, _, statuses, tracker := upgradeResultServer(t, false)
	if err := srv.handleUpgradeResult(context.Background(), endpointInst(), &agentv1.UpgradeResult{
		JobId: "job-1", Stage: agentv1.UpgradeStage_UPGRADE_STAGE_APPLYING,
		Outcome: agentv1.UpgradeOutcome_UPGRADE_OUTCOME_SUCCEEDED,
	}); err != nil {
		t.Fatalf("handleUpgradeResult: %v", err)
	}
	if _, progress, _ := tracker.snapshot(); len(progress) != 0 {
		t.Fatalf("非 rollout 动作不应回写 target: %+v", progress)
	}
	if got := statuses.recordedStatuses(); len(got) != 0 {
		t.Fatalf("非 rollout 动作不得修改端点升级状态: %v", got)
	}
}

func TestUpgradeResultTruncatesErrorDetail(t *testing.T) {
	srv, _, _, tracker := upgradeResultServer(t, true)
	long := strings.Repeat("x", 260)
	if err := srv.handleUpgradeResult(context.Background(), endpointInst(), &agentv1.UpgradeResult{
		JobId: "job-1", Stage: agentv1.UpgradeStage_UPGRADE_STAGE_VERIFYING,
		Outcome: agentv1.UpgradeOutcome_UPGRADE_OUTCOME_FAILED, Reason: long + "\n/Users/secret",
	}); err != nil {
		t.Fatalf("handleUpgradeResult: %v", err)
	}
	_, progress, _ := tracker.snapshot()
	if len(progress) != 1 {
		t.Fatalf("progress = %+v", progress)
	}
	detail := progress[0].p.ErrorDetail
	if len(detail) > upgradeDetailLimit || strings.ContainsAny(detail, "\n") {
		t.Fatalf("error_detail 必须截断且单行，got %q (len=%d)", detail, len(detail))
	}
}

// rolloutHeartbeatStore lets a heartbeat update both the endpoint row and the
// upgrade status recorded by TrackEndpointStatus.
type rolloutHeartbeatStore struct {
	fakeHeartbeatStore
	mu       sync.Mutex
	statuses []inventory.EndpointStatus
}

func (s *rolloutHeartbeatStore) SetEndpointStatus(_ context.Context, _, _ string, status inventory.EndpointStatus) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.statuses = append(s.statuses, status)
	return nil
}

func TestHeartbeatVerifiesVersionForRestartedTargets(t *testing.T) {
	inv := &rolloutHeartbeatStore{}
	tracker := &fakeRolloutTracker{tracked: map[string]bool{}}
	srv := NewServer(nil, inv, nil, nil, nil, nil, WithRolloutTracking(tracker))
	hello := &agentv1.AgentHello{AgentVersion: "0.5.0"}
	if err := srv.handleHeartbeat(context.Background(), endpointInst(), hello, &agentv1.AgentHeartbeat{}); err != nil {
		t.Fatalf("handleHeartbeat: %v", err)
	}
	_, _, verified := tracker.snapshot()
	if len(verified) != 1 || verified[0].endpointID != "ep-1" || verified[0].agentVersion != "0.5.0" {
		t.Fatalf("verify 调用 = %+v, want ep-1/0.5.0", verified)
	}
}

func TestHeartbeatSkipsVerificationWithoutVersion(t *testing.T) {
	inv := &rolloutHeartbeatStore{}
	tracker := &fakeRolloutTracker{tracked: map[string]bool{}}
	srv := NewServer(nil, inv, nil, nil, nil, nil, WithRolloutTracking(tracker))
	if err := srv.handleHeartbeat(context.Background(), endpointInst(), &agentv1.AgentHello{}, &agentv1.AgentHeartbeat{}); err != nil {
		t.Fatalf("handleHeartbeat: %v", err)
	}
	if _, _, verified := tracker.snapshot(); len(verified) != 0 {
		t.Fatalf("无版本上报时不应验证: %+v", verified)
	}
}
