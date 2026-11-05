package upstream

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestClientFetchesAndCaches(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer ctl" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"credential":"sk-upstream"}`))
	}))
	defer srv.Close()

	c := NewClient(srv.URL, "ctl")
	for i := 0; i < 2; i++ {
		got, err := c.Credential(context.Background(), "openai")
		if err != nil || got != "sk-upstream" {
			t.Fatalf("got %q err %v", got, err)
		}
	}
	if hits.Load() != 1 {
		t.Fatalf("cache miss: %d fetches", hits.Load())
	}
}

func TestClientNotFound(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()
	c := NewClient(srv.URL, "ctl")
	if _, err := c.Credential(context.Background(), "missing"); err == nil {
		t.Fatal("want error for missing credential")
	}
}

// blockingServer returns a server whose handler blocks until release is
// closed, signalling the first received request on reached.
func blockingServer(t *testing.T, hits *atomic.Int32, status int, body string) (*httptest.Server, <-chan struct{}, chan struct{}) {
	t.Helper()
	reached := make(chan struct{}, 1)
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		select {
		case reached <- struct{}{}:
		default:
		}
		<-release
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv, reached, release
}

func TestConcurrentMissSharesOneFetch(t *testing.T) {
	var hits atomic.Int32
	srv, reached, release := blockingServer(t, &hits, http.StatusOK, `{"credential":"sk-upstream"}`)
	c := NewClient(srv.URL, "ctl")

	const n = 32
	start := make(chan struct{})
	values := make(chan string, n)
	errs := make(chan error, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			v, err := c.Credential(context.Background(), "openai")
			values <- v
			errs <- err
		}()
	}
	close(start)
	select {
	case <-reached:
	case <-time.After(2 * time.Second):
		t.Fatal("no request reached the server")
	}
	time.Sleep(100 * time.Millisecond) // let the other goroutines join the flight
	close(release)
	wg.Wait()
	close(values)
	close(errs)

	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent caller failed: %v", err)
		}
	}
	for v := range values {
		if v != "sk-upstream" {
			t.Fatalf("got %q", v)
		}
	}
	if got := hits.Load(); got != 1 {
		t.Fatalf("want 1 upstream fetch, got %d", got)
	}
}

func TestConcurrentFailureSharedAndRetried(t *testing.T) {
	var hits atomic.Int32
	srv, reached, release := blockingServer(t, &hits, http.StatusInternalServerError, "boom")
	c := NewClient(srv.URL, "ctl")

	const n = 16
	start := make(chan struct{})
	errs := make(chan error, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, err := c.Credential(context.Background(), "p")
			errs <- err
		}()
	}
	close(start)
	select {
	case <-reached:
	case <-time.After(2 * time.Second):
		t.Fatal("no request reached the server")
	}
	time.Sleep(100 * time.Millisecond)
	close(release)
	wg.Wait()
	close(errs)

	for err := range errs {
		if err == nil {
			t.Fatal("want shared error for every waiter")
		}
	}
	if got := hits.Load(); got != 1 {
		t.Fatalf("want 1 upstream fetch for a shared failure, got %d", got)
	}

	// A failed fetch must not be cached: the next call hits the server again.
	got, err := c.Credential(context.Background(), "p")
	if err == nil {
		t.Fatalf("want retry to fail too, got %q", got)
	}
	if got := hits.Load(); got != 2 {
		t.Fatalf("want retry to refetch, got %d fetches", got)
	}
}

func TestCancelledWaiterDoesNotBlockOrPolluteCache(t *testing.T) {
	var hits atomic.Int32
	srv, reached, release := blockingServer(t, &hits, http.StatusOK, `{"credential":"sk-upstream"}`)
	c := NewClient(srv.URL, "ctl")

	type result struct {
		value string
		err   error
	}
	leader := make(chan result, 1)
	go func() {
		v, err := c.Credential(context.Background(), "p")
		leader <- result{v, err}
	}()
	select {
	case <-reached:
	case <-time.After(2 * time.Second):
		t.Fatal("no request reached the server")
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	start := time.Now()
	if _, err := c.Credential(ctx, "p"); !errors.Is(err, context.Canceled) {
		t.Fatalf("want context.Canceled, got %v", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("cancelled waiter blocked for %v", elapsed)
	}

	close(release)
	got := <-leader
	if got.err != nil || got.value != "sk-upstream" {
		t.Fatalf("leader got %q err %v", got.value, got.err)
	}
	if n := hits.Load(); n != 1 {
		t.Fatalf("want 1 upstream fetch, got %d", n)
	}

	// The successful result is cached even though a waiter was cancelled.
	gotValue, err := c.Credential(context.Background(), "p")
	if err != nil || gotValue != "sk-upstream" {
		t.Fatalf("cache hit failed: %q err %v", gotValue, err)
	}
	if n := hits.Load(); n != 1 {
		t.Fatalf("cache not populated: %d fetches", n)
	}
}

func TestCancelledLeaderDoesNotPoisonFlight(t *testing.T) {
	var hits atomic.Int32
	srv, reached, release := blockingServer(t, &hits, http.StatusOK, `{"credential":"sk-upstream"}`)
	c := NewClient(srv.URL, "ctl")

	leaderCtx, cancelLeader := context.WithCancel(context.Background())
	leaderErr := make(chan error, 1)
	go func() {
		_, err := c.Credential(leaderCtx, "p")
		leaderErr <- err
	}()
	select {
	case <-reached:
	case <-time.After(2 * time.Second):
		t.Fatal("no request reached the server")
	}

	cancelLeader()
	if err := <-leaderErr; !errors.Is(err, context.Canceled) {
		t.Fatalf("want leader context.Canceled, got %v", err)
	}

	// A waiter that joins after the leader left still gets the fetch result.
	waiter := make(chan struct{})
	var waiterValue string
	var waiterErr error
	go func() {
		waiterValue, waiterErr = c.Credential(context.Background(), "p")
		close(waiter)
	}()
	time.Sleep(50 * time.Millisecond)
	close(release)
	<-waiter
	if waiterErr != nil || waiterValue != "sk-upstream" {
		t.Fatalf("waiter got %q err %v", waiterValue, waiterErr)
	}
	if n := hits.Load(); n != 1 {
		t.Fatalf("want 1 upstream fetch, got %d", n)
	}
}
