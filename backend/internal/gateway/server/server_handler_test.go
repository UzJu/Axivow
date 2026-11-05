package server

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/gateway/config"
)

func TestReadyzBodyAndToggle(t *testing.T) {
	s := New(config.Config{}, http.NotFoundHandler(), nil)
	if s.Ready() {
		t.Fatal("Ready() = true before SetReady")
	}

	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("code = %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "not ready") {
		t.Fatalf("body = %q", rec.Body.String())
	}

	s.SetReady(true)
	if !s.Ready() {
		t.Fatal("Ready() = false after SetReady(true)")
	}
	rec = httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if rec.Code != http.StatusOK || rec.Body.Len() != 0 {
		t.Fatalf("code/body = %d/%q", rec.Code, rec.Body.String())
	}

	// Readiness must be able to drop again during shutdown.
	s.SetReady(false)
	rec = httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("code after SetReady(false) = %d", rec.Code)
	}
}

func TestPanicBodyDoesNotLeakPanicValue(t *testing.T) {
	h := recoverMiddleware(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic("super-secret-value")
	}), slog.Default())
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/secret/path", nil))

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("code = %d", rec.Code)
	}
	body := rec.Body.String()
	if strings.Contains(body, "super-secret-value") {
		t.Fatalf("panic value leaked to the client: %s", body)
	}
	if !strings.Contains(body, `"message":"internal_error"`) {
		t.Fatalf("body = %q", body)
	}
}

func TestAbortHandlerPanicIsRepanicked(t *testing.T) {
	defer func() {
		if v := recover(); v != http.ErrAbortHandler {
			t.Fatalf("recovered %v, want http.ErrAbortHandler", v)
		}
	}()
	h := recoverMiddleware(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic(http.ErrAbortHandler)
	}), slog.Default())
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
}

func TestHandlerDelegatesAndHealthTakesPrecedence(t *testing.T) {
	var gotPath string
	s := New(config.Config{}, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.WriteHeader(http.StatusTeapot)
	}), nil)

	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/custom/route", nil))
	if rec.Code != http.StatusTeapot || gotPath != "/custom/route" {
		t.Fatalf("code/path = %d/%q", rec.Code, gotPath)
	}

	gotPath = ""
	rec = httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/livez", nil))
	if rec.Code != http.StatusOK || gotPath != "" {
		t.Fatalf("livez should not reach the inner handler: code=%d path=%q", rec.Code, gotPath)
	}
}
