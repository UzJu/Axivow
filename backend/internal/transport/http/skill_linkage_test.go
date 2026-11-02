package httptransport

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// fakeSkillLinkageStore embeds the runtime.Store port so it can be assigned to
// server.runtime while only implementing the linkage read model used here.
type fakeSkillLinkageStore struct {
	runtime.Store
	page    runtime.SkillRuntimeInvocationPage
	related runtime.AlertRelatedSkills
	err     error

	gotOrgID  string
	gotID     string
	gotLimit  int
	gotOffset int
	alertCall bool
}

func (f *fakeSkillLinkageStore) ListSkillRuntimeInvocations(_ context.Context, orgID, assetID string, limit, offset int) (runtime.SkillRuntimeInvocationPage, error) {
	f.gotOrgID, f.gotID, f.gotLimit, f.gotOffset = orgID, assetID, limit, offset
	return f.page, f.err
}

func (f *fakeSkillLinkageStore) ListAlertRelatedSkills(_ context.Context, orgID, alertID string, limit int) (runtime.AlertRelatedSkills, error) {
	f.gotOrgID, f.gotID, f.gotLimit, f.alertCall = orgID, alertID, limit, true
	return f.related, f.err
}

func skillLinkageRequest(t *testing.T, target string, pathName, pathValue string) *http.Request {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, target, nil)
	req.SetPathValue(pathName, pathValue)
	return req.WithContext(withPrincipal(req.Context(), principal{
		User: identity.User{ID: "user-1", OrganizationID: "org-1"},
	}))
}

func TestSkillRuntimeInvocationsHandler(t *testing.T) {
	store := &fakeSkillLinkageStore{page: runtime.SkillRuntimeInvocationPage{
		Items: []runtime.SkillRuntimeInvocation{{
			SessionID: "session-1", EndpointID: "endpoint-1", EndpointHostname: "host-1",
			AgentProduct: "claude-code", NativeSessionID: "native-1",
			SessionStatus: "active", ToolUseID: "tool-1", InvocationCount: 2, AlertCount: 3,
		}},
		Total: 1, Limit: 5, Offset: 10,
	}}
	srv := &server{runtime: store}
	rec := httptest.NewRecorder()
	srv.handleSkillRuntimeInvocations(rec, skillLinkageRequest(t,
		"/api/v1/assets/asset-1/runtime-invocations?limit=5&offset=10", "id", "asset-1"))

	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if store.gotOrgID != "org-1" || store.gotID != "asset-1" || store.gotLimit != 5 || store.gotOffset != 10 {
		t.Fatalf("store 参数错误: org=%q id=%q limit=%d offset=%d",
			store.gotOrgID, store.gotID, store.gotLimit, store.gotOffset)
	}
	var body runtime.SkillRuntimeInvocationPage
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("解析响应: %v", err)
	}
	if body.Total != 1 || len(body.Items) != 1 || body.Items[0].SessionID != "session-1" || body.Items[0].AlertCount != 3 {
		t.Fatalf("响应不匹配: %+v", body)
	}
}

func TestSkillRuntimeInvocationsHandlerValidation(t *testing.T) {
	for _, target := range []string{
		"/api/v1/assets/asset-1/runtime-invocations?limit=0",
		"/api/v1/assets/asset-1/runtime-invocations?limit=101",
		"/api/v1/assets/asset-1/runtime-invocations?offset=-1",
		"/api/v1/assets/asset-1/runtime-invocations?limit=abc",
	} {
		store := &fakeSkillLinkageStore{}
		srv := &server{runtime: store}
		rec := httptest.NewRecorder()
		srv.handleSkillRuntimeInvocations(rec, skillLinkageRequest(t, target, "id", "asset-1"))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s status=%d，期望 400", target, rec.Code)
		}
		if store.gotID != "" {
			t.Fatalf("%s 不应调用 store", target)
		}
	}
}

func TestSkillRuntimeInvocationsHandlerNotFound(t *testing.T) {
	srv := &server{runtime: &fakeSkillLinkageStore{err: runtime.ErrNotFound}}
	rec := httptest.NewRecorder()
	srv.handleSkillRuntimeInvocations(rec, skillLinkageRequest(t,
		"/api/v1/assets/missing/runtime-invocations", "id", "missing"))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status=%d body=%s，期望 404", rec.Code, rec.Body.String())
	}
}

func TestAlertRelatedSkillsHandler(t *testing.T) {
	store := &fakeSkillLinkageStore{related: runtime.AlertRelatedSkills{
		AlertID: "alert-1",
		Matched: []runtime.AlertRelatedSkill{{
			AssetID: "asset-1", Name: "update-config", EndpointID: "endpoint-1",
			SessionID: "session-1", Evidence: []string{"tool_input.skill=update-config"},
		}},
		Unmatched: []runtime.UnmatchedSkillName{{Name: "unknown-skill"}},
		Basis:     []string{"告警会话由内部会话 ID 关联"},
		Note:      runtime.AlertSkillLinkageNote,
	}}
	srv := &server{runtime: store}
	rec := httptest.NewRecorder()
	srv.handleAlertRelatedSkills(rec, skillLinkageRequest(t,
		"/api/v1/runtime/alerts/alert-1/related-skills?limit=5", "alertID", "alert-1"))

	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if !store.alertCall || store.gotOrgID != "org-1" || store.gotID != "alert-1" || store.gotLimit != 5 {
		t.Fatalf("store 参数错误: called=%v org=%q id=%q limit=%d",
			store.alertCall, store.gotOrgID, store.gotID, store.gotLimit)
	}
	var body runtime.AlertRelatedSkills
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("解析响应: %v", err)
	}
	if len(body.Matched) != 1 || body.Matched[0].AssetID != "asset-1" || len(body.Unmatched) != 1 {
		t.Fatalf("响应不匹配: %+v", body)
	}
	if body.Note == "" {
		t.Fatal("响应缺少因果边界说明")
	}
}

func TestAlertRelatedSkillsHandlerNotFound(t *testing.T) {
	srv := &server{runtime: &fakeSkillLinkageStore{err: runtime.ErrNotFound}}
	rec := httptest.NewRecorder()
	srv.handleAlertRelatedSkills(rec, skillLinkageRequest(t,
		"/api/v1/runtime/alerts/missing/related-skills", "alertID", "missing"))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status=%d body=%s，期望 404", rec.Code, rec.Body.String())
	}
}

func TestSkillLinkageStoreUnavailable(t *testing.T) {
	// A runtime.Store that does not implement SkillLinkageStore must be
	// reported as unavailable, not as a panic or an empty success.
	srv := &server{runtime: unavailableRuntimeStore{}}
	rec := httptest.NewRecorder()
	srv.handleSkillRuntimeInvocations(rec, skillLinkageRequest(t,
		"/api/v1/assets/asset-1/runtime-invocations", "id", "asset-1"))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status=%d body=%s，期望 503", rec.Code, rec.Body.String())
	}
}

type unavailableRuntimeStore struct {
	runtime.Store
}
