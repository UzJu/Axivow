package proxy

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/dlp"
	"github.com/UzJu/Axivow/backend/internal/gateway/config"
	"github.com/UzJu/Axivow/backend/internal/gateway/inspect"
	"github.com/UzJu/Axivow/backend/internal/gateway/routing"
)

func benchCompiled(b *testing.B) *inspect.Compiled {
	b.Helper()
	c, err := inspect.Compile([]dlp.Detector{
		{Category: "pii.phone_cn", Name: "phone", Pattern: `\b1[3-9]\d{9}\b`, Validator: "phone_digits", Enabled: true},
	}, []inspect.Rule{
		{ID: "resp", Detector: "pii.phone_cn", Direction: "response", Action: "redact"},
	})
	if err != nil {
		b.Fatal(err)
	}
	return c
}

func benchHandler(b *testing.B, upstreamURL, protocol string, opts Options) http.Handler {
	b.Helper()
	u, err := url.Parse(upstreamURL)
	if err != nil {
		b.Fatal(err)
	}
	rt, err := routing.New([]routing.Route{{
		Hosts:    []string{"gw.local"},
		Paths:    []string{"/v1/chat/completions"},
		Provider: "p",
		Protocol: protocol,
	}})
	if err != nil {
		b.Fatal(err)
	}
	return HandlerWithOptions(rt, func(string) (*url.URL, bool) { return u, true },
		NewTransport(config.Timeouts{}, config.Limits{}), opts)
}

// BenchmarkHandlerPassthrough 度量无检测时的反向代理转发开销。
func BenchmarkHandlerPassthrough(b *testing.B) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"r1","model":"gpt","choices":[{"message":{"role":"assistant","content":"hello"}}]}`)
	}))
	defer upstream.Close()

	h := benchHandler(b, upstream.URL, "openai", Options{})
	body := []byte(`{"model":"gpt","messages":[{"role":"user","content":"hello"}]}`)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		req := httptest.NewRequest(http.MethodPost, "http://gw.local/v1/chat/completions", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			b.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
	}
}

// BenchmarkHandlerSSE 度量 SSE 重写路径（Framer + Detector + 观察回调）。
func BenchmarkHandlerSSE(b *testing.B) {
	const frames = 32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		for i := 0; i < frames; i++ {
			fmt.Fprintf(w, "data: {\"id\":\"c1\",\"model\":\"gpt\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"token %d call 13800138000\"},\"finish_reason\":null}]}\n\n", i)
		}
		fmt.Fprint(w, "data: {\"id\":\"c1\",\"model\":\"gpt\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":7,\"completion_tokens\":9}}\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer upstream.Close()

	c := benchCompiled(b)
	opts := Options{
		SSEWrap: func(_ context.Context, _ routing.Route, body io.Reader) io.ReadCloser {
			return OpenAISSERewriter(body, c, 1<<20)
		},
	}
	h := benchHandler(b, upstream.URL, "openai", opts)
	body := []byte(`{"model":"gpt","stream":true,"messages":[{"role":"user","content":"hello"}]}`)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		req := httptest.NewRequest(http.MethodPost, "http://gw.local/v1/chat/completions", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			b.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
	}
}
