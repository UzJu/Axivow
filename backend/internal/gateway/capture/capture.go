// Package capture records the raw request and response of every proxied
// request for the console request log. Bodies are bounded, shipped to the
// Backend (which encrypts them at rest) and never logged locally.
package capture

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/UzJu/Axivow/backend/internal/gateway/audit"
)

// Payload is one captured request/response pair.
type Payload struct {
	RequestID  string    `json:"request_id"`
	Request    string    `json:"request"`
	Response   string    `json:"response"`
	Truncated  bool      `json:"truncated"`
	CapturedAt time.Time `json:"captured_at"`
}

// Sink persists captured payloads.
type Sink interface {
	Write(ctx context.Context, p Payload) error
}

// AsyncSink queues payloads so capture never blocks the request path.
type AsyncSink struct {
	w       Sink
	ch      chan Payload
	log     *slog.Logger
	dropped atomic.Uint64
}

func NewAsyncSink(w Sink, queue int, log *slog.Logger) *AsyncSink {
	if queue <= 0 {
		queue = 1000
	}
	if log == nil {
		log = slog.Default()
	}
	return &AsyncSink{w: w, ch: make(chan Payload, queue), log: log}
}

func (s *AsyncSink) Write(_ context.Context, p Payload) error {
	select {
	case s.ch <- p:
		return nil
	default:
		s.dropped.Add(1)
		return fmt.Errorf("capture queue full")
	}
}

func (s *AsyncSink) Dropped() uint64 { return s.dropped.Load() }

func (s *AsyncSink) Run(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			for {
				select {
				case p := <-s.ch:
					s.persist(p)
				default:
					return
				}
			}
		case p := <-s.ch:
			s.persist(p)
		}
	}
}

func (s *AsyncSink) persist(p Payload) {
	if err := s.w.Write(context.Background(), p); err != nil {
		s.log.Warn("request capture persist failed", "request_id", p.RequestID, "error", err)
	}
}

// State tracks whether the pipeline already emitted an audit event, so the
// fallback recorder does not duplicate rows.
type State struct {
	mu      sync.Mutex
	audited bool
}

type stateKey struct{}

func WithState(ctx context.Context, s *State) context.Context {
	return context.WithValue(ctx, stateKey{}, s)
}

// MarkAudited is called by the pipeline after recording its event.
func MarkAudited(ctx context.Context) {
	if s, ok := ctx.Value(stateKey{}).(*State); ok {
		s.mu.Lock()
		s.audited = true
		s.mu.Unlock()
	}
}

func wasAudited(ctx context.Context) bool {
	s, ok := ctx.Value(stateKey{}).(*State)
	if !ok {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.audited
}

type statusWriter struct {
	http.ResponseWriter
	status      int
	wroteHeader bool
	header      http.Header
	buf         bytes.Buffer
	remaining   int64
	truncated   *bool
}

func (w *statusWriter) WriteHeader(code int) {
	if !w.wroteHeader {
		w.status = code
		w.wroteHeader = true
		w.header = w.ResponseWriter.Header().Clone()
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	if w.remaining > 0 {
		n := int64(len(b))
		if n > w.remaining {
			n = w.remaining
			*w.truncated = true
		}
		w.buf.Write(b[:n])
		w.remaining -= n
	} else if len(b) > 0 {
		*w.truncated = true
	}
	return w.ResponseWriter.Write(b)
}

func (w *statusWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

type captureReader struct {
	r         io.ReadCloser
	buf       *bytes.Buffer
	remaining int64
	truncated *bool
}

func (c *captureReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	if n > 0 && c.remaining > 0 {
		take := int64(n)
		if take > c.remaining {
			take = c.remaining
			*c.truncated = true
		}
		c.buf.Write(p[:take])
		c.remaining -= take
	}
	return n, err
}

func (c *captureReader) Close() error { return c.r.Close() }

// Middleware records every request (including auth/quota rejections) and emits
// a fallback audit event when the pipeline did not record one.
func Middleware(sink Sink, max int64, emit func(audit.Event) bool, log *slog.Logger) func(http.Handler) http.Handler {
	if max <= 0 {
		max = 1 << 20
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			reqID := r.Header.Get("X-Request-Id")
			if reqID == "" {
				reqID = fmt.Sprintf("%d-%d", start.UnixNano(), time.Now().UnixNano()%1000)
				r.Header.Set("X-Request-Id", reqID)
			}
			state := &State{}
			ctx := WithState(r.Context(), state)
			r = r.WithContext(ctx)

			reqHead := requestHead(r)
			reqBuf := &bytes.Buffer{}
			truncated := false
			if r.Body != nil {
				r.Body = &captureReader{r: r.Body, buf: reqBuf, remaining: max, truncated: &truncated}
			}
			sw := &statusWriter{ResponseWriter: w, status: 0, remaining: max, truncated: &truncated}
			next.ServeHTTP(sw, r)

			if sink != nil {
				resp := responseHead(sw.status, sw.header) + sw.buf.String()
				req := reqHead + reqBuf.String()
				if err := sink.Write(context.Background(), Payload{
					RequestID: reqID, Request: req, Response: resp,
					Truncated: truncated, CapturedAt: start,
				}); err != nil && log != nil {
					log.Warn("request capture dropped", "request_id", reqID, "error", err)
				}
			}
			if !wasAudited(r.Context()) && emit != nil {
				status := sw.status
				decision := "allow"
				action := "request_logged"
				if status >= 400 {
					decision = "deny"
				}
				emit(audit.Event{
					EventID: reqID, RequestID: reqID, OccurredAt: time.Now(),
					AppID: r.Header.Get("X-Axivow-App"), Decision: decision,
					Action: action, HTTPStatus: status,
					LatencyMS: time.Since(start).Milliseconds(),
				})
			}
		})
	}
}

func requestHead(r *http.Request) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s %s\r\n", r.Method, r.URL.RequestURI(), r.Proto)
	fmt.Fprintf(&b, "Host: %s\r\n", r.Host)
	writeHeaders(&b, r.Header)
	b.WriteString("\r\n")
	return b.String()
}

func responseHead(status int, header http.Header) string {
	if status == 0 {
		status = http.StatusOK
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s %d %s\r\n", "HTTP/1.1", status, http.StatusText(status))
	writeHeaders(&b, header)
	b.WriteString("\r\n")
	return b.String()
}

func writeHeaders(b *strings.Builder, h http.Header) {
	keys := make([]string, 0, len(h))
	for k := range h {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		for _, v := range h[k] {
			fmt.Fprintf(b, "%s: %s\r\n", k, v)
		}
	}
}
