package httptransport

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/dlp"
	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/policy"
)

func sensitivePolicyYAML(detectorPattern, ruleDetector, action string) string {
	return sensitivePolicyYAMLWithMode("observe", detectorPattern, ruleDetector, action)
}

func sensitivePolicyYAMLWithMode(mode, detectorPattern, ruleDetector, action string) string {
	return `apiVersion: axivow/v1
kind: RuntimePolicy
metadata:
  name: sensitive-protection
spec:
  mode: ` + mode + `
  detectors:
    - category: pii.email
      pattern: '` + detectorPattern + `'
      validator: none
      enabled: true
  rules:
    - id: mask-emails
      priority: 100
      when:
        event: UserPromptSubmit
        field: prompt
        detector: ` + ruleDetector + `
      then:
        action: ` + action + `
`
}

// TestParsePolicyRejectsSensitiveSections verifies the generic runtime policy
// endpoint no longer accepts DLP detectors/rules; those belong to the
// sensitive-data category and its dedicated validator.
func TestParsePolicyRejectsSensitiveSections(t *testing.T) {
	if _, err := parsePolicy(sensitivePolicyYAML(`[a-z]+@[a-z]+\.[a-z]+`, "pii.email", "deny")); err == nil {
		t.Fatal("运行时策略不应接受 detectors/rules")
	}
}

func TestParseSensitiveEventPage(t *testing.T) {
	cases := []struct {
		page, pageSize, limit, offset string
		wantLimit, wantOffset         int
	}{
		{"", "", "", "", 20, 0},
		{"2", "10", "", "", 10, 10},
		{"", "", "50", "", 50, 0},
		{"", "", "9999", "", 100, 0},
		{"", "", "", "100", 20, 100},
		{"0", "0", "", "", 20, 0},
	}
	for _, tc := range cases {
		limit, offset := parseSensitiveEventPage(tc.page, tc.pageSize, tc.limit, tc.offset)
		if limit != tc.wantLimit || offset != tc.wantOffset {
			t.Fatalf("page=%q pageSize=%q limit=%q offset=%q: got (%d,%d), want (%d,%d)",
				tc.page, tc.pageSize, tc.limit, tc.offset, limit, offset, tc.wantLimit, tc.wantOffset)
		}
	}
}

// fakeSensitivePolicyStore 只实现敏感防护 GET/PUT 用到的策略存储方法。
type fakeSensitivePolicyStore struct {
	policy.Store
	pol              policy.Policy
	revisions        map[int]policy.Revision
	created          bool
	saved            policy.Revision
	publishedYAML    string
	publishedVersion string
}

func (f *fakeSensitivePolicyStore) GetPolicyByCategory(_ context.Context, _, _ string) (policy.Policy, error) {
	if f.pol.ID == "" {
		return policy.Policy{}, policy.ErrNotFound
	}
	return f.pol, nil
}

func (f *fakeSensitivePolicyStore) CreatePolicy(_ context.Context, _, name, category string) (policy.Policy, error) {
	f.created = true
	f.pol = policy.Policy{ID: "p1", Name: name, Category: category}
	return f.pol, nil
}

func (f *fakeSensitivePolicyStore) UpsertRevision(_ context.Context, _, policyID string, revision int, yamlText, hash string) (policy.Revision, error) {
	f.saved = policy.Revision{PolicyID: policyID, Revision: revision, PolicyYAML: yamlText, Hash: hash}
	return f.saved, nil
}

func (f *fakeSensitivePolicyStore) GetRevision(_ context.Context, _, _ string, revision int) (policy.Revision, error) {
	rev, ok := f.revisions[revision]
	if !ok {
		return policy.Revision{}, policy.ErrNotFound
	}
	return rev, nil
}

func (f *fakeSensitivePolicyStore) PublishedSensitivePolicy(_ context.Context, _ string) (string, string, bool, error) {
	if f.publishedYAML == "" {
		return "", "", false, nil
	}
	return f.publishedYAML, f.publishedVersion, true, nil
}

func (f *fakeSensitivePolicyStore) PublishRevision(_ context.Context, _ string, policyID string, _ int, mode policy.Mode) (policy.Policy, error) {
	pol := f.pol
	pol.ID = policyID
	pol.Mode = mode
	if mode == policy.ModeBlock {
		pol.Status = policy.StatusBlockPublished
	} else {
		pol.Status = policy.StatusObservePublished
	}
	return pol, nil
}

// TestPublishSensitiveProtectionSyncsGatewayPolicy 证明敏感策略发布后会把当前
// 规则同步进 Gateway 控制面，使控制台能显示待发布的签名 Bundle。同步失败不能
// 让已经提交的策略发布返回错误。
func TestPublishSensitiveProtectionSyncsGatewayPolicy(t *testing.T) {
	store := &fakeSensitivePolicyStore{
		pol: policy.Policy{
			ID: "p1", Name: "敏感信息防护", Category: policy.CategorySensitiveData,
			Mode: policy.ModeObserve, CurrentRevision: 1,
		},
		revisions: map[int]policy.Revision{
			1: {Revision: 1, PolicyYAML: sensitiveRuleYAML(dlp.ModeObserve, "")},
		},
	}
	synced := 0
	s := &server{policies: store, gatewayPolicySync: func(context.Context) error {
		synced++
		return nil
	}}
	rec := httptest.NewRecorder()
	s.handlePublishSensitiveProtection(rec, sensitiveProtectionRequest(http.MethodPost, `{"mode":"observe"}`))
	if rec.Code != http.StatusAccepted {
		t.Fatalf("发布敏感策略 status = %d，期望 202: %s", rec.Code, rec.Body.String())
	}
	if synced != 1 {
		t.Fatalf("Gateway 策略同步次数 = %d，期望 1", synced)
	}

	s.gatewayPolicySync = func(context.Context) error {
		return errors.New("policy source unavailable")
	}
	rec = httptest.NewRecorder()
	s.handlePublishSensitiveProtection(rec, sensitiveProtectionRequest(http.MethodPost, `{"mode":"observe"}`))
	if rec.Code != http.StatusAccepted {
		t.Fatalf("Gateway 同步失败时敏感策略发布 status = %d，期望 202: %s", rec.Code, rec.Body.String())
	}
}

func sensitiveProtectionRequest(method, body string) *http.Request {
	req := httptest.NewRequest(method, "/api/v1/sensitive-protection", strings.NewReader(body))
	return req.WithContext(withPrincipal(req.Context(), principal{
		User: identity.User{OrganizationID: "org-1", Role: identity.RoleSecurityAdmin},
	}))
}

func sensitiveRuleYAML(mode, ruleMode string) string {
	modeLine := ""
	if ruleMode != "" {
		modeLine = "        mode: " + ruleMode + "\n"
	}
	return `apiVersion: axivow/v1
kind: RuntimePolicy
metadata:
  name: 敏感信息防护
spec:
  mode: ` + mode + `
  detectors:
    - category: pii.email
      pattern: '[a-z]+@[a-z]+\.[a-z]+'
      validator: none
      enabled: true
  rules:
    - id: rule-1
      priority: 100
      when:
        event: PreToolUse
        field: tool_input
        detector: pii.email
      then:
        action: deny
` + modeLine
}

// TestGetSensitiveProtectionReturnsRuleMode 证明 GET 从已存 YAML 读回规则级 mode，
// 旧 YAML 无 mode 时返回空值（继承全局）。
func TestGetSensitiveProtectionReturnsRuleMode(t *testing.T) {
	store := &fakeSensitivePolicyStore{
		pol: policy.Policy{
			ID: "p1", Name: "敏感信息防护", Category: policy.CategorySensitiveData,
			Mode: policy.ModeBlock, CurrentRevision: 1,
		},
		revisions: map[int]policy.Revision{
			1: {Revision: 1, PolicyYAML: sensitiveRuleYAML(dlp.ModeBlock, dlp.ModeObserve)},
		},
	}
	s := &server{policies: store}
	rec := httptest.NewRecorder()
	s.handleGetSensitiveProtection(rec, sensitiveProtectionRequest(http.MethodGet, ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET status = %d，期望 200: %s", rec.Code, rec.Body.String())
	}
	var resp sensitiveProtectionResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("解析响应: %v", err)
	}
	if resp.Mode != dlp.ModeBlock {
		t.Fatalf("全局 mode = %q，期望 block", resp.Mode)
	}
	if len(resp.Rules) != 1 || resp.Rules[0].Mode != dlp.ModeObserve {
		t.Fatalf("规则 mode = %+v，期望 observe", resp.Rules)
	}

	// 旧 YAML 没有规则级 mode：解析为空值，语义是继承全局。
	store.revisions[1] = policy.Revision{Revision: 1, PolicyYAML: sensitiveRuleYAML(dlp.ModeBlock, "")}
	rec = httptest.NewRecorder()
	s.handleGetSensitiveProtection(rec, sensitiveProtectionRequest(http.MethodGet, ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("旧 YAML GET status = %d，期望 200: %s", rec.Code, rec.Body.String())
	}
	var legacyResp sensitiveProtectionResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &legacyResp); err != nil {
		t.Fatalf("解析响应: %v", err)
	}
	if len(legacyResp.Rules) != 1 || legacyResp.Rules[0].Mode != "" {
		t.Fatalf("旧 YAML 规则 mode = %+v，期望空值继承全局", legacyResp.Rules)
	}
}

// TestSaveSensitiveProtectionRuleMode 证明 PUT 接受并按有效模式校验规则级 mode，
// 保存的 YAML 完整携带 then.mode。
func TestSaveSensitiveProtectionRuleMode(t *testing.T) {
	const body = `{"mode":"block","detectors":[],"rules":[
		{"id":"rule-1","priority":100,"event":"PostToolUse","field":"tool_output","detector":"pii.phone","action":"deny","mode":"observe"}
	]}`
	store := &fakeSensitivePolicyStore{pol: policy.Policy{
		ID: "p1", Name: "敏感信息防护", Category: policy.CategorySensitiveData, Mode: policy.ModeObserve,
	}}
	s := &server{policies: store}
	rec := httptest.NewRecorder()
	s.handleSaveSensitiveProtection(rec, sensitiveProtectionRequest(http.MethodPut, body))
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT status = %d，期望 200: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(store.saved.PolicyYAML, "mode: observe") {
		t.Fatalf("保存的 YAML 缺少规则级 mode:\n%s", store.saved.PolicyYAML)
	}
	mode, _, _, rules, err := dlp.ParsePolicyConfig(store.saved.PolicyYAML)
	if err != nil {
		t.Fatalf("解析保存的 YAML: %v", err)
	}
	if mode != dlp.ModeBlock || len(rules) != 1 || rules[0].Mode != dlp.ModeObserve {
		t.Fatalf("保存后读回 mode/规则 = (%q, %+v)，期望 (block, rule observe)", mode, rules)
	}
}

func TestSaveProtectionPreservesOmittedSections(t *testing.T) {
	const initial = `apiVersion: axivow/v1
kind: RuntimePolicy
metadata:
  name: 敏感信息防护
spec:
  mode: observe
  scope:
    products:
      - cursor
  detectors:
    - category: pii.email
      pattern: '[a-z]+@[a-z]+\.[a-z]+'
      validator: none
      enabled: true
  rules:
    - id: rule-1
      priority: 100
      when:
        event: UserPromptSubmit
        field: prompt
        detector: pii.email
      then:
        action: deny
`
	newStore := func() *fakeSensitivePolicyStore {
		return &fakeSensitivePolicyStore{
			pol: policy.Policy{
				ID: "p1", Name: "敏感信息防护", Category: policy.CategorySensitiveData,
				Mode: policy.ModeObserve, CurrentRevision: 1,
			},
			revisions: map[int]policy.Revision{
				1: {PolicyID: "p1", Revision: 1, PolicyYAML: initial},
			},
		}
	}

	t.Run("omitted detectors and rules are preserved", func(t *testing.T) {
		store := newStore()
		s := &server{policies: store}
		rec := httptest.NewRecorder()
		body := `{"mode":"observe"}`
		s.handleSaveSensitiveProtection(rec, sensitiveProtectionRequest(http.MethodPut, body))
		if rec.Code != http.StatusOK {
			t.Fatalf("PUT status = %d，期望 200: %s", rec.Code, rec.Body.String())
		}
		_, _, detectors, rules, err := dlp.ParsePolicyConfig(store.saved.PolicyYAML)
		if err != nil {
			t.Fatalf("解析保存的 YAML: %v", err)
		}
		if len(detectors) != 1 || len(rules) != 1 {
			t.Fatalf("省略的 detectors/rules 未被保留: detectors=%d rules=%d", len(detectors), len(rules))
		}
	})

	t.Run("omitted scope is preserved", func(t *testing.T) {
		store := newStore()
		s := &server{policies: store}
		rec := httptest.NewRecorder()
		body := `{"mode":"observe","detectors":[],"rules":[]}`
		s.handleSaveSensitiveProtection(rec, sensitiveProtectionRequest(http.MethodPut, body))
		if rec.Code != http.StatusOK {
			t.Fatalf("PUT status = %d，期望 200: %s", rec.Code, rec.Body.String())
		}
		_, products, _, _, err := dlp.ParsePolicyConfig(store.saved.PolicyYAML)
		if err != nil {
			t.Fatalf("解析保存的 YAML: %v", err)
		}
		if len(products) != 1 || products[0] != "cursor" {
			t.Fatalf("省略的 scope 未被保留: %v", products)
		}
	})
}

func TestSaveSensitiveProtectionRejectsInvalidRuleMode(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{
			name: "非法 mode 取值",
			body: `{"mode":"block","detectors":[],"rules":[
				{"id":"rule-1","priority":100,"event":"PreToolUse","field":"tool_input","detector":"pii.phone","action":"deny","mode":"audit"}
			]}`,
		},
		{
			name: "规则 block 覆盖全局 observe 但不在同步控制点",
			body: `{"mode":"observe","detectors":[],"rules":[
				{"id":"rule-1","priority":100,"event":"PostToolUse","field":"tool_output","detector":"pii.phone","action":"deny","mode":"block"}
			]}`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := &fakeSensitivePolicyStore{pol: policy.Policy{
				ID: "p1", Name: "敏感信息防护", Category: policy.CategorySensitiveData, Mode: policy.ModeObserve,
			}}
			s := &server{policies: store}
			rec := httptest.NewRecorder()
			s.handleSaveSensitiveProtection(rec, sensitiveProtectionRequest(http.MethodPut, tc.body))
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("PUT status = %d，期望 400: %s", rec.Code, rec.Body.String())
			}
			if store.saved.PolicyYAML != "" {
				t.Fatalf("非法配置不应保存: %s", store.saved.PolicyYAML)
			}
		})
	}
}

func TestSensitiveProtectionCaptureOriginalRoundTrip(t *testing.T) {
	captureYAML := strings.Replace(sensitiveRuleYAML(dlp.ModeObserve, ""),
		"spec:\n  mode:", "spec:\n  captureOriginal: true\n  mode:", 1)
	store := &fakeSensitivePolicyStore{
		pol: policy.Policy{
			ID: "p1", Name: "敏感信息防护", Category: policy.CategorySensitiveData,
			Mode: policy.ModeObserve, CurrentRevision: 1,
		},
		revisions: map[int]policy.Revision{1: {Revision: 1, PolicyYAML: captureYAML}},
	}
	s := &server{policies: store, captureOriginal: false}
	rec := httptest.NewRecorder()
	s.handleGetSensitiveProtection(rec, sensitiveProtectionRequest(http.MethodGet, ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET status = %d: %s", rec.Code, rec.Body.String())
	}
	var got sensitiveProtectionResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("解析 GET: %v", err)
	}
	if !got.CaptureOriginal {
		t.Fatal("GET 未返回策略中的 capture_original=true")
	}

	// 未提供字段时保留当前值。
	rec = httptest.NewRecorder()
	s.handleSaveSensitiveProtection(rec, sensitiveProtectionRequest(http.MethodPut, `{"mode":"observe"}`))
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT status = %d: %s", rec.Code, rec.Body.String())
	}
	if capture, err := dlp.ParseCaptureOriginal(store.saved.PolicyYAML); err != nil || !capture {
		t.Fatalf("省略字段应保留 true: capture=%v err=%v", capture, err)
	}

	// 显式关闭后写入新版本。
	rec = httptest.NewRecorder()
	s.handleSaveSensitiveProtection(rec, sensitiveProtectionRequest(http.MethodPut, `{"mode":"observe","capture_original":false}`))
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT status = %d: %s", rec.Code, rec.Body.String())
	}
	if capture, err := dlp.ParseCaptureOriginal(store.saved.PolicyYAML); err != nil || capture {
		t.Fatalf("显式关闭后应为 false: capture=%v err=%v", capture, err)
	}
}

// TestGetSensitiveProtectionReturnsPublishedSnapshot 证明 GET 同时返回当前草稿
// （顶层字段）与最近一次发布的不可变快照，控制台据此展示“已发布”和“草稿”。
func TestGetSensitiveProtectionReturnsPublishedSnapshot(t *testing.T) {
	draftYAML := sensitiveRuleYAML(dlp.ModeObserve, "")
	publishedYAML := `apiVersion: axivow/v1
kind: RuntimePolicy
metadata:
  name: 敏感信息防护
spec:
  mode: block
  captureOriginal: true
  detectors:
    - category: pii.email
      pattern: '[a-z]+@[a-z]+\.[a-z]+'
      validator: none
      enabled: true
  rules:
    - id: block-emails
      priority: 10
      when:
        event: UserPromptSubmit
        field: prompt
        detector: pii.email
      then:
        action: deny
`
	store := &fakeSensitivePolicyStore{
		pol: policy.Policy{
			ID: "p1", Name: "敏感信息防护", Category: policy.CategorySensitiveData,
			Mode: policy.ModeBlock, Status: policy.StatusBlockPublished, CurrentRevision: 8,
		},
		revisions:        map[int]policy.Revision{8: {Revision: 8, PolicyYAML: draftYAML}},
		publishedYAML:    publishedYAML,
		publishedVersion: "7",
	}
	s := &server{policies: store}
	rec := httptest.NewRecorder()
	s.handleGetSensitiveProtection(rec, sensitiveProtectionRequest(http.MethodGet, ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET status = %d: %s", rec.Code, rec.Body.String())
	}
	var got sensitiveProtectionResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("解析 GET: %v", err)
	}
	if got.CurrentRevision != 8 || got.Mode != dlp.ModeObserve {
		t.Fatalf("顶层应为草稿 revision=8/observe，实际 revision=%d mode=%q", got.CurrentRevision, got.Mode)
	}
	if got.Published == nil {
		t.Fatal("GET 未返回已发布快照")
	}
	if got.Published.Revision != 7 || got.Published.Mode != dlp.ModeBlock {
		t.Fatalf("已发布快照 = revision %d mode %q，期望 7/block", got.Published.Revision, got.Published.Mode)
	}
	if got.Published.Status != string(policy.StatusBlockPublished) {
		t.Fatalf("已发布状态 = %q", got.Published.Status)
	}
	if !got.Published.CaptureOriginal {
		t.Fatal("已发布快照应保留 capture_original=true")
	}
	if len(got.Published.Detectors) != 1 || len(got.Published.Rules) != 1 {
		t.Fatalf("已发布快照 detectors=%d rules=%d", len(got.Published.Detectors), len(got.Published.Rules))
	}
	if got.Published.Rules[0].ID != "block-emails" {
		t.Fatalf("已发布规则 = %q", got.Published.Rules[0].ID)
	}
}
