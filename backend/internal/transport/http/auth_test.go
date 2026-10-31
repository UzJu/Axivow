package httptransport

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/storage/postgres"
)

func newTestServer(t *testing.T) http.Handler {
	t.Helper()
	ctx := context.Background()
	cfg := postgres.Config{
		Host: "127.0.0.1", Port: 5432, Database: "axivow_test_http",
		User: "axivow", Password: "axivow_local_dev", SSLMode: "disable",
	}

	db, err := sql.Open("pgx", cfg.DSN())
	if err != nil {
		t.Fatalf("打开测试库连接: %v", err)
	}
	if err := db.PingContext(ctx); err != nil {
		t.Skipf("跳过：PostgreSQL 测试库不可用: %v", err)
	}
	if _, err := db.ExecContext(ctx, `DROP SCHEMA public CASCADE; CREATE SCHEMA public;`); err != nil {
		t.Fatalf("重置测试库: %v", err)
	}
	db.Close()

	if err := postgres.Migrate(cfg, "../../../migrations"); err != nil {
		t.Fatalf("迁移测试库: %v", err)
	}
	store, err := postgres.New(ctx, cfg)
	if err != nil {
		t.Fatalf("连接测试库: %v", err)
	}
	t.Cleanup(store.Close)

	// Bootstrap the default admin so login works.
	hash, err := identity.HashPassword("123456")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	roles := make([]identity.Role, 0, len(identity.BuiltinRoles))
	for name, perms := range identity.BuiltinRoles {
		roles = append(roles, identity.Role{Name: name, DisplayName: identity.RoleDisplayNames[name], Permissions: perms})
	}
	if err := store.Bootstrap(ctx,
		identity.Organization{ID: "00000000-0000-4000-8000-000000000001", Name: "default"},
		roles,
		identity.CreateUser{Username: "admin", DisplayName: "管理员", Role: identity.RolePlatformAdmin, PasswordHash: hash, MustChangePassword: true},
	); err != nil {
		t.Fatalf("Bootstrap: %v", err)
	}

	ca, err := identity.NewCA()
	if err != nil {
		t.Fatalf("NewCA: %v", err)
	}

	return NewRouter(Options{
		Logger:              slog.New(slog.NewTextHandler(io.Discard, nil)),
		Identity:            store,
		Inventory:           store,
		Assets:              store,
		Policies:            store,
		Runtime:             store,
		Assessments:         store,
		CA:                  ca,
		SessionIdle:         30 * time.Minute,
		SessionAbsolute:     12 * time.Hour,
		EnrollmentTTL:       15 * time.Minute,
		SkillUploadMaxBytes: 50 << 20,
		LoginMaxFailures:    5,
		LoginFailureWindow:  10 * time.Minute,
		LoginLockDuration:   15 * time.Minute,
	})
}

func TestSessionLogoutRevokesCookie(t *testing.T) {
	handler := newTestServer(t)

	// Login as the default admin.
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login",
		strings.NewReader(`{"username":"admin","password":"123456"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("登录 status=%d body=%s", rec.Code, rec.Body.String())
	}

	var token string
	for _, c := range rec.Result().Cookies() {
		if c.Name == sessionCookieName {
			token = c.Value
		}
	}
	if token == "" {
		t.Fatal("登录未设置会话 Cookie")
	}

	// The login response carries the CSRF token required by mutating requests.
	var login struct {
		CSRFToken string `json:"csrf_token"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &login); err != nil || login.CSRFToken == "" {
		t.Fatalf("登录响应缺少 csrf_token: body=%s err=%v", rec.Body.String(), err)
	}

	// Logout revokes the session and clears the cookie.
	logout := httptest.NewRequest(http.MethodPost, "/api/v1/auth/logout", nil)
	logout.AddCookie(&http.Cookie{Name: sessionCookieName, Value: token})
	logout.Header.Set("X-CSRF-Token", login.CSRFToken)
	rec2 := httptest.NewRecorder()
	handler.ServeHTTP(rec2, logout)
	if rec2.Code != http.StatusNoContent {
		t.Fatalf("登出 status=%d body=%s，期望 204", rec2.Code, rec2.Body.String())
	}

	// The revoked cookie must no longer authenticate.
	me := httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	me.AddCookie(&http.Cookie{Name: sessionCookieName, Value: token})
	rec3 := httptest.NewRecorder()
	handler.ServeHTTP(rec3, me)
	if rec3.Code != http.StatusUnauthorized {
		t.Fatalf("登出后 /me status=%d，期望 401", rec3.Code)
	}
}
