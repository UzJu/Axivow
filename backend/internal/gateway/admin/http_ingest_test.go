package admin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/gateway/events"
	"github.com/UzJu/Axivow/backend/internal/gateway/persist"
	"github.com/UzJu/Axivow/backend/internal/gateway/trace"
)

type fakeTraceStore struct {
	written []trace.Trace
}

func (f *fakeTraceStore) Write(_ context.Context, t trace.Trace) error {
	f.written = append(f.written, t)
	return nil
}
func (f *fakeTraceStore) Query(context.Context, trace.Query) (trace.Page, error) {
	return trace.Page{}, nil
}
func (f *fakeTraceStore) Health(context.Context, time.Time) (persist.Health, error) {
	return persist.Health{}, nil
}
func (f *fakeTraceStore) Series(context.Context, time.Time) ([]persist.SeriesPoint, error) {
	return nil, nil
}
func (f *fakeTraceStore) Models(context.Context, time.Time) ([]persist.ModelUsage, error) {
	return nil, nil
}

type fakeEventWriter struct {
	orgID string
	got   []events.Event
}

func (f *fakeEventWriter) WriteRuntime(_ context.Context, orgID string, ev events.Event) error {
	f.orgID = orgID
	f.got = append(f.got, ev)
	return nil
}

func ingestRequest(t *testing.T, h http.Handler, path, token, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestIngestRequiresServiceToken(t *testing.T) {
	s := New(nil)
	s.SetControlToken([]byte("ctl"))
	h := s.Handler(edSigner{})
	rec := ingestRequest(t, h, "/api/v1/gateway/ingest/traces", "", `{"items":[]}`)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("want 401, got %d", rec.Code)
	}
}

func TestIngestTracesStoresItems(t *testing.T) {
	s := New(nil)
	s.SetControlToken([]byte("ctl"))
	store := &fakeTraceStore{}
	s.SetTraces(store)
	h := s.Handler(edSigner{})

	rec := ingestRequest(t, h, "/api/v1/gateway/ingest/traces", "ctl",
		`{"items":[{"id":"t1","model":"gpt","started_at":"2026-11-04T00:00:00Z"},{"id":"t2"}]}`)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	if len(store.written) != 2 || store.written[0].ID != "t1" || store.written[0].Model != "gpt" {
		t.Fatalf("written = %+v", store.written)
	}
}

func TestIngestRejectsOversizedBatch(t *testing.T) {
	s := New(nil)
	s.SetControlToken([]byte("ctl"))
	s.SetTraces(&fakeTraceStore{})
	h := s.Handler(edSigner{})

	items := make([]map[string]string, 1001)
	body, _ := json.Marshal(map[string]any{"items": items})
	rec := ingestRequest(t, h, "/api/v1/gateway/ingest/traces", "ctl", string(body))
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("want 413, got %d", rec.Code)
	}
}

func TestIngestEventsRequiresWriterAndOrg(t *testing.T) {
	s := New(nil)
	s.SetControlToken([]byte("ctl"))
	h := s.Handler(edSigner{})

	rec := ingestRequest(t, h, "/api/v1/gateway/ingest/events", "ctl", `{"items":[]}`)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("want 503 without writer, got %d", rec.Code)
	}

	writer := &fakeEventWriter{}
	s.SetEventWriter(writer)
	s.SetOrganizationID("org-1")
	rec = ingestRequest(t, h, "/api/v1/gateway/ingest/events", "ctl",
		`{"items":[{"trace_id":"t1","direction":"request","decision":"redact","categories":["pii.phone"]}]}`)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	if writer.orgID != "org-1" || len(writer.got) != 1 || writer.got[0].TraceID != "t1" {
		t.Fatalf("writer = %+v org=%s", writer.got, writer.orgID)
	}
}

func TestIngestAuditRequiresStorage(t *testing.T) {
	s := New(nil)
	s.SetControlToken([]byte("ctl"))
	h := s.Handler(edSigner{})
	rec := ingestRequest(t, h, "/api/v1/gateway/ingest/audit", "ctl", `{"items":[]}`)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("want 503 without PG, got %d", rec.Code)
	}
}

type fakeRequestLogs struct {
	sealed map[string][]byte
}

func (f *fakeRequestLogs) Put(_ context.Context, id string, _ time.Time, sealed []byte) error {
	if f.sealed == nil {
		f.sealed = map[string][]byte{}
	}
	f.sealed[id] = sealed
	return nil
}

func (f *fakeRequestLogs) Get(_ context.Context, id string) ([]byte, bool, error) {
	v, ok := f.sealed[id]
	return v, ok, nil
}

type fakeContentStore struct {
	payload []byte
	ok      bool
	stored  string
}

func (f *fakeContentStore) PutContent(_ context.Context, traceID string, _ time.Time, payload []byte) error {
	f.stored = traceID
	f.payload = payload
	f.ok = true
	return nil
}

func (f *fakeContentStore) GetContent(_ context.Context, traceID string) ([]byte, bool, error) {
	if !f.ok || traceID != f.stored {
		return nil, false, nil
	}
	return f.payload, true, nil
}

func TestIngestStoresCapturedContent(t *testing.T) {
	s := New(nil)
	s.SetControlToken([]byte("ctl"))
	s.SetTraces(&fakeTraceStore{})
	content := &fakeContentStore{}
	s.SetContentStore(content)
	s.SetKEK([]byte("0123456789abcdef0123456789abcdef"))
	h := s.Handler(edSigner{})

	rec := ingestRequest(t, h, "/api/v1/gateway/ingest/traces", "ctl",
		`{"items":[{"id":"t1","started_at":"2026-11-04T00:00:00Z","content":{"request":"aGVsbG8="}}]}`)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	if content.stored != "t1" || len(content.payload) == 0 {
		t.Fatalf("content not stored: %q %s", content.stored, content.payload)
	}
	// Stored bytes must be the sealed envelope, never the plaintext JSON.
	if strings.Contains(string(content.payload), "hello") || strings.Contains(string(content.payload), `"request"`) {
		t.Fatalf("content stored in plaintext: %s", content.payload)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/gateway/traces/t1/content", nil)
	got := httptest.NewRecorder()
	h.ServeHTTP(got, req)
	if got.Code != http.StatusOK || !strings.Contains(got.Body.String(), "hello") {
		t.Fatalf("content endpoint = %d %s", got.Code, got.Body.String())
	}
	// Body reads are audited with the trace id, never the content.
	audits := s.QueryAudit("", time.Time{}, time.Time{}, 10)
	if len(audits) != 1 || audits[0].Action != "trace_content_read" || audits[0].RequestID != "t1" {
		t.Fatalf("content read audit = %+v", audits)
	}
	for _, ev := range audits {
		if strings.Contains(ev.RequestID, "hello") {
			t.Fatal("audit leaked content")
		}
	}

	missing := httptest.NewRecorder()
	h.ServeHTTP(missing, httptest.NewRequest(http.MethodGet, "/api/v1/gateway/traces/missing/content", nil))
	if missing.Code != http.StatusNotFound {
		t.Fatalf("missing content = %d", missing.Code)
	}
}

func TestIngestDropsContentWithoutKEK(t *testing.T) {
	s := New(nil)
	s.SetControlToken([]byte("ctl"))
	s.SetTraces(&fakeTraceStore{})
	content := &fakeContentStore{}
	s.SetContentStore(content)
	h := s.Handler(edSigner{})

	rec := ingestRequest(t, h, "/api/v1/gateway/ingest/traces", "ctl",
		`{"items":[{"id":"t1","started_at":"2026-11-04T00:00:00Z","content":{"request":"aGVsbG8="}}]}`)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("metadata ingest must still succeed, got %d body=%s", rec.Code, rec.Body.String())
	}
	if content.stored != "" || len(content.payload) != 0 {
		t.Fatalf("plaintext content must not be stored: %q %s", content.stored, content.payload)
	}

	got := httptest.NewRecorder()
	h.ServeHTTP(got, httptest.NewRequest(http.MethodGet, "/api/v1/gateway/traces/t1/content", nil))
	if got.Code != http.StatusServiceUnavailable {
		t.Fatalf("content read without KEK = %d %s", got.Code, got.Body.String())
	}
}

func TestRequestLogIngestAndRead(t *testing.T) {
	s := New(nil)
	s.SetControlToken([]byte("ctl"))
	logs := &fakeRequestLogs{}
	s.SetRequestLogStore(logs)
	s.SetKEK([]byte("0123456789abcdef0123456789abcdef"))
	h := s.Handler(edSigner{})

	rec := ingestRequest(t, h, "/api/v1/gateway/ingest/request-log", "ctl",
		`{"request_id":"req-1","request":"POST /v1 HTTP/1.1\r\n\r\nbody","response":"HTTP/1.1 200\r\n\r\nok","truncated":false}`)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("ingest = %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(string(logs.sealed["req-1"]), "body") {
		t.Fatal("request log stored in plaintext")
	}

	got := httptest.NewRecorder()
	h.ServeHTTP(got, httptest.NewRequest(http.MethodGet, "/api/v1/gateway/request-logs/req-1", nil))
	if got.Code != http.StatusOK || !strings.Contains(got.Body.String(), "POST /v1") {
		t.Fatalf("read = %d %s", got.Code, got.Body.String())
	}
	audits := s.QueryAudit("", time.Time{}, time.Time{}, 10)
	if len(audits) != 1 || audits[0].Action != "request_log_read" {
		t.Fatalf("audit = %+v", audits)
	}

	missing := httptest.NewRecorder()
	h.ServeHTTP(missing, httptest.NewRequest(http.MethodGet, "/api/v1/gateway/request-logs/nope", nil))
	if missing.Code != http.StatusNotFound {
		t.Fatalf("missing = %d", missing.Code)
	}
}
