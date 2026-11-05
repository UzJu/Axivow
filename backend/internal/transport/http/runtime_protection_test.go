package httptransport

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/dlp"
	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/policy"
	"github.com/UzJu/Axivow/backend/internal/runtime"
	"github.com/UzJu/Axivow/backend/internal/runtime/judgment"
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

// fakeJudgmentRuntime 嵌入 runtime.Store，只实现研判设置与统计读取端口，
// 用于验证 runtimeProtection 的覆盖计算与容错路径。
type fakeJudgmentRuntime struct {
	runtime.Store
	settings    judgment.Settings
	settingsErr error
	stats       map[string]dlp.RuleJudgmentStats
	statsErr    error

	gotSettingsOrg string
	gotStatsOrg    string
	gotStatsIDs    []string
}

func (f *fakeJudgmentRuntime) GetJudgmentSettings(_ context.Context, orgID string) (judgment.Settings, error) {
	f.gotSettingsOrg = orgID
	return f.settings, f.settingsErr
}

func (f *fakeJudgmentRuntime) SaveJudgmentSettings(_ context.Context, _ string, item judgment.Settings) (judgment.Settings, error) {
	return item, nil
}

func (f *fakeJudgmentRuntime) JudgmentStatsByRule(_ context.Context, orgID string, ruleIDs []string) (map[string]dlp.RuleJudgmentStats, error) {
	f.gotStatsOrg = orgID
	f.gotStatsIDs = append([]string{}, ruleIDs...)
	return f.stats, f.statsErr
}

func runtimeProtectionWithRuntimeStates(t *testing.T, s *server) map[string]dlp.BuiltinRuleState {
	t.Helper()
	resp := getRuntimeProtection(t, s)
	return builtinRuleIndex(resp.BuiltinRules)
}

func TestRuntimeProtectionJudgmentCoverage(t *testing.T) {
	updated := time.Date(2026, 11, 2, 9, 30, 0, 0, time.UTC)
	lastJudged := time.Date(2026, 11, 2, 10, 0, 0, 0, time.UTC)
	judgmentStore := &fakeJudgmentRuntime{
		settings: judgment.Settings{
			Enabled: true, AsyncEnabled: true,
			Events: []string{"UserPromptSubmit", "PreToolUse"}, Shadow: false, UpdatedAt: updated,
		},
		stats: map[string]dlp.RuleJudgmentStats{
			"rt.command.privilege": {Total: 4, Succeeded: 3, Failed: 1, LastJudgedAt: &lastJudged},
		},
	}
	s := &server{policies: &fakeSensitivePolicyStore{}, runtime: judgmentStore, judgmentAsyncAvailable: true}
	index := runtimeProtectionWithRuntimeStates(t, s)

	if judgmentStore.gotSettingsOrg != "org-1" {
		t.Fatalf("研判设置组织 = %q，期望 org-1", judgmentStore.gotSettingsOrg)
	}
	if judgmentStore.gotStatsOrg != "org-1" || len(judgmentStore.gotStatsIDs) != 20 {
		t.Fatalf("统计查询组织/规则数 = %q/%d，期望 org-1/20", judgmentStore.gotStatsOrg, len(judgmentStore.gotStatsIDs))
	}

	privilege := index["rt.command.privilege"]
	if privilege.JudgmentCoverage == nil {
		t.Fatal("privilege 缺少 judgment_coverage")
	}
	if privilege.JudgmentCoverage.SyncStatus != dlp.JudgmentCoverageCovered {
		t.Fatalf("privilege sync_status = %q，期望 covered", privilege.JudgmentCoverage.SyncStatus)
	}
	if privilege.JudgmentCoverage.AsyncStatus != dlp.JudgmentAsyncAvailable {
		t.Fatalf("privilege async_status = %q，期望 available", privilege.JudgmentCoverage.AsyncStatus)
	}
	if privilege.JudgmentCoverage.Stats.Total != 4 || privilege.JudgmentCoverage.Stats.Succeeded != 3 ||
		privilege.JudgmentCoverage.Stats.Failed != 1 || privilege.JudgmentCoverage.Stats.LastJudgedAt == nil {
		t.Fatalf("privilege stats = %+v", privilege.JudgmentCoverage.Stats)
	}

	hidden := index["rt.injection.hidden_unicode"]
	if hidden.JudgmentCoverage == nil || hidden.JudgmentCoverage.SyncStatus != dlp.JudgmentCoveragePartial {
		t.Fatalf("hidden_unicode coverage = %+v，期望 partial", hidden.JudgmentCoverage)
	}
	for _, state := range index {
		if state.JudgmentCoverage == nil {
			t.Fatalf("规则 %s 缺少 judgment_coverage", state.ID)
		}
	}

	// 顶层 judgment 能力摘要。
	rec := httptest.NewRecorder()
	s.handleGetRuntimeProtection(rec, runtimeProtectionRequest(http.MethodGet, ""))
	resp := decodeRuntimeResponse(t, rec)
	if !resp.Judgment.SyncEnabled || resp.Judgment.Shadow || resp.Judgment.AsyncStatus != dlp.JudgmentAsyncAvailable {
		t.Fatalf("顶层 judgment = %+v", resp.Judgment)
	}
	if len(resp.Judgment.Events) != 2 || resp.Judgment.Events[0] != "UserPromptSubmit" || resp.Judgment.Events[1] != "PreToolUse" {
		t.Fatalf("顶层 events = %v，期望 [UserPromptSubmit PreToolUse]", resp.Judgment.Events)
	}
	if resp.Judgment.UpdatedAt == nil || !resp.Judgment.UpdatedAt.Equal(updated) {
		t.Fatalf("顶层 updated_at = %v，期望 %v", resp.Judgment.UpdatedAt, updated)
	}

	// JSON 字段名必须与契约一致。
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("解析响应: %v", err)
	}
	if _, ok := raw["judgment"]; !ok {
		t.Fatal("响应缺少顶层 judgment 字段")
	}
	var rawRules []map[string]json.RawMessage
	if err := json.Unmarshal(raw["builtin_rules"], &rawRules); err != nil {
		t.Fatalf("解析 builtin_rules: %v", err)
	}
	if _, ok := rawRules[0]["judgment_coverage"]; !ok {
		t.Fatal("builtin_rules[0] 缺少 judgment_coverage 字段")
	}
}

func TestRuntimeProtectionJudgmentDisabled(t *testing.T) {
	judgmentStore := &fakeJudgmentRuntime{
		settings: judgment.Settings{Enabled: false, Events: []string{"PreToolUse"}},
	}
	s := &server{policies: &fakeSensitivePolicyStore{}, runtime: judgmentStore, judgmentAsyncAvailable: true}
	rec := httptest.NewRecorder()
	s.handleGetRuntimeProtection(rec, runtimeProtectionRequest(http.MethodGet, ""))
	resp := decodeRuntimeResponse(t, rec)

	if resp.Judgment.SyncEnabled || resp.Judgment.AsyncEnabled || resp.Judgment.AsyncStatus != dlp.JudgmentAsyncDisabled {
		t.Fatalf("顶层 judgment = %+v，期望同步关闭、异步 disabled", resp.Judgment)
	}
	index := builtinRuleIndex(resp.BuiltinRules)
	privilege := index["rt.command.privilege"]
	if privilege.JudgmentCoverage == nil || privilege.JudgmentCoverage.SyncStatus != dlp.JudgmentCoverageDisabled {
		t.Fatalf("privilege coverage = %+v，期望 disabled", privilege.JudgmentCoverage)
	}
	for _, product := range privilege.JudgmentCoverage.Products {
		if product.Product == "claude-code" && product.Status != dlp.JudgmentCoverageDisabled {
			t.Fatalf("claude-code status = %q，期望 disabled", product.Status)
		}
	}
}

func TestRuntimeProtectionJudgmentSettingsUnavailable(t *testing.T) {
	// runtime store 未实现研判设置端口：覆盖 unknown，统计保持零值。
	untouched := &server{policies: &fakeSensitivePolicyStore{}, judgmentAsyncAvailable: true}
	resp := getRuntimeProtection(t, untouched)
	if resp.Judgment.SyncEnabled || resp.Judgment.AsyncStatus != dlp.JudgmentAsyncUnknown {
		t.Fatalf("顶层 judgment = %+v，期望设置不可读时异步 unknown", resp.Judgment)
	}
	if !resp.Judgment.AsyncAvailable {
		t.Fatalf("顶层 judgment = %+v，期望服务端仍报告 async_available", resp.Judgment)
	}
	if resp.Judgment.Events == nil || len(resp.Judgment.Events) != 0 {
		t.Fatalf("不可读设置时顶层 events = %v，期望空数组", resp.Judgment.Events)
	}
	index := builtinRuleIndex(resp.BuiltinRules)
	privilege := index["rt.command.privilege"]
	if privilege.JudgmentCoverage == nil || privilege.JudgmentCoverage.SyncStatus != dlp.JudgmentCoverageUnknown {
		t.Fatalf("privilege coverage = %+v，期望 unknown", privilege.JudgmentCoverage)
	}

	// 设置读取失败与统计读取失败都不影响接口可用性。
	failing := &fakeJudgmentRuntime{settingsErr: fmt.Errorf("boom"), statsErr: fmt.Errorf("boom")}
	s := &server{policies: &fakeSensitivePolicyStore{}, runtime: failing, judgmentAsyncAvailable: true}
	rec := httptest.NewRecorder()
	s.handleGetRuntimeProtection(rec, runtimeProtectionRequest(http.MethodGet, ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET status = %d，期望 200: %s", rec.Code, rec.Body.String())
	}
	failedResp := decodeRuntimeResponse(t, rec)
	for _, state := range failedResp.BuiltinRules {
		if state.JudgmentCoverage == nil || state.JudgmentCoverage.SyncStatus != dlp.JudgmentCoverageUnknown {
			t.Fatalf("规则 %s coverage = %+v，期望 unknown", state.ID, state.JudgmentCoverage)
		}
		if state.JudgmentCoverage.Stats.Total != 0 {
			t.Fatalf("规则 %s stats = %+v，期望零值", state.ID, state.JudgmentCoverage.Stats)
		}
	}
}

func TestRuntimeProtectionSaveIncludesJudgmentCoverage(t *testing.T) {
	judgmentStore := &fakeJudgmentRuntime{
		settings: judgment.Settings{Enabled: true, AsyncEnabled: true, Shadow: true},
	}
	s := &server{policies: newFakeProtectionPolicyStore(), runtime: judgmentStore, judgmentAsyncAvailable: true}
	body := `{"mode":"observe","builtin_rules":[{"id":"rt.command.privilege","enabled":false}]}`
	rec := httptest.NewRecorder()
	s.handleSaveRuntimeProtection(rec, runtimeProtectionRequest(http.MethodPut, body))
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT status = %d: %s", rec.Code, rec.Body.String())
	}
	var saveResp runtimeProtectionSaveResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &saveResp); err != nil {
		t.Fatalf("解析 PUT 响应: %v", err)
	}
	index := builtinRuleIndex(saveResp.BuiltinRules)
	privilege := index["rt.command.privilege"]
	if privilege.JudgmentCoverage == nil {
		t.Fatal("保存响应缺少 judgment_coverage")
	}
	// settings.Events 为空时按默认 3 个事件，PreToolUse 规则覆盖为 shadow。
	if privilege.JudgmentCoverage.SyncStatus != dlp.JudgmentCoverageShadow {
		t.Fatalf("保存响应 sync_status = %q，期望 shadow", privilege.JudgmentCoverage.SyncStatus)
	}
	if privilege.JudgmentCoverage.AsyncStatus != dlp.JudgmentAsyncAvailable {
		t.Fatalf("保存响应 async_status = %q，期望 available", privilege.JudgmentCoverage.AsyncStatus)
	}
	for _, state := range saveResp.BuiltinRules {
		if state.JudgmentCoverage == nil {
			t.Fatalf("保存响应规则 %s 缺少 judgment_coverage", state.ID)
		}
	}
}
