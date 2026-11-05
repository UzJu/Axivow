package proxy

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/dlp"
	"github.com/UzJu/Axivow/backend/internal/gateway/config"
	"github.com/UzJu/Axivow/backend/internal/gateway/inspect"
	"github.com/UzJu/Axivow/backend/internal/gateway/pipeline"
	"github.com/UzJu/Axivow/backend/internal/gateway/routing"
	"github.com/UzJu/Axivow/backend/internal/gateway/trace"
)

type traceSinkFunc func(trace.Trace)

func (f traceSinkFunc) Write(t trace.Trace) { f(t) }

func e2eCompiled(t *testing.T) *inspect.Compiled {
	t.Helper()
	c, err := inspect.Compile([]dlp.Detector{
		{Category: "pii.phone_cn", Name: "phone", Pattern: `\b1[3-9]\d{9}\b`, Validator: "phone_digits", Enabled: true},
	}, []inspect.Rule{
		{ID: "req", Detector: "pii.phone_cn", Direction: "request", Action: "redact"},
		{ID: "resp", Detector: "pii.phone_cn", Direction: "response", Action: "redact"},
	})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// e2eChain wires the request inspector in front of the proxy exactly as the
// gateway binary does, with the rewriter chosen by route protocol.
func e2eChain(t *testing.T, route routing.Route, upstream *httptest.Server) (http.Handler, *pipeline.Inspector) {
	t.Helper()
	u, _ := url.Parse(upstream.URL)
	rt, err := routing.New([]routing.Route{route})
	if err != nil {
		t.Fatal(err)
	}
	insp := pipeline.New(nil, 1<<20, "block", nil, nil, slog.Default())
	insp.SetCompiled(e2eCompiled(t))
	opts := Options{
		InspectJSON: func(_ context.Context, body []byte) ([]byte, bool, error) {
			out, blocked, _, err := insp.Compiled().RedactJSON(body)
			return out, blocked, err
		},
		SSEWrap: func(ctx context.Context, r routing.Route, body io.Reader) io.ReadCloser {
			rec, _ := trace.RecorderFromContext(ctx)
			if strings.EqualFold(r.Protocol, "anthropic") {
				if rec != nil {
					return AnthropicSSERewriter(body, insp.Compiled(), 1<<20, rec.ObserveAnthropicEvent)
				}
				return AnthropicSSERewriter(body, insp.Compiled(), 1<<20)
			}
			if rec != nil {
				return OpenAISSERewriter(body, insp.Compiled(), 1<<20, rec.ObserveOpenAIEvent)
			}
			return OpenAISSERewriter(body, insp.Compiled(), 1<<20)
		},
	}
	h := insp.Middleware(HandlerWithOptions(rt, func(string) (*url.URL, bool) { return u, true }, NewTransport(config.Timeouts{}, config.Limits{}), opts))
	return h, insp
}

func TestE2EOpenAISDKStreamIsRedacted(t *testing.T) {
	var upstreamBody string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		upstreamBody = string(b)
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(200)
		// Phone number split across three deltas, as a real completion would
		// be chunked by token boundaries.
		for _, part := range []string{"138", "0013", "8000"} {
			fmt.Fprintf(w, "data: {\"id\":\"c1\",\"object\":\"chat.completion.chunk\",\"model\":\"gpt\",\"choices\":[{\"index\":0,\"delta\":{\"content\":%q},\"finish_reason\":null}]}\n\n", part)
		}
		fmt.Fprint(w, "data: {\"id\":\"c1\",\"model\":\"gpt\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":7,\"completion_tokens\":9}}\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer upstream.Close()

	h, insp := e2eChain(t, routing.Route{Hosts: []string{"api.gw"}, Paths: []string{"/v1/chat/completions"}, Provider: "p", Protocol: "openai"}, upstream)
	var recorded trace.Trace
	insp.SetTraceSink(traceSinkFunc(func(tr trace.Trace) { recorded = tr }))
	req := httptest.NewRequest(http.MethodPost, "http://api.gw/v1/chat/completions",
		strings.NewReader(`{"model":"gpt","stream":true,"messages":[{"role":"user","content":"call 13800138000"}]}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != 200 {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if strings.Contains(upstreamBody, "13800138000") || !strings.Contains(upstreamBody, "[[PII_PHONE_CN]]") {
		t.Fatalf("request not redacted upstream: %s", upstreamBody)
	}
	out := rec.Body.String()
	if strings.Contains(out, "13800138000") {
		t.Fatalf("response leaked: %s", out)
	}
	if !strings.Contains(out, "[DONE]") || !strings.Contains(out, `"finish_reason":"stop"`) {
		t.Fatalf("stream shape broken for SDK: %s", out)
	}
	if i, j := strings.Index(out, "[[PII_PHONE_CN]]"), strings.Index(out, "[DONE]"); i < 0 || j < 0 || i > j {
		t.Fatalf("redacted tail must precede [DONE]: %s", out)
	}
	if rec.Header().Get("Content-Length") != "" {
		t.Fatalf("rewritten stream must not keep Content-Length: %q", rec.Header().Get("Content-Length"))
	}
	if recorded.Model != "gpt" || recorded.InputTokens != 7 || recorded.OutputTokens != 9 {
		t.Fatalf("trace metadata = %+v", recorded)
	}
	if len(recorded.Spans) == 0 {
		t.Fatalf("trace spans missing: %+v", recorded)
	}
	for _, line := range strings.Split(out, "\n") {
		if !strings.HasPrefix(line, "data: ") || line == "data: [DONE]" {
			continue
		}
		var v map[string]any
		if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &v); err != nil {
			t.Fatalf("invalid SSE JSON %q: %v", line, err)
		}
	}
}

func TestE2EAnthropicSDKStreamIsRedacted(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(200)
		frames := []string{
			`event: message_start` + "\n" + `data: {"type":"message_start","message":{"id":"msg_1","model":"claude","usage":{"input_tokens":11}}}` + "\n\n",
			`event: content_block_start` + "\n" + `data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}` + "\n\n",
			`event: content_block_delta` + "\n" + `data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"138"}}` + "\n\n",
			`event: content_block_delta` + "\n" + `data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"0013"}}` + "\n\n",
			`event: content_block_delta` + "\n" + `data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"8000"}}` + "\n\n",
			`event: content_block_stop` + "\n" + `data: {"type":"content_block_stop","index":0}` + "\n\n",
			`event: message_delta` + "\n" + `data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":5}}` + "\n\n",
			`event: message_stop` + "\n" + `data: {"type":"message_stop"}` + "\n\n",
		}
		for _, f := range frames {
			fmt.Fprint(w, f)
		}
	}))
	defer upstream.Close()

	h, insp := e2eChain(t, routing.Route{Hosts: []string{"api.gw"}, Paths: []string{"/v1/messages"}, Provider: "a", Protocol: "anthropic"}, upstream)
	var recorded trace.Trace
	insp.SetTraceSink(traceSinkFunc(func(tr trace.Trace) { recorded = tr }))
	req := httptest.NewRequest(http.MethodPost, "http://api.gw/v1/messages",
		strings.NewReader(`{"model":"claude","stream":true,"messages":[{"role":"user","content":"hi"}]}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	out := rec.Body.String()
	if strings.Contains(out, "13800138000") {
		t.Fatalf("anthropic stream leaked: %s", out)
	}
	if !strings.Contains(out, "[[PII_PHONE_CN]]") {
		t.Fatalf("anthropic stream not redacted: %s", out)
	}
	if !strings.Contains(out, "event: message_stop") {
		t.Fatalf("anthropic framing broken: %s", out)
	}
	if i, j := strings.Index(out, "[[PII_PHONE_CN]]"), strings.Index(out, "event: message_stop"); i < 0 || j < 0 || i > j {
		t.Fatalf("redacted tail must precede message_stop: %s", out)
	}
	if recorded.Model != "claude" || recorded.InputTokens != 11 || recorded.OutputTokens != 5 {
		t.Fatalf("trace metadata = %+v", recorded)
	}
}

func TestE2ENonStreamJSONResponseIsRedacted(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(200)
		fmt.Fprint(w, `{"id":"msg_1","model":"claude","content":[{"type":"text","text":"call 13800138000"}],"usage":{"input_tokens":3,"output_tokens":5}}`)
	}))
	defer upstream.Close()

	h, _ := e2eChain(t, routing.Route{Hosts: []string{"api.gw"}, Paths: []string{"/v1/messages"}, Provider: "a", Protocol: "anthropic"}, upstream)
	req := httptest.NewRequest(http.MethodPost, "http://api.gw/v1/messages",
		strings.NewReader(`{"model":"claude","messages":[{"role":"user","content":"hi"}]}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != 200 {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	out := rec.Body.String()
	if strings.Contains(out, "13800138000") || !strings.Contains(out, "[[PII_PHONE_CN]]") {
		t.Fatalf("non-stream response not redacted: %s", out)
	}
	var v map[string]any
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		t.Fatalf("invalid JSON after rewrite: %v %s", err, out)
	}
	if v["model"] != "claude" {
		t.Fatalf("model lost: %v", v["model"])
	}
}
