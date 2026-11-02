package httptransport

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/audit"
	"github.com/UzJu/Axivow/backend/internal/identity"
)

// auditListIdentity serves audit reads without a database.
type auditListIdentity struct {
	identity.Store
	filter       audit.Filter
	records      []audit.Record
	next         string
	listErr      error
	summary      audit.Summary
	summaryCalls int
	summarySince *time.Time
	summaryUntil *time.Time
}

func (f *auditListIdentity) ListAuditRecords(_ context.Context, _ string, filter audit.Filter) ([]audit.Record, string, error) {
	f.filter = filter
	return f.records, f.next, f.listErr
}

func (f *auditListIdentity) SummarizeAudit(_ context.Context, _ string, since, until *time.Time) (audit.Summary, error) {
	f.summaryCalls++
	f.summarySince = since
	f.summaryUntil = until
	return f.summary, nil
}

func getAuditList(t *testing.T, ident *auditListIdentity, target string) *httptest.ResponseRecorder {
	t.Helper()
	s := &server{identity: ident}
	req := httptest.NewRequest(http.MethodGet, target, nil)
	req = req.WithContext(withPrincipal(req.Context(), principal{
		User: identity.User{ID: "u1", OrganizationID: "org-1"},
	}))
	rec := httptest.NewRecorder()
	s.handleListAudit(rec, req)
	return rec
}

func TestListAuditParsesFiltersAndReturnsSummary(t *testing.T) {
	ident := &auditListIdentity{
		records: []audit.Record{{ID: "r1", ActorID: "u1", Action: "user.create", Result: "success"}},
		next:    "cursor-2",
		summary: audit.Summary{Total: 3, Actors: []audit.ActorSummary{{ActorID: "u1", ActorName: "管理员", Count: 3}}},
	}
	rec := getAuditList(t, ident,
		"/api/v1/audit?actor_id=u9&action=user&target_type=user&outcome=failed&since=2026-11-01T00:00:00Z&until=2026-11-02T00:00:00Z&limit=5")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if ident.filter.ActorID != "u9" || ident.filter.Action != "user" ||
		ident.filter.TargetType != "user" || ident.filter.Outcome != audit.OutcomeFailed {
		t.Fatalf("筛选条件解析错误: %+v", ident.filter)
	}
	if ident.filter.Limit != 5 {
		t.Fatalf("limit = %d，期望 5", ident.filter.Limit)
	}
	if ident.filter.Since == nil || !ident.filter.Since.Equal(time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("since 解析错误: %+v", ident.filter.Since)
	}
	if ident.filter.Until == nil || !ident.filter.Until.Equal(time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("until 解析错误: %+v", ident.filter.Until)
	}

	var body auditListResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("响应不是有效 JSON: %v", err)
	}
	if len(body.Items) != 1 || body.Items[0].ID != "r1" {
		t.Fatalf("items = %+v", body.Items)
	}
	if body.NextCursor == nil || *body.NextCursor != "cursor-2" {
		t.Fatalf("next_cursor = %v", body.NextCursor)
	}
	if body.Summary == nil || body.Summary.Total != 3 {
		t.Fatalf("summary = %+v", body.Summary)
	}
	if ident.summaryCalls != 1 {
		t.Fatalf("summary 调用次数 = %d，期望 1", ident.summaryCalls)
	}
	if ident.summarySince == nil || ident.summaryUntil == nil {
		t.Fatalf("summary 未收到时间范围")
	}
}

func TestListAuditSkipsSummaryOnLaterPages(t *testing.T) {
	ident := &auditListIdentity{records: []audit.Record{}}
	rec := getAuditList(t, ident, "/api/v1/audit?cursor=abc")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if ident.filter.Cursor != "abc" {
		t.Fatalf("cursor = %q", ident.filter.Cursor)
	}
	if ident.summaryCalls != 0 {
		t.Fatalf("翻页不应重新汇总，调用次数 = %d", ident.summaryCalls)
	}
	var body auditListResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("响应不是有效 JSON: %v", err)
	}
	if body.Summary != nil {
		t.Fatalf("翻页不应返回 summary: %+v", body.Summary)
	}
	if body.Items == nil {
		t.Fatalf("空列表应返回 []，不能是 null")
	}
}

func TestListAuditRejectsInvalidQueries(t *testing.T) {
	cases := []string{
		"/api/v1/audit?outcome=unknown",
		"/api/v1/audit?since=yesterday",
		"/api/v1/audit?since=2026-11-02T00:00:00Z&until=2026-11-01T00:00:00Z",
	}
	for _, target := range cases {
		ident := &auditListIdentity{records: []audit.Record{}}
		rec := getAuditList(t, ident, target)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status = %d，期望 400", target, rec.Code)
		}
	}
}

func TestListAuditMapsInvalidCursorToBadRequest(t *testing.T) {
	ident := &auditListIdentity{listErr: audit.ErrInvalidCursor}
	rec := getAuditList(t, ident, "/api/v1/audit?cursor=broken")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var body errorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("响应不是有效 JSON: %v", err)
	}
	if body.Code != "invalid_cursor" {
		t.Fatalf("code = %q，期望 invalid_cursor", body.Code)
	}
}
