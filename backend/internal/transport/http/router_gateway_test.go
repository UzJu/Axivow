package httptransport

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/gateway/admin"
	"github.com/UzJu/Axivow/backend/internal/identity"
)

func TestGatewayRoutePermissionMapping(t *testing.T) {
	cases := []struct {
		method string
		path   string
		want   string
	}{
		{http.MethodGet, "/api/v1/gateway/keys", identity.PermGatewayRead},
		{http.MethodGet, "/api/v1/gateway/audit", identity.PermGatewayRead},
		{http.MethodGet, "/api/v1/gateway/traces", identity.PermGatewayRead},
		{http.MethodGet, "/api/v1/gateway/traces/t1", identity.PermGatewayRead},
		{http.MethodGet, "/api/v1/gateway/request-logs", identity.PermGatewayRead},
		// Captured plaintext bodies are stricter than metadata reads.
		{http.MethodGet, "/api/v1/gateway/request-logs/req-1", identity.PermGatewayBodyRead},
		// Availability metadata never returns captured plaintext.
		{http.MethodGet, "/api/v1/gateway/request-logs/req-1/metadata", identity.PermGatewayRead},
		{http.MethodGet, "/api/v1/gateway/audit/export", identity.PermGatewayRead},
		{http.MethodGet, "/api/v1/gateway/requests/req-1/events", identity.PermGatewayRead},
		{http.MethodGet, "/api/v1/gateway/traces/t1/content", identity.PermGatewayBodyRead},
		{http.MethodHead, "/api/v1/gateway/traces/t1/content", identity.PermGatewayBodyRead},
		// Non-GET keeps the original write mapping even on body paths.
		{http.MethodPost, "/api/v1/gateway/request-logs/req-1", identity.PermGatewayWrite},
		{http.MethodPut, "/api/v1/gateway/traces/t1/content", identity.PermGatewayWrite},
	}
	for _, c := range cases {
		if got := gatewayRoutePermission(c.method, c.path); got != c.want {
			t.Errorf("%s %s = %s, want %s", c.method, c.path, got, c.want)
		}
	}
}

// fakeIdentityStore implements only the methods the authenticate middleware
// calls; the embedded nil interface fails loudly if another method is reached.
type fakeIdentityStore struct {
	identity.Store
	user     identity.User
	csrfHash string
	apiKey   *identity.OpenAPIKey
}

func (f *fakeIdentityStore) AuthenticateOpenAPIKey(_ context.Context, _ string) (identity.OpenAPIKey, error) {
	if f.apiKey == nil {
		return identity.OpenAPIKey{}, identity.ErrInvalidOpenAPIKey
	}
	return *f.apiKey, nil
}

func (f *fakeIdentityStore) TouchOpenAPIKey(_ context.Context, _ string, _ time.Time) error {
	return nil
}

func (f *fakeIdentityStore) GetSession(_ context.Context, tokenHash string) (identity.Session, error) {
	return identity.Session{
		TokenHash:  tokenHash,
		UserID:     f.user.ID,
		OrgID:      f.user.OrganizationID,
		CSRFHash:   f.csrfHash,
		ExpiresAt:  time.Now().Add(time.Hour),
		LastSeenAt: time.Now(),
	}, nil
}

func (f *fakeIdentityStore) GetUser(_ context.Context, _, _ string) (identity.User, error) {
	return f.user, nil
}

func (f *fakeIdentityStore) TouchSession(_ context.Context, _ string, _ time.Time) error {
	return nil
}

// PermissionsForRole mirrors the database lookup with the built-in matrix so
// authenticate can resolve session permissions in tests.
func (f *fakeIdentityStore) PermissionsForRole(_ context.Context, _, role string) ([]string, error) {
	return identity.PermissionsFor(role), nil
}

func TestGatewayBodyReadRBAC(t *testing.T) {
	sessionCookie := &http.Cookie{Name: sessionCookieName, Value: "test-session"}
	adminReached := false
	gatewayAdmin := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		adminReached = true
		w.WriteHeader(http.StatusOK)
	})

	newRouterForRole := func(role string) http.Handler {
		return NewRouter(Options{
			Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
			Identity: &fakeIdentityStore{user: identity.User{
				ID:             "u1",
				OrganizationID: "org-1",
				Username:       "analyst",
				Role:           role,
			}},
			GatewayAdmin:    gatewayAdmin,
			SessionIdle:     time.Hour,
			SessionAbsolute: time.Hour,
		})
	}

	doGet := func(h http.Handler, path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.AddCookie(sessionCookie)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	// security_analyst has gateway:read but not gateway:body_read.
	analyst := newRouterForRole(identity.RoleSecurityAnalyst)
	for _, path := range []string{
		"/api/v1/gateway/request-logs/req-1",
		"/api/v1/gateway/traces/t1/content",
	} {
		adminReached = false
		if rec := doGet(analyst, path); rec.Code != http.StatusForbidden {
			t.Fatalf("%s：无 %s 应返回 403，得到 %d", path, identity.PermGatewayBodyRead, rec.Code)
		}
		if adminReached {
			t.Fatalf("%s：权限拒绝后不应进入 gateway admin handler", path)
		}
	}
	// Metadata reads keep working with gateway:read.
	adminReached = false
	if rec := doGet(analyst, "/api/v1/gateway/keys"); rec.Code != http.StatusOK || !adminReached {
		t.Fatalf("gateway:read 元数据读取 = %d reached=%v", rec.Code, adminReached)
	}

	// platform_admin owns gateway:body_read.
	admin := newRouterForRole(identity.RolePlatformAdmin)
	for _, path := range []string{
		"/api/v1/gateway/request-logs/req-1",
		"/api/v1/gateway/traces/t1/content",
	} {
		adminReached = false
		if rec := doGet(admin, path); rec.Code != http.StatusOK || !adminReached {
			t.Fatalf("%s：有 %s 应返回 200，得到 %d reached=%v", path, identity.PermGatewayBodyRead, rec.Code, adminReached)
		}
	}
}

// TestGatewayAPIKeyScopeAndActor verifies OpenAPI keys with gateway scopes pass
// the router's scope check and that the gateway admin sees an api_key actor
// instead of the client-supplied headers.
func TestGatewayAPIKeyScopeAndActor(t *testing.T) {
	key := &identity.OpenAPIKey{
		ID:             "ak1",
		OrganizationID: "org-1",
		Name:           "ci-key",
		KeyID:          "25071b5292148717",
		Scopes:         []string{identity.PermGatewayRead},
	}
	store := &fakeIdentityStore{apiKey: key}
	var got http.Header
	reached := false
	gatewayAdmin := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached = true
		got = r.Header.Clone()
		w.WriteHeader(http.StatusOK)
	})
	router := NewRouter(Options{
		Logger:          slog.New(slog.NewTextHandler(io.Discard, nil)),
		Identity:        store,
		GatewayAdmin:    gatewayAdmin,
		SessionIdle:     time.Hour,
		SessionAbsolute: time.Hour,
	})
	token := "axo_" + key.KeyID + "_" + strings.Repeat("a", 64)
	do := func(method, path string) *httptest.ResponseRecorder {
		reached = false
		req := httptest.NewRequest(method, path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		// A client attempt to forge the internal actor headers must be overwritten.
		req.Header.Set(admin.ActorTypeHeader, "user")
		req.Header.Set(admin.ActorIDHeader, "attacker")
		req.Header.Set(admin.ActorNameHeader, "mallory")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	if rec := do(http.MethodGet, "/api/v1/gateway/keys"); rec.Code != http.StatusOK || !reached {
		t.Fatalf("gateway:read 密钥读取 = %d reached=%v body=%s", rec.Code, reached, rec.Body.String())
	}
	if v := got.Get(admin.ActorTypeHeader); v != admin.ActorKindAPIKey {
		t.Fatalf("actor type = %q, 期望 api_key", v)
	}
	if v := got.Get(admin.ActorIDHeader); v != "ak1" {
		t.Fatalf("actor id = %q, 期望 ak1", v)
	}
	if v := got.Get(admin.ActorNameHeader); v != "ci-key" {
		t.Fatalf("actor name = %q, 期望 ci-key", v)
	}

	// Body reads need gateway:body_read, writes need gateway:write.
	if rec := do(http.MethodGet, "/api/v1/gateway/request-logs/req-1"); rec.Code != http.StatusForbidden || reached {
		t.Fatalf("无 gateway:body_read 读取正文 = %d reached=%v", rec.Code, reached)
	}
	if rec := do(http.MethodPost, "/api/v1/gateway/keys"); rec.Code != http.StatusForbidden || reached {
		t.Fatalf("无 gateway:write 创建 Key = %d reached=%v", rec.Code, reached)
	}

	store.apiKey = &identity.OpenAPIKey{
		ID:             "ak2",
		OrganizationID: "org-1",
		Name:           "body-reader",
		KeyID:          "25071b5292148717",
		Scopes:         []string{identity.PermGatewayBodyRead},
	}
	if rec := do(http.MethodGet, "/api/v1/gateway/request-logs/req-1"); rec.Code != http.StatusOK || !reached {
		t.Fatalf("有 gateway:body_read 读取正文 = %d reached=%v", rec.Code, reached)
	}
	if v := got.Get(admin.ActorTypeHeader); v != admin.ActorKindAPIKey {
		t.Fatalf("actor type = %q, 期望 api_key", v)
	}
}
