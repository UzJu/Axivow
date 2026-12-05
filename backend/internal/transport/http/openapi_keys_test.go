package httptransport

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/audit"
	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/storage/postgres"
)

var openAPIKeySecretPattern = regexp.MustCompile(`^axo_[0-9a-f]{16}_[0-9a-f]{64}$`)

// newOpenAPIKeyAdmin 创建一个无强制改密的 platform_admin，避免使用 bootstrap
// admin（其 must_change_password=true 会挡住所有业务路由）。
func newOpenAPIKeyAdmin(t *testing.T, store *postgres.Store) (string, identity.User) {
	t.Helper()
	ctx := context.Background()
	org, err := store.GetOrganization(ctx)
	if err != nil {
		t.Fatalf("GetOrganization: %v", err)
	}
	hash, err := identity.HashPassword("123456")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	user, err := store.CreateUser(ctx, org.ID, identity.CreateUser{
		Username: "key-admin", DisplayName: "密钥管理员", Role: identity.RolePlatformAdmin, PasswordHash: hash,
	})
	if err != nil {
		t.Fatalf("CreateUser(key-admin): %v", err)
	}
	return org.ID, user
}

func doOpenAPIKeyRequest(t *testing.T, handler http.Handler, method, path, body string,
	cookie *http.Cookie, csrf, bearer string) *httptest.ResponseRecorder {
	t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, reader)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	if csrf != "" {
		req.Header.Set("X-CSRF-Token", csrf)
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

// createOpenAPIKeyForTest 通过会话创建密钥并返回完整响应（含一次性 secret）。
func createOpenAPIKeyForTest(t *testing.T, handler http.Handler, cookie *http.Cookie, csrf, name string,
	scopes []string) openAPIKeyCreateResponse {
	t.Helper()
	payload, err := json.Marshal(map[string]any{"name": name, "scopes": scopes})
	if err != nil {
		t.Fatalf("Marshal 创建请求: %v", err)
	}
	rec := doOpenAPIKeyRequest(t, handler, http.MethodPost, "/api/v1/openapi-keys",
		string(payload), cookie, csrf, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("创建密钥 status=%d body=%s", rec.Code, rec.Body.String())
	}
	var resp openAPIKeyCreateResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("解析创建响应: %v body=%s", err, rec.Body.String())
	}
	return resp
}

func errorCode(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var body struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("解析错误响应: %v body=%s", err, rec.Body.String())
	}
	return body.Code
}

func TestOpenAPIKeyCreateReturnsSecretOnce(t *testing.T) {
	handler, store, _ := newTestServer(t)
	newOpenAPIKeyAdmin(t, store)
	cookie, csrf := loginForTest(t, handler, "key-admin", "123456")

	resp := createOpenAPIKeyForTest(t, handler, cookie, csrf, "ci", []string{"endpoints:read"})
	if !openAPIKeySecretPattern.MatchString(resp.Secret) {
		t.Fatalf("secret 格式不符: %q", resp.Secret)
	}
	if resp.Key.Prefix != "axo_"+resp.Key.KeyID+"_" || !strings.HasPrefix(resp.Secret, resp.Key.Prefix) {
		t.Fatalf("prefix=%q key_id=%q secret=%q 不一致", resp.Key.Prefix, resp.Key.KeyID, resp.Secret)
	}
	if resp.Key.ID == "" || len(resp.Key.Scopes) != 1 || resp.Key.Scopes[0] != "endpoints:read" {
		t.Fatalf("创建响应字段不完整: %+v", resp.Key)
	}
	if resp.Key.Disabled {
		t.Fatal("新密钥不应处于禁用状态")
	}

	// 列表只返回元数据，绝不返回 secret 或 secret_hash。
	rec := doOpenAPIKeyRequest(t, handler, http.MethodGet, "/api/v1/openapi-keys", "", cookie, "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("列表 status=%d body=%s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if strings.Contains(body, resp.Secret) {
		t.Fatalf("列表响应泄露了 secret: %s", body)
	}
	if strings.Contains(body, "secret") {
		t.Fatalf("列表响应包含 secret 字段: %s", body)
	}
	var list struct {
		Items      []map[string]any `json:"items"`
		NextCursor any              `json:"next_cursor"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("解析列表: %v", err)
	}
	if len(list.Items) != 1 || list.Items[0]["id"] != resp.Key.ID {
		t.Fatalf("列表内容不符: %s", body)
	}
}

func TestOpenAPIKeyBearerAuthAndScope(t *testing.T) {
	handler, store, _ := newTestServer(t)
	newOpenAPIKeyAdmin(t, store)
	cookie, csrf := loginForTest(t, handler, "key-admin", "123456")
	resp := createOpenAPIKeyForTest(t, handler, cookie, csrf, "reader", []string{"endpoints:read"})

	// 有 endpoints:read scope 时可读取端点。
	rec := doOpenAPIKeyRequest(t, handler, http.MethodGet, "/api/v1/endpoints", "", nil, "", resp.Secret)
	if rec.Code != http.StatusOK {
		t.Fatalf("密钥读取端点 status=%d body=%s", rec.Code, rec.Body.String())
	}
	// 没有 users:read scope 时精确拒绝。
	rec = doOpenAPIKeyRequest(t, handler, http.MethodGet, "/api/v1/users", "", nil, "", resp.Secret)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("密钥读取用户 status=%d，期望 403 body=%s", rec.Code, rec.Body.String())
	}

	// secret 错误、密钥不存在都折叠为 401 invalid_api_key。
	badSecret := resp.Key.Prefix + strings.Repeat("0", 64)
	rec = doOpenAPIKeyRequest(t, handler, http.MethodGet, "/api/v1/endpoints", "", nil, "", badSecret)
	if rec.Code != http.StatusUnauthorized || errorCode(t, rec) != "invalid_api_key" {
		t.Fatalf("错误 secret status=%d code=%s，期望 401 invalid_api_key", rec.Code, errorCode(t, rec))
	}
	rec = doOpenAPIKeyRequest(t, handler, http.MethodGet, "/api/v1/endpoints", "", nil, "", "axo_not-a-key")
	if rec.Code != http.StatusUnauthorized || errorCode(t, rec) != "invalid_api_key" {
		t.Fatalf("格式错误密钥 status=%d，期望 401", rec.Code)
	}

	// 成功鉴权会尽力更新 last_used_at。
	rec = doOpenAPIKeyRequest(t, handler, http.MethodGet, "/api/v1/openapi-keys/"+resp.Key.ID, "", cookie, "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("查询密钥 status=%d body=%s", rec.Code, rec.Body.String())
	}
	var key openAPIKeyJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &key); err != nil {
		t.Fatalf("解析密钥: %v", err)
	}
	if key.LastUsedAt == nil {
		t.Fatal("成功鉴权后 last_used_at 应被更新")
	}
}

func TestOpenAPIKeyDisabledExpiredDeletedRejected(t *testing.T) {
	handler, store, _ := newTestServer(t)
	newOpenAPIKeyAdmin(t, store)
	cookie, csrf := loginForTest(t, handler, "key-admin", "123456")

	// 禁用。
	disabled := createOpenAPIKeyForTest(t, handler, cookie, csrf, "disabled", []string{"endpoints:read"})
	rec := doOpenAPIKeyRequest(t, handler, http.MethodPatch, "/api/v1/openapi-keys/"+disabled.Key.ID,
		`{"disabled":true}`, cookie, csrf, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("禁用密钥 status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = doOpenAPIKeyRequest(t, handler, http.MethodGet, "/api/v1/endpoints", "", nil, "", disabled.Secret)
	if rec.Code != http.StatusUnauthorized || errorCode(t, rec) != "invalid_api_key" {
		t.Fatalf("禁用后 status=%d，期望 401 invalid_api_key", rec.Code)
	}

	// 过期：PATCH 把过期时间设到过去（契约允许，等价于立即过期）。
	expired := createOpenAPIKeyForTest(t, handler, cookie, csrf, "expired", []string{"endpoints:read"})
	past := time.Now().Add(-time.Minute).UTC().Format(time.RFC3339)
	rec = doOpenAPIKeyRequest(t, handler, http.MethodPatch, "/api/v1/openapi-keys/"+expired.Key.ID,
		`{"expires_at":"`+past+`"}`, cookie, csrf, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("设置过期时间 status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = doOpenAPIKeyRequest(t, handler, http.MethodGet, "/api/v1/endpoints", "", nil, "", expired.Secret)
	if rec.Code != http.StatusUnauthorized || errorCode(t, rec) != "invalid_api_key" {
		t.Fatalf("过期后 status=%d，期望 401 invalid_api_key", rec.Code)
	}

	// 删除。
	deleted := createOpenAPIKeyForTest(t, handler, cookie, csrf, "deleted", []string{"endpoints:read"})
	rec = doOpenAPIKeyRequest(t, handler, http.MethodDelete, "/api/v1/openapi-keys/"+deleted.Key.ID, "", cookie, csrf, "")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("删除密钥 status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = doOpenAPIKeyRequest(t, handler, http.MethodGet, "/api/v1/endpoints", "", nil, "", deleted.Secret)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("删除后 status=%d，期望 401", rec.Code)
	}
}

func TestOpenAPIKeyPatchScopesDisabledAndClearExpiry(t *testing.T) {
	handler, store, _ := newTestServer(t)
	newOpenAPIKeyAdmin(t, store)
	cookie, csrf := loginForTest(t, handler, "key-admin", "123456")

	payload, _ := json.Marshal(map[string]any{
		"name":       "patchable",
		"scopes":     []string{"endpoints:read"},
		"expires_at": time.Now().Add(24 * time.Hour).UTC().Format(time.RFC3339),
	})
	rec := doOpenAPIKeyRequest(t, handler, http.MethodPost, "/api/v1/openapi-keys", string(payload), cookie, csrf, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("创建带过期时间密钥 status=%d body=%s", rec.Code, rec.Body.String())
	}
	var created openAPIKeyCreateResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("解析创建响应: %v", err)
	}
	if created.Key.ExpiresAt == nil {
		t.Fatal("创建时应设置 expires_at")
	}

	// 更新 scopes 与 disabled；未提供 name 保持不变。
	rec = doOpenAPIKeyRequest(t, handler, http.MethodPatch, "/api/v1/openapi-keys/"+created.Key.ID,
		`{"scopes":["assets:read","endpoints:read"],"disabled":true}`, cookie, csrf, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH status=%d body=%s", rec.Code, rec.Body.String())
	}
	var patched openAPIKeyJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &patched); err != nil {
		t.Fatalf("解析 PATCH 响应: %v", err)
	}
	if len(patched.Scopes) != 2 || patched.Scopes[0] != "assets:read" || patched.Scopes[1] != "endpoints:read" {
		t.Fatalf("scopes 未更新: %v", patched.Scopes)
	}
	if !patched.Disabled {
		t.Fatal("disabled 未更新")
	}
	if patched.Name != "patchable" {
		t.Fatalf("省略 name 时应保持不变，实际 %q", patched.Name)
	}

	// 显式 expires_at:null 清除过期时间，并恢复启用。
	rec = doOpenAPIKeyRequest(t, handler, http.MethodPatch, "/api/v1/openapi-keys/"+created.Key.ID,
		`{"expires_at":null,"disabled":false}`, cookie, csrf, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("清除过期时间 status=%d body=%s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &patched); err != nil {
		t.Fatalf("解析 PATCH 响应: %v", err)
	}
	if patched.ExpiresAt != nil {
		t.Fatalf("expires_at 应为 null，实际 %v", patched.ExpiresAt)
	}
	if patched.Disabled {
		t.Fatal("disabled 应为 false")
	}
	// 未提供 scopes 的 PATCH 必须保留原权限范围，不能被 NULL/空数组覆盖。
	if len(patched.Scopes) != 2 || patched.Scopes[0] != "assets:read" || patched.Scopes[1] != "endpoints:read" {
		t.Fatalf("省略 scopes 时应保留原值，实际 %v", patched.Scopes)
	}
}

func TestOpenAPIKeyScopeEscalationRejected(t *testing.T) {
	handler, store, _ := newTestServer(t)
	newOpenAPIKeyAdmin(t, store)
	cookie, csrf := loginForTest(t, handler, "key-admin", "123456")

	// 会话调用者可以创建任意已注册权限（platform_admin 拥有全部），
	// 这里构造一个有限的、可写 openapi_keys 的密钥用于越权测试。
	limited := createOpenAPIKeyForTest(t, handler, cookie, csrf, "limited",
		[]string{"openapi_keys:write", "endpoints:read"})

	// API key 创建超出自身 scope 的密钥 -> 400 invalid_scope。
	escalate, _ := json.Marshal(map[string]any{"name": "escalated", "scopes": []string{"users:write"}})
	rec := doOpenAPIKeyRequest(t, handler, http.MethodPost, "/api/v1/openapi-keys",
		string(escalate), nil, "", limited.Secret)
	if rec.Code != http.StatusBadRequest || errorCode(t, rec) != "invalid_scope" {
		t.Fatalf("越权创建 status=%d code=%s，期望 400 invalid_scope body=%s",
			rec.Code, errorCode(t, rec), rec.Body.String())
	}

	// API key PATCH 越权 scopes 同样拒绝。
	rec = doOpenAPIKeyRequest(t, handler, http.MethodPatch, "/api/v1/openapi-keys/"+limited.Key.ID,
		`{"scopes":["users:write"]}`, nil, "", limited.Secret)
	if rec.Code != http.StatusBadRequest || errorCode(t, rec) != "invalid_scope" {
		t.Fatalf("越权 PATCH status=%d code=%s，期望 400 invalid_scope", rec.Code, errorCode(t, rec))
	}

	// 未注册的权限码即使会话调用者拥有全部权限也拒绝。
	unknown, _ := json.Marshal(map[string]any{"name": "unknown", "scopes": []string{"definitely:not_registered"}})
	rec = doOpenAPIKeyRequest(t, handler, http.MethodPost, "/api/v1/openapi-keys",
		string(unknown), cookie, csrf, "")
	if rec.Code != http.StatusBadRequest || errorCode(t, rec) != "invalid_scope" {
		t.Fatalf("未知 scope status=%d code=%s，期望 400 invalid_scope", rec.Code, errorCode(t, rec))
	}
}

func TestOpenAPIKeySessionOnlyRoutesAndNoCSRF(t *testing.T) {
	handler, store, _ := newTestServer(t)
	newOpenAPIKeyAdmin(t, store)
	cookie, csrf := loginForTest(t, handler, "key-admin", "123456")
	key := createOpenAPIKeyForTest(t, handler, cookie, csrf, "sessionless",
		[]string{"openapi_keys:read", "openapi_keys:write"})

	// /auth/me 是会话专属路由，API key 必须被拒绝。
	rec := doOpenAPIKeyRequest(t, handler, http.MethodGet, "/api/v1/auth/me", "", nil, "", key.Secret)
	if rec.Code != http.StatusForbidden || errorCode(t, rec) != "api_key_not_allowed" {
		t.Fatalf("API key 访问 /auth/me status=%d code=%s，期望 403 api_key_not_allowed body=%s",
			rec.Code, errorCode(t, rec), rec.Body.String())
	}

	// API key 的 PATCH 不需要 X-CSRF-Token。
	rec = doOpenAPIKeyRequest(t, handler, http.MethodPatch, "/api/v1/openapi-keys/"+key.Key.ID,
		`{"description":"updated by api key"}`, nil, "", key.Secret)
	if rec.Code != http.StatusOK {
		t.Fatalf("API key PATCH 无 CSRF status=%d body=%s", rec.Code, rec.Body.String())
	}
	var updated openAPIKeyJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &updated); err != nil {
		t.Fatalf("解析 PATCH 响应: %v", err)
	}
	if updated.Description != "updated by api key" {
		t.Fatalf("description 未更新: %q", updated.Description)
	}

	// API key 自身调用时审计 ActorType=api_key、ActorID=密钥内部 id，且 diff 不含 secret。
	org, err := store.GetOrganization(context.Background())
	if err != nil {
		t.Fatalf("GetOrganization: %v", err)
	}
	records, _, err := store.ListAuditRecords(context.Background(), org.ID, audit.Filter{
		Action: "openapi_key.update", Limit: 10,
	})
	if err != nil {
		t.Fatalf("ListAuditRecords: %v", err)
	}
	found := false
	for _, record := range records {
		if record.TargetID != key.Key.ID {
			continue
		}
		found = true
		if record.ActorType != "api_key" || record.ActorID != key.Key.ID {
			t.Fatalf("API key 审计身份错误: actor_type=%q actor_id=%q", record.ActorType, record.ActorID)
		}
		diff, _ := json.Marshal(record.Diff)
		if strings.Contains(string(diff), key.Secret) || strings.Contains(string(diff), "secret") {
			t.Fatalf("审计 diff 泄露 secret: %s", diff)
		}
	}
	if !found {
		t.Fatal("未找到 openapi_key.update 审计记录")
	}
}

func TestOpenAPIKeyNameConflict(t *testing.T) {
	handler, store, _ := newTestServer(t)
	newOpenAPIKeyAdmin(t, store)
	cookie, csrf := loginForTest(t, handler, "key-admin", "123456")

	createOpenAPIKeyForTest(t, handler, cookie, csrf, "dup", []string{"endpoints:read"})
	second := createOpenAPIKeyForTest(t, handler, cookie, csrf, "dup2", []string{"endpoints:read"})

	payload, _ := json.Marshal(map[string]any{"name": "dup", "scopes": []string{"endpoints:read"}})
	rec := doOpenAPIKeyRequest(t, handler, http.MethodPost, "/api/v1/openapi-keys",
		string(payload), cookie, csrf, "")
	if rec.Code != http.StatusConflict || errorCode(t, rec) != "name_taken" {
		t.Fatalf("同名创建 status=%d code=%s，期望 409 name_taken", rec.Code, errorCode(t, rec))
	}

	// PATCH 改名冲突同样 409。
	rec = doOpenAPIKeyRequest(t, handler, http.MethodPatch, "/api/v1/openapi-keys/"+second.Key.ID,
		`{"name":"dup"}`, cookie, csrf, "")
	if rec.Code != http.StatusConflict || errorCode(t, rec) != "name_taken" {
		t.Fatalf("同名 PATCH status=%d code=%s，期望 409 name_taken", rec.Code, errorCode(t, rec))
	}
}
