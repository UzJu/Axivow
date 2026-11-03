package upstream

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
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
