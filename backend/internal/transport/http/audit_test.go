package httptransport

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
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

// ---------------------------------------------------------------- ledger

type fakeLedger struct {
	entries   []audit.Entry
	next      string
	listErr   error
	filter    audit.ListFilter
	verify    audit.Verification
	verifyErr error
	fromSeq   int64
	toSeq     int64
	head      audit.ChainHead
	headErr   error
	jobs      []audit.ExportJob
	jobErr    error
}

func (f *fakeLedger) ListAuditEvents(_ context.Context, _ string, filter audit.ListFilter) ([]audit.Entry, string, error) {
	f.filter = filter
	return f.entries, f.next, f.listErr
}

func (f *fakeLedger) VerifyAuditChain(_ context.Context, _ string, fromSeq, toSeq int64) (audit.Verification, error) {
	f.fromSeq, f.toSeq = fromSeq, toSeq
	return f.verify, f.verifyErr
}

func (f *fakeLedger) AuditChainHead(_ context.Context, _ string) (audit.ChainHead, error) {
	return f.head, f.headErr
}

func (f *fakeLedger) AppendAuditExportJob(_ context.Context, _ string, job audit.ExportJob) error {
	f.jobs = append(f.jobs, job)
	return f.jobErr
}

func ledgerRequest(method, target string, body io.Reader, role string) *http.Request {
	req := httptest.NewRequest(method, target, body)
	return req.WithContext(withPrincipal(req.Context(), principal{User: identity.User{
		ID:             "u1",
		OrganizationID: "org-1",
		Role:           role,
	}}))
}

func TestListAuditEventsParsesFiltersAndCursor(t *testing.T) {
	ledger := &fakeLedger{
		entries: []audit.Entry{{ID: "e1", Seq: 8, Action: "endpoint.disable"}},
		next:    "8",
		head:    audit.ChainHead{NextSeq: 9, LastHash: "hash-8"},
	}
	s := &server{ledger: ledger}
	req := ledgerRequest(http.MethodGet,
		"/api/v1/audit/events?action=endpoint&target_type=endpoint&target_id=e1&request_id=r1"+
			"&command_id=c1&approval_id=a1&chain_id=default&outcome=succeeded"+
			"&since=2026-11-01T00:00:00Z&until=2026-11-02T00:00:00Z&cursor=7&limit=5",
		nil, identity.RoleSecurityAnalyst)
	rec := httptest.NewRecorder()
	s.handleListAuditEvents(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	filter := ledger.filter
	if filter.Action != "endpoint" || filter.TargetType != "endpoint" || filter.TargetID != "e1" ||
		filter.RequestID != "r1" || filter.CommandID != "c1" || filter.ApprovalID != "a1" ||
		filter.ChainID != "default" || filter.Outcome != audit.OutcomeSucceeded ||
		filter.Cursor != "7" || filter.Limit != 5 {
		t.Fatalf("账本筛选解析错误: %+v", filter)
	}
	if filter.Since == nil || filter.Until == nil {
		t.Fatalf("时间范围未解析: %+v", filter)
	}

	var body auditEventsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("响应不是有效 JSON: %v", err)
	}
	if len(body.Items) != 1 || body.Items[0].Seq != 8 {
		t.Fatalf("items = %+v", body.Items)
	}
	if body.NextCursor == nil || *body.NextCursor != "8" {
		t.Fatalf("next_cursor = %v", body.NextCursor)
	}
	if body.ChainHead.NextSeq != 9 || body.ChainHead.LastHash != "hash-8" {
		t.Fatalf("chain_head = %+v", body.ChainHead)
	}
}

func TestListAuditEventsRejectsInvalidQueries(t *testing.T) {
	for _, target := range []string{
		"/api/v1/audit/events?outcome=unknown",
		"/api/v1/audit/events?since=yesterday",
		"/api/v1/audit/events?since=2026-11-02T00:00:00Z&until=2026-11-01T00:00:00Z",
	} {
		s := &server{ledger: &fakeLedger{}}
		rec := httptest.NewRecorder()
		s.handleListAuditEvents(rec, ledgerRequest(http.MethodGet, target, nil, identity.RoleSecurityAnalyst))
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status = %d，期望 400", target, rec.Code)
		}
	}

	s := &server{ledger: &fakeLedger{listErr: audit.ErrInvalidCursor}}
	rec := httptest.NewRecorder()
	s.handleListAuditEvents(rec, ledgerRequest(http.MethodGet, "/api/v1/audit/events?cursor=broken", nil, identity.RoleSecurityAnalyst))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("非法 cursor status = %d，期望 400", rec.Code)
	}
	var body errorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body.Code != "invalid_cursor" {
		t.Fatalf("错误码 = %q，期望 invalid_cursor", body.Code)
	}
}

func TestVerifyAuditChainReportsSuccessAndFailure(t *testing.T) {
	ledger := &fakeLedger{
		verify: audit.Verification{OK: true, Checked: 3, FirstSeq: 1, LastSeq: 3},
		head:   audit.ChainHead{NextSeq: 4, LastHash: "head-hash"},
	}
	s := &server{ledger: ledger}
	rec := httptest.NewRecorder()
	s.handleVerifyAudit(rec, ledgerRequest(http.MethodGet, "/api/v1/audit/verify?from_seq=1&to_seq=3", nil, identity.RoleSecurityAdmin))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if ledger.fromSeq != 1 || ledger.toSeq != 3 {
		t.Fatalf("verify 范围 = %d..%d", ledger.fromSeq, ledger.toSeq)
	}
	var ok auditVerifyResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &ok); err != nil {
		t.Fatalf("响应不是有效 JSON: %v", err)
	}
	if !ok.OK || !ok.Valid || ok.Checked != 3 || ok.HeadSeq != 3 || ok.HeadHash != "head-hash" {
		t.Fatalf("校验响应 = %+v", ok)
	}

	ledger.verify = audit.Verification{
		OK: false, Checked: 1, FirstSeq: 1, LastSeq: 3,
		FailureSeq: 2, Reason: audit.VerifyReasonHashMismatch,
	}
	rec = httptest.NewRecorder()
	s.handleVerifyAudit(rec, ledgerRequest(http.MethodGet, "/api/v1/audit/verify", nil, identity.RoleSecurityAdmin))
	if rec.Code != http.StatusOK {
		t.Fatalf("失败校验 status = %d: %s", rec.Code, rec.Body.String())
	}
	var broken auditVerifyResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &broken); err != nil {
		t.Fatalf("响应不是有效 JSON: %v", err)
	}
	if broken.OK || broken.Checked != 1 || broken.FailureSeq != 2 || broken.Reason != audit.VerifyReasonHashMismatch {
		t.Fatalf("失败校验响应 = %+v", broken)
	}

	rec = httptest.NewRecorder()
	s.handleVerifyAudit(rec, ledgerRequest(http.MethodGet, "/api/v1/audit/verify?from_seq=5&to_seq=2", nil, identity.RoleSecurityAdmin))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("倒序范围 status = %d，期望 400", rec.Code)
	}
}

func TestExportAuditWritesBoundedJSONLAndJob(t *testing.T) {
	ledger := &fakeLedger{entries: []audit.Entry{
		{ID: "e1", Seq: 1, Action: "endpoint.disable", Outcome: audit.OutcomeRequested, Hash: "h1", PrevHash: ""},
		{ID: "e2", Seq: 2, Action: "endpoint.enable", Outcome: audit.OutcomeSucceeded, Hash: "h2", PrevHash: "h1"},
	}}
	s := &server{ledger: ledger}
	rec := httptest.NewRecorder()
	s.handleExportAudit(rec, ledgerRequest(http.MethodPost, "/api/v1/audit/export",
		strings.NewReader(`{"format":"jsonl","action":"endpoint"}`), identity.RoleSecurityAdmin))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if disposition := rec.Header().Get("Content-Disposition"); !strings.Contains(disposition, "attachment") {
		t.Fatalf("Content-Disposition = %q", disposition)
	}
	if count := rec.Header().Get("X-Audit-Export-Count"); count != "2" {
		t.Fatalf("X-Audit-Export-Count = %q", count)
	}
	lines := strings.Split(strings.TrimSpace(rec.Body.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("JSONL 行数 = %d，期望 2", len(lines))
	}
	var first audit.Entry
	if err := json.Unmarshal([]byte(lines[0]), &first); err != nil || first.Seq != 1 {
		t.Fatalf("首行不是账本事件: %v %s", err, lines[0])
	}
	if strings.Contains(rec.Body.String(), "org-1") {
		t.Fatal("导出不应包含组织字段")
	}

	sum := sha256.Sum256(rec.Body.Bytes())
	if digest := rec.Header().Get("X-Audit-Export-SHA256"); digest != hex.EncodeToString(sum[:]) {
		t.Fatalf("导出摘要 = %q", digest)
	}
	if len(ledger.jobs) != 1 {
		t.Fatalf("导出任务写入次数 = %d", len(ledger.jobs))
	}
	job := ledger.jobs[0]
	if job.Status != "completed" || job.RecordCount != 2 || job.Format != "jsonl" ||
		job.ArtifactSHA256 != hex.EncodeToString(sum[:]) || job.RequestedBy != "u1" {
		t.Fatalf("导出任务 = %+v", job)
	}
	if job.Filter["action"] != "endpoint" || job.Filter["format"] != "jsonl" {
		t.Fatalf("导出过滤条件 = %+v", job.Filter)
	}
}

func TestExportAuditRejectsOversizedRange(t *testing.T) {
	entries := make([]audit.Entry, 10001)
	for i := range entries {
		entries[i] = audit.Entry{ID: "e", Seq: int64(i + 1)}
	}
	ledger := &fakeLedger{entries: entries}
	s := &server{ledger: ledger}
	rec := httptest.NewRecorder()
	s.handleExportAudit(rec, ledgerRequest(http.MethodPost, "/api/v1/audit/export",
		strings.NewReader(`{"format":"jsonl"}`), identity.RoleSecurityAdmin))

	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("超限 status = %d，期望 413", rec.Code)
	}
	var body errorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body.Code != "export_too_large" {
		t.Fatalf("错误码 = %q", body.Code)
	}
	if len(ledger.jobs) != 0 {
		t.Fatalf("超限导出不应写任务，实际 %d", len(ledger.jobs))
	}
}

func TestExportAuditRejectsInvalidBody(t *testing.T) {
	for _, payload := range []string{
		`{"format":"xml"}`,
		`{"format":"jsonl","from_seq":5,"to_seq":2}`,
		`{"format":"jsonl","since":"yesterday"}`,
		`{"format":"jsonl","since":"2026-11-02T00:00:00Z","until":"2026-11-01T00:00:00Z"}`,
		`{"format":"jsonl","unknown_field":true}`,
	} {
		s := &server{ledger: &fakeLedger{}}
		rec := httptest.NewRecorder()
		s.handleExportAudit(rec, ledgerRequest(http.MethodPost, "/api/v1/audit/export",
			strings.NewReader(payload), identity.RoleSecurityAdmin))
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status = %d，期望 400", payload, rec.Code)
		}
	}
}

func TestAuditLedgerPermissions(t *testing.T) {
	ledger := &fakeLedger{
		entries: []audit.Entry{},
		head:    audit.ChainHead{NextSeq: 1},
	}
	s := &server{ledger: ledger}

	// security_analyst has audit:read but not audit:verify/export.
	rec := httptest.NewRecorder()
	s.requirePermission(identity.PermAuditRead, http.HandlerFunc(s.handleListAuditEvents)).
		ServeHTTP(rec, ledgerRequest(http.MethodGet, "/api/v1/audit/events", nil, identity.RoleSecurityAnalyst))
	if rec.Code != http.StatusOK {
		t.Fatalf("audit:read status = %d，期望 200", rec.Code)
	}

	for name, tc := range map[string]struct {
		perm    string
		handler http.HandlerFunc
	}{
		"verify": {identity.PermAuditVerify, s.handleVerifyAudit},
		"export": {identity.PermAuditExport, s.handleExportAudit},
	} {
		rec := httptest.NewRecorder()
		s.requirePermission(tc.perm, tc.handler).
			ServeHTTP(rec, ledgerRequest(http.MethodGet, "/api/v1/audit/"+name, nil, identity.RoleSecurityAnalyst))
		if rec.Code != http.StatusForbidden {
			t.Errorf("%s: status = %d，期望 403", name, rec.Code)
		}
	}
}
