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
func (f *fakeTraceStore) Query(context.Context, trace.Query) ([]trace.Trace, error) {
	return nil, nil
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
