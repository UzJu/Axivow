package pipeline

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/gateway/audit"
	"github.com/UzJu/Axivow/backend/internal/gateway/capture"
	"github.com/UzJu/Axivow/backend/internal/gateway/events"
	"github.com/UzJu/Axivow/backend/internal/gateway/trace"
)

// TestServerRequestIDIgnoresRepeatedClientID verifies that a client reusing the
// same X-Request-Id still produces distinct audit/trace/event ids and that every
// record lands instead of being collapsed by an ON CONFLICT key.
func TestServerRequestIDIgnoresRepeatedClientID(t *testing.T) {
	in := testInspector(t, "block")
	sink, audits, stopAudit := startAuditSink(t)
	in.sink = sink
	store := events.NewStore()
	in.SetEvents(store)
	tr := &traceCapture{}
	in.SetTraceSink(tr)

	h := in.Middleware(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Fatal("blocked request must not be forwarded")
	}))
	for i := 0; i < 2; i++ {
		req := newRequest("http://gw/v1/chat/completions", phoneBody)
		req.Header.Set("X-Request-Id", "client-reused")
		h.ServeHTTP(httptest.NewRecorder(), withTestIdentity(req))
	}
	stopAudit()

	audits.mu.Lock()
	got := append([]audit.Event(nil), audits.events...)
	audits.mu.Unlock()
	if len(got) != 2 {
		t.Fatalf("audit events = %d, want 2: %+v", len(got), got)
	}
	if got[0].EventID == got[1].EventID {
		t.Fatalf("audit ids collided on the client id: %q", got[0].EventID)
	}
	for _, ev := range got {
		if ev.EventID == "" || ev.EventID == "client-reused" || ev.EventID != ev.RequestID {
			t.Fatalf("audit id = %q/%q, must be server-generated", ev.EventID, ev.RequestID)
		}
	}

	tr.mu.Lock()
	traces := append([]trace.Trace(nil), tr.got...)
	tr.mu.Unlock()
	if len(traces) != 2 {
		t.Fatalf("traces = %d, want 2", len(traces))
	}
	if traces[0].ID == traces[1].ID {
		t.Fatalf("trace ids collided on the client id: %q", traces[0].ID)
	}
	for i, ev := range got {
		if traces[i].ID != ev.EventID {
			t.Fatalf("trace id %q != audit id %q", traces[i].ID, ev.EventID)
		}
	}

	evs := store.List("gateway", 10)
	if len(evs) != 2 {
		t.Fatalf("events = %d, want 2: %+v", len(evs), evs)
	}
	seen := map[string]bool{}
	for _, e := range evs {
		if e.TraceID == "client-reused" {
			t.Fatalf("event trace id reused the client id: %+v", e)
		}
		seen[e.TraceID] = true
	}
	if len(seen) != 2 {
		t.Fatalf("event trace ids = %v, want 2 distinct", seen)
	}
}

// TestClientAppHeaderCannotOverrideKeyAppID verifies key attribution wins over
// the client-supplied X-Axivow-App header in both audit and trace.
func TestClientAppHeaderCannotOverrideKeyAppID(t *testing.T) {
	in := New(nil, 1<<20, "block", nil, nil, slog.Default())
	sink, audits, stopAudit := startAuditSink(t)
	in.sink = sink
	tr := &traceCapture{}
	in.SetTraceSink(tr)

	h := in.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusOK)
	}))
	req := newRequest("http://gw/v1/chat/completions", cleanBody)
	req.Header.Set("X-Axivow-App", "app-client")
	h.ServeHTTP(httptest.NewRecorder(), withTestIdentity(req))
	stopAudit()

	ev := audits.single(t)
	if ev.AppID != "app-1" || ev.KeyID != "key-1" {
		t.Fatalf("audit app/key = %q/%q, want key identity", ev.AppID, ev.KeyID)
	}
	if tc := tr.single(t); tc.AppID != "app-1" {
		t.Fatalf("trace app = %q, want key identity", tc.AppID)
	}
}

// TestPassthroughAppHeaderUsedWithoutIdentity verifies the header still applies
// to pass-through requests that carry no verified key identity.
func TestPassthroughAppHeaderUsedWithoutIdentity(t *testing.T) {
	in := New(nil, 1<<20, "block", nil, nil, slog.Default())
	sink, audits, stopAudit := startAuditSink(t)
	in.sink = sink
	tr := &traceCapture{}
	in.SetTraceSink(tr)

	h := in.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusOK)
	}))
	req := newRequest("http://gw/v1/chat/completions", cleanBody)
	req.Header.Set("X-Axivow-App", "app-passthrough")
	h.ServeHTTP(httptest.NewRecorder(), req)
	stopAudit()

	ev := audits.single(t)
	if ev.AppID != "app-passthrough" || ev.KeyID != "" {
		t.Fatalf("audit app/key = %q/%q, want header app", ev.AppID, ev.KeyID)
	}
	if tc := tr.single(t); tc.AppID != "app-passthrough" {
		t.Fatalf("trace app = %q, want header app", tc.AppID)
	}
}

// TestPipelineAndCaptureShareServerRequestID composes the real capture and
// pipeline middleware and verifies the request-log row and the audit event use
// the same server-generated id, with the client id preserved only as metadata.
func TestPipelineAndCaptureShareServerRequestID(t *testing.T) {
	sink := &payloadSink{}
	var fallback []audit.Event
	in := New(nil, 1<<20, "block", nil, nil, slog.Default())
	auditSink, audits, stopAudit := startAuditSink(t)
	in.sink = auditSink

	h := capture.Middleware(sink, 1024, func(ev audit.Event) bool {
		fallback = append(fallback, ev)
		return true
	}, nil)(in.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusOK)
	})))
	req := newRequest("http://gw/v1/chat/completions", cleanBody)
	req.Header.Set("X-Request-Id", "client-original")
	h.ServeHTTP(httptest.NewRecorder(), req)
	stopAudit()

	if len(fallback) != 0 {
		t.Fatalf("pipeline audited; fallback must not duplicate: %+v", fallback)
	}
	sink.mu.Lock()
	payloads := append([]capture.Payload(nil), sink.got...)
	sink.mu.Unlock()
	if len(payloads) != 1 {
		t.Fatalf("payloads = %d, want 1", len(payloads))
	}
	ev := audits.single(t)
	if payloads[0].RequestID != ev.EventID || ev.EventID == "" || ev.EventID == "client-original" {
		t.Fatalf("request-log id %q != audit id %q", payloads[0].RequestID, ev.EventID)
	}
	if !strings.Contains(payloads[0].Request, "X-Request-Id: client-original") {
		t.Fatalf("client X-Request-Id not preserved as metadata: %q", payloads[0].Request)
	}
}

type payloadSink struct {
	mu  sync.Mutex
	got []capture.Payload
}

func (p *payloadSink) Write(_ context.Context, item capture.Payload) error {
	p.mu.Lock()
	p.got = append(p.got, item)
	p.mu.Unlock()
	return nil
}

// TestCaptureSamplingUsesServerRequestID verifies the body-capture sampling
// hash is computed from the server request id, not the client X-Request-Id.
// The two ids are chosen so the client id alone would give the opposite answer.
func TestCaptureSamplingUsesServerRequestID(t *testing.T) {
	in := New(nil, 1<<20, "block", nil, nil, slog.Default())
	in.SetCaptureSample("20%")
	tr := &traceCapture{}
	in.SetTraceSink(tr)

	h := in.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusOK)
	}))
	pickID := func(want bool) string {
		for i := 0; i < 10000; i++ {
			id := fmt.Sprintf("server-id-%d", i)
			if trace.ShouldCapture(id, "20%", false) == want {
				return id
			}
		}
		t.Fatalf("no id with ShouldCapture=%v found", want)
		return ""
	}
	keep, skip := pickID(true), pickID(false)
	body := `{"model":"gpt","messages":[{"role":"user","content":"hello"}]}`
	run := func(serverID, clientID string) {
		req := newRequest("http://gw/v1/chat/completions", body)
		req.Header.Set("X-Request-Id", clientID)
		// Simulate the capture middleware assigning the server id.
		req = req.WithContext(capture.WithState(req.Context(), capture.NewState(serverID)))
		h.ServeHTTP(httptest.NewRecorder(), req)
	}
	run(keep, skip) // server id samples in, client id would sample out
	run(skip, keep) // server id samples out, client id would sample in

	tr.mu.Lock()
	got := append([]trace.Trace(nil), tr.got...)
	tr.mu.Unlock()
	if len(got) != 2 {
		t.Fatalf("traces = %d, want 2", len(got))
	}
	if got[0].ID != keep || got[0].Content == nil {
		t.Fatalf("trace[0] id/content = %q/%v, want capture on server id", got[0].ID, got[0].Content)
	}
	if got[1].ID != skip || got[1].Content != nil {
		t.Fatalf("trace[1] id/content = %q/%v, want no capture on server id", got[1].ID, got[1].Content)
	}
}
