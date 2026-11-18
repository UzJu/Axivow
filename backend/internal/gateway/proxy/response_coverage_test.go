package proxy

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/gateway/config"
	"github.com/UzJu/Axivow/backend/internal/gateway/routing"
	"github.com/UzJu/Axivow/backend/internal/gateway/trace"
)

// newCoverageHandler builds a proxy whose upstream records nothing and whose
// provider target carries an optional BaseURL path, mirroring deployments where
// the outbound URL differs from the inbound path.
func newCoverageHandler(t *testing.T, upstream http.Handler, targetPath string) http.Handler {
	t.Helper()
	up := httptest.NewServer(upstream)
	t.Cleanup(up.Close)
	u, err := url.Parse(up.URL)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = targetPath
	rt, err := routing.New([]routing.Route{{Hosts: []string{"gw.local"}, Paths: []string{"/v1"}, Provider: "p"}})
	if err != nil {
		t.Fatal(err)
	}
	return Handler(rt, func(string) (*url.URL, bool) { return u, true }, NewTransport(config.Timeouts{}, config.Limits{}))
}

func serveWithRecorder(t *testing.T, h http.Handler, path string, rec *trace.Recorder) *httptest.ResponseRecorder {
	t.Helper()
	return serveRequestWithRecorder(t, h, http.MethodPost, path, rec)
}

func serveRequestWithRecorder(t *testing.T, h http.Handler, method, path string, rec *trace.Recorder) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, "http://gw.local"+path, strings.NewReader(`{"model":"m"}`))
	req = req.WithContext(trace.WithRecorder(req.Context(), rec))
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	return rr
}

func findResponseFinding(rec *trace.Recorder, ruleID string) (trace.Finding, bool) {
	for _, f := range rec.ResponseFindings() {
		if f.RuleID == ruleID {
			return f, true
		}
	}
	return trace.Finding{}, false
}

// A non-JSON, non-SSE response cannot be inspected by the JSON inspector. When
// response rules are active the proxy must forward it unchanged and record a
// coverage gap instead of claiming it was checked.
func TestResponseContentTypeGapMarkedWhenRulesActive(t *testing.T) {
	for _, ct := range []string{"text/plain; charset=utf-8", "application/x-ndjson"} {
		t.Run(ct, func(t *testing.T) {
			h := newCoverageHandler(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", ct)
				_, _ = w.Write([]byte("plain body"))
			}), "")
			rec := trace.NewRecorder(time.Now())
			rec.SetResponseRulesActive(true)
			rr := serveWithRecorder(t, h, "/v1/chat/completions", rec)

			if rr.Body.String() != "plain body" {
				t.Fatalf("body changed: %q", rr.Body.String())
			}
			if rr.Code != http.StatusOK {
				t.Fatalf("status changed: %d", rr.Code)
			}
			f, ok := findResponseFinding(rec, trace.ResponseContentTypeGapRuleID)
			if !ok {
				t.Fatalf("missing coverage gap: %+v", rec.ResponseFindings())
			}
			if f.Action != trace.CoverageGapAction || f.Detector != trace.CoverageGapCategory || f.FieldPath != trace.ResponseContentTypeGapFieldPath {
				t.Fatalf("finding = %+v", f)
			}
		})
	}
}

// With no active response rules a non-JSON body is a deliberate pass-through,
// not a coverage gap; emitting a marker would create noise on every response.
func TestResponseContentTypeGapNotMarkedWithoutActiveRules(t *testing.T) {
	h := newCoverageHandler(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte("plain body"))
	}), "")
	rec := trace.NewRecorder(time.Now())
	rr := serveWithRecorder(t, h, "/v1/chat/completions", rec)

	if rr.Body.String() != "plain body" {
		t.Fatalf("body changed: %q", rr.Body.String())
	}
	if f := rec.ResponseFindings(); len(f) != 0 {
		t.Fatalf("unexpected findings: %+v", f)
	}
}

// Compressed bodies are outside the inspection paths (the JSON/SSE inspectors
// skip any encoded response), so they must not be marked; the existing
// fail-closed check for response policy still applies when enabled.
func TestCompressedResponseNotMarked(t *testing.T) {
	h := newCoverageHandler(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		w.Header().Set("Content-Encoding", "gzip")
		_, _ = w.Write([]byte("raw-bytes"))
	}), "")
	rec := trace.NewRecorder(time.Now())
	rec.SetResponseRulesActive(true)
	rr := serveWithRecorder(t, h, "/v1/chat/completions", rec)

	if rr.Body.String() != "raw-bytes" {
		t.Fatalf("body changed: %q", rr.Body.String())
	}
	if f := rec.ResponseFindings(); len(f) != 0 {
		t.Fatalf("encoded response must not be marked: %+v", f)
	}
}

// OpenAI Responses streams carry no choices/delta envelope, so the inline SSE
// inspector leaves them untouched. The marker is protocol-level and must be
// recorded from the inbound path even when the provider BaseURL adds a path.
func TestResponsesStreamGapMarkedFromInboundPath(t *testing.T) {
	var upstreamPath string
	h := newCoverageHandler(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamPath = r.URL.Path
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"type\":\"response.output_text.delta\"}\n\n"))
	}), "/provider")

	rec := trace.NewRecorder(time.Now())
	rr := serveWithRecorder(t, h, "/v1/responses", rec)

	if upstreamPath != "/provider/v1/responses" {
		t.Fatalf("upstream path = %q", upstreamPath)
	}
	if !strings.Contains(rr.Body.String(), "response.output_text.delta") {
		t.Fatalf("stream body changed: %q", rr.Body.String())
	}
	f, ok := findResponseFinding(rec, trace.ResponsesStreamGapRuleID)
	if !ok {
		t.Fatalf("missing Responses coverage gap: %+v", rec.ResponseFindings())
	}
	if f.Action != trace.CoverageGapAction || f.FieldPath != trace.ResponsesStreamGapFieldPath {
		t.Fatalf("finding = %+v", f)
	}
}

// SSE on any other path is not a Responses stream and must not receive the
// Responses marker.
func TestResponsesStreamGapNotMarkedForChatSSE(t *testing.T) {
	h := newCoverageHandler(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"choices\":[]}\n\n"))
	}), "")
	rec := trace.NewRecorder(time.Now())
	rec.SetResponseRulesActive(true)
	rr := serveWithRecorder(t, h, "/v1/chat/completions", rec)

	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d", rr.Code)
	}
	if f := rec.ResponseFindings(); len(f) != 0 {
		t.Fatalf("chat SSE must not be marked: %+v", f)
	}
}

// HEAD and 204/304 responses carry no inspectable body; marking them would
// pollute coverage data without protecting any content.
func TestNoBodyResponsesNotMarked(t *testing.T) {
	t.Run("HEAD", func(t *testing.T) {
		h := newCoverageHandler(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/plain")
			_, _ = w.Write([]byte("ignored"))
		}), "")
		rec := trace.NewRecorder(time.Now())
		rec.SetResponseRulesActive(true)
		rr := serveRequestWithRecorder(t, h, http.MethodHead, "/v1/chat/completions", rec)

		if rr.Code != http.StatusOK {
			t.Fatalf("status = %d", rr.Code)
		}
		if f := rec.ResponseFindings(); len(f) != 0 {
			t.Fatalf("HEAD must not be marked: %+v", f)
		}
	})

	for _, status := range []int{http.StatusNoContent, http.StatusNotModified} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			h := newCoverageHandler(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/plain")
				w.WriteHeader(status)
			}), "")
			rec := trace.NewRecorder(time.Now())
			rec.SetResponseRulesActive(true)
			rr := serveRequestWithRecorder(t, h, http.MethodGet, "/v1/chat/completions", rec)

			if rr.Code != status {
				t.Fatalf("status = %d, want %d", rr.Code, status)
			}
			if f := rec.ResponseFindings(); len(f) != 0 {
				t.Fatalf("%d must not be marked: %+v", status, f)
			}
		})
	}
}

// An encoded Responses stream is not inspected and also not marked: the
// existing encoded-response rule governs it.
func TestResponsesStreamGapNotMarkedWhenEncoded(t *testing.T) {
	h := newCoverageHandler(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Content-Encoding", "gzip")
		_, _ = w.Write([]byte("raw-stream"))
	}), "")
	rec := trace.NewRecorder(time.Now())
	rr := serveWithRecorder(t, h, "/v1/responses", rec)

	if rr.Body.String() != "raw-stream" {
		t.Fatalf("body changed: %q", rr.Body.String())
	}
	if f := rec.ResponseFindings(); len(f) != 0 {
		t.Fatalf("encoded stream must not be marked: %+v", f)
	}
}
