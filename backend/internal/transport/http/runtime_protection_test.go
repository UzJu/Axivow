package httptransport

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/dlp"
	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/policy"
)

// fakeProtectionPolicyStore 按 category 分开保存策略行与 revision，用于验证
// 运行时防护与敏感信息防护互不覆盖。
type fakeProtectionPolicyStore struct {
	policy.Store
	policies  map[string]policy.Policy
	revisions map[string]map[int]policy.Revision
	saved     map[string]policy.Revision
	nextID    int
}

func newFakeProtectionPolicyStore() *fakeProtectionPolicyStore {
	return &fakeProtectionPolicyStore{
		policies:  map[string]policy.Policy{},
		revisions: map[string]map[int]policy.Revision{},
		saved:     map[string]policy.Revision{},
	}
}

func (f *fakeProtectionPolicyStore) GetPolicyByCategory(_ context.Context, _, category string) (policy.Policy, error) {
	pol, ok := f.policies[category]
	if !ok {
		return policy.Policy{}, policy.ErrNotFound
	}
	return pol, nil
}

func (f *fakeProtectionPolicyStore) CreatePolicy(_ context.Context, _, name, category string) (policy.Policy, error) {
	f.nextID++
	pol := policy.Policy{ID: fmt.Sprintf("p%d", f.nextID), Name: name, Category: category, Status: policy.StatusDraft}
	f.policies[category] = pol
	return pol, nil
}

func (f *fakeProtectionPolicyStore) UpsertRevision(_ context.Context, _, policyID string, revision int, yamlText, hash string) (policy.Revision, error) {
	rev := policy.Revision{PolicyID: policyID, Revision: revision, PolicyYAML: yamlText, Hash: hash, Status: policy.StatusDraft}
	if f.revisions[policyID] == nil {
		f.revisions[policyID] = map[int]policy.Revision{}
	}
	f.revisions[policyID][revision] = rev
	for category, pol := range f.policies {
		if pol.ID != policyID {
			continue
		}
		pol.CurrentRevision = revision
		f.policies[category] = pol
		f.saved[category] = rev
	}
	return rev, nil
}

func (f *fakeProtectionPolicyStore) GetRevision(_ context.Context, _, policyID string, revision int) (policy.Revision, error) {
	if revs := f.revisions[policyID]; revs != nil {
		if rev, ok := revs[revision]; ok {
			return rev, nil
		}
	}
	return policy.Revision{}, policy.ErrNotFound
}

func (f *fakeProtectionPolicyStore) PublishRevision(_ context.Context, _, policyID string, revision int, mode policy.Mode) (policy.Policy, error) {
	for category, pol := range f.policies {
		if pol.ID != policyID {
			continue
		}
		status := policy.StatusObservePublished
		if mode == policy.ModeBlock {
			status = policy.StatusBlockPublished
		}
		pol.Mode = mode
		pol.Status = status
		pol.CurrentRevision = revision
		f.policies[category] = pol
		revs := f.revisions[policyID]
		for n, rev := range revs {
			if n == revision {
				rev.Status = status
			} else if rev.Status == policy.StatusObservePublished || rev.Status == policy.StatusBlockPublished {
				rev.Status = policy.StatusSuperseded
			}
			revs[n] = rev
		}
		return pol, nil
	}
	return policy.Policy{}, policy.ErrNotFound
}

// seedPolicy 直接写入一条已存在的策略行和 revision，便于构造独立分类的初始状态。
func seedPolicy(t *testing.T, f *fakeProtectionPolicyStore, category, name string, mode policy.Mode, status policy.Status, yamlText string) policy.Policy {
	t.Helper()
	pol, err := f.CreatePolicy(context.Background(), "org-1", name, category)
	if err != nil {
		t.Fatalf("CreatePolicy: %v", err)
	}
	if _, err := f.UpsertRevision(context.Background(), "org-1", pol.ID, 1, yamlText, "hash-"+category); err != nil {
		t.Fatalf("UpsertRevision: %v", err)
	}
	pol = f.policies[category]
	pol.Mode = mode
	pol.Status = status
	pol.CurrentRevision = 1
	f.policies[category] = pol
	rev := f.revisions[pol.ID][1]
	rev.Status = status
	f.revisions[pol.ID][1] = rev
	return pol
}

func runtimeProtectionRequest(method, body string) *http.Request {
	req := httptest.NewRequest(method, "/api/v1/runtime-protection", strings.NewReader(body))
	return req.WithContext(withPrincipal(req.Context(), principal{
		User: identity.User{OrganizationID: "org-1", Role: identity.RoleSecurityAdmin},
	}))
}

func runtimePolicyYAML(mode string, overrides []dlp.BuiltinRuleOverride) string {
	yamlText, err := dlp.RenderPolicyYAMLWithBuiltins(runtimePolicyName, mode, nil, nil, nil, overrides, false)
	if err != nil {
		panic(err)
	}
	return yamlText
}

func decodeRuntimeResponse(t *testing.T, rec *httptest.ResponseRecorder) runtimeProtectionResponse {
	t.Helper()
	var resp runtimeProtectionResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("解析响应: %v", err)
	}
	return resp
}

func TestRuntimeProtectionGetDefaults(t *testing.T) {
	s := &server{policies: newFakeProtectionPolicyStore()}
	rec := httptest.NewRecorder()
	s.handleGetRuntimeProtection(rec, runtimeProtectionRequest(http.MethodGet, ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET status = %d: %s", rec.Code, rec.Body.String())
	}
	resp := decodeRuntimeResponse(t, rec)
	if resp.PolicyName != runtimePolicyName || resp.Mode != dlp.ModeObserve || resp.Status != string(policy.StatusDraft) {
		t.Fatalf("默认响应 = %+v", resp)
	}
	if len(resp.BuiltinRules) != 20 {
		t.Fatalf("builtin_rules 数量 = %d，期望 20", len(resp.BuiltinRules))
	}
	if resp.Scope.Products == nil || len(resp.Scope.Products) != 0 {
		t.Fatalf("默认 scope = %+v，期望空 products 数组", resp.Scope)
	}
}

func TestRuntimeProtectionSaveAndPublish(t *testing.T) {
	store := newFakeProtectionPolicyStore()
	s := &server{policies: store}
	body := `{"mode":"observe","scope":{"products":["claude-code"]},"builtin_rules":[{"id":"rt.command.download_exec","enabled":false}]}`
	rec := httptest.NewRecorder()
	s.handleSaveRuntimeProtection(rec, runtimeProtectionRequest(http.MethodPut, body))
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT status = %d: %s", rec.Code, rec.Body.String())
	}
	var saveResp runtimeProtectionSaveResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &saveResp); err != nil {
		t.Fatalf("解析 PUT 响应: %v", err)
	}
	if saveResp.Revision != 1 || saveResp.PolicyID == "" {
		t.Fatalf("保存响应 = %+v", saveResp)
	}
	stored := store.saved[policy.CategoryRuntime]
	mode, products, detectors, rules, builtins, err := dlp.ParsePolicyConfigWithBuiltins(stored.PolicyYAML)
	if err != nil {
		t.Fatalf("解析保存的 YAML: %v", err)
	}
	if mode != dlp.ModeObserve || len(products) != 1 || len(detectors) != 0 || len(rules) != 0 {
		t.Fatalf("运行时策略内容 = mode %q products %v detectors %d rules %d", mode, products, len(detectors), len(rules))
	}
	if len(builtins) != 1 || builtins[0].ID != "rt.command.download_exec" {
		t.Fatalf("内置覆盖 = %+v", builtins)
	}
	if !strings.Contains(stored.PolicyYAML, "name: "+runtimePolicyName) {
		t.Fatalf("策略名称错误:\n%s", stored.PolicyYAML)
	}

	// 发布 observe。
	rec = httptest.NewRecorder()
	s.handlePublishRuntimeProtection(rec, runtimeProtectionRequest(http.MethodPost, `{"mode":"observe"}`))
	if rec.Code != http.StatusAccepted {
		t.Fatalf("publish status = %d: %s", rec.Code, rec.Body.String())
	}
	if store.policies[policy.CategoryRuntime].Status != policy.StatusObservePublished {
		t.Fatalf("发布后状态 = %q", store.policies[policy.CategoryRuntime].Status)
	}
}

func TestRuntimeProtectionRejectsSensitiveFields(t *testing.T) {
	for _, body := range []string{
		`{"mode":"observe","detectors":[]}`,
		`{"mode":"observe","rules":[]}`,
	} {
		s := &server{policies: newFakeProtectionPolicyStore()}
		rec := httptest.NewRecorder()
		s.handleSaveRuntimeProtection(rec, runtimeProtectionRequest(http.MethodPut, body))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("body %s status = %d，期望 400: %s", body, rec.Code, rec.Body.String())
		}
	}
}

func TestSensitiveProtectionRejectsBuiltinRules(t *testing.T) {
	store := &fakeSensitivePolicyStore{}
	s := &server{policies: store}
	rec := httptest.NewRecorder()
	body := `{"mode":"observe","detectors":[],"rules":[],"builtin_rules":[{"id":"rt.command.privilege","enabled":false}]}`
	s.handleSaveSensitiveProtection(rec, sensitiveProtectionRequest(http.MethodPut, body))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("PUT status = %d，期望 400: %s", rec.Code, rec.Body.String())
	}
	if store.saved.PolicyYAML != "" {
		t.Fatalf("包含 builtin_rules 的请求不应保存: %s", store.saved.PolicyYAML)
	}
}

func TestSensitiveProtectionGetOmitsBuiltinRules(t *testing.T) {
	s := &server{policies: &fakeSensitivePolicyStore{}}
	rec := httptest.NewRecorder()
	s.handleGetSensitiveProtection(rec, sensitiveProtectionRequest(http.MethodGet, ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET status = %d: %s", rec.Code, rec.Body.String())
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("解析响应: %v", err)
	}
	if _, ok := raw["builtin_rules"]; ok {
		t.Fatal("敏感信息防护 GET 不应返回 builtin_rules")
	}
}

func TestRuntimeSaveDoesNotTouchSensitivePolicy(t *testing.T) {
	store := newFakeProtectionPolicyStore()
	sensitive := seedPolicy(t, store, policy.CategorySensitiveData, sensitivePolicyName,
		policy.ModeBlock, policy.StatusBlockPublished, sensitiveRuleYAML(dlp.ModeBlock, ""))
	s := &server{policies: store}
	rec := httptest.NewRecorder()
	body := `{"mode":"observe","builtin_rules":[{"id":"rt.command.privilege","enabled":false}]}`
	s.handleSaveRuntimeProtection(rec, runtimeProtectionRequest(http.MethodPut, body))
	if rec.Code != http.StatusOK {
		t.Fatalf("runtime PUT status = %d: %s", rec.Code, rec.Body.String())
	}
	after := store.policies[policy.CategorySensitiveData]
	if after.Mode != policy.ModeBlock || after.Status != policy.StatusBlockPublished || after.CurrentRevision != 1 {
		t.Fatalf("运行时保存改变了敏感策略: %+v", after)
	}
	if _, ok := store.revisions[sensitive.ID][2]; ok {
		t.Fatal("运行时保存不应为敏感策略创建 revision")
	}
	if store.saved[policy.CategoryRuntime].PolicyID == sensitive.ID {
		t.Fatal("运行时保存写入了敏感策略行")
	}
}

func TestSensitiveSaveDoesNotTouchRuntimePolicy(t *testing.T) {
	store := newFakeProtectionPolicyStore()
	runtimePolicy := seedPolicy(t, store, policy.CategoryRuntime, runtimePolicyName,
		policy.ModeObserve, policy.StatusObservePublished, runtimePolicyYAML(dlp.ModeObserve, nil))
	s := &server{policies: store}
	rec := httptest.NewRecorder()
	body := `{"mode":"block","detectors":[],"rules":[]}`
	s.handleSaveSensitiveProtection(rec, sensitiveProtectionRequest(http.MethodPut, body))
	if rec.Code != http.StatusOK {
		t.Fatalf("sensitive PUT status = %d: %s", rec.Code, rec.Body.String())
	}
	after := store.policies[policy.CategoryRuntime]
	if after.Mode != policy.ModeObserve || after.Status != policy.StatusObservePublished || after.CurrentRevision != 1 {
		t.Fatalf("敏感保存改变了运行时策略: %+v", after)
	}
	if _, ok := store.revisions[runtimePolicy.ID][2]; ok {
		t.Fatal("敏感保存不应为运行时策略创建 revision")
	}
}

func TestRuntimePublishDoesNotChangeSensitivePolicy(t *testing.T) {
	store := newFakeProtectionPolicyStore()
	seedPolicy(t, store, policy.CategoryRuntime, runtimePolicyName,
		policy.ModeObserve, policy.StatusObservePublished, runtimePolicyYAML(dlp.ModeObserve, nil))
	sensitive := seedPolicy(t, store, policy.CategorySensitiveData, sensitivePolicyName,
		policy.ModeBlock, policy.StatusBlockPublished, sensitiveRuleYAML(dlp.ModeBlock, ""))
	s := &server{policies: store}
	rec := httptest.NewRecorder()
	s.handlePublishRuntimeProtection(rec, runtimeProtectionRequest(http.MethodPost, `{"mode":"observe"}`))
	if rec.Code != http.StatusAccepted {
		t.Fatalf("runtime publish status = %d: %s", rec.Code, rec.Body.String())
	}
	after := store.policies[policy.CategorySensitiveData]
	if after.Mode != policy.ModeBlock || after.Status != policy.StatusBlockPublished || after.CurrentRevision != 1 {
		t.Fatalf("运行时发布改变了敏感策略: %+v", after)
	}
	if got := store.revisions[sensitive.ID][1].Status; got != policy.StatusBlockPublished {
		t.Fatalf("敏感 revision 状态 = %q，期望 block_published", got)
	}
}

func TestSensitivePublishDoesNotChangeRuntimePolicy(t *testing.T) {
	store := newFakeProtectionPolicyStore()
	runtimePolicy := seedPolicy(t, store, policy.CategoryRuntime, runtimePolicyName,
		policy.ModeObserve, policy.StatusObservePublished, runtimePolicyYAML(dlp.ModeObserve, nil))
	seedPolicy(t, store, policy.CategorySensitiveData, sensitivePolicyName,
		policy.ModeObserve, policy.StatusObservePublished, sensitiveRuleYAML(dlp.ModeObserve, ""))
	s := &server{policies: store}
	rec := httptest.NewRecorder()
	s.handlePublishSensitiveProtection(rec, sensitiveProtectionRequest(http.MethodPost, `{"mode":"observe"}`))
	if rec.Code != http.StatusAccepted {
		t.Fatalf("sensitive publish status = %d: %s", rec.Code, rec.Body.String())
	}
	after := store.policies[policy.CategoryRuntime]
	if after.Mode != policy.ModeObserve || after.Status != policy.StatusObservePublished || after.CurrentRevision != 1 {
		t.Fatalf("敏感发布改变了运行时策略: %+v", after)
	}
	if got := store.revisions[runtimePolicy.ID][1].Status; got != policy.StatusObservePublished {
		t.Fatalf("运行时 revision 状态 = %q，期望 observe_published", got)
	}
}
