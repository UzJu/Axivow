package httptransport

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/identity"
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
	if n, err := store.IngestEvents(ctx, orgID, makeAlertEvents(t, endpointID)); err != nil || n != 3 {
		t.Fatalf("IngestEvents n=%d err=%v", n, err)
	}
	page, err := store.ListAlerts(ctx, orgID, runtime.AlertFilter{})
	if err != nil {
		t.Fatalf("ListAlerts: %v", err)
	}
	var alert runtime.Alert
	for _, item := range page.Items {
		if item.RuleID == "rule-1" {
			alert = item
		}
	}
	if alert.ID == "" || alert.Scope.SessionID == "" {
		t.Fatalf("未找到可用于同步研判匹配的告警: %+v", page.Items)
	}

	base := time.Date(2026, 11, 1, 0, 5, 0, 0, time.UTC)
	syncItem, err := store.SaveDirect(ctx, judgment.Judgment{
		OrganizationID: orgID, AlertID: "", EventID: "sync-judgment",
		SessionID: alert.Scope.SessionID, RuleID: alert.RuleID,
		Status: judgment.StatusSucceeded, Verdict: judgment.VerdictSuspicious,
		RiskScore: 55, Confidence: 0.7, RecommendedAction: "review",
		TriggerKind: judgment.TriggerPolicyDecision, PromptVersion: judgment.PromptVersion,
		ModelProfile: "test", CreatedAt: base, UpdatedAt: base,
	})
	if err != nil {
		t.Fatalf("SaveDirect sync: %v", err)
	}
	asyncItem, err := store.SaveDirect(ctx, judgment.Judgment{
		OrganizationID: orgID, AlertID: alert.ID, EventID: "async-judgment",
		SessionID: alert.Scope.RuntimeSessionID, RuleID: alert.RuleID,
		Status: judgment.StatusSucceeded, Verdict: judgment.VerdictMalicious,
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
