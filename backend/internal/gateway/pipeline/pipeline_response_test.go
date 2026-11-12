package pipeline

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/dlp"
	"github.com/UzJu/Axivow/backend/internal/gateway/audit"
	"github.com/UzJu/Axivow/backend/internal/gateway/events"
	"github.com/UzJu/Axivow/backend/internal/gateway/inspect"
	"github.com/UzJu/Axivow/backend/internal/gateway/protocol"
	"github.com/UzJu/Axivow/backend/internal/gateway/proxy"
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

// compiledRedactAndAlert compiles one redact and one alert response rule with
// distinct detectors so tests can tell which rule produced a finding.
func compiledRedactAndAlert(t *testing.T) *inspect.Compiled {
	t.Helper()
	c, err := inspect.Compile(
		[]dlp.Detector{
			{Category: "pii.phone_cn", Name: "phone", Pattern: `\b1[3-9]\d{9}\b`, Validator: "phone_digits", Enabled: true},
			{Category: "test.secret", Name: "secret", Pattern: `secret-[a-z]{4}`, Enabled: true},
		},
		[]inspect.Rule{
			{ID: "resp-redact", Detector: "pii.phone_cn", Direction: "response", Action: "redact"},
			{ID: "resp-alert", Detector: "test.secret", Direction: "response", Action: "alert"},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func openAIContentEvent(part string) string {
	return fmt.Sprintf(`data: {"id":"c1","model":"gpt","choices":[{"index":0,"delta":{"content":%q},"finish_reason":null}]}`+"\n\n", part)
}

func openAIContentText(t *testing.T, stream string) string {
	t.Helper()
	var b strings.Builder
	for _, line := range strings.Split(stream, "\n") {
		data, ok := strings.CutPrefix(line, "data: ")
		if !ok || data == "[DONE]" {
			continue
		}
		var ev struct {
			Choices []struct {
				Delta struct {
					Content string `json:"content"`
				} `json:"delta"`
			} `json:"choices"`
		}
		if err := json.Unmarshal([]byte(data), &ev); err != nil {
			t.Fatalf("invalid SSE JSON %q: %v", line, err)
		}
		for _, ch := range ev.Choices {
			b.WriteString(ch.Delta.Content)
		}
	}
	return b.String()
}

// TestResponseStreamScanWithRedactAndAlertRules covers a stream that has both
// redact and alert response rules: the rewriter still redacts the payload per
// event, and the deferred end-of-response scan is the only findings source, so
// the alert hit is no longer dropped.
func TestResponseStreamScanWithRedactAndAlertRules(t *testing.T) {
	c := compiledRedactAndAlert(t)
	in, store, tr, audits, stopAudit := responseInspector(t, c)

	stream := strings.Join([]string{
		openAIContentEvent("call 138"),
		openAIContentEvent("00138000 secret-"),
		openAIContentEvent("abcd"),
		"data: [DONE]\n\n",
	}, "")
	var written string
	h := in.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec, ok := trace.RecorderFromContext(r.Context())
		if !ok {
			t.Fatal("recorder missing from context")
		}
		if !rec.ResponseScanEnabled() {
			t.Fatal("response scan must be enabled when redact rules exist")
		}
		out, err := io.ReadAll(proxy.OpenAISSERewriter(strings.NewReader(stream), c, 1<<20, rec.ObserveOpenAIEvent))
		if err != nil {
			t.Fatal(err)
		}
		written = string(out)
		_, _ = w.Write(out)
	}))
	h.ServeHTTP(httptest.NewRecorder(), withTestIdentity(newRequest("http://gw/v1/chat/completions", cleanBody)))
	stopAudit()

	// The redact rule still rewrites the stream; the alert rule must not.
	if text := openAIContentText(t, written); text != "call [[PII_PHONE_CN]] secret-abcd" {
		t.Fatalf("streamed text = %q", text)
	}

	ev := audits.single(t)
	if ev.Decision != "allow" || ev.Action != "allow" {
		t.Fatalf("request decision must stay allow: %q/%q", ev.Decision, ev.Action)
	}
	if len(ev.Findings) != 2 {
		t.Fatalf("audit findings = %+v", ev.Findings)
	}
	got := map[string]string{}
	for _, f := range ev.Findings {
		got[f.RuleID] = f.Action
		if f.FieldPath != "$response" || f.Count != 1 {
			t.Fatalf("finding = %+v", f)
		}
	}
	if got["resp-redact"] != "redact" || got["resp-alert"] != "alert" {
		t.Fatalf("audit findings = %+v", ev.Findings)
	}

	tc := tr.single(t)
	traceRules := map[string]bool{}
	for _, f := range tc.Findings {
		if f.FieldPath == "$response" {
			traceRules[f.RuleID] = true
		}
	}
	if len(traceRules) != 2 || !traceRules["resp-redact"] || !traceRules["resp-alert"] {
		t.Fatalf("trace findings = %+v", tc.Findings)
	}

	evs := store.List("gateway", 10)
	if len(evs) != 1 || evs[0].Direction != "response" || evs[0].Decision != "redact" {
		t.Fatalf("events = %+v", evs)
	}
	cats := map[string]bool{}
	for _, cat := range evs[0].Categories {
		cats[cat] = true
	}
	if !cats["pii.phone_cn"] || !cats["test.secret"] {
		t.Fatalf("categories = %v", evs[0].Categories)
	}
}

// TestResponseInputJSONDeltaBackfilledWithRedactRules covers Anthropic tool
// arguments under a redact rule: input_json_delta fragments are forwarded
// untouched and keep the coverage-gap marker, while the deferred scan still
// surfaces the alert hit in the accumulated fragments.
func TestResponseInputJSONDeltaBackfilledWithRedactRules(t *testing.T) {
	c := compiledRedactAndAlert(t)
	in, store, tr, audits, stopAudit := responseInspector(t, c)

	stream := strings.Join([]string{
		"event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_1\",\"model\":\"claude\",\"usage\":{\"input_tokens\":5}}}\n\n",
		"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"call 13800138000\"}}\n\n",
		"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":1,\"delta\":{\"type\":\"input_json_delta\",\"partial_json\":\"{\\\"secret\\\":\\\"secret-abcd\\\"}\"}}\n\n",
		"event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":1}\n\n",
		"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n",
	}, "")
	var written string
	h := in.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec, _ := trace.RecorderFromContext(r.Context())
		if !rec.ResponseScanEnabled() {
			t.Fatal("response scan must be enabled when redact rules exist")
		}
		out, err := io.ReadAll(proxy.AnthropicSSERewriter(strings.NewReader(stream), c, 1<<20, rec.ObserveAnthropicEvent))
		if err != nil {
			t.Fatal(err)
		}
		written = string(out)
		_, _ = w.Write(out)
	}))
	h.ServeHTTP(httptest.NewRecorder(), withTestIdentity(newRequest("http://gw/v1/messages", cleanBody)))
	stopAudit()

	if strings.Contains(written, "13800138000") || !strings.Contains(written, "[[PII_PHONE_CN]]") {
		t.Fatalf("text_delta must still be redacted: %s", written)
	}
	// Tool arguments are not rewritten; the gap marker must stay so the trace
	// never claims they were modified.
	if !strings.Contains(written, "secret-abcd") || !strings.Contains(written, `"partial_json"`) {
		t.Fatalf("input_json_delta must be forwarded untouched: %s", written)
	}

	ev := audits.single(t)
	got := map[string]audit.FindingSummary{}
	for _, f := range ev.Findings {
		got[f.RuleID] = f
	}
	if len(ev.Findings) != 3 {
		t.Fatalf("audit findings = %+v", ev.Findings)
	}
	if f := got["resp-redact"]; f.Action != "redact" || f.Count != 1 || f.FieldPath != "$response" {
		t.Fatalf("redact finding = %+v", f)
	}
	if f := got["resp-alert"]; f.Action != "alert" || f.Count != 1 || f.FieldPath != "$response" {
		t.Fatalf("alert finding = %+v", f)
	}
	if f := got[trace.ToolArgumentsGapRuleID]; f.Action != trace.ToolArgumentsGapAction || f.FieldPath != trace.ToolArgumentsFieldPath {
		t.Fatalf("gap finding = %+v", f)
	}

	tc := tr.single(t)
	traceRules := map[string]bool{}
	for _, f := range tc.Findings {
		traceRules[f.RuleID] = true
	}
	if len(traceRules) != 3 || !traceRules["resp-redact"] || !traceRules["resp-alert"] || !traceRules[trace.ToolArgumentsGapRuleID] {
		t.Fatalf("trace findings = %+v", tc.Findings)
	}

	evs := store.List("gateway", 10)
	if len(evs) != 1 || evs[0].Direction != "response" || evs[0].Decision != "redact" {
		t.Fatalf("events = %+v", evs)
	}
	cats := map[string]bool{}
	for _, cat := range evs[0].Categories {
		cats[cat] = true
	}
	if !cats["test.secret"] || !cats[trace.ToolArgumentsGapCategory] {
		t.Fatalf("categories = %v", evs[0].Categories)
	}
}
