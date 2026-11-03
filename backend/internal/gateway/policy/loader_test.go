package policy

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/gateway/config"
)

const testBundle = `
version: "2"
expiresAt: "2030-01-01T00:00:00Z"
providers:
  - id: openai
    baseURL: "https://api.openai.com"
    authHeader: "Authorization"
routes:
  - hosts: ["api.openai.com"]
    paths: ["/v1/chat"]
    protocol: openai
    provider: openai
`

func newTestLoader(t *testing.T, body []byte, sign bool) (*Loader, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	sig := ed25519.Sign(priv, body)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("If-None-Match") == `"v2"` {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", `"v2"`)
		if sign {
			w.Header().Set("X-Axivow-Signature", base64.StdEncoding.EncodeToString(sig))
		} else {
			w.Header().Set("X-Axivow-Signature", base64.StdEncoding.EncodeToString(make([]byte, ed25519.SignatureSize)))
		}
		_, _ = w.Write(body)
	}))
	t.Cleanup(srv.Close)
	dir := t.TempDir()
	token := filepath.Join(dir, "token")
	if err := os.WriteFile(token, []byte("test-token"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{ControlPlane: config.ControlPlane{
		BaseURL:   srv.URL,
		TokenFile: token,
		LKGFile:   filepath.Join(dir, "bundle.lkg"),
	}}
	return NewLoader(cfg, pub), priv
}

func TestRefreshLoadsSignedBundle(t *testing.T) {
	l, _ := newTestLoader(t, []byte(testBundle), true)
	if err := l.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	if l.Current() == nil || l.Current().Version != "2" {
		t.Fatalf("current = %+v", l.Current())
	}
	if l.Stale(time.Now()) {
		t.Fatal("bundle should not be stale")
	}
}

func TestRefreshRejectsBadSignature(t *testing.T) {
	l, _ := newTestLoader(t, []byte(testBundle), false)
	if err := l.Refresh(context.Background()); err == nil {
		t.Fatal("want signature error")
	}
	if l.Current() != nil {
		t.Fatal("current should stay nil")
	}
}

func TestRefresh304KeepsCurrent(t *testing.T) {
	l, _ := newTestLoader(t, []byte(testBundle), true)
	if err := l.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	first := l.Current()
	if err := l.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	if l.Current() != first {
		t.Fatal("304 should keep the same pointer")
	}
}

func TestExpiredBundleIsStale(t *testing.T) {
	body := []byte(`version: "1"
expiresAt: "2020-01-01T00:00:00Z"
providers:
  - {id: p, baseURL: "https://api.openai.com"}
routes:
  - {hosts: ["a.com"], paths: ["/v1"], protocol: openai, provider: p}
`)
	b, err := Parse(body)
	if err != nil {
		t.Fatal(err)
	}
	l := &Loader{}
	l.cur.Store(b)
	if !l.Stale(time.Now()) {
		t.Fatal("want stale")
	}
}

func TestLoadLastKnownGood(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "lkg.yaml")
	if err := os.WriteFile(path, []byte(testBundle), 0o600); err != nil {
		t.Fatal(err)
	}
	l := &Loader{lkgPath: path}
	if err := l.LoadLastKnownGood(); err != nil {
		t.Fatal(err)
	}
	if l.Current() == nil || l.Current().Version != "2" {
		t.Fatalf("current = %+v", l.Current())
	}
}
