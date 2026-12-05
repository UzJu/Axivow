package admin

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/gateway/audit"
	"github.com/UzJu/Axivow/backend/internal/gateway/persist"
	"github.com/UzJu/Axivow/backend/internal/gateway/upstream"
)

type auditListResponse struct {
	Items      []audit.Event    `json:"items"`
	HasMore    bool             `json:"has_more"`
	Total      *int64           `json:"total"`
	KindCounts map[string]int64 `json:"kind_counts"`
}

func getAuditList(t *testing.T, h http.Handler, path string) auditListResponse {
	t.Helper()
	rec := gatewayRequest(t, h, http.MethodGet, path, "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s = %d %s", path, rec.Code, rec.Body.String())
	}
	var resp auditListResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("解析 audit 列表: %v", err)
	}
	return resp
}

func auditEventIDs(events []audit.Event) []string {
	out := make([]string, len(events))
	for i, ev := range events {
		out[i] = ev.EventID
	}
	return out
}

// seedAuditKinds writes one row of each record kind plus a second request with
// a failing status, so kind/status filters and counts have real data.
func seedAuditKinds(t *testing.T, pg *PG, now time.Time) {
	t.Helper()
	rows := []audit.Event{
		{
			EventID: "req-200", RequestID: "req-200", OccurredAt: now.Add(-4 * time.Minute),
			AppID: "app-a", KeyID: "key-1", Model: "deepseek-v4", Protocol: "openai",
			Decision: "alert", Action: "alert", HTTPStatus: 200,
			Findings: []audit.FindingSummary{{RuleID: "credential.secret", Detector: "secret", Action: "alert", Count: 2}},
		},
		{
			EventID: "req-504", RequestID: "req-504", OccurredAt: now.Add(-3 * time.Minute),
			AppID: "app-a", KeyID: "key-1", Model: "deepseek-v4",
			Decision: "allow", Action: "allow", HTTPStatus: 504,
		},
		{
			EventID: "trace-content:req-200:abc", RequestID: "req-200",
			OccurredAt: now.Add(-2 * time.Minute), Action: "trace_content_read", Decision: "allow",
		},
		{
			EventID: "gateway.key.create:key-1:def", OccurredAt: now.Add(-time.Minute),
			Action: "gateway.key.create", Decision: "allow",
		},
		{
			EventID: "misc-1", OccurredAt: now.Add(-30 * time.Second), Decision: "allow",
		},
	}
	for _, ev := range rows {
		if err := pg.RecordAudit(context.Background(), ev); err != nil {
			t.Fatalf("写入 audit %s: %v", ev.EventID, err)
		}
	}
}

func TestGatewayAuditKindStatusAndTotalsHTTP(t *testing.T) {
	s, pg, _ := newGatewayTestStore(t)
	now := time.Now().UTC().Truncate(time.Second)
	seedAuditKinds(t, pg, now)
	h := s.Handler(edSigner{})

	list := getAuditList(t, h, "/api/v1/gateway/audit?kind=request")
	if got := auditEventIDs(list.Items); len(got) != 2 || got[0] != "req-504" || got[1] != "req-200" {
		t.Fatalf("kind=request 结果 = %v", got)
	}
	if list.Total == nil || *list.Total != 2 {
		t.Fatalf("kind=request total = %v，期望 2", list.Total)
	}
	wantCounts := map[string]int64{
		audit.KindRequest: 2, audit.KindBodyRead: 1,
		audit.KindManagement: 1, audit.KindOther: 1,
	}
	for kind, want := range wantCounts {
		if got := list.KindCounts[kind]; got != want {
			t.Fatalf("kind_counts[%s] = %d，期望 %d（全部: %+v）", kind, got, want, list.KindCounts)
		}
	}

	list = getAuditList(t, h, "/api/v1/gateway/audit?kind=request&http_status=504")
	if got := auditEventIDs(list.Items); len(got) != 1 || got[0] != "req-504" {
		t.Fatalf("request+504 结果 = %v", got)
	}
	if list.Total == nil || *list.Total != 1 {
		t.Fatalf("request+504 total = %v", list.Total)
	}

	list = getAuditList(t, h, "/api/v1/gateway/audit?http_status=5xx")
	if got := auditEventIDs(list.Items); len(got) != 1 || got[0] != "req-504" {
		t.Fatalf("5xx 结果 = %v", got)
	}

	list = getAuditList(t, h, "/api/v1/gateway/audit?kind=management")
	if got := auditEventIDs(list.Items); len(got) != 1 || got[0] != "gateway.key.create:key-1:def" {
		t.Fatalf("kind=management 结果 = %v", got)
	}

	list = getAuditList(t, h, "/api/v1/gateway/audit?kind=body_read")
	if got := auditEventIDs(list.Items); len(got) != 1 || got[0] != "trace-content:req-200:abc" {
		t.Fatalf("kind=body_read 结果 = %v", got)
	}

	list = getAuditList(t, h, "/api/v1/gateway/audit?kind=other")
	if got := auditEventIDs(list.Items); len(got) != 1 || got[0] != "misc-1" {
		t.Fatalf("kind=other 结果 = %v", got)
	}

	// kind=all is the unfiltered view and paging reports the full total.
	list = getAuditList(t, h, "/api/v1/gateway/audit?kind=all&limit=2")
	if len(list.Items) != 2 || !list.HasMore {
		t.Fatalf("kind=all 第一页 = %d 条 has_more=%v", len(list.Items), list.HasMore)
	}
	if list.Total == nil || *list.Total != 5 {
		t.Fatalf("kind=all total = %v，期望 5", list.Total)
	}

	// q composes with kind: only the request carrying the finding matches.
	list = getAuditList(t, h, "/api/v1/gateway/audit?kind=request&q=key-1")
	if got := auditEventIDs(list.Items); len(got) != 2 {
		t.Fatalf("kind+q 结果 = %v", got)
	}

	for _, bad := range []string{
		"/api/v1/gateway/audit?kind=requests",
		"/api/v1/gateway/audit?http_status=6xx",
		"/api/v1/gateway/audit?http_status=6000",
	} {
		rec := gatewayRequest(t, h, http.MethodGet, bad, "", "")
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("GET %s = %d，期望 400", bad, rec.Code)
		}
	}
}

func TestGatewayRelatedEventsHTTP(t *testing.T) {
	s, pg, _ := newGatewayTestStore(t)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	for _, ev := range []audit.Event{
		{EventID: "req-9", RequestID: "req-9", OccurredAt: now.Add(-3 * time.Minute), Decision: "allow", Action: "allow"},
		{EventID: "trace-content:req-9:a", RequestID: "req-9", OccurredAt: now.Add(-2 * time.Minute), Decision: "allow", Action: "trace_content_read"},
		{EventID: "reqlog:req-9:b", RequestID: "req-9", OccurredAt: now.Add(-time.Minute), Decision: "allow", Action: "request_log_read"},
		{EventID: "req-other", RequestID: "req-other", OccurredAt: now, Decision: "allow", Action: "allow"},
	} {
		if err := pg.RecordAudit(ctx, ev); err != nil {
			t.Fatalf("写入 audit %s: %v", ev.EventID, err)
		}
	}
	h := s.Handler(edSigner{})

	rec := gatewayRequest(t, h, http.MethodGet, "/api/v1/gateway/requests/req-9/events", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET related = %d %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Items   []audit.Event `json:"items"`
		HasMore bool          `json:"has_more"`
		Total   int64         `json:"total"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("解析 related: %v", err)
	}
	got := auditEventIDs(resp.Items)
	want := []string{"reqlog:req-9:b", "trace-content:req-9:a", "req-9"}
	if len(got) != len(want) {
		t.Fatalf("关联事件 = %v，期望 %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("关联事件顺序 = %v，期望 %v", got, want)
		}
	}
	if resp.Total != 3 || resp.HasMore {
		t.Fatalf("关联事件 total=%d has_more=%v", resp.Total, resp.HasMore)
	}

	rec = gatewayRequest(t, h, http.MethodGet, "/api/v1/gateway/requests/unknown/events", "", "")
	if rec.Code != http.StatusOK || !jsonContains(rec, `"total":0`) {
		t.Fatalf("未知请求关联事件 = %d %s", rec.Code, rec.Body.String())
	}
	rec = gatewayRequest(t, h, http.MethodGet, "/api/v1/gateway/requests/req-9", "", "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("缺少 /events 后缀 = %d，期望 404", rec.Code)
	}
}

func TestGatewayRequestLogMetadataAndMissReasons(t *testing.T) {
	s, pg, pool := newGatewayTestStore(t)
	s.SetKEK([]byte(readAuditTestKEK))
	logs := persist.NewRequestLogs(pool)
	logs.SetOrganizationID(testOrgA)
	s.SetRequestLogStore(logs)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)

	sealed, err := upstream.SealWithAAD([]byte(readAuditTestKEK), []byte(`{"request":"GET / HTTP/1.1"}`), upstream.RequestLogAAD("req-stored"))
	if err != nil {
		t.Fatalf("加密请求日志: %v", err)
	}
	if err := logs.Put(ctx, "req-stored", now.Add(-time.Minute), sealed); err != nil {
		t.Fatalf("写入请求日志: %v", err)
	}
	// Recent request without a stored row: capture never succeeded.
	if err := pg.RecordAudit(ctx, audit.Event{
		EventID: "req-recent", RequestID: "req-recent", OccurredAt: now.Add(-time.Hour),
		Decision: "allow", Action: "allow", HTTPStatus: 200,
	}); err != nil {
		t.Fatal(err)
	}
	// Request older than the 7-day default retention: purged.
	if err := pg.RecordAudit(ctx, audit.Event{
		EventID: "req-old", RequestID: "req-old", OccurredAt: now.Add(-10 * 24 * time.Hour),
		Decision: "allow", Action: "allow", HTTPStatus: 200,
	}); err != nil {
		t.Fatal(err)
	}
	h := s.Handler(edSigner{})

	states := map[string]string{
		"req-stored": RequestLogStateAvailable,
		"req-recent": RequestLogStateNotCaptured,
		"req-old":    RequestLogStateExpired,
		"req-none":   RequestLogStateNotFound,
	}
	for id, want := range states {
		rec := gatewayRequest(t, h, http.MethodGet, "/api/v1/gateway/request-logs/"+id+"/metadata", "", "")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET metadata %s = %d %s", id, rec.Code, rec.Body.String())
		}
		var meta requestLogAvailability
		if err := json.Unmarshal(rec.Body.Bytes(), &meta); err != nil {
			t.Fatalf("解析 metadata %s: %v", id, err)
		}
		if meta.State != want {
			t.Fatalf("metadata %s state = %s，期望 %s", id, meta.State, want)
		}
		if want == RequestLogStateAvailable && !meta.Readable {
			t.Fatalf("metadata %s 应可读", id)
		}
		if meta.RetentionDays != 7 {
			t.Fatalf("metadata %s retention_days = %d，期望 7", id, meta.RetentionDays)
		}
	}

	// The content endpoint explains the same miss with distinct error codes.
	codes := map[string]string{
		"req-recent": "request_log_not_captured",
		"req-old":    "request_log_expired",
		"req-none":   "request_log_not_found",
	}
	for id, want := range codes {
		rec := gatewayRequest(t, h, http.MethodGet, "/api/v1/gateway/request-logs/"+id, "", "")
		if rec.Code != http.StatusNotFound || !jsonContains(rec, want) {
			t.Fatalf("GET request-log %s = %d %s，期望 404 %s", id, rec.Code, rec.Body.String(), want)
		}
	}
}

func TestGatewayAuditExportHTTP(t *testing.T) {
	s, pg, _ := newGatewayTestStore(t)
	now := time.Now().UTC().Truncate(time.Second)
	seedAuditKinds(t, pg, now)
	h := s.Handler(edSigner{})

	rec := gatewayRequest(t, h, http.MethodGet, "/api/v1/gateway/audit/export?kind=request&http_status=5xx", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET export = %d %s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/csv") {
		t.Fatalf("Content-Type = %q", ct)
	}
	if cd := rec.Header().Get("Content-Disposition"); !strings.Contains(cd, "attachment") {
		t.Fatalf("Content-Disposition = %q", cd)
	}
	if got := rec.Header().Get("X-Axivow-Export-Count"); got != "1" {
		t.Fatalf("导出条数 header = %q，期望 1", got)
	}
	if got := rec.Header().Get("X-Axivow-Export-Truncated"); got != "false" {
		t.Fatalf("截断 header = %q，期望 false", got)
	}
	body := strings.TrimPrefix(rec.Body.String(), "\ufeff")
	rows, err := csv.NewReader(strings.NewReader(body)).ReadAll()
	if err != nil {
		t.Fatalf("解析 CSV: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("CSV 行数 = %d，期望 header+1（%v）", len(rows), rows)
	}
	if rows[0][0] != "event_id" || rows[0][2] != "kind" {
		t.Fatalf("CSV header = %v", rows[0])
	}
	if rows[1][0] != "req-504" || rows[1][2] != audit.KindRequest || rows[1][12] != "504" {
		t.Fatalf("CSV 数据行 = %v", rows[1])
	}

	// Invalid filters keep the JSON error contract instead of a partial CSV.
	rec = gatewayRequest(t, h, http.MethodGet, "/api/v1/gateway/audit/export?kind=bad", "", "")
	if rec.Code != http.StatusBadRequest || !jsonContains(rec, "invalid_kind") {
		t.Fatalf("非法 kind 导出 = %d %s", rec.Code, rec.Body.String())
	}
}

func TestCSVSafe(t *testing.T) {
	cases := map[string]string{
		"=1+1":  "'=1+1",
		"+x":    "'+x",
		"-x":    "'-x",
		"@cmd":  "'@cmd",
		"plain": "plain",
		"":      "",
	}
	for in, want := range cases {
		if got := csvSafe(in); got != want {
			t.Fatalf("csvSafe(%q) = %q，期望 %q", in, got, want)
		}
	}
}
