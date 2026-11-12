package httptransport

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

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
