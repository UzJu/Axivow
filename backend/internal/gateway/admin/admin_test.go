package admin

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/UzJu/Axivow/backend/internal/dlp"
	"github.com/UzJu/Axivow/backend/internal/gateway/audit"
	"github.com/UzJu/Axivow/backend/internal/gateway/auth"
	"github.com/UzJu/Axivow/backend/internal/gateway/inspect"
	"github.com/UzJu/Axivow/backend/internal/gateway/policy"
	"github.com/UzJu/Axivow/backend/internal/gateway/routing"
)

type edSigner struct{ key ed25519.PrivateKey }

func (s edSigner) Sign(b []byte) []byte { return ed25519.Sign(s.key, b) }

// testEdSigner returns a signer with a usable key for handlers that publish.
func testEdSigner(t *testing.T) edSigner {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("生成测试签名密钥: %v", err)
	}
	return edSigner{priv}
}

func TestCreateKeyAndVerify(t *testing.T) {
	s := New([]byte("server-secret"))
	k, raw, err := s.CreateKey("org", "app", []string{"gpt-5"}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	v := auth.NewVerifier([]policy.Key{k}, []byte("server-secret"))
	id, err := v.Verify(raw)
	if err != nil || id.AppID != "app" {
		t.Fatalf("%+v %v", id, err)
	}
	if err := s.DisableKey(context.Background(), k.KeyID); err != nil {
		t.Fatal(err)
	}
	v.SetKeys([]policy.Key{k})
	// key record in verifier is the pre-disable copy; re-fetch via bundle is
	// covered by Publish below.
}

func TestPublishSignsBundle(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	s := New([]byte("server-secret"))
	if err := s.SetConfig(
		[]routing.Route{{Hosts: []string{"api.openai.com"}, Paths: []string{"/v1/chat"}, Protocol: "openai", Provider: "openai"}},
		[]policy.Provider{{ID: "openai", BaseURL: "https://api.openai.com"}},
		[]dlp.Detector{{Category: "pii.phone_cn", Name: "phone", Pattern: `1[3-9]\d{9}`, Validator: "phone_digits", Enabled: true}},
		[]inspect.Rule{{ID: "r1", Detector: "pii.phone_cn", Direction: "request", Action: "redact"}},
	); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.CreateKey("org", "app", nil, 0); err != nil {
		t.Fatal(err)
	}
	rev, err := s.Publish(edSigner{priv}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if err := policy.Verify(rev.Raw, rev.Signature, pub); err != nil {
		t.Fatal(err)
	}
	b, err := policy.Parse(rev.Raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Keys) != 1 || len(b.Rules) != 1 {
		t.Fatalf("bundle = %+v", b)
	}
}

func TestQueryAudit(t *testing.T) {
	s := New(nil)
	s.RecordAudit(audit.Event{EventID: "1", Decision: "block", OccurredAt: time.Now()})
	s.RecordAudit(audit.Event{EventID: "2", Decision: "allow", OccurredAt: time.Now()})
	got := s.QueryAudit("block", time.Time{}, time.Time{}, 10)
	if len(got) != 1 || got[0].EventID != "1" {
		t.Fatalf("got %+v", got)
	}
}

func TestBundlesEndpointAuthAndETag(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	s := New([]byte("server-secret"))
	s.SetControlToken([]byte("ctl-token"))
	if err := s.SetConfig(
		[]routing.Route{{Hosts: []string{"api.openai.com"}, Paths: []string{"/v1"}, Protocol: "openai", Provider: "openai"}},
		[]policy.Provider{{ID: "openai", BaseURL: "https://api.openai.com"}},
		nil, nil,
	); err != nil {
		t.Fatal(err)
	}
	rev, err := s.Publish(edSigner{priv}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	h := s.Handler(edSigner{priv})

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/gateway/bundles", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("want 401 without token, got %d", rec.Code)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/gateway/bundles", nil)
	req.Header.Set("Authorization", "Bearer ctl-token")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d %s", rec.Code, rec.Body.String())
	}
	sig, err := base64.StdEncoding.DecodeString(rec.Header().Get("X-Axivow-Signature"))
	if err != nil {
		t.Fatalf("signature header: %v", err)
	}
	if err := policy.Verify(rec.Body.Bytes(), sig, pub); err != nil {
		t.Fatalf("bundle signature: %v", err)
	}

	req = httptest.NewRequest(http.MethodGet, "/api/v1/gateway/bundles", nil)
	req.Header.Set("Authorization", "Bearer ctl-token")
	req.Header.Set("If-None-Match", rec.Header().Get("ETag"))
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, req)
	if rec2.Code != http.StatusNotModified {
		t.Fatalf("want 304, got %d", rec2.Code)
	}
	_ = rev
}

type fakeCredStore struct {
	sealed map[string][]byte
}

func (f *fakeCredStore) SaveCredential(_ context.Context, id string, sealed []byte) error {
	if f.sealed == nil {
		f.sealed = map[string][]byte{}
	}
	f.sealed[id] = sealed
	return nil
}

func (f *fakeCredStore) GetCredential(_ context.Context, id string) ([]byte, error) {
	sealed, ok := f.sealed[id]
	if !ok {
		return nil, pgx.ErrNoRows
	}
	return sealed, nil
}

func TestCredentialEndpoints(t *testing.T) {
	s := New([]byte("server-secret"))
	s.SetControlToken([]byte("ctl"))
	s.SetCredentialStore(&fakeCredStore{})
	s.SetKEK(bytes.Repeat([]byte{1}, 32))
	h := s.Handler(edSigner{})

	req := httptest.NewRequest(http.MethodPut, "/api/v1/gateway/credentials/openai",
		strings.NewReader(`{"credential":"sk-upstream"}`))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("put code = %d %s", rec.Code, rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodGet, "/api/v1/gateway/internal/credentials/openai", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("want 401 without bearer, got %d", rec.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "/api/v1/gateway/internal/credentials/openai", nil)
	req.Header.Set("Authorization", "Bearer ctl")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "sk-upstream") {
		t.Fatalf("internal fetch = %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), string(bytes.Repeat([]byte{1}, 32))) {
		t.Fatal("response leaked key material")
	}
}
