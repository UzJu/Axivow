package httptransport

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/runtime"
	"github.com/UzJu/Axivow/backend/internal/runtime/judgment"
	"github.com/UzJu/Axivow/backend/internal/storage/postgres"
)

// fakeAlertListStore captures the AlertFilter built by handleListAlerts without
// requiring a database.
type fakeAlertListStore struct {
	runtime.Store
	filter runtime.AlertFilter
	page   runtime.AlertPage
}

func (f *fakeAlertListStore) ListAlerts(_ context.Context, _ string, filter runtime.AlertFilter) (runtime.AlertPage, error) {
	f.filter = filter
	return f.page, nil
}

func TestListAlertsParsesExperimentAndArmFilters(t *testing.T) {
	store := &fakeAlertListStore{page: runtime.AlertPage{Items: []runtime.Alert{}, Limit: 50}}
	srv := &server{runtime: store}
	newRequest := func(target string) *http.Request {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		return req.WithContext(withPrincipal(req.Context(), principal{User: identity.User{
			ID: "u1", OrganizationID: "org-1", Role: identity.RoleViewer,
		}}))
	}

	rec := httptest.NewRecorder()
	srv.handleListAlerts(rec, newRequest("/api/v1/runtime/alerts?experiment=exp-1&arm=shadow&status=open"))
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if store.filter.ExperimentID != "exp-1" || store.filter.Arm != "shadow" ||
		store.filter.Status != runtime.AlertOpen {
		t.Fatalf("过滤条件未传递: %+v", store.filter)
	}

	// experiment_id is accepted as an alias, matching the rollout list handler.
	rec = httptest.NewRecorder()
	srv.handleListAlerts(rec, newRequest("/api/v1/runtime/alerts?experiment_id=exp-2&arm=canary"))
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if store.filter.ExperimentID != "exp-2" || store.filter.Arm != "canary" {
		t.Fatalf("experiment_id 别名未生效: %+v", store.filter)
	}

	rec = httptest.NewRecorder()
	srv.handleListAlerts(rec, newRequest("/api/v1/runtime/alerts?arm=bogus"))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("非法 arm status=%d，期望 400", rec.Code)
	}
}

func TestListAlertsParsesQueryFilter(t *testing.T) {
	store := &fakeAlertListStore{page: runtime.AlertPage{Items: []runtime.Alert{}, Limit: 50}}
	srv := &server{runtime: store}
	req := httptest.NewRequest(http.MethodGet,
		"/api/v1/runtime/alerts?q=%20ssh%20key%20&status=open&severity=high", nil)
	req = req.WithContext(withPrincipal(req.Context(), principal{User: identity.User{
		ID: "u1", OrganizationID: "org-1", Role: identity.RoleViewer,
	}}))
	rec := httptest.NewRecorder()
	srv.handleListAlerts(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if store.filter.Query != "ssh key" || store.filter.Status != runtime.AlertOpen ||
		store.filter.Severity != "high" {
		t.Fatalf("q 过滤条件未传递: %+v", store.filter)
	}

	// An absent or blank q keeps the existing behavior.
	for _, target := range []string{"/api/v1/runtime/alerts", "/api/v1/runtime/alerts?q=%20%20"} {
		store.filter = runtime.AlertFilter{}
		blank := httptest.NewRequest(http.MethodGet, target, nil)
		blank = blank.WithContext(withPrincipal(blank.Context(), principal{User: identity.User{
			ID: "u1", OrganizationID: "org-1", Role: identity.RoleViewer,
		}}))
		rec = httptest.NewRecorder()
		srv.handleListAlerts(rec, blank)
		if rec.Code != http.StatusOK || store.filter.Query != "" {
			t.Fatalf("%s: status=%d filter=%+v", target, rec.Code, store.filter)
		}
	}
}

func TestListAlertsParsesQuickAgentAndTimeFilters(t *testing.T) {
	store := &fakeAlertListStore{page: runtime.AlertPage{Items: []runtime.Alert{}, Limit: 50}}
	srv := &server{runtime: store}
	newRequest := func(target string) *http.Request {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		return req.WithContext(withPrincipal(req.Context(), principal{User: identity.User{
			ID: "u1", OrganizationID: "org-1", Role: identity.RoleViewer,
		}}))
	}

	rec := httptest.NewRecorder()
	srv.handleListAlerts(rec, newRequest(
		"/api/v1/runtime/alerts?agent_product=%20claude-code%20&agent_instance_id=inst-1"+
			"&from=2026-12-01T00:00:00Z&to=2026-12-02T00:00:00.000Z"+
			"&quick=open,execution_pending,open"))
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if store.filter.AgentProduct != "claude-code" || store.filter.AgentInstanceID != "inst-1" {
		t.Fatalf("agent 过滤条件未传递: %+v", store.filter)
	}
	wantFrom := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	wantTo := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	if !store.filter.From.Equal(wantFrom) || !store.filter.To.Equal(wantTo) {
		t.Fatalf("时间范围未传递: from=%v to=%v", store.filter.From, store.filter.To)
	}
	if len(store.filter.Quick) != 2 || store.filter.Quick[0] != runtime.AlertQuickOpen ||
		store.filter.Quick[1] != runtime.AlertQuickExecutionPending {
		t.Fatalf("快捷筛选未传递或未去重: %+v", store.filter.Quick)
	}

	// Empty quick values are ignored rather than rejected.
	rec = httptest.NewRecorder()
	srv.handleListAlerts(rec, newRequest("/api/v1/runtime/alerts?quick=%20"))
	if rec.Code != http.StatusOK || len(store.filter.Quick) != 0 {
		t.Fatalf("空 quick status=%d quick=%+v", rec.Code, store.filter.Quick)
	}

	for _, target := range []string{
		"/api/v1/runtime/alerts?quick=malicious,bogus",
		"/api/v1/runtime/alerts?from=yesterday",
		"/api/v1/runtime/alerts?to=2026-12-01T00:00:00Z&from=2026-12-02T00:00:00Z",
	} {
		rec = httptest.NewRecorder()
		srv.handleListAlerts(rec, newRequest(target))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: status=%d，期望 400", target, rec.Code)
		}
	}
}

type alertJudgmentJSON struct {
	JudgmentID        string  `json:"judgment_id"`
	Status            string  `json:"status"`
	Verdict           string  `json:"verdict"`
	RiskScore         int     `json:"risk_score"`
	Confidence        float64 `json:"confidence"`
	RecommendedAction string  `json:"recommended_action"`
	TriggerKind       string  `json:"trigger_kind"`
	ErrorCode         string  `json:"error_code"`
	Shadow            bool    `json:"shadow"`
	Stale             bool    `json:"stale"`
}

type alertListResponse struct {
	Items []struct {
		AlertID   string `json:"alert_id"`
		Detection *struct {
			Source            string `json:"source"`
			SourceLabel       string `json:"source_label"`
			BasisTitle        string `json:"basis_title"`
			Name              string `json:"name"`
			DisplayTitle      string `json:"display_title"`
			CategoryLabel     string `json:"category_label"`
			HitObject         string `json:"hit_object"`
			EvidenceLabel     string `json:"evidence_label"`
			EmptyEvidenceNote string `json:"empty_evidence_note"`
			Explanation       string `json:"explanation"`
			Reason            string `json:"reason"`
			ReasonLabel       string `json:"reason_label"`
		} `json:"detection"`
		Severity       string             `json:"severity"`
		Category       string             `json:"category"`
		ControlPoint   string             `json:"control_point"`
		DecisionAction string             `json:"decision_action"`
		Reason         string             `json:"reason"`
		Evidence       []string           `json:"evidence"`
		Status         string             `json:"status"`
		Count          int64              `json:"count"`
		EvidenceIDs    []string           `json:"evidence_event_ids"`
		EffectStatus   string             `json:"effect_status"`
		Judgment       *alertJudgmentJSON `json:"judgment"`
		Scope          struct {
			SessionID        string `json:"session_id"`
			RuntimeSessionID string `json:"runtime_session_id"`
		} `json:"scope"`
	} `json:"items"`
	Total  int `json:"total"`
	Limit  int `json:"limit"`
	Offset int `json:"offset"`
}

func loginForTest(t *testing.T, handler http.Handler, username, password string) (*http.Cookie, string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login",
		strings.NewReader(`{"username":"`+username+`","password":"`+password+`"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("登录 %s status=%d body=%s", username, rec.Code, rec.Body.String())
	}
	var body struct {
		CSRFToken string `json:"csrf_token"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body.CSRFToken == "" {
		t.Fatalf("登录响应缺少 csrf_token: %s", rec.Body.String())
	}
	for _, c := range rec.Result().Cookies() {
		if c.Name == sessionCookieName {
			return c, body.CSRFToken
		}
	}
	t.Fatal("登录未设置会话 Cookie")
	return nil, ""
}

func seedAlertTestData(t *testing.T, store interface {
	GetOrganization(context.Context) (identity.Organization, error)
	ResetPasswordByUsername(context.Context, string, string, string, bool) (string, error)
	CreateUser(context.Context, string, identity.CreateUser) (identity.User, error)
	CreateEndpoint(context.Context, string, inventory.Endpoint) (inventory.Endpoint, error)
}) (string, string) {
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
	if _, err := store.ResetPasswordByUsername(ctx, org.ID, "admin", hash, false); err != nil {
		t.Fatalf("ResetPasswordByUsername: %v", err)
	}
	if _, err := store.CreateUser(ctx, org.ID, identity.CreateUser{
		Username: "viewer", DisplayName: "只读", Role: identity.RoleViewer,
		PasswordHash: hash, MustChangePassword: false,
	}); err != nil {
		t.Fatalf("CreateUser(viewer): %v", err)
	}
	endpoint, err := store.CreateEndpoint(ctx, org.ID, inventory.Endpoint{
		Hostname: "host-alerts", OS: "darwin", Architecture: "arm64", Status: inventory.EndpointRegistered,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint: %v", err)
	}
	return org.ID, endpoint.ID
}

// makeDecisionEvents builds policy-decision events. They create sessions and
// policy-decision audit rows, but no rule alerts.
func makeDecisionEvents(t *testing.T, endpointID string) []runtime.Event {
	t.Helper()
	t0 := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	build := func(id string, seq int64, action, rule string, at time.Time) runtime.Event {
		payload := map[string]any{
			"action": action, "rule_id": rule, "execution_status": "enforced",
		}
		if rule == "rule-1" {
			payload["control_point"] = "PreToolUse"
			payload["reason"] = "builtin rule matched: rule-1"
			payload["findings"] = []any{map[string]any{
				"rule_id": "rule-1", "category": "command", "control_point": "PreToolUse",
				"severity": "high", "mode": "block", "action": "deny",
				"reason": "recursive delete outside workspace", "evidence": []any{"/tmp/x (outside workspace)"},
			}}
		}
		raw, err := json.Marshal(payload)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		return runtime.Event{
			InstallationID: "inst-http-alerts", EndpointID: endpointID, EventID: id, Sequence: seq,
			AgentProduct: "claude-code", Surface: "cli", NativeEventName: "AxivowPolicyDecision",
			NormalizedJSON: raw, ObservedAt: at, NativeSessionID: "sess-http",
			OSUserID: "501", AgentInstanceID: "claude-http", SessionIDSource: "native",
		}
	}
	return []runtime.Event{
		build("e1", 1, "denied", "rule-1", t0),
		build("e2", 2, "denied", "rule-1", t0.Add(time.Minute)),
		build("e3", 3, "would_block", "rule-2", t0.Add(2*time.Minute)),
	}
}

// seedAlertFixtures inserts two AI alerts directly. Rule-derived alerts no
// longer exist, so list/triage HTTP tests seed rows instead.
func seedAlertFixtures(t *testing.T, store *postgres.Store, orgID, endpointID string) {
	t.Helper()
	ctx := context.Background()
	t0 := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	high := runtime.Alert{
		DedupKey: endpointID + "|sess-http|ai|prompt_injection", ProtectionID: "runtime.ai-context",
		DetectionName: "凭据窃取与外传", Severity: "high",
		Category: "prompt_injection", ControlPoint: "PreToolUse", DecisionAction: "would_block",
		Reason:   "模型判断会话正在读取凭据并外传",
		Evidence: []string{"cat ~/.ssh/id_rsa"}, Status: runtime.AlertOpen,
		FirstSeen: t0, LastSeen: t0, EvidenceEventIDs: []string{"e1"},
		EffectStatus: "enforced",
		Scope: runtime.AlertScope{
			EndpointID: endpointID, SessionID: "sess-http", RuntimeSessionID: "runtime-session-http",
			AgentProduct: "claude-code", AgentInstanceID: "claude-http-inst",
		},
	}
	if _, err := store.UpsertAlert(ctx, orgID, high); err != nil {
		t.Fatalf("UpsertAlert(high): %v", err)
	}
	high.LastSeen = t0.Add(time.Minute)
	high.EvidenceEventIDs = []string{"e2"}
	if _, err := store.UpsertAlert(ctx, orgID, high); err != nil {
		t.Fatalf("UpsertAlert(high aggregate): %v", err)
	}
	low := runtime.Alert{
		DedupKey: endpointID + "|sess-http|ai|egress", ProtectionID: "runtime.ai-context",
		DetectionName: "可疑外联", Severity: "low", Category: "egress",
		Status: runtime.AlertOpen, FirstSeen: t0.Add(2 * time.Minute), LastSeen: t0.Add(2 * time.Minute),
		EvidenceEventIDs: []string{"e3"},
		Scope: runtime.AlertScope{
			EndpointID: endpointID, SessionID: "sess-http", RuntimeSessionID: "runtime-session-http",
			AgentProduct: "claude-code", AgentInstanceID: "claude-http-inst",
		},
	}
	if _, err := store.UpsertAlert(ctx, orgID, low); err != nil {
		t.Fatalf("UpsertAlert(low): %v", err)
	}
}

func TestRuntimeAlertsHTTPListAndTriage(t *testing.T) {
	handler, store, _ := newTestServer(t)
	orgID, endpointID := seedAlertTestData(t, store)
	seedAlertFixtures(t, store, orgID, endpointID)

	adminCookie, adminCSRF := loginForTest(t, handler, "admin", "123456")
	viewerCookie, viewerCSRF := loginForTest(t, handler, "viewer", "123456")

	do := func(method, path string, body string, cookie *http.Cookie, csrf string) *httptest.ResponseRecorder {
		var reader *strings.Reader
		if body == "" {
			reader = strings.NewReader("")
		} else {
			reader = strings.NewReader(body)
		}
		req := httptest.NewRequest(method, path, reader)
		if cookie != nil {
			req.AddCookie(cookie)
		}
		if csrf != "" {
			req.Header.Set("X-CSRF-Token", csrf)
		}
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	// 未认证不可读。
	if rec := do(http.MethodGet, "/api/v1/runtime/alerts", "", nil, ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("未登录 GET status=%d", rec.Code)
	}

	rec := do(http.MethodGet, "/api/v1/runtime/alerts", "", adminCookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET status=%d body=%s", rec.Code, rec.Body.String())
	}
	var page alertListResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		t.Fatalf("解析响应: %v", err)
	}
	if page.Total != 2 || len(page.Items) != 2 || page.Limit != 50 || page.Offset != 0 {
		t.Fatalf("列表形状错误: %+v", page)
	}
	if page.Items[0].Detection == nil || page.Items[0].Detection.Source != "unknown" ||
		page.Items[0].Severity != "low" {
		t.Fatalf("排序/严重度错误: %+v", page.Items[0])
	}
	if page.Items[1].Count != 2 || len(page.Items[1].EvidenceIDs) != 2 || page.Items[1].EffectStatus != "enforced" {
		t.Fatalf("聚合字段错误: %+v", page.Items[1])
	}
	if page.Items[1].Category != "prompt_injection" ||
		page.Items[1].ControlPoint != "PreToolUse" || page.Items[1].DecisionAction != "would_block" ||
		page.Items[1].Reason != "模型判断会话正在读取凭据并外传" ||
		len(page.Items[1].Evidence) != 1 {
		t.Fatalf("检测上下文未返回: %+v", page.Items[1])
	}
	if page.Items[1].Scope.SessionID != "sess-http" || page.Items[1].Scope.RuntimeSessionID == "" {
		t.Fatalf("scope 应同时携带原生与内部会话 ID: %+v", page.Items[1].Scope)
	}

	// 过滤。
	rec = do(http.MethodGet, "/api/v1/runtime/alerts?severity=high&status=open&limit=1&offset=0", "", adminCookie, "")
	var filtered alertListResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &filtered); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("过滤 GET status=%d err=%v", rec.Code, err)
	}
	if filtered.Total != 1 || len(filtered.Items) != 1 || filtered.Items[0].Detection == nil ||
		filtered.Items[0].Detection.Name != "模型判断会话正在读取凭据并外传" {
		t.Fatalf("过滤结果错误: %+v", filtered)
	}
	if rec := do(http.MethodGet, "/api/v1/runtime/alerts?status=bogus", "", adminCookie, ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("非法状态 GET status=%d，期望 400", rec.Code)
	}

	alertID := page.Items[1].AlertID
	triagePath := "/api/v1/runtime/alerts/" + alertID + "/triage"

	// 非法状态不落库。
	if rec := do(http.MethodPost, triagePath, `{"status":"bogus"}`, adminCookie, adminCSRF); rec.Code != http.StatusBadRequest {
		t.Fatalf("非法状态 POST status=%d body=%s", rec.Code, rec.Body.String())
	}
	// 非法负责人被拒绝。
	if rec := do(http.MethodPost, triagePath, `{"status":"triaged","assignee_id":"not-a-user"}`, adminCookie, adminCSRF); rec.Code != http.StatusBadRequest {
		t.Fatalf("非法负责人 POST status=%d body=%s", rec.Code, rec.Body.String())
	}
	// 正常分诊。
	rec = do(http.MethodPost, triagePath, `{"status":"triaged","comment":"已确认"}`, adminCookie, adminCSRF)
	if rec.Code != http.StatusOK {
		t.Fatalf("分诊 POST status=%d body=%s", rec.Code, rec.Body.String())
	}
	var updated struct {
		AlertID string `json:"alert_id"`
		Status  string `json:"status"`
		Comment string `json:"comment"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &updated); err != nil {
		t.Fatalf("解析分诊响应: %v", err)
	}
	if updated.AlertID != alertID || updated.Status != "triaged" || updated.Comment != "已确认" {
		t.Fatalf("分诊响应错误: %+v", updated)
	}
	// 未知告警返回 404。
	if rec := do(http.MethodPost, "/api/v1/runtime/alerts/00000000-0000-4000-8000-0000000000ff/triage",
		`{"status":"triaged"}`, adminCookie, adminCSRF); rec.Code != http.StatusNotFound {
		t.Fatalf("未知告警 status=%d，期望 404", rec.Code)
	}

	// viewer 可读不可分诊。
	if rec := do(http.MethodGet, "/api/v1/runtime/alerts", "", viewerCookie, ""); rec.Code != http.StatusOK {
		t.Fatalf("viewer GET status=%d", rec.Code)
	}
	if rec := do(http.MethodPost, triagePath, `{"status":"resolved"}`, viewerCookie, viewerCSRF); rec.Code != http.StatusForbidden {
		t.Fatalf("viewer POST status=%d，期望 403", rec.Code)
	}
	// 未带 CSRF 的管理操作被拒绝。
	if rec := do(http.MethodPost, triagePath, `{"status":"resolved"}`, adminCookie, ""); rec.Code != http.StatusForbidden {
		t.Fatalf("缺少 CSRF status=%d，期望 403", rec.Code)
	}
}

// TestRuntimeAlertsHTTPFilterTotals verifies that the agent, hit-time and quick
// filters narrow both the page and the total count through one WHERE clause.
func TestRuntimeAlertsHTTPFilterTotals(t *testing.T) {
	handler, store, _ := newTestServer(t)
	ctx := context.Background()
	orgID, endpointID := seedAlertTestData(t, store)
	seedAlertFixtures(t, store, orgID, endpointID)

	all, err := store.ListAlerts(ctx, orgID, runtime.AlertFilter{})
	if err != nil {
		t.Fatalf("ListAlerts: %v", err)
	}
	var highAlert runtime.Alert
	for _, item := range all.Items {
		if item.Severity == "high" {
			highAlert = item
		}
	}
	if highAlert.ID == "" {
		t.Fatalf("未找到 high 告警: %+v", all.Items)
	}
	judgedAt := time.Now().UTC()
	if _, err := store.SaveDirect(ctx, judgment.Judgment{
		OrganizationID: orgID, AlertID: highAlert.ID, EventID: "judgment-quick-malicious",
		SessionID: highAlert.Scope.RuntimeSessionID,
		Status:    judgment.StatusSucceeded, Verdict: judgment.VerdictMalicious,
		RecommendedAction: "block", TriggerKind: judgment.TriggerPolicyDecision,
		PromptVersion: judgment.PromptVersion, ModelProfile: "test",
		CreatedAt: judgedAt, UpdatedAt: judgedAt,
	}); err != nil {
		t.Fatalf("SaveDirect: %v", err)
	}

	cookie, _ := loginForTest(t, handler, "admin", "123456")
	get := func(query string) alertListResponse {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/api/v1/runtime/alerts"+query, nil)
		req.AddCookie(cookie)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s status=%d body=%s", query, rec.Code, rec.Body.String())
		}
		var body alertListResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("解析 %s: %v", query, err)
		}
		return body
	}

	cases := []struct {
		name      string
		query     string
		wantTotal int
	}{
		{"all", "", 2},
		{"agent-product", "?agent_product=claude-code", 2},
		{"agent-product-miss", "?agent_product=hermes", 0},
		{"agent-instance", "?agent_instance_id=claude-http-inst", 2},
		// high last_seen is t0+1m, low is t0+2m.
		{"from", "?from=2026-11-01T00:01:30Z", 1},
		{"to", "?to=2026-11-01T00:01:30Z", 1},
		{"quick-open", "?quick=open", 2},
		{"quick-execution-pending", "?quick=execution_pending", 1},
		{"quick-malicious", "?quick=malicious", 1},
		{"quick-and-severity", "?quick=malicious&severity=low", 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			body := get(tc.query)
			if body.Total != tc.wantTotal {
				t.Fatalf("total=%d，期望 %d: %+v", body.Total, tc.wantTotal, body)
			}
			if len(body.Items) != tc.wantTotal {
				t.Fatalf("items=%d，期望 %d: %+v", len(body.Items), tc.wantTotal, body)
			}
		})
	}

	// Filters and pagination share the same WHERE: the total stays the full
	// filtered count while the page is bounded by limit/offset.
	windowed := get("?quick=execution_pending&limit=1&offset=1")
	if windowed.Total != 1 || len(windowed.Items) != 0 || windowed.Limit != 1 || windowed.Offset != 1 {
		t.Fatalf("分页窗口错误: %+v", windowed)
	}
}

// TestAlertJudgmentVisibilityRequiresJudgmentPermission verifies that a caller
// with runtime:read but without runtime:judgment_read sees alerts but never the
// AI conclusion, on both the list and the triage response.
func TestAlertJudgmentVisibilityRequiresJudgmentPermission(t *testing.T) {
	handler, store, _ := newTestServer(t)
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
	if alert.ID == "" {
		t.Fatalf("未找到 AI 告警: %+v", page.Items)
	}
	createdAt := alert.LastSeen.Add(time.Minute)
	saved, err := store.SaveDirect(ctx, judgment.Judgment{
		OrganizationID: orgID, AlertID: alert.ID, EventID: "judgment-visibility",
		SessionID: alert.Scope.RuntimeSessionID,
		Status:    judgment.StatusFailed, Verdict: judgment.VerdictUndetermined,
		RecommendedAction: "review", ErrorCode: "model_unavailable",
		TriggerKind: judgment.TriggerPolicyDecision, PromptVersion: judgment.PromptVersion,
		ModelProfile: "test", CreatedAt: createdAt, UpdatedAt: createdAt,
	})
	if err != nil {
		t.Fatalf("SaveDirect: %v", err)
	}

	adminCookie, _ := loginForTest(t, handler, "admin", "123456")
	viewerCookie, _ := loginForTest(t, handler, "viewer", "123456")

	getAlerts := func(cookie *http.Cookie) alertListResponse {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/api/v1/runtime/alerts", nil)
		req.AddCookie(cookie)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET alerts status=%d body=%s", rec.Code, rec.Body.String())
		}
		var body alertListResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("解析告警列表: %v", err)
		}
		return body
	}

	adminPage := getAlerts(adminCookie)
	var adminAlert *alertJudgmentJSON
	for _, item := range adminPage.Items {
		if item.Category == "prompt_injection" {
			adminAlert = item.Judgment
		}
	}
	if adminAlert == nil {
		t.Fatal("platform_admin 应看到告警的最新研判摘要")
	}
	if adminAlert.JudgmentID != saved.ID || adminAlert.Status != string(judgment.StatusFailed) ||
		adminAlert.Verdict != string(judgment.VerdictUndetermined) || adminAlert.ErrorCode != "model_unavailable" ||
		adminAlert.RecommendedAction != "review" || adminAlert.TriggerKind != string(judgment.TriggerPolicyDecision) ||
		adminAlert.Stale {
		t.Fatalf("研判摘要字段错误: %+v", adminAlert)
	}

	viewerPage := getAlerts(viewerCookie)
	for _, item := range viewerPage.Items {
		if item.Judgment != nil {
			t.Fatalf("viewer 不应看到研判结论: %+v", item.Judgment)
		}
	}

	// A viewer principal without runtime:judgment_read must also get a triage
	// response without the judgment summary.
	srv := &server{runtime: store}
	req := httptest.NewRequest(http.MethodPost, "/api/v1/runtime/alerts/"+alert.ID+"/triage",
		strings.NewReader(`{"status":"triaged"}`))
	req.Header.Set("Content-Type", "application/json")
	req.SetPathValue("alertID", alert.ID)
	req = req.WithContext(withPrincipal(req.Context(), principal{User: identity.User{
		ID: "viewer-principal", OrganizationID: orgID, Role: identity.RoleViewer,
	}}))
	rec := httptest.NewRecorder()
	srv.handleTriageAlert(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("分诊 status=%d body=%s", rec.Code, rec.Body.String())
	}
	var triaged map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &triaged); err != nil {
		t.Fatalf("解析分诊响应: %v", err)
	}
	if raw, ok := triaged["judgment"]; ok && string(raw) != "null" {
		t.Fatalf("无权限的分诊响应不应带研判摘要: %s", raw)
	}
}

func TestAlertDetectionIsAIContextOnly(t *testing.T) {
	ai := runtime.Alert{
		ProtectionID: "runtime.ai-context", Category: "prompt_injection",
		DetectionName: "凭据窃取与外传",
		Reason:        "模型判断会话正在读取凭据并外传",
		Judgment:      &runtime.AlertJudgmentSummary{Status: "succeeded", Verdict: "malicious"},
	}
	failed := runtime.Alert{
		Category: "prompt_injection", Reason: "模型不可用",
		Judgment: &runtime.AlertJudgmentSummary{Status: "failed", Verdict: "undetermined"},
	}
	benign := runtime.Alert{
		Category: "prompt_injection",
		Judgment: &runtime.AlertJudgmentSummary{Status: "succeeded", Verdict: "benign"},
	}
	noJudgment := runtime.Alert{Category: "egress", Reason: "可疑外联"}

	cases := []struct {
		name       string
		item       runtime.Alert
		read       bool
		wantSource string
		wantTitle  string
		wantLabel  string
		wantReason string
	}{
		{"ai", ai, true, "ai", "AI 上下文：凭据窃取与外传", "AI 上下文命中", "模型判断会话正在读取凭据并外传"},
		{"failed-is-unknown", failed, true, "unknown", "模型不可用", "来源未知", "模型不可用"},
		{"benign-is-unknown", benign, true, "unknown", "提示词注入", "来源未知", ""},
		{"no-judgment-is-unknown", noJudgment, true, "unknown", "可疑外联", "来源未知", "可疑外联"},
		{"viewer-cannot-infer-ai", ai, false, "unknown", "运行时风险", "来源未知", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := buildAlertDetection(tc.item, tc.read)
			if got.Source != tc.wantSource {
				t.Fatalf("source=%q want %q", got.Source, tc.wantSource)
			}
			if got.DisplayTitle != tc.wantTitle {
				t.Fatalf("display_title=%q want %q", got.DisplayTitle, tc.wantTitle)
			}
			if got.SourceLabel != tc.wantLabel {
				t.Fatalf("source_label=%q want %q", got.SourceLabel, tc.wantLabel)
			}
			if got.Reason != tc.wantReason {
				t.Fatalf("reason=%q want %q", got.Reason, tc.wantReason)
			}
		})
	}

	viewer := buildAlertDetection(ai, false)
	if viewer.Source != "unknown" || viewer.CategoryLabel != "" || viewer.Reason != "" ||
		viewer.DisplayTitle != "运行时风险" || viewer.BasisTitle != "运行时风险" {
		t.Fatalf("无研判权限的 viewer 不应推断 AI 命中: %+v", viewer)
	}
	if aiDetection := buildAlertDetection(ai, true); aiDetection.Name != "凭据窃取与外传" ||
		aiDetection.BasisTitle != "凭据窃取与外传" || aiDetection.HitObject != "会话上下文" ||
		aiDetection.EvidenceLabel != "AI 研判依据" ||
		aiDetection.EmptyEvidenceNote == "" {
		t.Fatalf("AI-only 告警应说明会话上下文依据: %+v", aiDetection)
	}
}

func TestRuntimeAlertsHTTPShowsStandaloneAIContextHit(t *testing.T) {
	handler, store, _ := newTestServer(t)
	ctx := context.Background()
	orgID, endpointID := seedAlertTestData(t, store)
	if n, err := store.IngestEvents(ctx, orgID, makeDecisionEvents(t, endpointID)); err != nil || n != 3 {
		t.Fatalf("IngestEvents n=%d err=%v", n, err)
	}
	var internalSessionID string
	if err := store.Pool().QueryRow(ctx, `
SELECT id::text FROM agent_sessions
WHERE organization_id = $1 AND native_session_id = 'sess-http'
ORDER BY started_at DESC LIMIT 1`, orgID).Scan(&internalSessionID); err != nil {
		t.Fatalf("查询内部会话: %v", err)
	}
	saved, err := store.SaveDirect(ctx, judgment.Judgment{
		OrganizationID: orgID, EventID: "ai-only-1", SessionID: internalSessionID,
		EndpointID: endpointID, Status: judgment.StatusSucceeded,
		Verdict: judgment.VerdictMalicious, RiskScore: 86, Confidence: 0.92,
		RecommendedAction: "block", Categories: []string{"prompt_injection"},
		DetectionName: "凭据窃取与外传",
		Rationale:     "模型识别到会话正在读取凭证并外传",
		TriggerKind:   judgment.TriggerSessionEvent, ModelName: "test-model",
		CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	})
	if err != nil {
		t.Fatalf("SaveDirect AI-only: %v", err)
	}
	if saved.AlertID == "" {
		t.Fatal("AI-only 研判未生成独立告警")
	}

	adminCookie, _ := loginForTest(t, handler, "admin", "123456")
	viewerCookie, _ := loginForTest(t, handler, "viewer", "123456")
	getAlerts := func(cookie *http.Cookie) alertListResponse {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/api/v1/runtime/alerts?limit=100", nil)
		req.AddCookie(cookie)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET alerts status=%d body=%s", rec.Code, rec.Body.String())
		}
		var body alertListResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("解析告警列表: %v", err)
		}
		return body
	}

	adminPage := getAlerts(adminCookie)
	adminIdx := -1
	for i, item := range adminPage.Items {
		if item.AlertID == saved.AlertID {
			adminIdx = i
			break
		}
	}
	if adminIdx < 0 {
		t.Fatalf("告警列表未展示 AI-only 告警 %s", saved.AlertID)
	}
	adminAI := adminPage.Items[adminIdx]
	if adminAI.Detection == nil || adminAI.Detection.Source != "ai" {
		t.Fatalf("AI-only 告警来源错误: %+v", adminAI)
	}
	if adminAI.Detection.Name != "凭据窃取与外传" || adminAI.Detection.BasisTitle != "凭据窃取与外传" {
		t.Fatalf("AI-only 告警应展示模型生成的检测名称: %+v", adminAI.Detection)
	}
	if adminAI.Judgment == nil || adminAI.Judgment.Verdict != "malicious" {
		t.Fatalf("AI-only 告警应关联恶意研判: %+v", adminAI.Judgment)
	}
	if adminAI.Scope.RuntimeSessionID != internalSessionID {
		t.Fatalf("AI-only 告警内部会话错误: %+v", adminAI.Scope)
	}

	viewerPage := getAlerts(viewerCookie)
	viewerIdx := -1
	for i, item := range viewerPage.Items {
		if item.AlertID == saved.AlertID {
			viewerIdx = i
			break
		}
	}
	if viewerIdx < 0 {
		t.Fatalf("viewer 应能看到 AI-only 告警本身")
	}
	viewerAI := viewerPage.Items[viewerIdx]
	if viewerAI.Judgment != nil {
		t.Fatalf("无研判权限的 viewer 不应看到 AI 研判: %+v", viewerAI.Judgment)
	}
	if viewerAI.Detection == nil || viewerAI.Detection.Source != "unknown" {
		t.Fatalf("无研判权限的 viewer 不应推断 AI 命中: %+v", viewerAI.Detection)
	}
	if viewerAI.Detection.CategoryLabel != "" || viewerAI.Detection.Reason != "" {
		t.Fatalf("无研判权限的 viewer 不应看到 AI 类别或理由: %+v", viewerAI.Detection)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/runtime/alerts/"+saved.AlertID+"/detections", nil)
	req.AddCookie(adminCookie)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("检测历史 status=%d body=%s", rec.Code, rec.Body.String())
	}
	var history struct {
		Items []struct {
			DetectionName string `json:"detection_name"`
			Shadow        bool   `json:"shadow"`
		} `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &history); err != nil {
		t.Fatalf("解析检测历史: %v", err)
	}
	if len(history.Items) != 1 || history.Items[0].DetectionName != "凭据窃取与外传" || history.Items[0].Shadow {
		t.Fatalf("检测历史 = %+v", history.Items)
	}
}

// fakeAlertTriageSyncStore records the follow-up sync triggered by a successful
// alert triage without requiring a database.
type fakeAlertTriageSyncStore struct {
	runtime.Store
	alert       runtime.Alert
	triageErr   error
	syncCalls   int
	syncOrgID   string
	syncAlertID string
	syncStatus  runtime.AlertStatus
	syncErr     error
}

func (f *fakeAlertTriageSyncStore) TriageAlert(context.Context, string, string, runtime.AlertTriage) (runtime.Alert, error) {
	if f.triageErr != nil {
		return runtime.Alert{}, f.triageErr
	}
	return f.alert, nil
}

func (f *fakeAlertTriageSyncStore) SyncFindingTriageFromAlert(_ context.Context, orgID, alertID string, status runtime.AlertStatus) (int64, error) {
	f.syncCalls++
	f.syncOrgID, f.syncAlertID, f.syncStatus = orgID, alertID, status
	if f.syncErr != nil {
		return 0, f.syncErr
	}
	return 1, nil
}

func TestTriageAlertSyncsFindingsBestEffort(t *testing.T) {
	store := &fakeAlertTriageSyncStore{alert: runtime.Alert{ID: "alert-1", Status: runtime.AlertFalsePositive}}
	srv := &server{runtime: store}
	newRequest := func() *http.Request {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/runtime/alerts/alert-1/triage",
			strings.NewReader(`{"status":"false_positive"}`))
		req.Header.Set("Content-Type", "application/json")
		req.SetPathValue("alertID", "alert-1")
		return req.WithContext(withPrincipal(req.Context(), principal{User: identity.User{
			ID: "u1", OrganizationID: "org-1", Role: identity.RoleViewer,
		}}))
	}

	rec := httptest.NewRecorder()
	srv.handleTriageAlert(rec, newRequest())
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if store.syncCalls != 1 || store.syncOrgID != "org-1" || store.syncAlertID != "alert-1" ||
		store.syncStatus != runtime.AlertFalsePositive {
		t.Fatalf("同步调用参数错误: calls=%d org=%q alert=%q status=%q",
			store.syncCalls, store.syncOrgID, store.syncAlertID, store.syncStatus)
	}

	// A sync failure must never fail the already-committed alert triage.
	store.syncErr = errors.New("sync failed")
	rec = httptest.NewRecorder()
	srv.handleTriageAlert(rec, newRequest())
	if rec.Code != http.StatusOK {
		t.Fatalf("同步失败不应影响主操作: status=%d body=%s", rec.Code, rec.Body.String())
	}
	if store.syncCalls != 2 {
		t.Fatalf("同步失败后仍应记录调用: calls=%d", store.syncCalls)
	}
}
