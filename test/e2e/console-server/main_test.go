package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestHandlerProxiesAPIAndFallsBackToIndex(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/ping" {
			t.Errorf("代理路径 = %q", r.URL.Path)
		}
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer backend.Close()

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("console-index"), 0o600); err != nil {
		t.Fatal(err)
	}
	handler, err := newHandler(config{Listen: "127.0.0.1:0", StaticDir: dir, APIOrigin: backend.URL})
	if err != nil {
		t.Fatal(err)
	}

	api := httptest.NewRecorder()
	handler.ServeHTTP(api, httptest.NewRequest(http.MethodGet, "/api/v1/ping", nil))
	if api.Code != http.StatusOK || api.Body.String() != `{"ok":true}` {
		t.Fatalf("API 代理 status=%d body=%q", api.Code, api.Body.String())
	}

	spa := httptest.NewRecorder()
	handler.ServeHTTP(spa, httptest.NewRequest(http.MethodGet, "/runtime/judgment", nil))
	if spa.Code != http.StatusOK || spa.Body.String() != "console-index" {
		t.Fatalf("SPA 回退 status=%d body=%q", spa.Code, spa.Body.String())
	}
}
