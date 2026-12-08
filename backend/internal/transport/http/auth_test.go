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
	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/storage/postgres"
)

func newTestServer(t *testing.T) (http.Handler, *postgres.Store, postgres.Config) {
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
	if _, err := db.ExecContext(ctx, `DROP SCHEMA IF EXISTS sandbox CASCADE; DROP SCHEMA public CASCADE; CREATE SCHEMA public;`); err != nil {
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
	store.ConfigureSessionMemory(true, "redacted_excerpt")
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

	return NewRouter(Options{
		Logger:              slog.New(slog.NewTextHandler(io.Discard, nil)),
		Identity:            store,
		Inventory:           store,
		Assets:              store,
		Policies:            store,
		Runtime:             store,
		Assessments:         store,
		SessionIdle:         30 * time.Minute,
		SessionAbsolute:     12 * time.Hour,
		EnrollmentTTL:       15 * time.Minute,
		SkillUploadMaxBytes: 50 << 20,
		LoginMaxFailures:    5,
		LoginFailureWindow:  10 * time.Minute,
		LoginLockDuration:   15 * time.Minute,
	}), store, cfg
}

func TestSessionLogoutRevokesCookie(t *testing.T) {
	handler, _, _ := newTestServer(t)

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

// TestAgentEnrollIssuesTokenAndStoresOnlyHash covers the token contract end to
// end: enrollment returns a one-time token, the database holds only its
// SHA-256 hash, the token authenticates while live, and revocation both clears
// the hash and makes the token return 401.
func TestAgentEnrollIssuesTokenAndStoresOnlyHash(t *testing.T) {
	handler, store, cfg := newTestServer(t)
	ctx := context.Background()

	org, err := store.GetOrganization(ctx)
	if err != nil {
		t.Fatalf("GetOrganization: %v", err)
	}
	admin, err := store.GetUserByUsername(ctx, org.ID, "admin")
	if err != nil {
		t.Fatalf("GetUserByUsername(admin): %v", err)
	}

	code, codeHash, err := identity.NewSessionToken()
	if err != nil {
		t.Fatalf("NewSessionToken: %v", err)
	}
	if _, err := store.CreateEnrollmentToken(ctx, org.ID, codeHash, "darwin", nil, time.Now().Add(15*time.Minute), admin.ID); err != nil {
		t.Fatalf("CreateEnrollmentToken: %v", err)
	}

	enroll := httptest.NewRequest(http.MethodPost, "/api/v1/agent/enroll",
		strings.NewReader(`{"os":"darwin","architecture":"arm64","agent_version":"0.1.0","hostname":"test-host"}`))
	enroll.Header.Set("Content-Type", "application/json")
	enroll.Header.Set("X-Enrollment-Code", code)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, enroll)
	if rec.Code != http.StatusCreated {
		t.Fatalf("注册 status=%d body=%s", rec.Code, rec.Body.String())
	}

	var resp map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("解析注册响应: %v", err)
	}
	for _, key := range []string{"endpoint_id", "installation_id", "agent_token", "policy_version"} {
		if _, ok := resp[key]; !ok {
			t.Fatalf("注册响应缺少 %q: %s", key, rec.Body.String())
		}
	}
	if _, ok := resp["client_certificate"]; ok {
		t.Fatal("注册响应不应再返回客户端证书")
	}
	if _, ok := resp["server_ca"]; ok {
		t.Fatal("注册响应不应再返回服务端 CA")
	}
	token, _ := resp["agent_token"].(string)
	if len(token) != 64 {
		t.Fatalf("agent_token 应为 32 字节 hex，实际长度 %d", len(token))
	}
	installationID, _ := resp["installation_id"].(string)
	endpointID, _ := resp["endpoint_id"].(string)

	db, err := sql.Open("pgx", cfg.DSN())
	if err != nil {
		t.Fatalf("打开测试库连接: %v", err)
	}
	defer db.Close()

	var stored sql.NullString
	if err := db.QueryRowContext(ctx,
		`SELECT token_hash FROM agent_installations WHERE installation_id = $1`, installationID,
	).Scan(&stored); err != nil {
		t.Fatalf("查询 token_hash: %v", err)
	}
	if !stored.Valid || stored.String != identity.HashToken(token) {
		t.Fatalf("token_hash 应为令牌的 SHA-256，实际 %q", stored.String)
	}
	if stored.String == token {
		t.Fatal("数据库不得存储令牌原文")
	}

	// The token authenticates while the endpoint is live.
	if _, err := store.GetAgentInstallationByToken(ctx, identity.HashToken(token)); err != nil {
		t.Fatalf("存活令牌应可认证: %v", err)
	}

	// Revocation clears the stored hash and the token stops authenticating.
	if err := store.SetEndpointStatus(ctx, org.ID, endpointID, inventory.EndpointRevoked); err != nil {
		t.Fatalf("SetEndpointStatus(revoked): %v", err)
	}
	if err := db.QueryRowContext(ctx,
		`SELECT token_hash FROM agent_installations WHERE installation_id = $1`, installationID,
	).Scan(&stored); err != nil {
		t.Fatalf("撤销后查询 token_hash: %v", err)
	}
	if stored.Valid {
		t.Fatalf("撤销后 token_hash 应被清空，实际 %q", stored.String)
	}
	if _, err := store.GetAgentInstallationByToken(ctx, identity.HashToken(token)); err == nil {
		t.Fatal("撤销后令牌不应再通过认证")
	}

	upload := httptest.NewRequest(http.MethodPut,
		"/api/v1/agent/skill-contents/"+strings.Repeat("a", 64), strings.NewReader("untrusted"))
	upload.Header.Set("Idempotency-Key", "test")
	upload.Header.Set("Authorization", "Bearer "+token)
	urec := httptest.NewRecorder()
	handler.ServeHTTP(urec, upload)
	if urec.Code != http.StatusUnauthorized {
		t.Fatalf("撤销后 Skill 上传 status=%d，期望 401", urec.Code)
	}
}
