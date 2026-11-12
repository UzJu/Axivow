package capture

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/gateway/audit"
	"github.com/UzJu/Axivow/backend/internal/gateway/auth"
)

type memSink struct {
	mu   sync.Mutex
	got  []Payload
	emit []audit.Event
}

func (m *memSink) Write(_ context.Context, p Payload) error {
	m.mu.Lock()
	m.got = append(m.got, p)
	m.mu.Unlock()
	return nil
}

func (m *memSink) Emit(ev audit.Event) bool {
	m.mu.Lock()
	m.emit = append(m.emit, ev)
	m.mu.Unlock()
	return true
}

func TestMiddlewareCapturesVerbatimAndAuditsFallback(t *testing.T) {
	sink := &memSink{}
	h := Middleware(sink, 1024, sink.Emit, nil)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		w.Header().Set("X-Test", "1")
		w.WriteHeader(201)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	req := httptest.NewRequest(http.MethodPost, "http://gw/v1/chat?x=1", strings.NewReader(`{"q":"hi"}`))
	req.Header.Set("X-Request-Id", "req-1")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if len(sink.got) != 1 {
		t.Fatalf("captures = %d", len(sink.got))
	}
	p := sink.got[0]
	// The request-log primary key is server-generated; the client id is kept
	// only as metadata in the captured request text.
	if p.RequestID == "" || p.RequestID == "req-1" {
		t.Fatalf("request id = %q, want a server-generated id", p.RequestID)
	}
	if !strings.Contains(p.Request, "POST /v1/chat?x=1") || !strings.Contains(p.Request, `{"q":"hi"}`) {
		t.Fatalf("request = %q", p.Request)
	}
	if !strings.Contains(p.Request, "X-Request-Id: req-1") {
		t.Fatalf("client X-Request-Id not preserved as metadata: %q", p.Request)
	}
	if !strings.Contains(p.Request, RequestIDHeader+": "+p.RequestID) {
		t.Fatalf("server request id header missing: %q", p.Request)
	}
	if !strings.Contains(p.Response, "201") || !strings.Contains(p.Response, `{"ok":true}`) || !strings.Contains(p.Response, "X-Test: 1") {
		t.Fatalf("response = %q", p.Response)
	}
	if len(sink.emit) != 1 || sink.emit[0].HTTPStatus != 201 || sink.emit[0].Action != "request_logged" {
		t.Fatalf("fallback audit = %+v", sink.emit)
	}
	if sink.emit[0].EventID != p.RequestID || sink.emit[0].RequestID != p.RequestID {
		t.Fatalf("fallback audit ids = %q/%q, request log id = %q", sink.emit[0].EventID, sink.emit[0].RequestID, p.RequestID)
	}
}

func TestMiddlewareServerRequestIDIgnoresRepeatedClientID(t *testing.T) {
	sink := &memSink{}
	h := Middleware(sink, 1024, sink.Emit, nil)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	for i := 0; i < 2; i++ {
		req := httptest.NewRequest(http.MethodPost, "http://gw/x", strings.NewReader("same"))
		req.Header.Set("X-Request-Id", "client-fixed")
		h.ServeHTTP(httptest.NewRecorder(), req)
	}
	if len(sink.got) != 2 || len(sink.emit) != 2 {
		t.Fatalf("payloads/audits = %d/%d, want 2/2", len(sink.got), len(sink.emit))
	}
	if sink.got[0].RequestID == sink.got[1].RequestID {
		t.Fatalf("server request ids collided: %q", sink.got[0].RequestID)
	}
	if sink.emit[0].EventID == sink.emit[1].EventID {
		t.Fatalf("audit ids collided: %q", sink.emit[0].EventID)
	}
	for i := range sink.got {
		if sink.got[i].RequestID != sink.emit[i].EventID {
			t.Fatalf("request log id %q != audit id %q", sink.got[i].RequestID, sink.emit[i].EventID)
		}
	}
}

func TestMiddlewareFallbackAppIDPrefersKeyIdentity(t *testing.T) {
	sink := &memSink{}
	h := Middleware(sink, 1024, sink.Emit, nil)(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	// Simulate the pipeline resolving the app from the verified key identity
	// before the fallback audit runs.
	req := httptest.NewRequest(http.MethodGet, "http://gw/x", nil)
	req.Header.Set("X-Axivow-App", "app-header")
	req = req.WithContext(auth.WithIdentity(req.Context(), auth.Identity{AppID: "app-key"}))
	h.ServeHTTP(httptest.NewRecorder(), req)
	if len(sink.emit) != 1 || sink.emit[0].AppID != "app-key" {
		t.Fatalf("fallback app = %+v, want key app", sink.emit)
	}
}

func TestMiddlewareFallbackAppIDUsesPipelineAttribution(t *testing.T) {
	sink := &memSink{}
	h := Middleware(sink, 1024, sink.Emit, nil)(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		// The pipeline saw a key identity with an empty AppID; the header must
		// not be used as a replacement.
		SetAppID(r.Context(), "")
	}))
	req := httptest.NewRequest(http.MethodGet, "http://gw/x", nil)
	req.Header.Set("X-Axivow-App", "app-header")
	h.ServeHTTP(httptest.NewRecorder(), req)
	if len(sink.emit) != 1 || sink.emit[0].AppID != "" {
		t.Fatalf("fallback app = %+v, want empty key app", sink.emit)
	}
}

func TestMiddlewareFallbackAppIDUsesHeaderWithoutIdentity(t *testing.T) {
	sink := &memSink{}
	h := Middleware(sink, 1024, sink.Emit, nil)(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	req := httptest.NewRequest(http.MethodGet, "http://gw/x", nil)
	req.Header.Set("X-Axivow-App", "app-passthrough")
	h.ServeHTTP(httptest.NewRecorder(), req)
	if len(sink.emit) != 1 || sink.emit[0].AppID != "app-passthrough" {
		t.Fatalf("fallback app = %+v, want header app", sink.emit)
	}
}

func TestMiddlewareMarksAuditedToAvoidDuplicate(t *testing.T) {
	sink := &memSink{}
	h := Middleware(sink, 1024, sink.Emit, nil)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		MarkAudited(r.Context())
		w.WriteHeader(200)
	}))
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "http://gw/x", nil))
	if len(sink.emit) != 0 {
		t.Fatalf("duplicate audit emitted: %+v", sink.emit)
	}
}

func TestMiddlewareTruncatesBodies(t *testing.T) {
	sink := &memSink{}
	h := Middleware(sink, 4, sink.Emit, nil)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		_, _ = w.Write([]byte("0123456789"))
	}))
	req := httptest.NewRequest(http.MethodPost, "http://gw/x", strings.NewReader("abcdefghij"))
	h.ServeHTTP(httptest.NewRecorder(), req)
	p := sink.got[0]
	if !p.Truncated {
		t.Fatal("expected truncation flag")
	}
	if strings.Contains(p.Request, "abcdefghij") || strings.Count(p.Response, "0123456789") > 0 {
		t.Fatalf("bodies not truncated: req=%q resp=%q", p.Request, p.Response)
	}
}

func TestMiddlewareWithLimitsPerDirection(t *testing.T) {
	sink := &memSink{}
	h := MiddlewareWithLimits(sink, 4, 8, sink.Emit, nil)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		_, _ = w.Write([]byte("0123456789"))
	}))
	req := httptest.NewRequest(http.MethodPost, "http://gw/x", strings.NewReader("abcdefghij"))
	h.ServeHTTP(httptest.NewRecorder(), req)
	p := sink.got[0]
	if !p.Truncated {
		t.Fatal("expected truncation flag")
	}
	if !strings.HasSuffix(p.Request, "abcd") || strings.Contains(p.Request, "abcde") {
		t.Fatalf("request limit not applied: %q", p.Request)
	}
	if !strings.HasSuffix(p.Response, "01234567") || strings.Contains(p.Response, "012345678") {
		t.Fatalf("response limit not applied: %q", p.Response)
	}
}

type fullSink struct {
	writes int
	drops  int
	emits  int
}

func (f *fullSink) Write(context.Context, Payload) error {
	f.writes++
	return nil
}

func (f *fullSink) Full() bool { return true }

func (f *fullSink) Drop() { f.drops++ }

func (f *fullSink) Emit(audit.Event) bool {
	f.emits++
	return true
}

func TestMiddlewareSkipsPayloadWhenQueueFull(t *testing.T) {
	sink := &fullSink{}
	large := strings.Repeat("x", 512<<10)
	h := Middleware(sink, 1<<20, sink.Emit, nil)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		_, _ = w.Write([]byte(large))
	}))
	req := httptest.NewRequest(http.MethodPost, "http://gw/x", strings.NewReader(large))
	req.Header.Set("X-Request-Id", "req-full")
	h.ServeHTTP(httptest.NewRecorder(), req)
	if sink.writes != 0 {
		t.Fatalf("payload built and written while queue full: %d", sink.writes)
	}
	if sink.drops != 1 {
		t.Fatalf("drops = %d, want 1", sink.drops)
	}
	if sink.emits != 1 {
		t.Fatalf("fallback audit emits = %d, want 1", sink.emits)
	}
}

func TestAsyncSinkFullAndDrop(t *testing.T) {
	as := NewAsyncSink(&memSink{}, 1, nil)
	ctx := context.Background()
	if err := as.Write(ctx, Payload{RequestID: "r1"}); err != nil {
		t.Fatalf("first write = %v", err)
	}
	if !as.Full() || as.Len() != 1 || as.Cap() != 1 {
		t.Fatalf("queue state: full=%v len=%d cap=%d", as.Full(), as.Len(), as.Cap())
	}
	if err := as.Write(ctx, Payload{RequestID: "r2"}); err == nil {
		t.Fatal("want queue full error")
	}
	as.Drop()
	if got := as.Dropped(); got != 2 {
		t.Fatalf("dropped = %d, want 2", got)
	}
}

type batchSink struct {
	mu      sync.Mutex
	singles []Payload
	batches [][]Payload
}

func (b *batchSink) Write(_ context.Context, p Payload) error {
	b.mu.Lock()
	b.singles = append(b.singles, p)
	b.mu.Unlock()
	return nil
}

func (b *batchSink) WriteBatch(_ context.Context, items []Payload) error {
	b.mu.Lock()
	b.batches = append(b.batches, append([]Payload(nil), items...))
	b.mu.Unlock()
	return nil
}

func (b *batchSink) counts() (singles int, batched int, sizes []int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, batch := range b.batches {
		sizes = append(sizes, len(batch))
	}
	return len(b.singles), len(b.batches), sizes
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("condition not met before deadline")
}

func runAsyncSink(t *testing.T, as *AsyncSink) (context.CancelFunc, <-chan struct{}) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		as.Run(ctx)
		close(done)
	}()
	return cancel, done
}

func TestAsyncSinkFlushesOnBatchSize(t *testing.T) {
	sink := &batchSink{}
	as := NewAsyncSink(sink, 256, nil)
	cancel, done := runAsyncSink(t, as)
	defer func() { cancel(); <-done }()

	for i := 0; i < captureBatchSize; i++ {
		if err := as.Write(context.Background(), Payload{RequestID: fmt.Sprintf("r%d", i)}); err != nil {
			t.Fatal(err)
		}
	}
	waitFor(t, func() bool {
		_, batched, sizes := sink.counts()
		return batched >= 1 && sizes[0] == captureBatchSize
	})
}

func TestAsyncSinkFlushesOnInterval(t *testing.T) {
	sink := &batchSink{}
	as := NewAsyncSink(sink, 256, nil)
	cancel, done := runAsyncSink(t, as)
	defer func() { cancel(); <-done }()

	for i := 0; i < 3; i++ {
		if err := as.Write(context.Background(), Payload{RequestID: fmt.Sprintf("r%d", i)}); err != nil {
			t.Fatal(err)
		}
	}
	waitFor(t, func() bool {
		_, _, sizes := sink.counts()
		return len(sizes) == 1 && sizes[0] == 3
	})
}

func TestAsyncSinkFlushesOnShutdown(t *testing.T) {
	sink := &batchSink{}
	as := NewAsyncSink(sink, 256, nil)
	cancel, done := runAsyncSink(t, as)
	if err := as.Write(context.Background(), Payload{RequestID: "r1"}); err != nil {
		t.Fatal(err)
	}
	if err := as.Write(context.Background(), Payload{RequestID: "r2"}); err != nil {
		t.Fatal(err)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not flush and exit on shutdown")
	}
	singles, batched, sizes := sink.counts()
	total := singles
	_ = batched
	for _, n := range sizes {
		total += n
	}
	if total != 2 {
		t.Fatalf("flushed %d payloads, want 2 (singles=%d sizes=%v)", total, singles, sizes)
	}
}

func TestAsyncSinkFallsBackToSingleWrites(t *testing.T) {
	sink := &memSink{}
	as := NewAsyncSink(sink, 256, nil)
	cancel, done := runAsyncSink(t, as)
	if err := as.Write(context.Background(), Payload{RequestID: "r1"}); err != nil {
		t.Fatal(err)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not exit")
	}
	if len(sink.got) != 1 || sink.got[0].RequestID != "r1" {
		t.Fatalf("singles = %+v", sink.got)
	}
}

func TestHTTPSinkPostsSingleAndBatch(t *testing.T) {
	var mu sync.Mutex
	var bodies [][]byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/gateway/ingest/request-log" {
			t.Errorf("path = %s", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer tok" {
			t.Errorf("authorization = %q", got)
		}
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, body)
		mu.Unlock()
		w.WriteHeader(http.StatusAccepted)
	}))
	defer srv.Close()

	sink := NewHTTPSink(srv.URL, "tok")
	if err := sink.Write(context.Background(), Payload{RequestID: "r1", Request: "q"}); err != nil {
		t.Fatal(err)
	}
	if err := sink.WriteBatch(context.Background(), []Payload{{RequestID: "r1"}, {RequestID: "r2"}}); err != nil {
		t.Fatal(err)
	}
	if len(bodies) != 2 {
		t.Fatalf("bodies = %d", len(bodies))
	}
	var single map[string]any
	if err := json.Unmarshal(bodies[0], &single); err != nil || single["request_id"] != "r1" {
		t.Fatalf("single body = %s err=%v", bodies[0], err)
	}
	if _, ok := single["items"]; ok {
		t.Fatalf("single body must not carry items: %s", bodies[0])
	}
	var batch struct {
		Items []Payload `json:"items"`
	}
	if err := json.Unmarshal(bodies[1], &batch); err != nil || len(batch.Items) != 2 || batch.Items[1].RequestID != "r2" {
		t.Fatalf("batch body = %s err=%v", bodies[1], err)
	}
}

func TestAsyncSinkFlushesOnByteBudget(t *testing.T) {
	sink := &batchSink{}
	as := NewAsyncSink(sink, 64, nil)
	cancel, done := runAsyncSink(t, as)
	defer func() { cancel(); <-done }()

	big := strings.Repeat("x", captureBatchBytes/2)
	for i := 0; i < 3; i++ {
		if err := as.Write(context.Background(), Payload{RequestID: fmt.Sprintf("r%d", i), Request: big}); err != nil {
			t.Fatal(err)
		}
	}
	waitFor(t, func() bool {
		_, _, sizes := sink.counts()
		return len(sizes) >= 1 && sizes[0] == 2
	})
}
