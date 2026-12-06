package httptransport

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/runtime"
	"github.com/UzJu/Axivow/backend/internal/runtime/judgment"
)

// TestListAlertJudgmentsIncludesSynchronousMatch covers the alert AI tab: the
// direct asynchronous judgment and the synchronous judgment that carries no
// alert id but matches the alert's native session id and rule id both appear.
func TestListAlertJudgmentsIncludesSynchronousMatch(t *testing.T) {
	_, store, _ := newTestServer(t)
	ctx := context.Background()
	orgID, endpointID := seedAlertTestData(t, store)
	seedAlertFixtures(t, store, orgID, endpointID)
	page, err := store.ListAlerts(ctx, orgID, runtime.AlertFilter{})
	if err != nil {
		t.Fatalf("ListAlerts: %v", err)
	}
	var alert runtime.Alert
	for _, item := range page.Items {
		if item.Category == "prompt_injection" {
			alert = item
		}
	}
	if alert.ID == "" || alert.Scope.SessionID == "" {
		t.Fatalf("未找到可用于同步研判匹配的告警: %+v", page.Items)
	}

	base := time.Date(2026, 11, 1, 0, 5, 0, 0, time.UTC)
	syncItem, err := store.SaveDirect(ctx, judgment.Judgment{
		OrganizationID: orgID, AlertID: "", EventID: "sync-judgment",
		SessionID: alert.Scope.SessionID,
		Status:    judgment.StatusSucceeded, Verdict: judgment.VerdictSuspicious,
		RiskScore: 55, Confidence: 0.7, RecommendedAction: "review",
		TriggerKind: judgment.TriggerPolicyDecision, PromptVersion: judgment.PromptVersion,
		ModelProfile: "test", CreatedAt: base, UpdatedAt: base,
	})
	if err != nil {
		t.Fatalf("SaveDirect sync: %v", err)
	}
	asyncItem, err := store.SaveDirect(ctx, judgment.Judgment{
		OrganizationID: orgID, AlertID: alert.ID, EventID: "async-judgment",
		SessionID: alert.Scope.RuntimeSessionID,
		Status:    judgment.StatusSucceeded, Verdict: judgment.VerdictMalicious,
		RiskScore: 85, Confidence: 0.9, RecommendedAction: "block",
		TriggerKind: judgment.TriggerPolicyDecision, PromptVersion: judgment.PromptVersion,
		ModelProfile: "test", CreatedAt: base.Add(time.Minute), UpdatedAt: base.Add(time.Minute),
	})
	if err != nil {
		t.Fatalf("SaveDirect async: %v", err)
	}

	srv := &server{runtime: store, judgments: store}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/runtime/alerts/"+alert.ID+"/judgments", nil)
	req.SetPathValue("alertID", alert.ID)
	req = req.WithContext(withPrincipal(req.Context(), principal{User: identity.User{
		ID: "admin-principal", OrganizationID: orgID, Role: identity.RolePlatformAdmin,
	}}))
	rec := httptest.NewRecorder()
	srv.handleListAlertJudgments(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var body struct {
		Items []judgment.Judgment `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("解析响应: %v", err)
	}
	if len(body.Items) != 2 {
		t.Fatalf("items=%d，期望同步与异步研判各 1 条: %+v", len(body.Items), body.Items)
	}
	byID := map[string]judgment.Judgment{}
	for _, item := range body.Items {
		byID[item.ID] = item
	}
	if _, ok := byID[syncItem.ID]; !ok {
		t.Fatalf("缺少同步研判 %s: %+v", syncItem.ID, body.Items)
	}
	if byID[syncItem.ID].AlertID != "" {
		t.Fatalf("同步研判 alert_id 应为空: %+v", byID[syncItem.ID])
	}
	if _, ok := byID[asyncItem.ID]; !ok {
		t.Fatalf("缺少异步研判 %s: %+v", asyncItem.ID, body.Items)
	}
	if body.Items[0].ID != asyncItem.ID {
		t.Fatalf("应按 created_at 倒序: %+v", body.Items)
	}
}

// TestListAlertJudgmentsUnknownAlert verifies the handler resolves the alert
// before listing, so an unknown alert is a 404 even when no judgments exist.
func TestListAlertJudgmentsUnknownAlert(t *testing.T) {
	_, store, _ := newTestServer(t)
	orgID, _ := seedAlertTestData(t, store)
	srv := &server{runtime: store, judgments: store}
	req := httptest.NewRequest(http.MethodGet,
		"/api/v1/runtime/alerts/00000000-0000-4000-8000-0000000000ff/judgments", nil)
	req.SetPathValue("alertID", "00000000-0000-4000-8000-0000000000ff")
	req = req.WithContext(withPrincipal(req.Context(), principal{User: identity.User{
		ID: "admin-principal", OrganizationID: orgID, Role: identity.RolePlatformAdmin,
	}}))
	rec := httptest.NewRecorder()
	srv.handleListAlertJudgments(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status=%d body=%s，期望 404", rec.Code, rec.Body.String())
	}
}

type sessionSeeder interface {
	IngestEvents(ctx context.Context, orgID string, events []runtime.Event) (int, error)
	ListSessions(ctx context.Context, orgID, cursor string, limit int, filter runtime.SessionFilter) ([]runtime.Session, string, error)
}

func seedSessionForJudgments(t *testing.T, store sessionSeeder, orgID, endpointID, installationID, nativeID string) runtime.Session {
	t.Helper()
	ctx := context.Background()
	raw, _ := json.Marshal(map[string]any{"tool_name": "Bash"})
	event := runtime.Event{
		InstallationID: installationID, EndpointID: endpointID, EventID: nativeID + "-e1", Sequence: 1,
		AgentProduct: "claude-code", Surface: "cli", NativeEventName: "PreToolUse",
		NormalizedJSON: raw, ObservedAt: time.Date(2026, 11, 2, 1, 0, 0, 0, time.UTC),
		NativeSessionID: nativeID, OSUserID: "501", AgentInstanceID: "claude-judgments",
		SessionIDSource: "native",
	}
	if n, err := store.IngestEvents(ctx, orgID, []runtime.Event{event}); err != nil || n != 1 {
		t.Fatalf("IngestEvents n=%d err=%v", n, err)
	}
	sessions, _, err := store.ListSessions(ctx, orgID, "", 50, runtime.SessionFilter{})
	if err != nil {
		t.Fatalf("ListSessions: %v", err)
	}
	for _, session := range sessions {
		if session.NativeSessionID == nativeID {
			return session
		}
	}
	t.Fatalf("未找到会话 %s: %+v", nativeID, sessions)
	return runtime.Session{}
}

func sessionJudgmentsRequest(t *testing.T, srv *server, orgID, sessionID string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet,
		"/api/v1/runtime/sessions/"+sessionID+"/judgments?limit=100", nil)
	req.SetPathValue("sessionID", sessionID)
	req = req.WithContext(withPrincipal(req.Context(), principal{User: identity.User{
		ID: "admin-principal", OrganizationID: orgID, Role: identity.RolePlatformAdmin,
	}}))
	rec := httptest.NewRecorder()
	srv.handleListSessionJudgments(rec, req)
	return rec
}

// TestListSessionJudgmentsReturnsItemsAndSummary covers the session risk view:
// newest judgments first and a summary whose max risk matches the session risk
// semantics (malicious/suspicious only).
func TestListSessionJudgmentsReturnsItemsAndSummary(t *testing.T) {
	_, store, _ := newTestServer(t)
	ctx := context.Background()
	orgID, endpointID := seedAlertTestData(t, store)
	session := seedSessionForJudgments(t, store, orgID, endpointID, "inst-http-judgment", "sess-http-judgment")

	base := time.Date(2026, 11, 2, 2, 0, 0, 0, time.UTC)
	makeItem := func(eventID string, at time.Time, verdict judgment.Verdict, risk int) judgment.Judgment {
		return judgment.Judgment{
			OrganizationID: orgID, EventID: eventID, SessionID: session.ID, EndpointID: endpointID,
			Status: judgment.StatusSucceeded, Verdict: verdict, RiskScore: risk, Confidence: 0.7,
			TriggerKind: judgment.TriggerSessionEvent, Shadow: true,
			PromptVersion: judgment.PromptVersion, ModelProfile: "test", CreatedAt: at, UpdatedAt: at,
		}
	}
	if _, err := store.SaveDirect(ctx, makeItem("session-j-old", base, judgment.VerdictSuspicious, 40)); err != nil {
		t.Fatalf("SaveDirect old: %v", err)
	}
	newer, err := store.SaveDirect(ctx, makeItem("session-j-new", base.Add(time.Minute), judgment.VerdictMalicious, 70))
	if err != nil {
		t.Fatalf("SaveDirect new: %v", err)
	}

	srv := &server{runtime: store, judgments: store}
	rec := sessionJudgmentsRequest(t, srv, orgID, session.ID)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var body struct {
		Items   []judgment.Judgment             `json:"items"`
		Summary judgment.SessionJudgmentSummary `json:"summary"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("解析响应: %v", err)
	}
	if len(body.Items) != 2 || body.Items[0].ID != newer.ID {
		t.Fatalf("items 应按 created_at 倒序: %+v", body.Items)
	}
	if body.Summary.Count != 2 || body.Summary.MaxRiskScore != 70 ||
		body.Summary.LatestVerdict != string(judgment.VerdictMalicious) ||
		body.Summary.LatestAt == nil || !body.Summary.LatestAt.Equal(base.Add(time.Minute)) {
		t.Fatalf("summary 错误: %+v", body.Summary)
	}
}

// TestListSessionJudgmentsCrossOrganizationNotFound proves the session scope is
// enforced server-side: another organization's session id is a 404.
func TestListSessionJudgmentsCrossOrganizationNotFound(t *testing.T) {
	_, store, _ := newTestServer(t)
	ctx := context.Background()
	orgA, _ := seedAlertTestData(t, store)

	orgBID := "00000000-0000-4000-8000-000000000002"
	hash, err := identity.HashPassword("123456")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	roles := make([]identity.Role, 0, len(identity.BuiltinRoles))
	for name, perms := range identity.BuiltinRoles {
		roles = append(roles, identity.Role{Name: name, DisplayName: identity.RoleDisplayNames[name], Permissions: perms})
	}
	if err := store.Bootstrap(ctx, identity.Organization{ID: orgBID, Name: "org-b"}, roles, identity.CreateUser{
		Username: "admin-b", DisplayName: "管理员B", Role: identity.RolePlatformAdmin,
		PasswordHash: hash, MustChangePassword: false,
	}); err != nil {
		t.Fatalf("Bootstrap org-b: %v", err)
	}
	endpointB, err := store.CreateEndpoint(ctx, orgBID, inventory.Endpoint{
		Hostname: "host-b", OS: "darwin", Architecture: "arm64", Status: inventory.EndpointRegistered,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint org-b: %v", err)
	}
	sessionB := seedSessionForJudgments(t, store, orgBID, endpointB.ID, "inst-http-org-b", "sess-http-org-b")

	srv := &server{runtime: store, judgments: store}
	if rec := sessionJudgmentsRequest(t, srv, orgA, sessionB.ID); rec.Code != http.StatusNotFound {
		t.Fatalf("跨组织访问 status=%d body=%s，期望 404", rec.Code, rec.Body.String())
	}
	if rec := sessionJudgmentsRequest(t, srv, orgBID, sessionB.ID); rec.Code != http.StatusOK {
		t.Fatalf("本组织访问 status=%d body=%s，期望 200", rec.Code, rec.Body.String())
	}
}

func TestGetJudgmentStatus(t *testing.T) {
	_, store, _ := newTestServer(t)
	ctx := context.Background()
	orgID, endpointID := seedAlertTestData(t, store)
	seedAlertFixtures(t, store, orgID, endpointID)

	base := time.Now().UTC().Add(-time.Minute)
	if _, err := store.SaveDirect(ctx, judgment.Judgment{
		OrganizationID: orgID, EventID: "status-ok",
		Status: judgment.StatusSucceeded, Verdict: judgment.VerdictBenign,
		TriggerKind: judgment.TriggerSessionEvent, CreatedAt: base, UpdatedAt: base,
	}); err != nil {
		t.Fatalf("SaveDirect: %v", err)
	}

	srv := &server{runtime: store, judgments: store}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/runtime/judgments/status?window_hours=24", nil)
	req = req.WithContext(withPrincipal(req.Context(), principal{User: identity.User{
		ID: "admin-principal", OrganizationID: orgID, Role: identity.RolePlatformAdmin,
	}}))
	rec := httptest.NewRecorder()
	srv.handleJudgmentStatus(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", rec.Code, rec.Body.String())
	}
	var got judgment.StatusSummary
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if got.WindowHours != 24 || got.Succeeded < 1 {
		t.Fatalf("summary = %+v", got)
	}
}
