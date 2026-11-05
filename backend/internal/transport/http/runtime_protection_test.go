package httptransport

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/dlp"
	"github.com/UzJu/Axivow/backend/internal/policy"
)

// fakeProtectionPolicyStore 按 category 分开保存策略行与 revision，用于验证
// 敏感信息防护不会越过自己的 category 读写运行时策略。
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

// testRuntimePolicyName is the category-runtime policy name used by the
// sensitive-protection isolation fixtures.
const testRuntimePolicyName = "运行时防护"

func runtimePolicyYAML(mode string) string {
	return `apiVersion: axivow/v1
kind: RuntimePolicy
metadata:
  name: ` + testRuntimePolicyName + `
spec:
  mode: ` + mode + `
`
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

func TestSensitiveSaveDoesNotTouchRuntimePolicy(t *testing.T) {
	store := newFakeProtectionPolicyStore()
	runtimePolicy := seedPolicy(t, store, policy.CategoryRuntime, testRuntimePolicyName,
		policy.ModeObserve, policy.StatusObservePublished, runtimePolicyYAML(dlp.ModeObserve))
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

func TestSensitivePublishDoesNotChangeRuntimePolicy(t *testing.T) {
	store := newFakeProtectionPolicyStore()
	runtimePolicy := seedPolicy(t, store, policy.CategoryRuntime, testRuntimePolicyName,
		policy.ModeObserve, policy.StatusObservePublished, runtimePolicyYAML(dlp.ModeObserve))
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
