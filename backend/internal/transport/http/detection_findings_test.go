package httptransport

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/runtime"
	"github.com/UzJu/Axivow/backend/internal/runtime/detection"
)

// fakeDetectionFindingStore captures the FindingFilter built by
// handleListDetectionFindings without requiring a database.
type fakeDetectionFindingStore struct {
	runtime.Store
	filter detection.FindingFilter
	page   detection.FindingPage
}

func (f *fakeDetectionFindingStore) ListDetectionFindings(_ context.Context, _ string, filter detection.FindingFilter) (detection.FindingPage, error) {
	f.filter = filter
	return f.page, nil
}

func detectionFindingsRequest(t *testing.T, target string) *http.Request {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, target, nil)
	return req.WithContext(withPrincipal(req.Context(), principal{User: identity.User{
		ID: "u1", OrganizationID: "org-1", Role: identity.RoleViewer,
	}}))
}

func TestListDetectionFindingsParsesFilters(t *testing.T) {
	store := &fakeDetectionFindingStore{page: detection.FindingPage{
		Items: []detection.Finding{}, Limit: 200, HasMore: false,
	}}
	srv := &server{runtime: store}

	rec := httptest.NewRecorder()
	srv.handleListDetectionFindings(rec, detectionFindingsRequest(t,
		"/api/v1/runtime/detection-findings?session_id=s-1&family=prompt_injection&verdict=malicious&status=open&coverage_state=partial&q=%20ssh%20&limit=20&offset=10"))
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	want := detection.FindingFilter{
		SessionID: "s-1", Family: "prompt_injection", Verdict: "malicious", Status: "open",
		CoverageState: "partial", Query: "ssh", Limit: 20, Offset: 10,
	}
	if store.filter != want {
		t.Fatalf("过滤条件未传递: got %+v want %+v", store.filter, want)
	}

	// limit is clamped to the 200 upper bound; an invalid limit falls back to
	// the default of 200.
	rec = httptest.NewRecorder()
	srv.handleListDetectionFindings(rec, detectionFindingsRequest(t,
		"/api/v1/runtime/detection-findings?limit=500"))
	if rec.Code != http.StatusOK || store.filter.Limit != 200 {
		t.Fatalf("limit 上限错误: status=%d filter=%+v", rec.Code, store.filter)
	}
	rec = httptest.NewRecorder()
	srv.handleListDetectionFindings(rec, detectionFindingsRequest(t,
		"/api/v1/runtime/detection-findings?limit=bogus"))
	if rec.Code != http.StatusOK || store.filter.Limit != 200 {
		t.Fatalf("非法 limit 应回退默认值: status=%d filter=%+v", rec.Code, store.filter)
	}
}

func TestListDetectionFindingsReturnsMetadataCatalog(t *testing.T) {
	store := &fakeDetectionFindingStore{page: detection.FindingPage{
		Items: []detection.Finding{}, Limit: 200, HasMore: false,
	}}
	srv := &server{runtime: store}

	rec := httptest.NewRecorder()
	srv.handleListDetectionFindings(rec, detectionFindingsRequest(t,
		"/api/v1/runtime/detection-findings"))
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var body struct {
		Metadata detection.Metadata `json:"metadata"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("解析响应: %v", err)
	}
	if len(body.Metadata.Families) != len(detection.Families) {
		t.Fatalf("家族目录不完整: %+v", body.Metadata.Families)
	}
	if body.Metadata.Families[0].Value != string(detection.FamilyPromptInjection) ||
		body.Metadata.Families[0].Label != detection.FamilyLabel(detection.FamilyPromptInjection) {
		t.Fatalf("家族标签应由后端提供: %+v", body.Metadata.Families[0])
	}
	if len(body.Metadata.Verdicts) == 0 || len(body.Metadata.Statuses) == 0 ||
		len(body.Metadata.CoverageStates) == 0 {
		t.Fatalf("结论/状态/覆盖目录不完整: %+v", body.Metadata)
	}
}

func TestListDetectionFindingsCursorAndNextCursor(t *testing.T) {
	store := &fakeDetectionFindingStore{page: detection.FindingPage{
		Items: []detection.Finding{{
			DetectionID: "det-1", Family: detection.FamilyPromptInjection,
			Verdict: detection.VerdictMalicious, Status: detection.StatusOpen,
		}},
		Limit: 50, Offset: 40, HasMore: true,
	}}
	srv := &server{runtime: store}

	cursor := encodeDetectionFindingsCursor(40)
	rec := httptest.NewRecorder()
	srv.handleListDetectionFindings(rec, detectionFindingsRequest(t,
		"/api/v1/runtime/detection-findings?limit=50&offset=10&cursor="+cursor))
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if store.filter.Offset != 40 {
		t.Fatalf("cursor 应优先于 offset: %+v", store.filter)
	}
	var body struct {
		Findings []struct {
			DetectionID string `json:"detection_id"`
			FamilyLabel string `json:"family_label"`
		} `json:"findings"`
		NextCursor *string `json:"next_cursor"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("解析响应: %v", err)
	}
	if len(body.Findings) != 1 || body.Findings[0].DetectionID != "det-1" ||
		body.Findings[0].FamilyLabel != "提示注入" {
		t.Fatalf("findings 响应错误: %+v", body.Findings)
	}
	if body.NextCursor == nil || *body.NextCursor != encodeDetectionFindingsCursor(90) {
		t.Fatalf("next_cursor 错误: %v", body.NextCursor)
	}

	// The last page carries a null next_cursor.
	store.page.HasMore = false
	rec = httptest.NewRecorder()
	srv.handleListDetectionFindings(rec, detectionFindingsRequest(t,
		"/api/v1/runtime/detection-findings"))
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("解析响应: %v", err)
	}
	if body.NextCursor != nil {
		t.Fatalf("末页 next_cursor 应为 null: %v", *body.NextCursor)
	}

	// A malformed cursor is rejected instead of silently restarting at offset 0.
	store.filter = detection.FindingFilter{}
	rec = httptest.NewRecorder()
	srv.handleListDetectionFindings(rec, detectionFindingsRequest(t,
		"/api/v1/runtime/detection-findings?cursor=not-base64!"))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("非法 cursor status=%d，期望 400", rec.Code)
	}
	if store.filter != (detection.FindingFilter{}) {
		t.Fatalf("非法 cursor 不应调用存储: %+v", store.filter)
	}
}

// fakeFindingTriageSyncStore records the follow-up alert sync triggered by a
// successful finding triage without requiring a database.
type fakeFindingTriageSyncStore struct {
	fakeDetectionFindingStore
	finding         detection.Finding
	triageErr       error
	syncCalls       int
	syncOrgID       string
	syncDetectionID string
	syncStatus      string
	syncErr         error
}

func (f *fakeFindingTriageSyncStore) UpdateFindingTriage(_ context.Context, _, _, _ string) (detection.Finding, error) {
	if f.triageErr != nil {
		return detection.Finding{}, f.triageErr
	}
	return f.finding, nil
}

func (f *fakeFindingTriageSyncStore) SyncAlertTriageFromFinding(_ context.Context, orgID, detectionID, status string) (int64, error) {
	f.syncCalls++
	f.syncOrgID, f.syncDetectionID, f.syncStatus = orgID, detectionID, status
	if f.syncErr != nil {
		return 0, f.syncErr
	}
	return 1, nil
}

func TestTriageDetectionFindingSyncsAlertsBestEffort(t *testing.T) {
	store := &fakeFindingTriageSyncStore{finding: detection.Finding{
		DetectionID: "det-1", Family: detection.FamilyPromptInjection,
		Status: detection.StatusFalsePositive,
	}}
	srv := &server{runtime: store}
	newRequest := func() *http.Request {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/runtime/detection-findings/det-1/triage",
			strings.NewReader(`{"status":"false_positive"}`))
		req.Header.Set("Content-Type", "application/json")
		req.SetPathValue("detectionID", "det-1")
		return req.WithContext(withPrincipal(req.Context(), principal{User: identity.User{
			ID: "u1", OrganizationID: "org-1", Role: identity.RoleViewer,
		}}))
	}

	rec := httptest.NewRecorder()
	srv.handleTriageDetectionFinding(rec, newRequest())
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if store.syncCalls != 1 || store.syncOrgID != "org-1" || store.syncDetectionID != "det-1" ||
		store.syncStatus != "false_positive" {
		t.Fatalf("同步调用参数错误: calls=%d org=%q detection=%q status=%q",
			store.syncCalls, store.syncOrgID, store.syncDetectionID, store.syncStatus)
	}

	// A sync failure must never fail the already-committed finding triage.
	store.syncErr = errors.New("sync failed")
	rec = httptest.NewRecorder()
	srv.handleTriageDetectionFinding(rec, newRequest())
	if rec.Code != http.StatusOK {
		t.Fatalf("同步失败不应影响主操作: status=%d body=%s", rec.Code, rec.Body.String())
	}
	if store.syncCalls != 2 {
		t.Fatalf("同步失败后仍应记录调用: calls=%d", store.syncCalls)
	}
}
