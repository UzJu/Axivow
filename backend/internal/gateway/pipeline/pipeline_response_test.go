package pipeline

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/dlp"
	"github.com/UzJu/Axivow/backend/internal/gateway/events"
	"github.com/UzJu/Axivow/backend/internal/gateway/inspect"
	"github.com/UzJu/Axivow/backend/internal/gateway/protocol"
	"github.com/UzJu/Axivow/backend/internal/gateway/trace"
)

func compiledResponse(t *testing.T, responseAction string) *inspect.Compiled {
	t.Helper()
	c, err := inspect.Compile(
		[]dlp.Detector{{Category: "pii.phone_cn", Name: "phone", Pattern: `\b1[3-9]\d{9}\b`, Validator: "phone_digits", Enabled: true}},
		[]inspect.Rule{
			{ID: "req", Detector: "pii.phone_cn", Direction: "request", Action: "alert"},
			{ID: "resp", Detector: "pii.phone_cn", Direction: "response", Action: responseAction},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func responseInspector(t *testing.T, c *inspect.Compiled) (*Inspector, *events.Store, *traceCapture, *auditCapture, func()) {
	t.Helper()
	in := New(protocol.DefaultRegistry(), 1<<20, "block", nil, nil, nil)
	in.SetCompiled(c)
	sink, audits, stop := startAuditSink(t)
	in.sink = sink
	store := events.NewStore()
	in.SetEvents(store)
	tr := &traceCapture{}
	in.SetTraceSink(tr)
	return in, store, tr, audits, stop
}

func TestResponseStreamScanRecordsFindings(t *testing.T) {
	in, store, tr, audits, stopAudit := responseInspector(t, compiledResponse(t, "alert"))

	h := in.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec, ok := trace.RecorderFromContext(r.Context())
		if !ok {
			t.Fatal("recorder missing from context")
		}
		if !rec.ResponseScanEnabled() {
			t.Fatal("response scan must be enabled for alert-only response rules")
		}
		// The phone number spans deltas; only an end-of-response scan can find
		// both full numbers.
		for _, part := range []string{"call 138", "00138000", " and 13900139000"} {
			rec.ObserveOpenAIEvent([]byte(fmt.Sprintf(`{"choices":[{"delta":{"content":%q}}]}`, part)))
		}
		_, _ = w.Write([]byte("ok"))
	}))
	req := withTestIdentity(newRequest("http://gw/v1/chat/completions", cleanBody))
	req.Header.Set("X-Request-Id", "req-resp")
	h.ServeHTTP(httptest.NewRecorder(), req)
	stopAudit()

	ev := audits.single(t)
	if ev.Decision != "allow" || ev.Action != "allow" {
		t.Fatalf("request decision must stay allow: %q/%q", ev.Decision, ev.Action)
	}
	if len(ev.Findings) != 1 {
		t.Fatalf("findings = %+v", ev.Findings)
	}
	f := ev.Findings[0]
	if f.RuleID != "resp" || f.Detector != "pii.phone_cn" || f.Action != "alert" ||
		f.FieldPath != "$response" || f.Count != 2 {
		t.Fatalf("response finding = %+v", f)
	}

	tc := tr.single(t)
	var responseFindings []trace.Finding
	for _, f := range tc.Findings {
		if f.FieldPath == "$response" {
			responseFindings = append(responseFindings, f)
		}
	}
	if len(responseFindings) != 1 || responseFindings[0].RuleID != "resp" || responseFindings[0].Count != 2 {
		t.Fatalf("trace findings = %+v", tc.Findings)
	}

	evs := store.List("gateway", 10)
	if len(evs) != 1 {
		t.Fatalf("events = %+v", evs)
	}
	if evs[0].Direction != "response" || evs[0].Decision != "alert" || evs[0].TraceID == "" || evs[0].TraceID == "req-resp" {
		t.Fatalf("event = %+v", evs[0])
	}
	if len(evs[0].Categories) != 1 || evs[0].Categories[0] != "pii.phone_cn" {
		t.Fatalf("categories = %v", evs[0].Categories)
	}
}

func TestResponseStreamScanTruncationMarked(t *testing.T) {
	in, _, tr, audits, stopAudit := responseInspector(t, compiledResponse(t, "alert"))

	h := in.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec, _ := trace.RecorderFromContext(r.Context())
		big := strings.Repeat("a", trace.MaxResponseScanBytes+16)
		rec.ObserveOpenAIEvent([]byte(`{"choices":[{"delta":{"content":"` + big + `"}}]}`))
		if _, truncated := rec.ResponseText(); !truncated {
			t.Fatal("response text must be marked truncated")
		}
		_, _ = w.Write([]byte("ok"))
	}))
	h.ServeHTTP(httptest.NewRecorder(), withTestIdentity(newRequest("http://gw/v1/chat/completions", cleanBody)))
	stopAudit()

	ev := audits.single(t)
	marker := false
	for _, f := range ev.Findings {
		if f.RuleID == "gateway.response_scan_truncated" && f.Action == "truncated" && f.Count == 1 {
			marker = true
		}
	}
	if !marker {
		t.Fatalf("audit findings must record the truncation gap: %+v", ev.Findings)
	}
	tc := tr.single(t)
	marker = false
	for _, f := range tc.Findings {
		if f.RuleID == "gateway.response_scan_truncated" && f.Action == "truncated" {
			marker = true
		}
	}
	if !marker {
		t.Fatalf("trace findings must record the truncation gap: %+v", tc.Findings)
	}
}

func TestNoResponseRulesSkipsAccumulation(t *testing.T) {
	in, store, _, audits, stopAudit := responseInspector(t, compiledPhone(t, "alert"))

	h := in.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec, _ := trace.RecorderFromContext(r.Context())
		if rec.ResponseScanEnabled() {
			t.Fatal("response scan must stay off without response rules")
		}
		rec.ObserveOpenAIEvent([]byte(`{"choices":[{"delta":{"content":"call 13800138000"}}]}`))
		if text, truncated := rec.ResponseText(); text != "" || truncated {
			t.Fatalf("nothing must be accumulated: %q/%v", text, truncated)
		}
		_, _ = w.Write([]byte("ok"))
	}))
	h.ServeHTTP(httptest.NewRecorder(), withTestIdentity(newRequest("http://gw/v1/chat/completions", cleanBody)))
	stopAudit()

	ev := audits.single(t)
	if len(ev.Findings) != 0 {
		t.Fatalf("findings = %+v", ev.Findings)
	}
	if evs := store.List("gateway", 10); len(evs) != 0 {
		t.Fatalf("events = %+v", evs)
	}
}

func TestResponseJSONFindingsRecorded(t *testing.T) {
	for _, tc := range []struct {
		action   string
		modified bool
	}{
		{action: "alert", modified: false},
		{action: "redact", modified: true},
	} {
		t.Run(tc.action, func(t *testing.T) {
			c := compiledResponse(t, tc.action)
			in, store, tr, audits, stopAudit := responseInspector(t, c)
			body := []byte(`{"choices":[{"message":{"content":"call 13800138000"}}]}`)
			var written []byte

			h := in.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				rec, _ := trace.RecorderFromContext(r.Context())
				// Emulate the proxy's non-streaming path: RedactJSON scans the
				// JSON body and its findings are attached to the recorder.
				out, blocked, findings, err := c.RedactJSON(body)
				if err != nil || blocked {
					t.Fatalf("err=%v blocked=%v", err, blocked)
				}
				if len(findings) != 1 || findings[0].FieldPath != "$.choices[0].message.content" {
					t.Fatalf("findings = %+v", findings)
				}
				outFindings := make([]trace.Finding, 0, len(findings))
				for _, f := range findings {
					outFindings = append(outFindings, trace.Finding{
						RuleID: f.RuleID, Detector: f.Detector, Action: f.EffectiveAction,
						FieldPath: f.FieldPath, Count: 1,
					})
				}
				rec.AddResponseFindings(outFindings)
				written = out
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write(out)
			}))
			h.ServeHTTP(httptest.NewRecorder(), withTestIdentity(newRequest("http://gw/v1/chat/completions", cleanBody)))
			stopAudit()

			if hasPhone := strings.Contains(string(written), "13800138000"); hasPhone == tc.modified {
				t.Fatalf("written body = %s", written)
			}

			ev := audits.single(t)
			if ev.Decision != "allow" {
				t.Fatalf("request decision = %q", ev.Decision)
			}
			if len(ev.Findings) != 1 || ev.Findings[0].RuleID != "resp" ||
				ev.Findings[0].Action != tc.action || ev.Findings[0].FieldPath != "$.choices[0].message.content" {
				t.Fatalf("audit findings = %+v", ev.Findings)
			}
			tr0 := tr.single(t)
			if len(tr0.Findings) != 1 || tr0.Findings[0].RuleID != "resp" {
				t.Fatalf("trace findings = %+v", tr0.Findings)
			}
			evs := store.List("gateway", 10)
			if len(evs) != 1 || evs[0].Direction != "response" || evs[0].Decision != tc.action {
				t.Fatalf("events = %+v", evs)
			}
		})
	}
}
