package admin

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"
)

// scopedTokenTestStore builds a store with all three scoped endpoints wired to
// working (in-memory) adapters so a valid token produces a non-401 response.
func scopedTokenTestStore() *Store {
	s := New(nil)
	s.SetTraces(&fakeTraceStore{})
	s.SetContentStore(&fakeContentStore{})
	s.SetCredentialStore(&fakeCredStore{})
	s.SetRequestLogStore(&fakeRequestLogs{})
	s.SetKEK(bytes.Repeat([]byte{5}, 32))
	return s
}

func tokenRequest(t *testing.T, h http.Handler, method, path, body, token string) *httptest.ResponseRecorder {
	t.Helper()
	var reader *bytes.Reader
	if body == "" {
		reader = bytes.NewReader(nil)
	} else {
		reader = bytes.NewReader([]byte(body))
	}
	req := httptest.NewRequest(method, path, reader)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestScopedServiceTokensPerEndpoint(t *testing.T) {
	s := scopedTokenTestStore()
	s.SetControlToken([]byte("main-token"))
	s.SetScopeTokens([]byte("bundle-token"), []byte("credential-token"), []byte("ingest-token"))
	h := s.Handler(edSigner{})

	endpoints := []struct {
		name               string
		method, path, body string
		valid              string
	}{
		{"bundles", http.MethodGet, "/api/v1/gateway/bundles", "", "bundle-token"},
		{"credentials", http.MethodGet, "/api/v1/gateway/internal/credentials/openai", "", "credential-token"},
		{"ingest-traces", http.MethodPost, "/api/v1/gateway/ingest/traces", `{"items":[]}`, "ingest-token"},
		{"ingest-request-log", http.MethodPost, "/api/v1/gateway/ingest/request-log", `{"items":[]}`, "ingest-token"},
	}
	tokens := []string{"main-token", "bundle-token", "credential-token", "ingest-token", "wrong-token"}
	for _, ep := range endpoints {
		for _, token := range tokens {
			rec := tokenRequest(t, h, ep.method, ep.path, ep.body, token)
			if token == ep.valid {
				if rec.Code == http.StatusUnauthorized {
					t.Fatalf("%s: 正确 token 不应返回 401 (%s)", ep.name, rec.Body.String())
				}
				continue
			}
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("%s: token %q 应返回 401，得到 %d %s", ep.name, token, rec.Code, rec.Body.String())
			}
			if bytes.Contains(rec.Body.Bytes(), []byte(ep.valid)) {
				t.Fatalf("%s: 401 响应泄露了 token 细节", ep.name)
			}
		}
	}
}

func TestScopedTokenValidationPreventsCrossScope(t *testing.T) {
	s := scopedTokenTestStore()
	s.SetControlToken([]byte("main-token"))
	s.SetScopeTokens([]byte("bundle-token"), []byte("credential-token"), []byte("ingest-token"))
	h := s.Handler(edSigner{})

	// A credential token must not read bundles or ingest traces, and vice versa.
	if rec := tokenRequest(t, h, http.MethodGet, "/api/v1/gateway/bundles", "", "credential-token"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("credential token 读取 bundles = %d", rec.Code)
	}
	if rec := tokenRequest(t, h, http.MethodPost, "/api/v1/gateway/ingest/traces", `{"items":[]}`, "bundle-token"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("bundle token 写入 ingest = %d", rec.Code)
	}
	// The legacy main token no longer reaches scoped endpoints once a scoped
	// token is configured.
	if rec := tokenRequest(t, h, http.MethodPost, "/api/v1/gateway/ingest/traces", `{"items":[]}`, "main-token"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("主 token 在已配置 ingest token 后仍可写入 = %d", rec.Code)
	}
}

func TestMainTokenFallbackWhenScopesUnset(t *testing.T) {
	s := scopedTokenTestStore()
	s.SetControlToken([]byte("main-token"))
	h := s.Handler(edSigner{})

	for _, req := range []struct {
		method, path, body string
	}{
		{http.MethodGet, "/api/v1/gateway/bundles", ""},
		{http.MethodGet, "/api/v1/gateway/internal/credentials/openai", ""},
		{http.MethodPost, "/api/v1/gateway/ingest/traces", `{"items":[]}`},
	} {
		if rec := tokenRequest(t, h, req.method, req.path, req.body, "main-token"); rec.Code == http.StatusUnauthorized {
			t.Fatalf("%s: 未配置 scope token 时主 token 应有效 (%s)", req.path, rec.Body.String())
		}
		if rec := tokenRequest(t, h, req.method, req.path, req.body, "other-token"); rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s: 错误 token 应返回 401，得到 %d", req.path, rec.Code)
		}
	}

	// With no token configured at all every endpoint rejects.
	empty := New(nil)
	empty.SetTraces(&fakeTraceStore{})
	eh := empty.Handler(edSigner{})
	if rec := tokenRequest(t, eh, http.MethodGet, "/api/v1/gateway/bundles", "", "any"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("未配置任何 token 时应返回 401，得到 %d", rec.Code)
	}
}

func TestScopeTokensLeaveOtherControlEndpointsOnMainToken(t *testing.T) {
	// SetScopeTokens must not change authorization for endpoints outside the
	// three scopes (the main control token still applies).
	s := New(nil)
	s.SetControlToken([]byte("main-token"))
	s.SetScopeTokens([]byte("bundle-token"), []byte("credential-token"), []byte("ingest-token"))
	if got := string(s.tokenFor(scopeControl)); got != "main-token" {
		t.Fatalf("scopeControl token = %q", got)
	}
}
