package httptransport

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/audit"
	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/storage/postgres"
)

const assessmentSettingsOrgID = "00000000-0000-4000-8000-000000000001"

// newAssessmentSettingsUser creates an enabled account without the forced
// first-login password change so settings routes are reachable. The bootstrap
// admin keeps must_change_password=true and cannot exercise them directly.
func newAssessmentSettingsUser(t *testing.T, store *postgres.Store, username, role string) identity.User {
	t.Helper()
	hash, err := identity.HashPassword("123456")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	user, err := store.CreateUser(context.Background(), assessmentSettingsOrgID, identity.CreateUser{
		Username: username, DisplayName: username, Role: role, PasswordHash: hash,
	})
	if err != nil {
		t.Fatalf("CreateUser(%s): %v", username, err)
	}
	return user
}

// newAssessmentSettingsRouter mirrors newTestServer's wiring but lets a test
// toggle the sandbox Runner availability and reuses an existing store.
func newAssessmentSettingsRouter(store *postgres.Store, sandboxConfigured bool) http.Handler {
	return NewRouter(Options{
		Logger:              slog.New(slog.NewTextHandler(io.Discard, nil)),
		Identity:            store,
		Inventory:           store,
		Assets:              store,
		Policies:            store,
		Runtime:             store,
		Assessments:         store,
		SandboxConfigured:   sandboxConfigured,
		SessionIdle:         30 * time.Minute,
		SessionAbsolute:     12 * time.Hour,
		EnrollmentTTL:       15 * time.Minute,
		SkillUploadMaxBytes: 50 << 20,
		LoginMaxFailures:    5,
		LoginFailureWindow:  10 * time.Minute,
		LoginLockDuration:   15 * time.Minute,
	})
}

func loginAssessmentSettingsUser(t *testing.T, handler http.Handler, username string) (*http.Cookie, string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login",
		strings.NewReader(fmt.Sprintf(`{"username":%q,"password":"123456"}`, username)))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("login %s status=%d body=%s", username, rec.Code, rec.Body.String())
	}
	var payload struct {
		CSRFToken string `json:"csrf_token"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil || payload.CSRFToken == "" {
		t.Fatalf("login %s payload=%s err=%v", username, rec.Body.String(), err)
	}
	var session *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == sessionCookieName {
			session = c
		}
	}
	if session == nil {
		t.Fatalf("login %s did not set %s cookie", username, sessionCookieName)
	}
	return session, payload.CSRFToken
}

func doAssessmentSettingsRequest(t *testing.T, handler http.Handler, method, body string, cookie *http.Cookie, csrf string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, "/api/v1/skill-assessment-settings", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if cookie != nil {
		req.AddCookie(cookie)
	}
	if csrf != "" {
		req.Header.Set("X-CSRF-Token", csrf)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

type assessmentSettingsEnvelope struct {
	Settings map[string]any `json:"settings"`
	Sandbox  struct {
		Configured bool `json:"configured"`
	} `json:"sandbox"`
}

func decodeAssessmentSettings(t *testing.T, rec *httptest.ResponseRecorder) assessmentSettingsEnvelope {
	t.Helper()
	var env assessmentSettingsEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode settings envelope: %v body=%s", err, rec.Body.String())
	}
	return env
}

func TestSkillAssessmentSettingsRequirePermission(t *testing.T) {
	handler, store, _ := newTestServer(t)
	newAssessmentSettingsUser(t, store, "settings-admin", identity.RolePlatformAdmin)
	newAssessmentSettingsUser(t, store, "settings-viewer", identity.RoleViewer)

	// Anonymous requests are rejected before any permission check.
	if rec := doAssessmentSettingsRequest(t, handler, http.MethodGet, "", nil, ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated GET status=%d body=%s", rec.Code, rec.Body.String())
	}

	viewerCookie, viewerCSRF := loginAssessmentSettingsUser(t, handler, "settings-viewer")
	if rec := doAssessmentSettingsRequest(t, handler, http.MethodGet, "", viewerCookie, ""); rec.Code != http.StatusOK {
		t.Fatalf("viewer GET status=%d body=%s，期望 200（findings:read）", rec.Code, rec.Body.String())
	}
	body := `{"auto_enabled":false,"sandbox_enabled":false,"sandbox_trigger":"all","sandbox_min_severity":"medium"}`
	if rec := doAssessmentSettingsRequest(t, handler, http.MethodPut, body, viewerCookie, viewerCSRF); rec.Code != http.StatusForbidden {
		t.Fatalf("viewer PUT status=%d body=%s，期望 403（缺少 assessments:run）", rec.Code, rec.Body.String())
	}

	adminCookie, adminCSRF := loginAssessmentSettingsUser(t, handler, "settings-admin")
	if rec := doAssessmentSettingsRequest(t, handler, http.MethodPut, body, adminCookie, adminCSRF); rec.Code != http.StatusOK {
		t.Fatalf("admin PUT status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestSkillAssessmentSettingsDefaultsAndSourceSwitching(t *testing.T) {
	handler, store, _ := newTestServer(t)
	newAssessmentSettingsUser(t, store, "settings-admin", identity.RolePlatformAdmin)
	cookie, csrf := loginAssessmentSettingsUser(t, handler, "settings-admin")

	rec := doAssessmentSettingsRequest(t, handler, http.MethodGet, "", cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET status=%d body=%s", rec.Code, rec.Body.String())
	}
	env := decodeAssessmentSettings(t, rec)
	if got := env.Settings["source"]; got != "yaml" {
		t.Fatalf("默认来源 = %v，期望 yaml", got)
	}
	if env.Settings["auto_enabled"] != true {
		t.Fatalf("默认 auto_enabled = %v，期望 true", env.Settings["auto_enabled"])
	}
	if env.Sandbox.Configured {
		t.Fatal("sandbox.configured 应为 false")
	}
	if _, ok := env.Settings["updated_at"]; ok {
		t.Fatalf("未保存设置不应返回 updated_at: %s", rec.Body.String())
	}

	body := `{"auto_enabled":false,"sandbox_enabled":false,"sandbox_trigger":"risk_findings","sandbox_min_severity":"high"}`
	saved := doAssessmentSettingsRequest(t, handler, http.MethodPut, body, cookie, csrf)
	if saved.Code != http.StatusOK {
		t.Fatalf("PUT status=%d body=%s", saved.Code, saved.Body.String())
	}
	var savedItem map[string]any
	if err := json.Unmarshal(saved.Body.Bytes(), &savedItem); err != nil {
		t.Fatalf("decode saved item: %v body=%s", err, saved.Body.String())
	}
	if savedItem["source"] != "organization" {
		t.Fatalf("保存后来源 = %v，期望 organization", savedItem["source"])
	}
	if savedItem["updated_at"] == nil || savedItem["updated_at"] == "" {
		t.Fatalf("保存后应返回 updated_at: %s", saved.Body.String())
	}

	env = decodeAssessmentSettings(t, doAssessmentSettingsRequest(t, handler, http.MethodGet, "", cookie, ""))
	if got := env.Settings["source"]; got != "organization" {
		t.Fatalf("再次读取来源 = %v，期望 organization", got)
	}
	if env.Settings["auto_enabled"] != false ||
		env.Settings["sandbox_trigger"] != "risk_findings" ||
		env.Settings["sandbox_min_severity"] != "high" {
		t.Fatalf("设置未持久化: %v", env.Settings)
	}

	item, err := store.GetSkillAssessmentSettings(context.Background(), assessmentSettingsOrgID)
	if err != nil || item.Source != "organization" || item.SandboxTrigger != "risk_findings" ||
		item.SandboxMinSeverity != "high" || item.AutoEnabled {
		t.Fatalf("存储层 item=%+v err=%v", item, err)
	}
}

func TestSkillAssessmentSettingsValidationAndSandboxGate(t *testing.T) {
	handler, store, _ := newTestServer(t)
	newAssessmentSettingsUser(t, store, "settings-admin", identity.RolePlatformAdmin)
	cookie, csrf := loginAssessmentSettingsUser(t, handler, "settings-admin")

	for name, body := range map[string]string{
		"invalid trigger":  `{"auto_enabled":true,"sandbox_enabled":false,"sandbox_trigger":"never","sandbox_min_severity":"medium"}`,
		"invalid severity": `{"auto_enabled":true,"sandbox_enabled":false,"sandbox_trigger":"all","sandbox_min_severity":"urgent"}`,
	} {
		rec := doAssessmentSettingsRequest(t, handler, http.MethodPut, body, cookie, csrf)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s status=%d body=%s，期望 400", name, rec.Code, rec.Body.String())
		}
	}
	if item, err := store.GetSkillAssessmentSettings(context.Background(), assessmentSettingsOrgID); err != nil || item.Source != "yaml" {
		t.Fatalf("invalid PUT 不应写库: item=%+v err=%v", item, err)
	}

	// sandbox_enabled=true requires a configured Runner; the default router has none.
	rec := doAssessmentSettingsRequest(t, handler, http.MethodPut,
		`{"auto_enabled":true,"sandbox_enabled":true,"sandbox_trigger":"all","sandbox_min_severity":"medium"}`, cookie, csrf)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "sandbox_unavailable") {
		t.Fatalf("未配置 Runner status=%d body=%s，期望 409 sandbox_unavailable", rec.Code, rec.Body.String())
	}

	configured := newAssessmentSettingsRouter(store, true)
	rec = doAssessmentSettingsRequest(t, configured, http.MethodPut,
		`{"auto_enabled":true,"sandbox_enabled":true,"sandbox_trigger":"all","sandbox_min_severity":"medium"}`, cookie, csrf)
	if rec.Code != http.StatusOK {
		t.Fatalf("已配置 Runner status=%d body=%s，期望 200", rec.Code, rec.Body.String())
	}
}

func TestSkillAssessmentSettingsAuditRecordsBeforeAndAfter(t *testing.T) {
	handler, store, _ := newTestServer(t)
	newAssessmentSettingsUser(t, store, "settings-admin", identity.RolePlatformAdmin)
	cookie, csrf := loginAssessmentSettingsUser(t, handler, "settings-admin")

	body := `{"auto_enabled":false,"sandbox_enabled":false,"sandbox_trigger":"risk_findings","sandbox_min_severity":"high"}`
	if rec := doAssessmentSettingsRequest(t, handler, http.MethodPut, body, cookie, csrf); rec.Code != http.StatusOK {
		t.Fatalf("PUT status=%d body=%s", rec.Code, rec.Body.String())
	}

	records, _, err := store.ListAuditRecords(context.Background(), assessmentSettingsOrgID,
		audit.Filter{Action: "assessment.settings.update"})
	if err != nil {
		t.Fatalf("ListAuditRecords: %v", err)
	}
	if len(records) != 1 {
		t.Fatalf("审计记录数 = %d，期望 1", len(records))
	}
	rec := records[0]
	if rec.Result != "success" || rec.TargetType != "organization" || rec.TargetID != assessmentSettingsOrgID {
		t.Fatalf("审计记录字段错误: %+v", rec)
	}
	before, ok := rec.Diff["before"].(map[string]any)
	if !ok {
		t.Fatalf("审计缺少 before: %+v", rec.Diff)
	}
	after, ok := rec.Diff["after"].(map[string]any)
	if !ok {
		t.Fatalf("审计缺少 after: %+v", rec.Diff)
	}
	if before["auto_enabled"] != true || before["source"] != "yaml" {
		t.Fatalf("before 值错误: %+v", before)
	}
	if after["auto_enabled"] != false || after["sandbox_trigger"] != "risk_findings" ||
		after["sandbox_min_severity"] != "high" || after["source"] != "organization" {
		t.Fatalf("after 值错误: %+v", after)
	}
}
