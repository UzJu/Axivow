package httptransport

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/policy"
)

type fakeEgressPolicyStore struct {
	policy.Store
	pol           policy.Policy
	revisions     map[int]policy.Revision
	saved         policy.Revision
	published     *policy.Revision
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

func (f *fakeEgressPolicyStore) PublishedRevision(_ context.Context, _, _ string) (policy.Revision, bool, error) {
	if f.published == nil {
		return policy.Revision{}, false, nil
	}
	return *f.published, true, nil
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

// fakeEgressReadinessInventory implements the optional readiness interface on
// top of a nil inventory.Store; every other inventory call panics, so the test
// also proves the handler only needs the aggregate here.
type fakeEgressReadinessInventory struct {
	inventory.Store
	readiness inventory.EndpointEgressReadiness
	calls     int
}

func (f *fakeEgressReadinessInventory) CountEndpointEgressReadiness(_ context.Context, _ string) (inventory.EndpointEgressReadiness, error) {
	f.calls++
	return f.readiness, nil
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
		IPRules: policy.EgressEnforce, Proxy: policy.EgressOff,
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

// TestGetEgressPolicyExposesPublishedRevision 验证控制台可以拿到智能体当前
// 接收的已发布修订，而不是只能看到组织最新（可能是草稿）的修订号。
func TestGetEgressPolicyExposesPublishedRevision(t *testing.T) {
	doc := egressTestPolicy()
	yamlText, err := policy.RenderEgressPolicy(doc)
	if err != nil {
		t.Fatal(err)
	}
	store := &fakeEgressPolicyStore{
		pol: policy.Policy{
			ID: "eg-1", Category: policy.CategoryEgress,
			Status: policy.StatusBlockPublished, Mode: policy.ModeBlock,
			CurrentRevision: 4,
		},
		revisions: map[int]policy.Revision{
			4: {PolicyID: "eg-1", Revision: 4, PolicyYAML: yamlText, Hash: "draft4"},
		},
		published: &policy.Revision{
			PolicyID: "eg-1", Revision: 3, PolicyYAML: yamlText,
			Hash: "pub3", Status: policy.StatusBlockPublished,
			CreatedAt: time.Date(2026, 12, 5, 9, 57, 21, 0, time.UTC),
		},
	}
	s := &server{policies: store}
	rec := httptest.NewRecorder()
	s.handleGetEgressPolicy(rec, egressRequest(http.MethodGet, "/api/v1/egress-policy", "", identity.RoleViewer))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	var resp egressPolicyResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Revision != 4 {
		t.Fatalf("当前修订 = %d，期望 4", resp.Revision)
	}
	if resp.PublishedRevision != 3 || resp.Published == nil {
		t.Fatalf("已发布修订 = %d published=%+v", resp.PublishedRevision, resp.Published)
	}
	if resp.Published.Mode != string(policy.ModeBlock) ||
		resp.Published.Status != string(policy.StatusBlockPublished) {
		t.Fatalf("已发布模式/状态 = %q/%q", resp.Published.Mode, resp.Published.Status)
	}
	if len(resp.Published.Policy.Rules) != 1 ||
		resp.Published.Policy.Rules[0].ID != "deny-relay" {
		t.Fatalf("已发布文档规则 = %+v", resp.Published.Policy.Rules)
	}
	if resp.Published.YAML == "" {
		t.Fatal("已发布文档缺少规范化 YAML")
	}
	if !resp.Published.PublishedAt.Equal(time.Date(2026, 12, 5, 9, 57, 21, 0, time.UTC)) {
		t.Fatalf("已发布时间 = %v", resp.Published.PublishedAt)
	}
}

// TestGetEgressPolicyExposesDeliveryReadiness 验证控制台能拿到终端可接收
// 出口策略的能力分布；发布成功不等于已下发，页面必须能说明被扣留的原因。
func TestGetEgressPolicyExposesDeliveryReadiness(t *testing.T) {
	doc := egressTestPolicy()
	yamlText, err := policy.RenderEgressPolicy(doc)
	if err != nil {
		t.Fatal(err)
	}
	store := &fakeEgressPolicyStore{
		pol: policy.Policy{
			ID: "eg-1", Category: policy.CategoryEgress,
			Status: policy.StatusBlockPublished, Mode: policy.ModeBlock,
			CurrentRevision: 6,
		},
		revisions: map[int]policy.Revision{
			6: {PolicyID: "eg-1", Revision: 6, PolicyYAML: yamlText, Hash: "rev6"},
		},
	}
	inventoryFake := &fakeEgressReadinessInventory{
		readiness: inventory.EndpointEgressReadiness{
			Total: 3, Supported: 0, PendingReview: 2, Unsupported: 1,
		},
	}
	s := &server{policies: store, inventory: inventoryFake}
	rec := httptest.NewRecorder()
	s.handleGetEgressPolicy(rec, egressRequest(http.MethodGet, "/api/v1/egress-policy", "", identity.RoleViewer))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	var resp egressPolicyResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if inventoryFake.calls != 1 {
		t.Fatalf("readiness calls = %d", inventoryFake.calls)
	}
	if resp.DeliveryReadiness == nil {
		t.Fatal("缺少 delivery_readiness")
	}
	want := inventory.EndpointEgressReadiness{Total: 3, Supported: 0, PendingReview: 2, Unsupported: 1}
	if *resp.DeliveryReadiness != want {
		t.Fatalf("delivery_readiness = %+v, want %+v", *resp.DeliveryReadiness, want)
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

// TestPublishEgressBlockDoesNotRequireCapableEndpoint 确认端点尚未声明
// policy:egress:v1 时阻断策略仍可发布：能力只决定下发状态（withheld /
// “未下发”），端点启用 runtime.egress.verified 后自动转为已下发。
func TestPublishEgressBlockDoesNotRequireCapableEndpoint(t *testing.T) {
	store := &fakeEgressPolicyStore{}
	s := &server{policies: store}
	yamlText, _ := policy.RenderEgressPolicy(egressTestPolicy())
	_, _ = store.UpsertRevision(context.Background(), "", "eg-1", 1, yamlText, "h1")
	store.pol = policy.Policy{ID: "eg-1", Category: policy.CategoryEgress, CurrentRevision: 1}

	rec := httptest.NewRecorder()
	s.handlePublishEgressPolicy(rec, egressRequest(http.MethodPost, "/api/v1/egress-policy/publish", `{"revision":1,"mode":"block"}`, identity.RoleSecurityAdmin))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s, want 200", rec.Code, rec.Body.String())
	}
	if store.publishedRev != 1 {
		t.Fatalf("publishedRev = %d, want 1", store.publishedRev)
	}
}

func TestRollbackEgressBlockDoesNotRequireCapableEndpoint(t *testing.T) {
	store := &fakeEgressPolicyStore{}
	s := &server{policies: store}
	yamlText, _ := policy.RenderEgressPolicy(egressTestPolicy())
	_, _ = store.UpsertRevision(context.Background(), "", "eg-1", 1, yamlText, "h1")
	store.pol = policy.Policy{ID: "eg-1", Category: policy.CategoryEgress, CurrentRevision: 1}

	rec := httptest.NewRecorder()
	s.handleRollbackEgressPolicy(rec, egressRequest(http.MethodPost, "/api/v1/egress-policy/rollback", `{"to_revision":1,"mode":"block"}`, identity.RoleSecurityAdmin))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s, want 200", rec.Code, rec.Body.String())
	}
	if store.rollbackTo != 1 || store.publishedRev == 0 {
		t.Fatalf("回滚发布应记录: rollbackTo=%d publishedRev=%d", store.rollbackTo, store.publishedRev)
	}
}
