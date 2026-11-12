package admin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/UzJu/Axivow/backend/internal/gateway/audit"
)

const readAuditTestKEK = "0123456789abcdef0123456789abcdef"

func newReadAuditStore(t *testing.T) *Store {
	t.Helper()
	s := New(nil)
	s.SetControlToken([]byte("ctl"))
	s.SetRequestLogStore(&fakeRequestLogs{})
	s.SetContentStore(&fakeContentStore{})
	s.SetKEK([]byte(readAuditTestKEK))
	return s
}

func getBody(t *testing.T, h http.Handler, path string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec
}

func listAuditEvents(t *testing.T, h http.Handler) []audit.Event {
	t.Helper()
	rec := getBody(t, h, "/api/v1/gateway/audit")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET audit = %d %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Items []audit.Event `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("解析 audit: %v", err)
	}
	return resp.Items
}

func actionEvents(items []audit.Event, action string) []audit.Event {
	var out []audit.Event
	for _, ev := range items {
		if ev.Action == action {
			out = append(out, ev)
		}
	}
	return out
}

// closedGatewayPool returns a pool that is already closed, so audit writes fail
// deterministically without touching a database.
func closedGatewayPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	cfg, err := pgxpool.ParseConfig(gatewayTestDSN)
	if err != nil {
		t.Fatalf("解析测试 DSN: %v", err)
	}
	pool, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatalf("创建 pool: %v", err)
	}
	pool.Close()
	return pool
}

func ingestRequestLog(t *testing.T, h http.Handler, id, request, response string) {
	t.Helper()
	body := `{"request_id":"` + id + `","request":` + mustJSON(t, request) + `,"response":` + mustJSON(t, response) + `}`
	rec := ingestRequest(t, h, "/api/v1/gateway/ingest/request-log", "ctl", body)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("request-log ingest = %d %s", rec.Code, rec.Body.String())
	}
}

func ingestTraceContent(t *testing.T, h http.Handler) {
	t.Helper()
	rec := ingestRequest(t, h, "/api/v1/gateway/ingest/traces", "ctl",
		`{"items":[{"id":"t1","started_at":"2026-11-04T00:00:00Z","content":{"request":"aGVsbG8="}}]}`)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("trace ingest = %d %s", rec.Code, rec.Body.String())
	}
}

func mustJSON(t *testing.T, s string) string {
	t.Helper()
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return string(b)
}

func TestRequestLogReadAuditsEveryRead(t *testing.T) {
	s := newReadAuditStore(t)
	h := s.Handler(edSigner{})
	ingestRequestLog(t, h, "req-1", "POST /v1 HTTP/1.1\r\n\r\nbody", "HTTP/1.1 200\r\n\r\nok")

	for i := 0; i < 2; i++ {
		rec := getBody(t, h, "/api/v1/gateway/request-logs/req-1")
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "POST /v1") {
			t.Fatalf("第 %d 次读取 = %d %s", i+1, rec.Code, rec.Body.String())
		}
	}

	events := actionEvents(listAuditEvents(t, h), "request_log_read")
	if len(events) != 2 {
		t.Fatalf("两次读取应产生 2 条审计，得到 %d 条: %+v", len(events), events)
	}
	seen := map[string]bool{}
	for _, ev := range events {
		if ev.RequestID != "req-1" {
			t.Fatalf("审计 request_id = %q", ev.RequestID)
		}
		if !strings.HasPrefix(ev.EventID, "reqlog:req-1:") {
			t.Fatalf("审计 event_id 格式 = %q", ev.EventID)
		}
		if seen[ev.EventID] {
			t.Fatalf("重复读取复用了 event_id %q", ev.EventID)
		}
		seen[ev.EventID] = true
		if strings.Contains(ev.EventID, "body") {
			t.Fatal("审计泄露正文")
		}
	}
}

func TestTraceContentReadAuditsEveryRead(t *testing.T) {
	s := newReadAuditStore(t)
	s.SetTraces(&fakeTraceStore{})
	h := s.Handler(edSigner{})
	ingestTraceContent(t, h)

	for i := 0; i < 2; i++ {
		rec := getBody(t, h, "/api/v1/gateway/traces/t1/content")
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "hello") {
			t.Fatalf("第 %d 次读取 = %d %s", i+1, rec.Code, rec.Body.String())
		}
	}

	events := actionEvents(listAuditEvents(t, h), "trace_content_read")
	if len(events) != 2 {
		t.Fatalf("两次读取应产生 2 条审计，得到 %d 条: %+v", len(events), events)
	}
	seen := map[string]bool{}
	for _, ev := range events {
		if ev.RequestID != "t1" {
			t.Fatalf("审计 request_id = %q", ev.RequestID)
		}
		if !strings.HasPrefix(ev.EventID, "trace-content:t1:") {
			t.Fatalf("审计 event_id 格式 = %q", ev.EventID)
		}
		if seen[ev.EventID] {
			t.Fatalf("重复读取复用了 event_id %q", ev.EventID)
		}
		seen[ev.EventID] = true
	}
}

func TestRequestLogReadFailsClosedWhenAuditFails(t *testing.T) {
	s := newReadAuditStore(t)
	pg := NewPG(closedGatewayPool(t))
	pg.SetOrganizationID(testOrgA)
	s.SetPG(pg)
	h := s.Handler(edSigner{})
	ingestRequestLog(t, h, "req-1", "POST /v1 HTTP/1.1\r\n\r\nbody", "HTTP/1.1 200\r\n\r\nok")

	rec := getBody(t, h, "/api/v1/gateway/request-logs/req-1")
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("审计写失败应返回 500，得到 %d %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "audit_failed") {
		t.Fatalf("错误码 = %s", rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "POST /v1") {
		t.Fatal("审计失败时返回了正文")
	}
}

func TestTraceContentReadFailsClosedWhenAuditFails(t *testing.T) {
	s := newReadAuditStore(t)
	s.SetTraces(&fakeTraceStore{})
	pg := NewPG(closedGatewayPool(t))
	pg.SetOrganizationID(testOrgA)
	s.SetPG(pg)
	h := s.Handler(edSigner{})
	ingestTraceContent(t, h)

	rec := getBody(t, h, "/api/v1/gateway/traces/t1/content")
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("审计写失败应返回 500，得到 %d %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "audit_failed") {
		t.Fatalf("错误码 = %s", rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "hello") {
		t.Fatal("审计失败时返回了正文")
	}
}

// TestBodyReadAuditVisibleInPGAuditList verifies that request_log_read and
// trace_content_read rows are no longer filtered out of the PostgreSQL-backed
// audit query, and that repeated reads are both present.
func TestBodyReadAuditVisibleInPGAuditList(t *testing.T) {
	s, _, _ := newGatewayTestStore(t)
	s.SetControlToken([]byte("ctl"))
	s.SetTraces(&fakeTraceStore{})
	s.SetRequestLogStore(&fakeRequestLogs{})
	s.SetContentStore(&fakeContentStore{})
	s.SetKEK([]byte(readAuditTestKEK))
	h := s.Handler(edSigner{})

	ingestRequestLog(t, h, "req-1", "POST /v1 HTTP/1.1\r\n\r\nbody", "HTTP/1.1 200\r\n\r\nok")
	ingestTraceContent(t, h)
	for i := 0; i < 2; i++ {
		if rec := getBody(t, h, "/api/v1/gateway/request-logs/req-1"); rec.Code != http.StatusOK {
			t.Fatalf("request-log read = %d %s", rec.Code, rec.Body.String())
		}
		if rec := getBody(t, h, "/api/v1/gateway/traces/t1/content"); rec.Code != http.StatusOK {
			t.Fatalf("trace content read = %d %s", rec.Code, rec.Body.String())
		}
	}

	events := listAuditEvents(t, h)
	if got := len(actionEvents(events, "request_log_read")); got != 2 {
		t.Fatalf("audit 列表应包含 2 条 request_log_read，得到 %d", got)
	}
	if got := len(actionEvents(events, "trace_content_read")); got != 2 {
		t.Fatalf("audit 列表应包含 2 条 trace_content_read，得到 %d", got)
	}
}
