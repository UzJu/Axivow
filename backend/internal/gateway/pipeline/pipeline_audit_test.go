package pipeline

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/dlp"
	"github.com/UzJu/Axivow/backend/internal/gateway/audit"
	"github.com/UzJu/Axivow/backend/internal/gateway/auth"
	"github.com/UzJu/Axivow/backend/internal/gateway/events"
	"github.com/UzJu/Axivow/backend/internal/gateway/inspect"
	"github.com/UzJu/Axivow/backend/internal/gateway/metrics"
	"github.com/UzJu/Axivow/backend/internal/gateway/routing"
	"github.com/UzJu/Axivow/backend/internal/gateway/trace"
)

const (
	phoneBody = `{"model":"gpt-4o","metadata":{"user_id":"sess-1"},"messages":[{"role":"user","content":"call 13800138000"}]}`
	cleanBody = `{"model":"gpt-4o","metadata":{"user_id":"sess-1"},"messages":[{"role":"user","content":"hello there"}]}`
)

func compiledPhone(t *testing.T, action string) *inspect.Compiled {
	t.Helper()
	c, err := inspect.Compile(
		[]dlp.Detector{{Category: "pii.phone_cn", Name: "phone", Pattern: `\b1[3-9]\d{9}\b`, Validator: "phone_digits", Enabled: true}},
		[]inspect.Rule{{ID: "r1", Detector: "pii.phone_cn", Direction: "request", Action: action}},
	)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func newRequest(target, body string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	return req
}

func withTestIdentity(r *http.Request) *http.Request {
	return r.WithContext(auth.WithIdentity(r.Context(), auth.Identity{
		TenantID: "tenant-1",
		AppID:    "app-1",
		KeyID:    "key-1",
	}))
}

// auditCapture collects audit events flushed by a real audit.Sink.
type auditCapture struct {
	mu     sync.Mutex
	events []audit.Event
}

func (c *auditCapture) flush(_ context.Context, batch []audit.Event) error {
	c.mu.Lock()
	c.events = append(c.events, batch...)
	c.mu.Unlock()
	return nil
}

func (c *auditCapture) single(t *testing.T) audit.Event {
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.events) != 1 {
		t.Fatalf("audit events = %d, want 1: %+v", len(c.events), c.events)
	}
	return c.events[0]
}

// startAuditSink runs a real sink; stop() drains and flushes deterministically.
func startAuditSink(t *testing.T) (*audit.Sink, *auditCapture, func()) {
	t.Helper()
	c := &auditCapture{}
	sink := audit.NewSink(64, 1, 2*time.Millisecond, c.flush)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		sink.Run(ctx)
		close(done)
	}()
	var once sync.Once
	stop := func() {
		once.Do(func() {
			cancel()
			select {
			case <-done:
			case <-time.After(2 * time.Second):
				t.Error("audit sink did not stop")
			}
		})
	}
	t.Cleanup(stop)
	return sink, c, stop
}

type traceCapture struct {
	mu  sync.Mutex
	got []trace.Trace
}

func (c *traceCapture) Write(tr trace.Trace) {
	c.mu.Lock()
	c.got = append(c.got, tr)
	c.mu.Unlock()
}

func (c *traceCapture) single(t *testing.T) trace.Trace {
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.got) != 1 {
		t.Fatalf("traces = %d, want 1: %+v", len(c.got), c.got)
	}
	return c.got[0]
}

func metricsText(t *testing.T, reg *metrics.Registry) string {
	t.Helper()
	rec := httptest.NewRecorder()
	reg.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	return rec.Body.String()
}

func TestBlockDecisionAuditTraceEventsMetrics(t *testing.T) {
	in := testInspector(t, "block")
	if in.Compiled() == nil {
		t.Fatal("Compiled() = nil after SetCompiled")
	}
	sink, audits, stopAudit := startAuditSink(t)
	in.sink = sink
	store := events.NewStore()
	in.SetEvents(store)
	tr := &traceCapture{}
	in.SetTraceSink(tr)
	reg := metrics.New()
	in.metrics = reg

	called := false
	h := in.Middleware(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true }))
	req := newRequest("http://gw/v1/chat/completions", phoneBody)
	req.Header.Set("X-Request-Id", "req-42")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, withTestIdentity(req))
	stopAudit()

	if called {
		t.Fatal("next handler must not run for a blocked request")
	}
	if rec.Code != http.StatusForbidden {
		t.Fatalf("code = %d, body = %s", rec.Code, rec.Body.String())
	}
	wantBody := `"blocked_by_policy"`
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Fatalf("content-type = %q", ct)
	}
	if !strings.Contains(rec.Body.String(), wantBody) {
		t.Fatalf("body = %s", rec.Body.String())
	}

	ev := audits.single(t)
	if ev.Decision != "block" || ev.Action != "block" {
		t.Fatalf("decision/action = %q/%q", ev.Decision, ev.Action)
	}
	if ev.AppID != "app-1" || ev.KeyID != "key-1" {
		t.Fatalf("app/key = %q/%q", ev.AppID, ev.KeyID)
	}
	if ev.Protocol != "openai" || ev.Model != "gpt-4o" {
		t.Fatalf("protocol/model = %q/%q", ev.Protocol, ev.Model)
	}
	if ev.HTTPStatus != http.StatusForbidden {
		t.Fatalf("http_status = %d", ev.HTTPStatus)
	}
	// The client X-Request-Id must never become the audit/trace primary key.
	if ev.EventID == "" || ev.EventID != ev.RequestID || ev.EventID == "req-42" {
		t.Fatalf("event/request id = %q/%q", ev.EventID, ev.RequestID)
	}
	if ev.OccurredAt.IsZero() || ev.LatencyMS < 0 {
		t.Fatalf("occurred/latency = %v/%d", ev.OccurredAt, ev.LatencyMS)
	}
	if len(ev.Findings) != 1 {
		t.Fatalf("findings = %+v", ev.Findings)
	}
	f := ev.Findings[0]
	if f.RuleID != "r1" || f.Detector != "pii.phone_cn" || f.FieldPath != "$.messages[0].content" ||
		f.Action != "block" || f.Count != 1 {
		t.Fatalf("finding = %+v", f)
	}

	tr0 := tr.single(t)
	if tr0.Status != "blocked" {
		t.Fatalf("trace status = %q", tr0.Status)
	}
	if tr0.ID != ev.EventID || tr0.AppID != "app-1" || tr0.Model != "gpt-4o" || tr0.SessionID != "sess-1" {
		t.Fatalf("trace = %+v (audit id %q)", tr0, ev.EventID)
	}
	if len(tr0.Spans) != 1 || tr0.Spans[0].Name != "inspect" || tr0.Spans[0].Status != "ok" {
		t.Fatalf("spans = %+v", tr0.Spans)
	}

	evs := store.List("gateway", 10)
	if len(evs) != 1 {
		t.Fatalf("events = %+v", evs)
	}
	if evs[0].TraceID != ev.EventID || evs[0].Model != "gpt-4o" ||
		evs[0].Decision != "block" || evs[0].Direction != "request" {
		t.Fatalf("event = %+v (audit id %q)", evs[0], ev.EventID)
	}
	if len(evs[0].Categories) != 1 || evs[0].Categories[0] != "pii.phone_cn" {
		t.Fatalf("categories = %v", evs[0].Categories)
	}

	text := metricsText(t, reg)
	for _, want := range []string{
		`gateway_requests_total{route="openai",status="403"} 1`,
		`gateway_detections_total{rule="r1",action="block"} 1`,
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q in metrics:\n%s", want, text)
		}
	}
}

func TestRedactDecisionAuditTrace(t *testing.T) {
	in := testInspector(t, "redact")
	sink, audits, stopAudit := startAuditSink(t)
	in.sink = sink
	tr := &traceCapture{}
	in.SetTraceSink(tr)

	var got string
	h := in.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = string(b)
		rec, ok := trace.RecorderFromContext(r.Context())
		if !ok {
			t.Error("recorder missing from context")
		}
		rec.SetUsage(12, 8)
		// Delay before the first output token so TTFT is observable.
		time.Sleep(2 * time.Millisecond)
		rec.ObserveOpenAIEvent([]byte(`{"choices":[{"delta":{"content":"x"}}]}`))
		w.WriteHeader(http.StatusCreated)
	}))
	req := newRequest("http://gw/v1/chat/completions", phoneBody)
	req.Header.Set("X-Axivow-App", "app-header")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, withTestIdentity(req))
	stopAudit()

	if strings.Contains(got, "13800138000") || !strings.Contains(got, "[[PII_PHONE_CN]]") {
		t.Fatalf("redacted body = %s", got)
	}
	if rec.Code != http.StatusCreated {
		t.Fatalf("code = %d", rec.Code)
	}

	ev := audits.single(t)
	if ev.Decision != "redact" || ev.Action != "redact" {
		t.Fatalf("decision/action = %q/%q", ev.Decision, ev.Action)
	}
	// The key identity owns the request; the client header cannot override it.
	if ev.AppID != "app-1" || ev.KeyID != "key-1" {
		t.Fatalf("app/key = %q/%q", ev.AppID, ev.KeyID)
	}
	if ev.HTTPStatus != http.StatusCreated {
		t.Fatalf("http_status = %d", ev.HTTPStatus)
	}
	if !ev.Stream || ev.TTFTMS < 1 {
		t.Fatalf("stream/ttft = %v/%d", ev.Stream, ev.TTFTMS)
	}
	if len(ev.Findings) != 1 || ev.Findings[0].Action != "redact" {
		t.Fatalf("findings = %+v", ev.Findings)
	}

	tc := tr.single(t)
	if tc.Status != "201" || tc.AppID != "app-1" {
		t.Fatalf("trace = %+v", tc)
	}
	if tc.InputTokens != 12 || tc.OutputTokens != 8 {
		t.Fatalf("tokens = %d/%d", tc.InputTokens, tc.OutputTokens)
	}
	if tc.TTFTMS < 1 {
		t.Fatalf("trace ttft = %d", tc.TTFTMS)
	}
}

func TestObserveModeForwardsAsWouldBlock(t *testing.T) {
	in := testInspector(t, "block")
	in.mode = "observe"
	sink, audits, stopAudit := startAuditSink(t)
	in.sink = sink
	store := events.NewStore()
	in.SetEvents(store)
	tr := &traceCapture{}
	in.SetTraceSink(tr)

	var got string
	h := in.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = string(b)
		w.WriteHeader(http.StatusOK)
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, newRequest("http://gw/v1/chat/completions", phoneBody))
	stopAudit()

	if got != phoneBody {
		t.Fatalf("observe mode changed the request body: %s", got)
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("code = %d", rec.Code)
	}
	ev := audits.single(t)
	if ev.Decision != "allow" || ev.Action != "allow" {
		t.Fatalf("decision/action = %q/%q", ev.Decision, ev.Action)
	}
	if len(ev.Findings) != 1 || ev.Findings[0].Action != "would_block" {
		t.Fatalf("findings = %+v", ev.Findings)
	}
	if tc := tr.single(t); tc.Status != "200" {
		t.Fatalf("trace status = %q", tc.Status)
	}
	evs := store.List("gateway", 10)
	if len(evs) != 1 || evs[0].Decision != "allow" {
		t.Fatalf("events = %+v", evs)
	}
}

func TestAllowDecisionWithoutFindings(t *testing.T) {
	in := testInspector(t, "block")
	sink, audits, stopAudit := startAuditSink(t)
	in.sink = sink
	store := events.NewStore()
	in.SetEvents(store)
	tr := &traceCapture{}
	in.SetTraceSink(tr)

	var got string
	h := in.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = string(b)
		// No explicit WriteHeader: the status writer must default to 200.
		_, _ = w.Write([]byte("ok"))
	}))
	req := newRequest("http://gw/v1/chat/completions", cleanBody)
	req.Header.Set("X-Request-Id", "req-7")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, withTestIdentity(req))
	stopAudit()

	if got != cleanBody {
		t.Fatalf("forwarded body = %q", got)
	}
	ev := audits.single(t)
	if ev.Decision != "allow" || ev.Action != "allow" {
		t.Fatalf("decision/action = %q/%q", ev.Decision, ev.Action)
	}
	if len(ev.Findings) != 0 {
		t.Fatalf("findings = %+v", ev.Findings)
	}
	if ev.Protocol != "openai" || ev.Model != "gpt-4o" || ev.HTTPStatus != http.StatusOK {
		t.Fatalf("protocol/model/status = %q/%q/%d", ev.Protocol, ev.Model, ev.HTTPStatus)
	}
	if ev.AppID != "app-1" || ev.KeyID != "key-1" || ev.EventID == "" || ev.EventID == "req-7" {
		t.Fatalf("app/key/event = %q/%q/%q", ev.AppID, ev.KeyID, ev.EventID)
	}
	if tc := tr.single(t); tc.Status != "200" || tc.SessionID != "sess-1" || tc.Model != "gpt-4o" {
		t.Fatalf("trace = %+v", tc)
	}
	if evs := store.List("gateway", 10); len(evs) != 0 {
		t.Fatalf("events without findings = %+v", evs)
	}
}

func TestAllowActionRuleForwards(t *testing.T) {
	in := testInspector(t, "allow")
	sink, audits, stopAudit := startAuditSink(t)
	in.sink = sink

	var got string
	h := in.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = string(b)
		w.WriteHeader(http.StatusOK)
	}))
	h.ServeHTTP(httptest.NewRecorder(), newRequest("http://gw/v1/chat/completions", phoneBody))
	stopAudit()

	if got != phoneBody {
		t.Fatalf("allow rule changed body: %s", got)
	}
	ev := audits.single(t)
	if ev.Decision != "allow" || len(ev.Findings) != 1 || ev.Findings[0].Action != "allow" {
		t.Fatalf("decision/findings = %q/%+v", ev.Decision, ev.Findings)
	}
}

// TestAuditDropIncrementsMetric exercises the sink-full branch without a
// running flusher: the first event fills the single slot, the second drops.
func TestAuditDropIncrementsMetric(t *testing.T) {
	sink := audit.NewSink(1, 1, time.Hour, nil)
	reg := metrics.New()
	in := New(nil, 1<<20, "block", sink, reg, nil)

	h := in.Middleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	for i := 0; i < 2; i++ {
		h.ServeHTTP(httptest.NewRecorder(), newRequest("http://gw/v1/chat/completions", cleanBody))
	}

	text := metricsText(t, reg)
	if !strings.Contains(text, "gateway_audit_dropped_total 1") {
		t.Fatalf("missing dropped counter:\n%s", text)
	}
}

func TestAuditCarriesRouteIdentity(t *testing.T) {
	in := testInspector(t, "redact")
	sink, audits, stopAudit := startAuditSink(t)
	in.sink = sink
	next := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})
	h := in.Middleware(next)

	route := routing.Route{
		Hosts:    []string{"gw.local"},
		Paths:    []string{"/v1/messages"},
		Protocol: "anthropic",
		Provider: "deepseek",
	}
	req := newRequest("http://gw/v1/messages", cleanBody)
	req = req.WithContext(routing.WithRoute(req.Context(), route))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	stopAudit()

	ev := audits.single(t)
	if ev.RouteID != route.EffectiveID() {
		t.Fatalf("route id = %q, want %q", ev.RouteID, route.EffectiveID())
	}
	if ev.Provider != "deepseek" || ev.Protocol != "anthropic" {
		t.Fatalf("provider/protocol = %q/%q", ev.Provider, ev.Protocol)
	}
}
