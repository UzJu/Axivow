package httptransport

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/assessment"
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
		QueueError bool `json:"queue_error"`
		Queue      *struct {
			Queued              int   `json:"queued"`
			Running             int   `json:"running"`
			RetryWait           int   `json:"retry_wait"`
			Failed              int   `json:"failed"`
			Deferred            int   `json:"deferred"`
			OldestQueuedSeconds int64 `json:"oldest_queued_seconds"`
		} `json:"queue"`
	} `json:"sandbox"`
}

// failingQueueStore 实现设置读写但不实现队列统计成功路径，用于验证辅助指标
// 失败时设置读取仍返回 200 并显式标记 queue_error。
type failingQueueStore struct {
	assessment.Store
	settings assessment.SkillAssessmentSettings
}

func (f failingQueueStore) GetSkillAssessmentSettings(context.Context, string) (assessment.SkillAssessmentSettings, error) {
	return f.settings, nil
}

func (f failingQueueStore) SaveSkillAssessmentSettings(context.Context, string, assessment.SkillAssessmentSettings, string) (assessment.SkillAssessmentSettings, error) {
	return f.settings, nil
}

func (f failingQueueStore) SandboxQueueStats(context.Context) (assessment.SandboxQueueStats, error) {
	return assessment.SandboxQueueStats{}, errors.New("queue stats unavailable")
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

func TestSkillAssessmentSettingsSandboxQueueStats(t *testing.T) {
	handler, store, cfg := newTestServer(t)
	ctx := context.Background()
	db, err := sql.Open("pgx", cfg.DSN())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	org, err := store.GetOrganization(ctx)
	if err != nil {
		t.Fatal(err)
	}
	newAssessmentSettingsUser(t, store, "settings-admin", identity.RolePlatformAdmin)
	cookie, _ := loginAssessmentSettingsUser(t, handler, "settings-admin")

	var asset, version string
	if err := db.QueryRowContext(ctx,
		`INSERT INTO assets(organization_id,asset_type,name) VALUES($1,'skill','queue-stats') RETURNING id`, org.ID).Scan(&asset); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx,
		`INSERT INTO asset_versions(organization_id,asset_id,version,content_hash) VALUES($1,$2,'v1','hash-queue-stats') RETURNING id`, org.ID, asset).Scan(&version); err != nil {
		t.Fatal(err)
	}
	insertRun := func(hash, state, details string) string {
		t.Helper()
		var id string
		if err := db.QueryRowContext(ctx, `
INSERT INTO assessment_runs(organization_id,asset_version_id,request_hash,state,execution_details)
VALUES($1,$2,$3,$4,$5::jsonb) RETURNING id`,
			org.ID, version, hash, state, details).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	queuedRun := insertRun("queue-stats-queued", "sandbox_pending", `{}`)
	// deferred run 因队列上限推迟补建，不应同时存在排队任务。
	insertRun("queue-stats-deferred", "partial", `{"stage_states":{"sandbox":"deferred"}}`)
	if _, err := store.CreateSandboxTask(ctx, assessment.SandboxTaskSpec{
		OrganizationID: org.ID, AssessmentRunID: queuedRun, ContentHash: "hash-queue-stats",
		PolicyRevision: "1", TriggerMode: "all", Origin: "auto",
	}); err != nil {
		t.Fatal(err)
	}

	env := decodeAssessmentSettings(t, doAssessmentSettingsRequest(t, handler, http.MethodGet, "", cookie, ""))
	if env.Sandbox.Queue == nil {
		t.Fatalf("sandbox.queue 缺失: %+v", env.Sandbox)
	}
	queue := env.Sandbox.Queue
	if queue.Queued != 1 || queue.Deferred != 1 {
		t.Fatalf("queue 计数错误: %+v", queue)
	}
	if queue.Running != 0 || queue.RetryWait != 0 || queue.Failed != 0 {
		t.Fatalf("非预期队列状态: %+v", queue)
	}
	if queue.OldestQueuedSeconds < 0 {
		t.Fatalf("oldest_queued_seconds 不应为负: %+v", queue)
	}
}

func TestSkillAssessmentSettingsQueueFailureDegrades(t *testing.T) {
	s := &server{assessments: failingQueueStore{settings: assessment.SkillAssessmentSettings{
		AutoEnabled: true, SandboxTrigger: "all", SandboxMinSeverity: "medium", Source: "yaml",
	}}}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/skill-assessment-settings", nil)
	req = req.WithContext(withPrincipal(req.Context(), principal{
		User: identity.User{ID: "u1", OrganizationID: assessmentSettingsOrgID},
	}))
	rec := httptest.NewRecorder()
	s.handleGetSkillAssessmentSettings(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("队列统计失败不应阻断设置读取: status=%d body=%s", rec.Code, rec.Body.String())
	}
	env := decodeAssessmentSettings(t, rec)
	if !env.Sandbox.QueueError {
		t.Fatalf("队列统计失败应标记 queue_error: %s", rec.Body.String())
	}
	if env.Sandbox.Queue != nil {
		t.Fatalf("队列统计失败不应返回零值 queue: %s", rec.Body.String())
	}
	if env.Settings["source"] != "yaml" || env.Settings["auto_enabled"] != true {
		t.Fatalf("设置内容丢失: %v", env.Settings)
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

// TestSkillAssessmentSettingsDisableCancelsQueuedSandboxTasks 验证关闭沙箱在
// 同一 PUT 内取消非手动排队任务并返回 cancelled_count，手动任务不受影响。
func TestSkillAssessmentSettingsDisableCancelsQueuedSandboxTasks(t *testing.T) {
	handler, store, cfg := newTestServer(t)
	ctx := context.Background()
	db, err := sql.Open("pgx", cfg.DSN())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	org, err := store.GetOrganization(ctx)
	if err != nil {
		t.Fatal(err)
	}
	newAssessmentSettingsUser(t, store, "settings-admin", identity.RolePlatformAdmin)
	cookie, csrf := loginAssessmentSettingsUser(t, handler, "settings-admin")
	configured := newAssessmentSettingsRouter(store, true)

	body := `{"auto_enabled":true,"sandbox_enabled":true,"sandbox_trigger":"all","sandbox_min_severity":"medium"}`
	if rec := doAssessmentSettingsRequest(t, configured, http.MethodPut, body, cookie, csrf); rec.Code != http.StatusOK {
		t.Fatalf("enable sandbox status=%d body=%s", rec.Code, rec.Body.String())
	}

	var asset, version string
	if err := db.QueryRowContext(ctx,
		`INSERT INTO assets(organization_id,asset_type,name) VALUES($1,'skill','settings-cancel') RETURNING id`, org.ID).Scan(&asset); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx,
		`INSERT INTO asset_versions(organization_id,asset_id,version,content_hash) VALUES($1,$2,'v1','hash-settings-cancel') RETURNING id`, org.ID, asset).Scan(&version); err != nil {
		t.Fatal(err)
	}
	insertRun := func(hash, state string) string {
		t.Helper()
		var id string
		if err := db.QueryRowContext(ctx, `
INSERT INTO assessment_runs(organization_id,asset_version_id,request_hash,state,execution_details)
VALUES($1,$2,$3,$4,'{"stage_states":{"static":"completed"}}'::jsonb) RETURNING id`,
			org.ID, version, hash, state).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	autoRun := insertRun("settings-cancel-auto", "sandbox_pending")
	manualRun := insertRun("settings-cancel-manual", "sandbox_pending")
	autoTask, err := store.CreateSandboxTask(ctx, assessment.SandboxTaskSpec{
		OrganizationID: org.ID, AssessmentRunID: autoRun, ContentHash: "hash-settings-cancel",
		PolicyRevision: "1", TriggerMode: "all", Origin: "auto",
	})
	if err != nil {
		t.Fatal(err)
	}
	manualTask, err := store.CreateSandboxTask(ctx, assessment.SandboxTaskSpec{
		OrganizationID: org.ID, AssessmentRunID: manualRun, ContentHash: "hash-settings-cancel",
		PolicyRevision: "1", TriggerMode: "all", Origin: "manual",
	})
	if err != nil {
		t.Fatal(err)
	}

	rec := doAssessmentSettingsRequest(t, configured, http.MethodPut,
		`{"auto_enabled":true,"sandbox_enabled":false,"sandbox_trigger":"all","sandbox_min_severity":"medium"}`, cookie, csrf)
	if rec.Code != http.StatusOK {
		t.Fatalf("disable sandbox status=%d body=%s", rec.Code, rec.Body.String())
	}
	var saved map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &saved); err != nil {
		t.Fatalf("decode response: %v body=%s", err, rec.Body.String())
	}
	if saved["cancelled_count"] != float64(1) {
		t.Fatalf("cancelled_count = %v, want 1: %s", saved["cancelled_count"], rec.Body.String())
	}
	var autoState, manualState string
	if err := db.QueryRowContext(ctx, `SELECT state FROM sandbox_tasks WHERE id=$1`, autoTask.ID).Scan(&autoState); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, `SELECT state FROM sandbox_tasks WHERE id=$1`, manualTask.ID).Scan(&manualState); err != nil {
		t.Fatal(err)
	}
	if autoState != "cancelled" || manualState != "queued" {
		t.Fatalf("auto=%s manual=%s, want cancelled/queued", autoState, manualState)
	}
	records, _, err := store.ListAuditRecords(ctx, org.ID, audit.Filter{Action: "assessment.sandbox.cancel"})
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 1 || records[0].Diff["reason"] != "sandbox_disabled" {
		t.Fatalf("cancel audit missing: %+v", records)
	}
}
