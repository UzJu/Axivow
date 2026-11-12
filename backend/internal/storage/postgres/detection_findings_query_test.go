package postgres

import (
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/runtime/detection"
)

func findingForQueryTest(orgID, sessionID, detectionID string, at time.Time) detection.Finding {
	return detection.Finding{
		DetectionID: detectionID, OrganizationID: orgID, SessionID: sessionID,
		Family: detection.FamilyPromptInjection, Verdict: detection.VerdictMalicious,
		Status: detection.StatusOpen, Severity: "high", Confidence: 0.9, RiskScore: 90,
		DetectionName: "SSH 凭据外传", Summary: "读取 ~/.ssh/id_rsa 并上传",
		DedupKey: detectionID, Version: 1,
		Coverage:  detection.Coverage{State: detection.CoverageComplete},
		FirstSeen: at, LastSeen: at,
	}
}

// TestDetectionFindingsListQueryFiltersAndPaging covers the console list
// filters (family, verdict, status, coverage_state, q) and offset paging on
// top of the existing session filter.
func TestDetectionFindingsListQueryFiltersAndPaging(t *testing.T) {
	store, ctx, orgID, endpoint := alertTestSetup(t)
	at := time.Date(2026, 11, 6, 0, 0, 0, 0, time.UTC)
	sessionA := ensureExperimentSession(t, store, ctx, orgID, endpoint.ID, "findings-query-a", at)
	sessionB := ensureExperimentSession(t, store, ctx, orgID, endpoint.ID, "findings-query-b", at.Add(time.Hour))

	high := findingForQueryTest(orgID, sessionA, "det-q-1", at)
	toolAbuse := findingForQueryTest(orgID, sessionA, "det-q-2", at.Add(time.Minute))
	toolAbuse.Family = detection.FamilyToolAbuse
	toolAbuse.Verdict = detection.VerdictSuspicious
	toolAbuse.Status = detection.StatusNeedsReview
	toolAbuse.Severity = "medium"
	toolAbuse.RiskScore = 70
	toolAbuse.DetectionName = "批量删除"
	toolAbuse.Summary = "递归删除工作区"
	toolAbuse.Coverage = detection.Coverage{State: detection.CoveragePartial, Missing: []string{"user_prompt"}}
	benign := findingForQueryTest(orgID, sessionB, "det-q-3", at.Add(2*time.Minute))
	benign.Family = detection.FamilyCredentialAccess
	benign.Verdict = detection.VerdictBenign
	benign.Severity = "info"
	benign.RiskScore = 10
	benign.DetectionName = "正常凭据读取"
	benign.Summary = "读取环境变量"

	for _, finding := range []detection.Finding{high, toolAbuse, benign} {
		if _, err := store.UpsertFinding(ctx, finding); err != nil {
			t.Fatalf("UpsertFinding(%s): %v", finding.DetectionID, err)
		}
	}

	cases := []struct {
		name      string
		filter    detection.FindingFilter
		wantIDs   []string
		wantLimit int
	}{
		{name: "all ordered by risk", filter: detection.FindingFilter{},
			wantIDs: []string{"det-q-1", "det-q-2", "det-q-3"}, wantLimit: 200},
		{name: "session", filter: detection.FindingFilter{SessionID: sessionA},
			wantIDs: []string{"det-q-1", "det-q-2"}},
		{name: "family", filter: detection.FindingFilter{Family: "tool_abuse"},
			wantIDs: []string{"det-q-2"}},
		{name: "verdict", filter: detection.FindingFilter{Verdict: "benign"},
			wantIDs: []string{"det-q-3"}},
		{name: "status", filter: detection.FindingFilter{Status: "needs_review"},
			wantIDs: []string{"det-q-2"}},
		{name: "coverage state", filter: detection.FindingFilter{CoverageState: "partial"},
			wantIDs: []string{"det-q-2"}},
		{name: "q detection name", filter: detection.FindingFilter{Query: "ssh"},
			wantIDs: []string{"det-q-1"}},
		{name: "q summary", filter: detection.FindingFilter{Query: "递归"},
			wantIDs: []string{"det-q-2"}},
		{name: "q family code", filter: detection.FindingFilter{Query: "credential_access"},
			wantIDs: []string{"det-q-3"}},
		{name: "q family label", filter: detection.FindingFilter{Query: "工具滥用"},
			wantIDs: []string{"det-q-2"}},
		{name: "q AND verdict", filter: detection.FindingFilter{Query: "ssh", Verdict: "benign"},
			wantIDs: nil},
		{name: "q no match", filter: detection.FindingFilter{Query: "nonexistent"},
			wantIDs: nil},
		{name: "limit clamps to 200", filter: detection.FindingFilter{Limit: 500},
			wantIDs: []string{"det-q-1", "det-q-2", "det-q-3"}, wantLimit: 200},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			page, err := store.ListDetectionFindings(ctx, orgID, tc.filter)
			if err != nil {
				t.Fatalf("ListDetectionFindings: %v", err)
			}
			got := make([]string, 0, len(page.Items))
			for _, item := range page.Items {
				got = append(got, item.DetectionID)
			}
			if len(got) != len(tc.wantIDs) {
				t.Fatalf("items=%v，期望 %v", got, tc.wantIDs)
			}
			for i := range got {
				if got[i] != tc.wantIDs[i] {
					t.Fatalf("items=%v，期望 %v", got, tc.wantIDs)
				}
			}
			if tc.wantLimit > 0 && page.Limit != tc.wantLimit {
				t.Fatalf("limit=%d，期望 %d", page.Limit, tc.wantLimit)
			}
		})
	}

	// Offset paging reports whether another page exists.
	first, err := store.ListDetectionFindings(ctx, orgID, detection.FindingFilter{Limit: 2})
	if err != nil {
		t.Fatalf("ListDetectionFindings page 1: %v", err)
	}
	if len(first.Items) != 2 || !first.HasMore || first.Offset != 0 {
		t.Fatalf("第一页错误: items=%d hasMore=%v offset=%d", len(first.Items), first.HasMore, first.Offset)
	}
	second, err := store.ListDetectionFindings(ctx, orgID, detection.FindingFilter{Limit: 2, Offset: 2})
	if err != nil {
		t.Fatalf("ListDetectionFindings page 2: %v", err)
	}
	if len(second.Items) != 1 || second.HasMore || second.Offset != 2 {
		t.Fatalf("第二页错误: items=%d hasMore=%v offset=%d", len(second.Items), second.HasMore, second.Offset)
	}
	if second.Items[0].DetectionID != "det-q-3" {
		t.Fatalf("第二页内容错误: %+v", second.Items[0])
	}

	// Organization isolation applies to the filtered list.
	other, err := store.ListDetectionFindings(ctx, "00000000-0000-4000-8000-0000000000b4", detection.FindingFilter{Query: "ssh"})
	if err != nil || len(other.Items) != 0 {
		t.Fatalf("跨组织列表 items=%d err=%v，期望空", len(other.Items), err)
	}
}
