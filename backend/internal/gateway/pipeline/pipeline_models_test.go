package pipeline

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/gateway/audit"
	"github.com/UzJu/Axivow/backend/internal/gateway/auth"
)

func TestModelNotAllowedIsRejected(t *testing.T) {
	var mu sync.Mutex
	var events []audit.Event
	sink := audit.NewSink(10, 10, time.Millisecond, func(_ context.Context, batch []audit.Event) error {
		mu.Lock()
		events = append(events, batch...)
		mu.Unlock()
		return nil
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go sink.Run(ctx)

	in := New(nil, 1<<20, "block", sink, nil, slog.Default())
	called := false
	h := in.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(200)
	}))
	req := httptest.NewRequest(http.MethodPost, "http://gw/v1/chat/completions",
		strings.NewReader(`{"model":"gpt-4o","messages":[]}`))
	req.Header.Set("Content-Type", "application/json")
	req = req.WithContext(auth.WithIdentity(req.Context(), auth.Identity{
		AppID: "app", KeyID: "k1", AllowedModels: []string{"gpt-5"},
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "model_not_allowed") {
		t.Fatalf("code=%d body=%s", rec.Code, rec.Body.String())
	}
	if called {
		t.Fatal("blocked request must not reach upstream")
	}
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(events)
		mu.Unlock()
		if n > 0 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(events) == 0 || events[0].Action != "model_not_allowed" || events[0].Decision != "deny" {
		t.Fatalf("audit = %+v", events)
	}
}
