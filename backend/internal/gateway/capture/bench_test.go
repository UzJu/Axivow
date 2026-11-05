package capture

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// discardSink keeps benchmark allocation figures limited to the capture path.
type discardSink struct{ calls int }

func (d *discardSink) Write(context.Context, Payload) error {
	d.calls++
	return nil
}

// BenchmarkMiddlewareCapture4K measures the per-request overhead of capture
// middleware (buffers plus payload strings) for 4KiB request and response
// bodies, against the same handler without capture.
func BenchmarkMiddlewareCapture4K(b *testing.B) {
	body := bytes.Repeat([]byte("x"), 4<<10)
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		_, _ = w.Write(body)
	})
	sink := &discardSink{}
	captured := Middleware(sink, 1<<20, nil, nil)(handler)

	run := func(b *testing.B, h http.Handler) {
		b.ReportAllocs()
		b.SetBytes(int64(len(body) * 2))
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			req := httptest.NewRequest(http.MethodPost, "http://gw/v1/chat", bytes.NewReader(body))
			h.ServeHTTP(httptest.NewRecorder(), req)
		}
	}

	b.Run("baseline", func(b *testing.B) { run(b, handler) })
	b.Run("capture", func(b *testing.B) { run(b, captured) })
}

// BenchmarkHTTPSinkSingleVsBatch compares per-payload ingest cost of one POST
// per payload against one POST per 50-payload batch over loopback HTTP.
func BenchmarkHTTPSinkSingleVsBatch(b *testing.B) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.WriteHeader(http.StatusAccepted)
	}))
	defer srv.Close()
	sink := NewHTTPSink(srv.URL, "token")
	payload := Payload{
		RequestID:  "req-1",
		Request:    strings.Repeat("a", 4<<10),
		Response:   strings.Repeat("b", 4<<10),
		CapturedAt: time.Now(),
	}
	ctx := context.Background()

	b.Run("single", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			if err := sink.Write(ctx, payload); err != nil {
				b.Fatal(err)
			}
		}
		b.ReportMetric(1, "posts/payload")
	})

	b.Run("batch50", func(b *testing.B) {
		items := make([]Payload, captureBatchSize)
		for i := range items {
			items[i] = payload
		}
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			if err := sink.WriteBatch(ctx, items); err != nil {
				b.Fatal(err)
			}
		}
		b.ReportMetric(1.0/captureBatchSize, "posts/payload")
		b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N*captureBatchSize), "ns/payload")
	})
}
