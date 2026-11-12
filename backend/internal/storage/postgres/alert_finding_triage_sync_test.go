package postgres

import (
	"context"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/runtime"
	"github.com/UzJu/Axivow/backend/internal/runtime/detection"
)

// TestTriageSyncStatusVocabularyMatchesDetection keeps the string constants in
// runtime/alerts.go aligned with detection.FindingStatus; runtime cannot import
// detection directly because detection already imports runtime.
func TestTriageSyncStatusVocabularyMatchesDetection(t *testing.T) {
	statuses := []struct {
		alert     runtime.AlertStatus
		finding   detection.FindingStatus
		overwrite bool
	}{
		{runtime.AlertFalsePositive, detection.StatusFalsePositive, true},
		{runtime.AlertResolved, detection.StatusConfirmed, false},
		{runtime.AlertAcceptedRisk, detection.StatusConfirmed, false},
	}
	for _, tc := range statuses {
		got, overwrite, ok := runtime.FindingStatusForAlertTriage(tc.alert)
		if !ok || got != string(tc.finding) || overwrite != tc.overwrite {
			t.Fatalf("FindingStatusForAlertTriage(%s)=(%q,%v,%v)，期望 (%q,%v,true)",
				tc.alert, got, overwrite, ok, tc.finding, tc.overwrite)
		}
	}
	back := []struct {
		finding detection.FindingStatus
		alert   runtime.AlertStatus
	}{
		{detection.StatusFalsePositive, runtime.AlertFalsePositive},
		{detection.StatusConfirmed, runtime.AlertResolved},
	}
	for _, tc := range back {
		got, ok := runtime.AlertStatusForFindingTriage(string(tc.finding))
		if !ok || got != tc.alert {
			t.Fatalf("AlertStatusForFindingTriage(%s)=(%q,%v)，期望 (%q,true)",
				tc.finding, got, ok, tc.alert)
		}
	}
}

// syncFinding inserts one finding for the triage-sync tests and fails the test
// on error.
func syncFinding(t *testing.T, store *Store, ctx context.Context, orgID, sessionID, detectionID string,
	family detection.Family, status detection.FindingStatus, at time.Time) {
	t.Helper()
	finding := findingForQueryTest(orgID, sessionID, detectionID, at)
	finding.Family = family
	finding.Status = status
	if _, err := store.UpsertFinding(ctx, finding); err != nil {
		t.Fatalf("UpsertFinding(%s): %v", detectionID, err)
	}
}

func syncFindingStatus(t *testing.T, store *Store, ctx context.Context, orgID, detectionID string) detection.FindingStatus {
	t.Helper()
	got, err := store.GetDetectionFinding(ctx, orgID, detectionID)
	if err != nil {
		t.Fatalf("GetDetectionFinding(%s): %v", detectionID, err)
	}
	return got.Status
}

func syncAlert(t *testing.T, store *Store, ctx context.Context, orgID, endpointID, dedupKey, sessionID, category string,
	status runtime.AlertStatus, at time.Time) runtime.Alert {
	t.Helper()
	alert, err := store.UpsertAlert(ctx, orgID, runtime.Alert{
		DedupKey: dedupKey, ProtectionID: "runtime.ai-context", Severity: "high",
		Status: status, Category: category, FirstSeen: at, LastSeen: at,
		EvidenceEventIDs: []string{"e1"},
		Scope: runtime.AlertScope{
			EndpointID: endpointID, SessionID: "native-" + dedupKey,
			RuntimeSessionID: sessionID,
		},
	})
	if err != nil {
		t.Fatalf("UpsertAlert(%s): %v", dedupKey, err)
	}
	return alert
}

func syncAlertStatus(t *testing.T, store *Store, ctx context.Context, orgID, alertID string) runtime.AlertStatus {
	t.Helper()
	got, err := store.GetAlert(ctx, orgID, alertID)
	if err != nil {
		t.Fatalf("GetAlert(%s): %v", alertID, err)
	}
	return got.Status
}

// TestSyncFindingTriageFromAlertFalsePositive verifies an alert triage of
// false_positive overwrites every finding in the same organization, internal
// session and family (the newest human decision wins), including a previously
// confirmed finding, while other families and sessions stay untouched.
func TestSyncFindingTriageFromAlertFalsePositive(t *testing.T) {
	store, ctx, orgID, endpoint := alertTestSetup(t)
	at := time.Date(2026, 11, 10, 0, 0, 0, 0, time.UTC)
	sessionA := ensureExperimentSession(t, store, ctx, orgID, endpoint.ID, "sync-alert-a", at)
	sessionB := ensureExperimentSession(t, store, ctx, orgID, endpoint.ID, "sync-alert-b", at.Add(time.Hour))

	syncFinding(t, store, ctx, orgID, sessionA, "det-sync-open", detection.FamilyPromptInjection, detection.StatusOpen, at)
	syncFinding(t, store, ctx, orgID, sessionA, "det-sync-confirmed", detection.FamilyPromptInjection, detection.StatusConfirmed, at)
	syncFinding(t, store, ctx, orgID, sessionA, "det-sync-other-family", detection.FamilyToolAbuse, detection.StatusOpen, at)
	syncFinding(t, store, ctx, orgID, sessionB, "det-sync-other-session", detection.FamilyPromptInjection, detection.StatusOpen, at)

	alert := syncAlert(t, store, ctx, orgID, endpoint.ID, "sync-fp-alert", sessionA, "prompt_injection", runtime.AlertOpen, at)
	affected, err := store.SyncFindingTriageFromAlert(ctx, orgID, alert.ID, runtime.AlertFalsePositive)
	if err != nil {
		t.Fatalf("SyncFindingTriageFromAlert: %v", err)
	}
	if affected != 2 {
		t.Fatalf("affected=%d，期望 2", affected)
	}
	if got := syncFindingStatus(t, store, ctx, orgID, "det-sync-open"); got != detection.StatusFalsePositive {
		t.Fatalf("同家族 open finding=%q，期望 false_positive", got)
	}
	if got := syncFindingStatus(t, store, ctx, orgID, "det-sync-confirmed"); got != detection.StatusFalsePositive {
		t.Fatalf("最新人工操作应覆盖 confirmed finding=%q，期望 false_positive", got)
	}
	if got := syncFindingStatus(t, store, ctx, orgID, "det-sync-other-family"); got != detection.StatusOpen {
		t.Fatalf("其他家族 finding=%q，期望保持 open", got)
	}
	if got := syncFindingStatus(t, store, ctx, orgID, "det-sync-other-session"); got != detection.StatusOpen {
		t.Fatalf("其他会话 finding=%q，期望保持 open", got)
	}
}

// TestSyncFindingTriageFromAlertResolvedHonorsHumanConclusions verifies
// resolved and accepted_risk raise only findings without a human conclusion to
// confirmed, while triaged/open do not touch findings at all.
func TestSyncFindingTriageFromAlertResolvedHonorsHumanConclusions(t *testing.T) {
	store, ctx, orgID, endpoint := alertTestSetup(t)
	at := time.Date(2026, 11, 10, 0, 0, 0, 0, time.UTC)
	sessionID := ensureExperimentSession(t, store, ctx, orgID, endpoint.ID, "sync-resolved", at)

	syncFinding(t, store, ctx, orgID, sessionID, "det-open", detection.FamilyPromptInjection, detection.StatusOpen, at)
	syncFinding(t, store, ctx, orgID, sessionID, "det-review", detection.FamilyPromptInjection, detection.StatusNeedsReview, at)
	syncFinding(t, store, ctx, orgID, sessionID, "det-insufficient", detection.FamilyPromptInjection, detection.StatusInsufficientContext, at)
	syncFinding(t, store, ctx, orgID, sessionID, "det-conflict", detection.FamilyPromptInjection, detection.StatusConflict, at)
	syncFinding(t, store, ctx, orgID, sessionID, "det-confirmed", detection.FamilyPromptInjection, detection.StatusConfirmed, at)
	syncFinding(t, store, ctx, orgID, sessionID, "det-false", detection.FamilyPromptInjection, detection.StatusFalsePositive, at)

	alert := syncAlert(t, store, ctx, orgID, endpoint.ID, "sync-resolved-alert", sessionID, "prompt_injection", runtime.AlertOpen, at)
	affected, err := store.SyncFindingTriageFromAlert(ctx, orgID, alert.ID, runtime.AlertResolved)
	if err != nil {
		t.Fatalf("SyncFindingTriageFromAlert: %v", err)
	}
	if affected != 4 {
		t.Fatalf("affected=%d，期望 4", affected)
	}
	for _, id := range []string{"det-open", "det-review", "det-insufficient", "det-conflict"} {
		if got := syncFindingStatus(t, store, ctx, orgID, id); got != detection.StatusConfirmed {
			t.Fatalf("%s=%q，期望 confirmed", id, got)
		}
	}
	if got := syncFindingStatus(t, store, ctx, orgID, "det-confirmed"); got != detection.StatusConfirmed {
		t.Fatalf("已 confirmed finding=%q，期望保持 confirmed", got)
	}
	if got := syncFindingStatus(t, store, ctx, orgID, "det-false"); got != detection.StatusFalsePositive {
		t.Fatalf("已 false_positive finding=%q，期望保持 false_positive", got)
	}

	// accepted_risk uses the same non-overwrite mapping: a new open finding is
	// confirmed, the prior false_positive finding stays.
	syncFinding(t, store, ctx, orgID, sessionID, "det-accepted", detection.FamilyPromptInjection, detection.StatusOpen, at)
	if _, err := store.SyncFindingTriageFromAlert(ctx, orgID, alert.ID, runtime.AlertAcceptedRisk); err != nil {
		t.Fatalf("SyncFindingTriageFromAlert(accepted_risk): %v", err)
	}
	if got := syncFindingStatus(t, store, ctx, orgID, "det-accepted"); got != detection.StatusConfirmed {
		t.Fatalf("accepted_risk 后 open finding=%q，期望 confirmed", got)
	}
	if got := syncFindingStatus(t, store, ctx, orgID, "det-false"); got != detection.StatusFalsePositive {
		t.Fatalf("accepted_risk 不得覆盖 false_positive finding=%q", got)
	}

	// Alert-only workflow states never rewrite finding conclusions.
	syncFinding(t, store, ctx, orgID, sessionID, "det-workflow", detection.FamilyPromptInjection, detection.StatusNeedsReview, at)
	for _, status := range []runtime.AlertStatus{runtime.AlertTriaged, runtime.AlertRemediationRequested, runtime.AlertOpen} {
		affected, err := store.SyncFindingTriageFromAlert(ctx, orgID, alert.ID, status)
		if err != nil || affected != 0 {
			t.Fatalf("同步 %s affected=%d err=%v，期望 0/nil", status, affected, err)
		}
	}
	if got := syncFindingStatus(t, store, ctx, orgID, "det-workflow"); got != detection.StatusNeedsReview {
		t.Fatalf("告警工作流状态不得修改 finding=%q", got)
	}
}

// TestSyncFindingTriageFromAlertSkipsUnscopedAlerts verifies alerts without an
// internal runtime session or with a legacy/non-family category never update
// findings.
func TestSyncFindingTriageFromAlertSkipsUnscopedAlerts(t *testing.T) {
	store, ctx, orgID, endpoint := alertTestSetup(t)
	at := time.Date(2026, 11, 10, 0, 0, 0, 0, time.UTC)
	sessionID := ensureExperimentSession(t, store, ctx, orgID, endpoint.ID, "sync-skip", at)
	syncFinding(t, store, ctx, orgID, sessionID, "det-skip", detection.FamilyPromptInjection, detection.StatusOpen, at)

	for _, tc := range []struct {
		name     string
		session  string
		category string
	}{
		{name: "空 runtime session", session: "", category: "prompt_injection"},
		{name: "空 category", session: sessionID, category: ""},
		{name: "legacy 非家族 category", session: sessionID, category: "egress"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			alert := syncAlert(t, store, ctx, orgID, endpoint.ID, "skip-"+tc.name, tc.session, tc.category, runtime.AlertOpen, at)
			affected, err := store.SyncFindingTriageFromAlert(ctx, orgID, alert.ID, runtime.AlertFalsePositive)
			if err != nil || affected != 0 {
				t.Fatalf("affected=%d err=%v，期望 0/nil", affected, err)
			}
			if got := syncFindingStatus(t, store, ctx, orgID, "det-skip"); got != detection.StatusOpen {
				t.Fatalf("不可同步告警不得修改 finding=%q", got)
			}
		})
	}

	// A historical non-AI alert cannot project findings even when its category
	// happens to equal a family name.
	legacy, err := store.UpsertAlert(ctx, orgID, runtime.Alert{
		DedupKey: "skip-legacy-protection", ProtectionID: "rule-1",
		Severity: "high", Status: runtime.AlertOpen, Category: "prompt_injection",
		FirstSeen: at, LastSeen: at, EvidenceEventIDs: []string{"e1"},
		Scope: runtime.AlertScope{EndpointID: endpoint.ID, RuntimeSessionID: sessionID},
	})
	if err != nil {
		t.Fatalf("UpsertAlert(legacy): %v", err)
	}
	if affected, err := store.SyncFindingTriageFromAlert(ctx, orgID, legacy.ID, runtime.AlertFalsePositive); err != nil || affected != 0 {
		t.Fatalf("legacy 告警 affected=%d err=%v，期望 0/nil", affected, err)
	}
	if got := syncFindingStatus(t, store, ctx, orgID, "det-skip"); got != detection.StatusOpen {
		t.Fatalf("legacy 告警不得修改 finding=%q", got)
	}
}

// TestSyncAlertTriageFromFindingFalsePositive verifies a finding triage of
// false_positive sets only alerts in the same organization, internal session
// and family to false_positive.
func TestSyncAlertTriageFromFindingFalsePositive(t *testing.T) {
	store, ctx, orgID, endpoint := alertTestSetup(t)
	at := time.Date(2026, 11, 10, 0, 0, 0, 0, time.UTC)
	sessionA := ensureExperimentSession(t, store, ctx, orgID, endpoint.ID, "sync-finding-a", at)
	sessionB := ensureExperimentSession(t, store, ctx, orgID, endpoint.ID, "sync-finding-b", at.Add(time.Hour))
	syncFinding(t, store, ctx, orgID, sessionA, "det-alert-sync-fp", detection.FamilyPromptInjection, detection.StatusOpen, at)

	match := syncAlert(t, store, ctx, orgID, endpoint.ID, "finding-fp-match", sessionA, "prompt_injection", runtime.AlertOpen, at)
	otherFamily := syncAlert(t, store, ctx, orgID, endpoint.ID, "finding-fp-family", sessionA, "tool_abuse", runtime.AlertOpen, at)
	otherSession := syncAlert(t, store, ctx, orgID, endpoint.ID, "finding-fp-session", sessionB, "prompt_injection", runtime.AlertOpen, at)

	// Same session id and family in another organization must stay untouched.
	otherOrgID := "00000000-0000-4000-8000-0000000000c2"
	bootstrapOrg(ctx, t, store, otherOrgID, "org-sync-other", "admin")
	foreign, err := store.UpsertAlert(ctx, otherOrgID, runtime.Alert{
		DedupKey: "finding-fp-foreign", ProtectionID: "runtime.ai-context",
		Severity: "high", Status: runtime.AlertOpen, Category: "prompt_injection",
		FirstSeen: at, LastSeen: at, EvidenceEventIDs: []string{"e1"},
		Scope: runtime.AlertScope{RuntimeSessionID: sessionA},
	})
	if err != nil {
		t.Fatalf("UpsertAlert(foreign): %v", err)
	}

	affected, err := store.SyncAlertTriageFromFinding(ctx, orgID, "det-alert-sync-fp", string(detection.StatusFalsePositive))
	if err != nil {
		t.Fatalf("SyncAlertTriageFromFinding: %v", err)
	}
	if affected != 1 {
		t.Fatalf("affected=%d，期望 1", affected)
	}
	if got := syncAlertStatus(t, store, ctx, orgID, match.ID); got != runtime.AlertFalsePositive {
		t.Fatalf("匹配告警=%q，期望 false_positive", got)
	}
	if got := syncAlertStatus(t, store, ctx, orgID, otherFamily.ID); got != runtime.AlertOpen {
		t.Fatalf("其他家族告警=%q，期望保持 open", got)
	}
	if got := syncAlertStatus(t, store, ctx, orgID, otherSession.ID); got != runtime.AlertOpen {
		t.Fatalf("其他会话告警=%q，期望保持 open", got)
	}
	if got := syncAlertStatus(t, store, ctx, otherOrgID, foreign.ID); got != runtime.AlertOpen {
		t.Fatalf("跨组织告警=%q，期望保持 open", got)
	}
}

// TestSyncAlertTriageFromFindingConfirmed verifies confirmed resolves matching
// alerts except an alert a human explicitly marked false_positive, and that
// other finding statuses never touch alerts.
func TestSyncAlertTriageFromFindingConfirmed(t *testing.T) {
	store, ctx, orgID, endpoint := alertTestSetup(t)
	at := time.Date(2026, 11, 10, 0, 0, 0, 0, time.UTC)
	sessionID := ensureExperimentSession(t, store, ctx, orgID, endpoint.ID, "sync-confirmed", at)
	syncFinding(t, store, ctx, orgID, sessionID, "det-alert-sync-confirmed", detection.FamilyPromptInjection, detection.StatusOpen, at)

	open := syncAlert(t, store, ctx, orgID, endpoint.ID, "finding-confirmed-open", sessionID, "prompt_injection", runtime.AlertOpen, at)
	accepted := syncAlert(t, store, ctx, orgID, endpoint.ID, "finding-confirmed-accepted", sessionID, "prompt_injection", runtime.AlertAcceptedRisk, at)
	falsePositive := syncAlert(t, store, ctx, orgID, endpoint.ID, "finding-confirmed-false", sessionID, "prompt_injection", runtime.AlertFalsePositive, at)
	otherFamily := syncAlert(t, store, ctx, orgID, endpoint.ID, "finding-confirmed-family", sessionID, "tool_abuse", runtime.AlertOpen, at)

	affected, err := store.SyncAlertTriageFromFinding(ctx, orgID, "det-alert-sync-confirmed", string(detection.StatusConfirmed))
	if err != nil {
		t.Fatalf("SyncAlertTriageFromFinding: %v", err)
	}
	if affected != 2 {
		t.Fatalf("affected=%d，期望 2", affected)
	}
	if got := syncAlertStatus(t, store, ctx, orgID, open.ID); got != runtime.AlertResolved {
		t.Fatalf("open 告警=%q，期望 resolved", got)
	}
	if got := syncAlertStatus(t, store, ctx, orgID, accepted.ID); got != runtime.AlertResolved {
		t.Fatalf("accepted_risk 告警=%q，期望 resolved", got)
	}
	if got := syncAlertStatus(t, store, ctx, orgID, falsePositive.ID); got != runtime.AlertFalsePositive {
		t.Fatalf("false_positive 告警=%q，期望保持 false_positive", got)
	}
	if got := syncAlertStatus(t, store, ctx, orgID, otherFamily.ID); got != runtime.AlertOpen {
		t.Fatalf("其他家族告警=%q，期望保持 open", got)
	}

	// Finding workflow states leave alerts untouched.
	for _, status := range []detection.FindingStatus{
		detection.StatusNeedsReview, detection.StatusInsufficientContext, detection.StatusConflict, detection.StatusOpen,
	} {
		if _, err := store.UpdateFindingTriage(ctx, orgID, "det-alert-sync-confirmed", string(status)); err != nil {
			t.Fatalf("UpdateFindingTriage(%s): %v", status, err)
		}
		affected, err := store.SyncAlertTriageFromFinding(ctx, orgID, "det-alert-sync-confirmed", string(status))
		if err != nil || affected != 0 {
			t.Fatalf("同步 finding %s affected=%d err=%v，期望 0/nil", status, affected, err)
		}
	}
	if got := syncAlertStatus(t, store, ctx, orgID, otherFamily.ID); got != runtime.AlertOpen {
		t.Fatalf("finding 工作流状态不得修改告警=%q", got)
	}

	// A finding outside the family vocabulary never updates alerts.
	syncFinding(t, store, ctx, orgID, sessionID, "det-alert-sync-empty-family", detection.Family(""), detection.StatusOpen, at)
	if _, err := store.UpdateFindingTriage(ctx, orgID, "det-alert-sync-empty-family", string(detection.StatusConfirmed)); err != nil {
		t.Fatalf("UpdateFindingTriage(empty family): %v", err)
	}
	affected, err = store.SyncAlertTriageFromFinding(ctx, orgID, "det-alert-sync-empty-family", string(detection.StatusConfirmed))
	if err != nil || affected != 0 {
		t.Fatalf("空 family affected=%d err=%v，期望 0/nil", affected, err)
	}
}
