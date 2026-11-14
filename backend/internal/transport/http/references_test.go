package httptransport

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/authorization"
	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/modelprovider"
	"github.com/UzJu/Axivow/backend/internal/runtime"
	"github.com/UzJu/Axivow/backend/internal/runtime/judgment"
	"github.com/UzJu/Axivow/backend/internal/toolgrant"
)

// 引用目录只返回选择所需字段，并支持最小权限读取；这些测试同时覆盖
// 保存路径上的引用存在性校验。

type fakeReferenceInventory struct {
	inventory.Store
	endpoints []inventory.Endpoint
}

func (f *fakeReferenceInventory) ListEndpoints(context.Context, string, string, int, inventory.EndpointFilter) ([]inventory.Endpoint, string, error) {
	return f.endpoints, "", nil
}

type fakeReferenceRuntime struct {
	runtime.Store
	tree runtime.SessionTree
}

func (f *fakeReferenceRuntime) SessionTree(context.Context, string, int) (runtime.SessionTree, error) {
	return f.tree, nil
}

type fakeReferenceIdentity struct {
	identity.Store
	users []identity.User
}

func (f *fakeReferenceIdentity) GetUser(_ context.Context, _, userID string) (identity.User, error) {
	for _, user := range f.users {
		if user.ID == userID {
			return user, nil
		}
	}
	return identity.User{}, identity.ErrNotFound
}

func (f *fakeReferenceIdentity) ListUsers(context.Context, string, string, int) ([]identity.User, string, error) {
	return f.users, "", nil
}

func newReferenceModelService(t *testing.T) *modelprovider.Service {
	t.Helper()
	service, err := modelprovider.New(modelprovider.Config{
		Revision: "rev-1",
		Providers: []modelprovider.Provider{{
			ID: "p1", Protocol: "openai_compatible",
			BaseURL: "https://api.example.com", SecretFile: "/tmp/secret", Secret: "s",
		}},
		Profiles: []modelprovider.Profile{
			{ID: "text-1", Name: "通用推理", Provider: "p1", Model: "m1", TimeoutSeconds: 10, MaxOutputTokens: 100, MaxConcurrency: 1},
			{ID: "emb-1", Provider: "p1", Model: "e1", Kind: "embedding", TimeoutSeconds: 10, MaxConcurrency: 1},
		},
		DefaultProfile: "text-1",
	})
	if err != nil {
		t.Fatalf("构造模型服务失败: %v", err)
	}
	return service
}

func referenceRequest(target string) *http.Request {
	req := httptest.NewRequest(http.MethodGet, target, nil)
	p := principal{User: identity.User{ID: "user-1", OrganizationID: "org-1", Role: identity.RoleSecurityAdmin}}
	return req.WithContext(withPrincipal(req.Context(), p))
}

func decodeReferenceItems[T any](t *testing.T, rec *httptest.ResponseRecorder) []T {
	t.Helper()
	var body struct {
		Items []T `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("解析响应失败: %v（%s）", err, rec.Body.String())
	}
	return body.Items
}

func TestModelProfileReferences(t *testing.T) {
	s := &server{models: newReferenceModelService(t)}

	rec := httptest.NewRecorder()
	s.handleListModelProfileReferences(rec, referenceRequest("/api/v1/references/model-profiles"))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	items := decodeReferenceItems[modelProfileReference](t, rec)
	if len(items) != 2 {
		t.Fatalf("items = %d，期望 2", len(items))
	}
	if items[0].ID != "text-1" || items[0].Kind != "text" || !items[0].Default || items[0].Name != "通用推理" {
		t.Fatalf("文本 Profile 字段异常: %+v", items[0])
	}

	rec = httptest.NewRecorder()
	s.handleListModelProfileReferences(rec, referenceRequest("/api/v1/references/model-profiles?kind=embedding"))
	items = decodeReferenceItems[modelProfileReference](t, rec)
	if len(items) != 1 || items[0].ID != "emb-1" || items[0].Default {
		t.Fatalf("embedding 过滤异常: %+v", items)
	}

	rec = httptest.NewRecorder()
	s.handleListModelProfileReferences(rec, referenceRequest("/api/v1/references/model-profiles?kind=other"))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("非法 kind status = %d，期望 400", rec.Code)
	}
}

func TestAgentReferencesIncludeInstallationsAndInstances(t *testing.T) {
	s := &server{
		inventory: &fakeReferenceInventory{endpoints: []inventory.Endpoint{{
			ID: "ep-1", Hostname: "host-a", InstallationID: "install-1",
		}}},
		runtime: &fakeReferenceRuntime{tree: runtime.SessionTree{Endpoints: []runtime.SessionTreeEndpoint{{
			EndpointID: "ep-1",
			Hostname:   "host-a",
			Users: []runtime.SessionTreeUser{{Agents: []runtime.SessionTreeAgent{
				{AgentProduct: "claude-code", AgentInstanceID: "claude-1"},
				{AgentProduct: "codex", AgentInstanceID: "codex-1"},
			}}},
		}}}},
	}
	rec := httptest.NewRecorder()
	s.handleListAgentReferences(rec, referenceRequest("/api/v1/references/agents"))
	items := decodeReferenceItems[agentReference](t, rec)
	if len(items) != 3 {
		t.Fatalf("items = %d，期望 3: %+v", len(items), items)
	}
	found := map[string]string{}
	for _, item := range items {
		found[item.ID] = item.Type
	}
	if found["install-1"] != "installation" || found["claude-1"] != "instance" || found["codex-1"] != "instance" {
		t.Fatalf("引用类型异常: %+v", found)
	}
}

func TestAgentReferenceValidation(t *testing.T) {
	s := &server{
		inventory: &fakeReferenceInventory{endpoints: []inventory.Endpoint{{
			ID: "ep-1", Hostname: "host-a", InstallationID: "install-1",
		}}},
	}
	if status, _, _ := s.requireAgentReferences(context.Background(), "org-1", []agentReferenceCheck{
		{field: "parent_agent_id", id: "install-1"},
	}); status != 0 {
		t.Fatalf("已注册安装应通过，status = %d", status)
	}
	if status, code, _ := s.requireAgentReferences(context.Background(), "org-1", []agentReferenceCheck{
		{field: "child_agent_id", id: "ghost"},
	}); status != http.StatusBadRequest || code != "invalid_reference" {
		t.Fatalf("未知 Agent 应拒绝，status = %d code = %s", status, code)
	}

	// 没有可查询存储时跳过校验，保持测试与未装配部署可用。
	empty := &server{}
	if status, _, _ := empty.requireAgentReferences(context.Background(), "org-1", []agentReferenceCheck{
		{field: "parent_agent_id", id: "ghost"},
	}); status != 0 {
		t.Fatalf("无存储时应跳过校验，status = %d", status)
	}
}

func TestToolGrantPrincipalValidation(t *testing.T) {
	s := &server{
		identity: &fakeReferenceIdentity{users: []identity.User{{ID: "user-1", Username: "alice"}}},
		inventory: &fakeReferenceInventory{endpoints: []inventory.Endpoint{{
			ID: "ep-1", Hostname: "host-a", InstallationID: "install-1",
		}}},
	}
	if status, _, _ := s.requireToolGrantPrincipal(context.Background(), "org-1", "user", "user-1"); status != 0 {
		t.Fatalf("已有用户应通过，status = %d", status)
	}
	if status, code, _ := s.requireToolGrantPrincipal(context.Background(), "org-1", "user", "ghost"); status != http.StatusBadRequest || code != "invalid_reference" {
		t.Fatalf("未知用户应拒绝，status = %d code = %s", status, code)
	}
	if status, _, _ := s.requireToolGrantPrincipal(context.Background(), "org-1", "agent", "install-1"); status != 0 {
		t.Fatalf("已注册安装应通过，status = %d", status)
	}
	if status, code, _ := s.requireToolGrantPrincipal(context.Background(), "org-1", "agent", "ghost"); status != http.StatusBadRequest || code != "invalid_reference" {
		t.Fatalf("未知 Agent 应拒绝，status = %d code = %s", status, code)
	}
	// system 是内置标识，不校验。
	if status, _, _ := s.requireToolGrantPrincipal(context.Background(), "org-1", "system", "system"); status != 0 {
		t.Fatalf("system principal 不应校验，status = %d", status)
	}
}

func TestJudgmentProfileReferenceValidation(t *testing.T) {
	s := &server{models: newReferenceModelService(t)}
	item := judgment.DefaultSettings()
	item.ProfileID = "text-1"
	item.DetectionPlan.EmbeddingProfile = "emb-1"
	if status, _, message := s.requireJudgmentProfileReferences(item); status != 0 {
		t.Fatalf("有效引用应通过，status = %d %s", status, message)
	}

	item.ProfileID = "emb-1"
	if status, code, _ := s.requireJudgmentProfileReferences(item); status != http.StatusBadRequest || code != "invalid_reference" {
		t.Fatalf("文本字段引用 embedding 应拒绝，status = %d code = %s", status, code)
	}

	item = judgment.DefaultSettings()
	item.DetectionPlan.EmbeddingProfile = "text-1"
	if status, code, _ := s.requireJudgmentProfileReferences(item); status != http.StatusBadRequest || code != "invalid_reference" {
		t.Fatalf("embedding 字段引用文本模型应拒绝，status = %d code = %s", status, code)
	}

	item = judgment.DefaultSettings()
	item.SessionMemory.Summary.ProfileID = "ghost"
	if status, code, _ := s.requireJudgmentProfileReferences(item); status != http.StatusBadRequest || code != "invalid_reference" {
		t.Fatalf("未知 Profile 应拒绝，status = %d code = %s", status, code)
	}

	// 未装配模型服务时跳过校验。
	empty := &server{}
	if status, _, _ := empty.requireJudgmentProfileReferences(item); status != 0 {
		t.Fatalf("无模型服务时应跳过校验，status = %d", status)
	}
}

func TestCreateToolGrantRejectsUnknownReferences(t *testing.T) {
	svc := &fakeToolGrantHTTP{createFn: func(_ context.Context, _, _ string, in toolgrant.CreateInput) (toolgrant.Grant, error) {
		grant := sampleToolGrant(time.Now())
		grant.Principal = in.Principal
		return grant, nil
	}}
	s := &server{
		toolGrants: svc,
		identity:   &fakeReferenceIdentity{users: []identity.User{{ID: "user-1", Username: "alice"}}},
		inventory:  &fakeReferenceInventory{endpoints: []inventory.Endpoint{{ID: "ep-1", Hostname: "host-a", InstallationID: "install-1"}}},
	}
	body := `{"principal_type":"user","principal_id":"ghost","product":"claude-code","tool_pattern":"tool","allowed_actions":["execute"]}`
	rec := httptest.NewRecorder()
	s.handleCreateToolGrant(rec, toolGrantRequest(http.MethodPost, "/api/v1/tool-grants", body, identity.RoleSecurityAdmin, "user-a"))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("未知用户 status = %d，期望 400: %s", rec.Code, rec.Body.String())
	}

	body = `{"principal_type":"agent","principal_id":"install-1","product":"claude-code","tool_pattern":"tool","allowed_actions":["execute"]}`
	rec = httptest.NewRecorder()
	s.handleCreateToolGrant(rec, toolGrantRequest(http.MethodPost, "/api/v1/tool-grants", body, identity.RoleSecurityAdmin, "user-a"))
	if rec.Code != http.StatusCreated {
		t.Fatalf("已注册 Agent status = %d，期望 201: %s", rec.Code, rec.Body.String())
	}
}

func TestCreateDelegationRejectsUnknownReferences(t *testing.T) {
	svc := &fakeDelegationHTTP{createFn: func(_ context.Context, _, _, _ string, in authorization.CreateDelegationInput) (authorization.Delegation, error) {
		delegation := sampleDelegation(time.Now())
		delegation.ParentAgentID = in.ParentAgentID
		delegation.ChildAgentID = in.ChildAgentID
		return delegation, nil
	}}
	s := &server{
		delegations: svc,
		inventory:   &fakeReferenceInventory{endpoints: []inventory.Endpoint{{ID: "ep-1", Hostname: "host-a", InstallationID: "install-1"}}},
	}
	body := `{"parent_agent_id":"install-1","child_agent_id":"ghost","allowed_actions":["tool:execute"]}`
	rec := httptest.NewRecorder()
	s.handleCreateAgentDelegation(rec, delegationRequest(http.MethodPost, "/api/v1/agent-delegations", body, identity.RoleSecurityAdmin, "user-a"))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("未知子 Agent status = %d，期望 400: %s", rec.Code, rec.Body.String())
	}

	body = `{"parent_agent_id":"install-1","child_agent_id":"install-1","allowed_actions":["tool:execute"]}`
	rec = httptest.NewRecorder()
	s.handleCreateAgentDelegation(rec, delegationRequest(http.MethodPost, "/api/v1/agent-delegations", body, identity.RoleSecurityAdmin, "user-a"))
	// 已注册但父子相同由领域层拒绝，这里只确认引用校验没有误判。
	if rec.Code == http.StatusBadRequest {
		var failure errorBody
		if err := json.Unmarshal(rec.Body.Bytes(), &failure); err != nil || failure.Code == "invalid_reference" {
			t.Fatalf("相同的已注册 ID 不应被引用校验拒绝: %s", rec.Body.String())
		}
	}
}
