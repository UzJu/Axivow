package admin

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/dlp"
	"github.com/UzJu/Axivow/backend/internal/gateway/inspect"
	"github.com/UzJu/Axivow/backend/internal/gateway/policy"
	"github.com/UzJu/Axivow/backend/internal/gateway/routing"
)

// countingSigner records how often the Store asked it to sign a bundle.
type countingSigner struct {
	edSigner
	calls atomic.Int64
}

func (s *countingSigner) Sign(b []byte) []byte {
	s.calls.Add(1)
	return s.edSigner.Sign(b)
}

// failingRevisionStore simulates a PostgreSQL revision write failure.
type failingRevisionStore struct{ err error }

func (f failingRevisionStore) SaveRevision(context.Context, Revision) error { return f.err }

func newCountingSigner(t *testing.T) *countingSigner {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("生成测试签名密钥: %v", err)
	}
	return &countingSigner{edSigner: edSigner{priv}}
}

func serve(t *testing.T, h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestCreateKeyPublishesImmediately(t *testing.T) {
	sig := newCountingSigner(t)
	s := New([]byte("server-secret"))
	h := s.Handler(sig)

	rec := serve(t, h, http.MethodPost, "/api/v1/gateway/keys", `{"tenant_id":"org","app_id":"app"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST keys = %d %s", rec.Code, rec.Body.String())
	}
	var created struct {
		Key       policy.Key `json:"key"`
		Published bool       `json:"published"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("解析创建响应: %v", err)
	}
	if created.Key.KeyID == "" || !created.Published {
		t.Fatalf("创建响应 = %+v", created)
	}
	if got := sig.calls.Load(); got != 1 {
		t.Fatalf("创建 key 后签名次数 = %d, want 1", got)
	}

	rec = serve(t, h, http.MethodGet, "/api/v1/gateway/policy/status", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET status = %d %s", rec.Code, rec.Body.String())
	}
	var st PublishStatus
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
		t.Fatalf("解析 status: %v", err)
	}
	if st.Version != "1" || st.Dirty || st.PublishedAt == nil {
		t.Fatalf("自动发布后 status = %+v", st)
	}
	if _, err := time.Parse(time.RFC3339, *st.PublishedAt); err != nil {
		t.Fatalf("published_at 不是 RFC3339: %q", *st.PublishedAt)
	}

	// A second key creates and publishes the next revision.
	rec = serve(t, h, http.MethodPost, "/api/v1/gateway/keys", `{"tenant_id":"org","app_id":"app-2"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("第二次 POST keys = %d %s", rec.Code, rec.Body.String())
	}
	st = s.PublishStatus(context.Background())
	if st.Version != "2" || sig.calls.Load() != 2 {
		t.Fatalf("第二次发布 status = %+v, calls = %d", st, sig.calls.Load())
	}
}

func TestDisableKeyPublishesImmediately(t *testing.T) {
	sig := newCountingSigner(t)
	s := New([]byte("server-secret"))
	h := s.Handler(sig)

	rec := serve(t, h, http.MethodPost, "/api/v1/gateway/keys", `{"tenant_id":"org","app_id":"app"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST keys = %d %s", rec.Code, rec.Body.String())
	}
	var created struct {
		Key policy.Key `json:"key"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("解析创建响应: %v", err)
	}

	rec = serve(t, h, http.MethodPost, "/api/v1/gateway/keys/"+created.Key.KeyID+"/disable", "")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("disable = %d %s", rec.Code, rec.Body.String())
	}
	if got := sig.calls.Load(); got != 2 {
		t.Fatalf("禁用 key 后签名次数 = %d, want 2", got)
	}
	st := s.PublishStatus(context.Background())
	if st.Version != "2" || st.Dirty || st.PublishedAt == nil {
		t.Fatalf("禁用后 status = %+v", st)
	}
}

func TestSetRoutesMarksDirtyUntilPublish(t *testing.T) {
	sig := newCountingSigner(t)
	s := New([]byte("server-secret"))
	h := s.Handler(sig)

	// Never published: empty version and null published_at.
	rec := serve(t, h, http.MethodGet, "/api/v1/gateway/policy/status", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET status = %d %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"version":""`) ||
		!strings.Contains(rec.Body.String(), `"published_at":null`) ||
		!strings.Contains(rec.Body.String(), `"dirty":false`) {
		t.Fatalf("未发布时 status = %s", rec.Body.String())
	}

	rec = serve(t, h, http.MethodPut, "/api/v1/gateway/routes",
		`{"items":[{"hosts":["api.openai.com"],"paths":["/v1"],"protocol":"openai","provider":"openai"}]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT routes = %d %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"dirty":true`) {
		t.Fatalf("PUT routes 响应未标记 dirty: %s", rec.Body.String())
	}
	if st := s.PublishStatus(context.Background()); !st.Dirty {
		t.Fatalf("SetRoutes 后 dirty = false")
	}

	rec = serve(t, h, http.MethodPut, "/api/v1/gateway/providers",
		`{"items":[{"id":"openai","base_url":"https://api.openai.com"}]}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"dirty":true`) {
		t.Fatalf("PUT providers = %d %s", rec.Code, rec.Body.String())
	}

	rec = serve(t, h, http.MethodPost, "/api/v1/gateway/policy/publish", "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("publish = %d %s", rec.Code, rec.Body.String())
	}
	st := s.PublishStatus(context.Background())
	if st.Version != "1" || st.Dirty || st.PublishedAt == nil {
		t.Fatalf("发布后 status = %+v", st)
	}
	if got := sig.calls.Load(); got != 1 {
		t.Fatalf("发布签名次数 = %d, want 1", got)
	}
}

func TestPublishFailureReturns500AndStaysDirty(t *testing.T) {
	sig := newCountingSigner(t)
	s := New([]byte("server-secret"))
	s.setRevisionStore(failingRevisionStore{err: errors.New("db down")})
	h := s.Handler(sig)

	if err := s.SetRoutes([]routing.Route{{Hosts: []string{"api.openai.com"}, Paths: []string{"/v1"}, Protocol: "openai", Provider: "openai"}}); err != nil {
		t.Fatalf("SetRoutes: %v", err)
	}
	rec := serve(t, h, http.MethodPost, "/api/v1/gateway/policy/publish", "")
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("publish 失败 = %d %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"error":"publish_failed"`) {
		t.Fatalf("publish 失败响应 = %s", rec.Body.String())
	}
	st := s.PublishStatus(context.Background())
	if !st.Dirty || st.Version != "" || st.PublishedAt != nil {
		t.Fatalf("发布失败后 status = %+v", st)
	}
}

func TestCreateKeyPublishFailureReturns500(t *testing.T) {
	sig := newCountingSigner(t)
	s := New([]byte("server-secret"))
	s.setRevisionStore(failingRevisionStore{err: errors.New("db down")})
	h := s.Handler(sig)

	rec := serve(t, h, http.MethodPost, "/api/v1/gateway/keys", `{"tenant_id":"org","app_id":"app"}`)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("key 创建 + 发布失败 = %d %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"error":"publish_failed"`) {
		t.Fatalf("失败响应 = %s", rec.Body.String())
	}

	s.mu.RLock()
	keyCount := len(s.keys)
	s.mu.RUnlock()
	if keyCount != 1 {
		t.Fatalf("发布失败后内存 key 数 = %d, want 1", keyCount)
	}
	if st := s.PublishStatus(context.Background()); !st.Dirty {
		t.Fatal("发布失败后 dirty = false")
	}
}

func TestDisableKeyPublishFailureReturns500(t *testing.T) {
	sig := newCountingSigner(t)
	s := New([]byte("server-secret"))
	key, _, err := s.CreateKey("org", "app", nil, 0)
	if err != nil {
		t.Fatalf("CreateKey: %v", err)
	}
	s.setRevisionStore(failingRevisionStore{err: errors.New("db down")})
	h := s.Handler(sig)

	rec := serve(t, h, http.MethodPost, "/api/v1/gateway/keys/"+key.KeyID+"/disable", "")
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("disable + 发布失败 = %d %s", rec.Code, rec.Body.String())
	}
	if rec.Code == http.StatusNoContent {
		t.Fatal("发布失败不得返回 204")
	}
	s.mu.RLock()
	disabled := s.keys[key.KeyID].Disabled
	s.mu.RUnlock()
	if !disabled {
		t.Fatal("禁用状态未写入内存")
	}
}

func TestPublishRequiresSigner(t *testing.T) {
	s := New([]byte("server-secret"))
	rec := serve(t, s.Handler(nil), http.MethodPost, "/api/v1/gateway/policy/publish", "")
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "signing_key_missing") {
		t.Fatalf("缺少 signer 时 publish = %d %s", rec.Code, rec.Body.String())
	}
}

func TestLoadPolicyDoesNotMarkDirty(t *testing.T) {
	s := New([]byte("server-secret"))
	s.SetPolicySource(func(context.Context) ([]dlp.Detector, []inspect.Rule, error) {
		return nil, nil, nil
	})
	if err := s.LoadPolicy(context.Background()); err != nil {
		t.Fatal(err)
	}
	if s.PublishStatus(context.Background()).Dirty {
		t.Fatal("startup policy load must not mark unpublished changes")
	}
	if err := s.RefreshPolicy(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !s.PublishStatus(context.Background()).Dirty {
		t.Fatal("explicit refresh should mark unpublished changes")
	}
}
