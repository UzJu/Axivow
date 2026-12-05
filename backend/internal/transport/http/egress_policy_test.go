package httptransport

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/policy"
)

type fakeEgressPolicyStore struct {
	policy.Store
	pol           policy.Policy
	revisions     map[int]policy.Revision
	saved         policy.Revision
	publishedRev  int
	publishedMode policy.Mode
	rollbackTo    int
}

func (f *fakeEgressPolicyStore) GetPolicyByCategory(_ context.Context, _, category string) (policy.Policy, error) {
	if f.pol.ID == "" || f.pol.Category != category {
		return policy.Policy{}, policy.ErrNotFound
	}
	return f.pol, nil
}

func (f *fakeEgressPolicyStore) CreatePolicy(_ context.Context, _, name, category string) (policy.Policy, error) {
	f.pol = policy.Policy{ID: "eg-1", Name: name, Category: category}
	return f.pol, nil
}

func (f *fakeEgressPolicyStore) UpsertRevision(_ context.Context, _, policyID string, revision int, yamlText, hash string) (policy.Revision, error) {
	rev := policy.Revision{PolicyID: policyID, Revision: revision, PolicyYAML: yamlText, Hash: hash}
	if f.revisions == nil {
		f.revisions = map[int]policy.Revision{}
	}
	f.revisions[revision] = rev
	f.pol.CurrentRevision = revision
	f.saved = rev
	return rev, nil
}

func (f *fakeEgressPolicyStore) GetRevision(_ context.Context, _, _ string, revision int) (policy.Revision, error) {
	rev, ok := f.revisions[revision]
	if !ok {
		return policy.Revision{}, policy.ErrNotFound
	}
	return rev, nil
}

func (f *fakeEgressPolicyStore) PublishRevision(_ context.Context, _, _ string, revision int, mode policy.Mode) (policy.Policy, error) {
	f.publishedRev = revision
	f.publishedMode = mode
	f.pol.Mode = mode
	return f.pol, nil
}

func (f *fakeEgressPolicyStore) Rollback(_ context.Context, _, _ string, toRevision int) (policy.Revision, error) {
	f.rollbackTo = toRevision
	target := f.revisions[toRevision]
	next := f.pol.CurrentRevision + 1
	return f.UpsertRevision(context.Background(), "", f.pol.ID, next, target.PolicyYAML, target.Hash)
}

func egressRequest(method, target, body, role string) *http.Request {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	return req.WithContext(withPrincipal(req.Context(), principal{
		User: identity.User{OrganizationID: "org-1", Role: role},
	}))
}

func egressTestPolicy() policy.EgressPolicy {
	p := policy.DefaultEgressPolicy()
	p.Revision = "1"
	p.Rules = []policy.EgressRuleSpec{{
		ID: "deny-relay", Action: policy.EgressActionBlock,
		Hosts: []string{"api.deepseek.com"}, Ports: []int{443},
	}}
	p.Enforcement = policy.EgressEnforcement{
		Config: policy.EgressEnforce, DNS: policy.EgressEnforce,
		IPRules: policy.EgressEnforce, Proxy: policy.EgressObserve,
		FailMode: policy.EgressFailHold,
	}
	return p.Normalize()
}

func TestGetEgressPolicyReturnsDefault(t *testing.T) {
	s := &server{policies: &fakeEgressPolicyStore{}}
	rec := httptest.NewRecorder()
	s.handleGetEgressPolicy(rec, egressRequest(http.MethodGet, "/api/v1/egress-policy", "", identity.RoleViewer))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	var resp egressPolicyResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Policy.DefaultAction != policy.EgressActionAllow || len(resp.Policy.Rules) != 0 {
		t.Fatalf("default policy = %+v", resp.Policy)
	}
}

func TestSaveEgressPolicyCreatesRevision(t *testing.T) {
	store := &fakeEgressPolicyStore{}
	s := &server{policies: store}
	doc := egressTestPolicy()
	body, _ := json.Marshal(egressPolicySaveRequest{Policy: &doc})
	rec := httptest.NewRecorder()
	s.handleSaveEgressPolicy(rec, egressRequest(http.MethodPut, "/api/v1/egress-policy", string(body), identity.RoleSecurityAdmin))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	if store.saved.Revision != 1 || !strings.Contains(store.saved.PolicyYAML, "kind: EgressPolicy") {
		t.Fatalf("saved revision = %+v", store.saved)
	}
	if store.pol.Category != policy.CategoryEgress {
		t.Fatalf("category = %q", store.pol.Category)
	}
}

func TestSaveEgressPolicyRejectsURLHost(t *testing.T) {
	store := &fakeEgressPolicyStore{}
	s := &server{policies: store}
	doc := egressTestPolicy()
	doc.Rules[0].Hosts = []string{"https://api.deepseek.com/v1"}
	body, _ := json.Marshal(egressPolicySaveRequest{Policy: &doc})
	rec := httptest.NewRecorder()
	s.handleSaveEgressPolicy(rec, egressRequest(http.MethodPut, "/api/v1/egress-policy", string(body), identity.RoleSecurityAdmin))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
}

func TestPublishEgressPolicyRequiresBlockPermission(t *testing.T) {
	store := &fakeEgressPolicyStore{}
	s := &server{policies: store}
	yamlText, _ := policy.RenderEgressPolicy(egressTestPolicy())
	_, _ = store.UpsertRevision(context.Background(), "", "eg-1", 1, yamlText, "h1")
	store.pol = policy.Policy{ID: "eg-1", Category: policy.CategoryEgress, CurrentRevision: 1}

	body := `{"revision":1,"mode":"block"}`
	rec := httptest.NewRecorder()
	s.handlePublishEgressPolicy(rec, egressRequest(http.MethodPost, "/api/v1/egress-policy/publish", body, identity.RoleViewer))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("viewer status = %d body=%s", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	s.handlePublishEgressPolicy(rec, egressRequest(http.MethodPost, "/api/v1/egress-policy/publish", body, identity.RoleSecurityAdmin))
	if rec.Code != http.StatusOK {
		t.Fatalf("admin status = %d body=%s", rec.Code, rec.Body.String())
	}
	if store.publishedRev != 1 || store.publishedMode != policy.ModeBlock {
		t.Fatalf("published = %d/%s", store.publishedRev, store.publishedMode)
	}
}

func TestPublishEgressAllowlistRejected(t *testing.T) {
	store := &fakeEgressPolicyStore{}
	s := &server{policies: store}
	doc := egressTestPolicy()
	doc.DefaultAction = policy.EgressActionBlock
	doc.UnknownClassAction = policy.EgressActionObserve
	yamlText, err := policy.RenderEgressPolicy(doc)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = store.UpsertRevision(context.Background(), "", "eg-1", 1, yamlText, "h1")
	store.pol = policy.Policy{ID: "eg-1", Category: policy.CategoryEgress, CurrentRevision: 1}

	rec := httptest.NewRecorder()
	s.handlePublishEgressPolicy(rec, egressRequest(http.MethodPost, "/api/v1/egress-policy/publish", `{"revision":1,"mode":"block"}`, identity.RoleSecurityAdmin))
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
}

func TestRollbackEgressPolicyPublishesNewRevision(t *testing.T) {
	store := &fakeEgressPolicyStore{}
	s := &server{policies: store}
	yamlText, _ := policy.RenderEgressPolicy(egressTestPolicy())
	_, _ = store.UpsertRevision(context.Background(), "", "eg-1", 1, yamlText, "h1")
	store.pol = policy.Policy{ID: "eg-1", Category: policy.CategoryEgress, CurrentRevision: 1}

	rec := httptest.NewRecorder()
	body := `{"to_revision":1,"mode":"block"}`
	s.handleRollbackEgressPolicy(rec, egressRequest(http.MethodPost, "/api/v1/egress-policy/rollback", body, identity.RoleSecurityAdmin))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	if store.rollbackTo != 1 || store.publishedRev != 2 {
		t.Fatalf("rollbackTo=%d publishedRev=%d", store.rollbackTo, store.publishedRev)
	}
}

func TestValidateEgressPolicyYAML(t *testing.T) {
	s := &server{}
	yamlText, _ := policy.RenderEgressPolicy(egressTestPolicy())
	body, _ := json.Marshal(egressPolicyValidateRequest{YAML: yamlText})
	rec := httptest.NewRecorder()
	s.handleValidateEgressPolicy(rec, egressRequest(http.MethodPost, "/api/v1/egress-policy/validate", string(body), identity.RoleViewer))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	var resp egressPolicyValidateResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if !resp.Valid || !resp.HasBlock {
		t.Fatalf("resp = %+v", resp)
	}
}

// fakeEgressEndpointStore 只实现能力计数，用来验证发布守卫。
type fakeEgressEndpointStore struct {
	inventory.Store
	count int
	err   error
}

func (f *fakeEgressEndpointStore) CountEndpointsWithCapability(_ context.Context, _, _, _ string) (int, error) {
	return f.count, f.err
}

func TestPublishEgressBlockRequiresCapableEndpoint(t *testing.T) {
	for _, tc := range []struct {
		name  string
		count int
		want  int
	}{
		{name: "no_capable_endpoint", count: 0, want: http.StatusUnprocessableEntity},
		{name: "capable_endpoint", count: 1, want: http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := &fakeEgressPolicyStore{}
			s := &server{policies: store, inventory: &fakeEgressEndpointStore{count: tc.count}}
			yamlText, _ := policy.RenderEgressPolicy(egressTestPolicy())
			_, _ = store.UpsertRevision(context.Background(), "", "eg-1", 1, yamlText, "h1")
			store.pol = policy.Policy{ID: "eg-1", Category: policy.CategoryEgress, CurrentRevision: 1}

			rec := httptest.NewRecorder()
			s.handlePublishEgressPolicy(rec, egressRequest(http.MethodPost, "/api/v1/egress-policy/publish", `{"revision":1,"mode":"block"}`, identity.RoleSecurityAdmin))
			if rec.Code != tc.want {
				t.Fatalf("status = %d body=%s, want %d", rec.Code, rec.Body.String(), tc.want)
			}
			if tc.want != http.StatusOK && store.publishedRev != 0 {
				t.Fatalf("无端点可执行时不得发布，publishedRev = %d", store.publishedRev)
			}
		})
	}
}

func TestRollbackEgressBlockRequiresCapableEndpoint(t *testing.T) {
	store := &fakeEgressPolicyStore{}
	s := &server{policies: store, inventory: &fakeEgressEndpointStore{count: 0}}
	yamlText, _ := policy.RenderEgressPolicy(egressTestPolicy())
	_, _ = store.UpsertRevision(context.Background(), "", "eg-1", 1, yamlText, "h1")
	store.pol = policy.Policy{ID: "eg-1", Category: policy.CategoryEgress, CurrentRevision: 1}

	rec := httptest.NewRecorder()
	s.handleRollbackEgressPolicy(rec, egressRequest(http.MethodPost, "/api/v1/egress-policy/rollback", `{"to_revision":1,"mode":"block"}`, identity.RoleSecurityAdmin))
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d body=%s, want 422", rec.Code, rec.Body.String())
	}
	if store.rollbackTo != 0 || store.publishedRev != 0 {
		t.Fatalf("无端点可执行时不得回滚发布，rollbackTo=%d publishedRev=%d", store.rollbackTo, store.publishedRev)
	}
}
