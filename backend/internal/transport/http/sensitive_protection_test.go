package httptransport

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/policy"
)

func sensitivePolicyYAML(detectorPattern, ruleDetector, action string) string {
	return `apiVersion: axivow/v1
kind: RuntimePolicy
metadata:
  name: sensitive-protection
spec:
  mode: observe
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

func TestParsePolicyWithDetectors(t *testing.T) {
	if _, err := parsePolicy(sensitivePolicyYAML(`[a-z]+@[a-z]+\.[a-z]+`, "pii.email", "deny")); err != nil {
		t.Fatalf("合法 DLP 策略被拒绝: %v", err)
	}
}

func TestParsePolicyRejectsInvalidDLP(t *testing.T) {
	cases := []struct {
		name string
		text string
	}{
		{"非法正则", sensitivePolicyYAML(`(unclosed`, "pii.email", "deny")},
		{"未知检测器", sensitivePolicyYAML(`[a-z]+@[a-z]+\.[a-z]+`, "pii.iban", "deny")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := parsePolicy(tc.text); err == nil {
				t.Fatal("应被拒绝")
			}
		})
	}
}

// blockRedactPolicyYAML 构造无检测器、block 模式下的重写规则；products 可选。
func blockRedactPolicyYAML(event string, products ...string) string {
	scope := ""
	if len(products) > 0 {
		scope = "  scope:\n    products: [" + strings.Join(products, ", ") + "]\n"
	}
	return `apiVersion: axivow/v1
kind: RuntimePolicy
metadata:
  name: redact-policy
spec:
  mode: block
` + scope + `  rules:
    - id: redact-rule
      priority: 100
      when:
        event: ` + event + `
        field: tool_input.command
      then:
        action: redact
        replacement: '[redacted]'
`
}

func TestParsePolicyScopedRedact(t *testing.T) {
	// 显式声明产品作用域、事件为可改写控制点时允许 redact。
	if err := validatePolicyYAML(blockRedactPolicyYAML("preToolUse", "cursor")); err != nil {
		t.Fatalf("scoped cursor redact 应被接受: %v", err)
	}
	// PreToolUse 在 Claude Code 与 Codex 上都可改写，未限定 products 仍可使用。
	if err := validatePolicyYAML(blockRedactPolicyYAML("PreToolUse")); err != nil {
		t.Fatalf("共享可改写控制点 PreToolUse 应被接受: %v", err)
	}
	cases := []struct {
		name string
		text string
	}{
		{"无 products 的 cursor redact", blockRedactPolicyYAML("preToolUse")},
		{"非可改写点 beforeShellExecution", blockRedactPolicyYAML("beforeShellExecution", "cursor")},
		{"cursor 未声明 PreToolUse 改写", blockRedactPolicyYAML("PreToolUse", "cursor")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := validatePolicyYAML(tc.text); err == nil {
				t.Fatal("应被拒绝")
			}
		})
	}
}

// fakeSensitiveStore 只实现敏感数据防护 handler 需要的生命周期方法。
type fakeSensitiveStore struct {
	policy.Store
	pol       policy.Policy
	revisions map[int]policy.Revision
	savedYAML string
	savedRev  int
}

func (f *fakeSensitiveStore) GetPolicyByCategory(_ context.Context, _, _ string) (policy.Policy, error) {
	if f.pol.ID == "" {
		return policy.Policy{}, policy.ErrNotFound
	}
	return f.pol, nil
}

func (f *fakeSensitiveStore) CreatePolicy(_ context.Context, _, name, category string) (policy.Policy, error) {
	f.pol = policy.Policy{ID: "p-sensitive", Name: name, Category: category, CurrentRevision: 0}
	return f.pol, nil
}

func (f *fakeSensitiveStore) UpsertRevision(_ context.Context, _, policyID string, revision int, yamlText, hash string) (policy.Revision, error) {
	f.savedYAML = yamlText
	f.savedRev = revision
	f.pol.CurrentRevision = revision
	return policy.Revision{PolicyID: policyID, Revision: revision, PolicyYAML: yamlText, Hash: hash}, nil
}

func (f *fakeSensitiveStore) GetRevision(_ context.Context, _, _ string, revision int) (policy.Revision, error) {
	rev, ok := f.revisions[revision]
	if !ok {
		return policy.Revision{}, policy.ErrNotFound
	}
	return rev, nil
}

func sensitiveRequest(method, body string) *http.Request {
	req := httptest.NewRequest(method, "/api/v1/sensitive-protection", strings.NewReader(body))
	return req.WithContext(withPrincipal(req.Context(), principal{
		User: identity.User{OrganizationID: "org-1"},
	}))
}

// cursorRedactSaveBody 是 block 模式下 preToolUse 的改写配置；scope 可选。
func cursorRedactSaveBody(scope string) string {
	scopeBlock := ""
	if scope != "" {
		scopeBlock = `"scope":{"products":` + scope + `},`
	}
	return `{` + scopeBlock + `"mode":"block",
  "detectors":[{"category":"custom.token","pattern":"tok_[a-z0-9]+","validator":"none","enabled":true}],
  "rules":[{"id":"cursor-redact","priority":100,"event":"preToolUse","field":"tool_input.command","detector":"custom.token","action":"redact","replacement":"[redacted]"}]}`
}

func TestSaveSensitiveProtectionScopedCursorRedact(t *testing.T) {
	store := &fakeSensitiveStore{}
	s := &server{policies: store}
	rec := httptest.NewRecorder()
	s.handleSaveSensitiveProtection(rec, sensitiveRequest(http.MethodPut, cursorRedactSaveBody(`["cursor"]`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("保存 scoped cursor redact status = %d，期望 200: %s", rec.Code, rec.Body.String())
	}
	for _, want := range []string{"scope:", "products:", "- cursor", "action: redact", "event: preToolUse"} {
		if !strings.Contains(store.savedYAML, want) {
			t.Fatalf("保存的 YAML 缺少 %q:\n%s", want, store.savedYAML)
		}
	}
	var resp sensitiveProtectionSaveResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("解析保存响应失败: %v", err)
	}
	if resp.Revision != 1 || resp.PolicyID != "p-sensitive" {
		t.Fatalf("保存响应 = %+v", resp)
	}
}

func TestSaveSensitiveProtectionCursorRedactRequiresProducts(t *testing.T) {
	store := &fakeSensitiveStore{}
	s := &server{policies: store}
	rec := httptest.NewRecorder()
	s.handleSaveSensitiveProtection(rec, sensitiveRequest(http.MethodPut, cursorRedactSaveBody("")))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("无 scope 的 cursor redact status = %d，期望 400: %s", rec.Code, rec.Body.String())
	}
	if store.savedYAML != "" {
		t.Fatal("被拒绝的配置不得写入版本")
	}
}

func TestGetSensitiveProtectionReadsBackProducts(t *testing.T) {
	store := &fakeSensitiveStore{
		pol: policy.Policy{ID: "p-sensitive", Name: sensitivePolicyName, CurrentRevision: 1},
		revisions: map[int]policy.Revision{1: {Revision: 1, PolicyYAML: `apiVersion: axivow/v1
kind: RuntimePolicy
metadata:
  name: sensitive
spec:
  mode: block
  scope:
    products: [cursor]
  detectors:
    - category: custom.token
      pattern: 'tok_[a-z0-9]+'
      validator: none
      enabled: true
  rules:
    - id: cursor-redact
      priority: 100
      when:
        event: preToolUse
        field: tool_input.command
        detector: custom.token
      then:
        action: redact
        replacement: '[redacted]'
`}},
	}
	s := &server{policies: store}
	rec := httptest.NewRecorder()
	s.handleGetSensitiveProtection(rec, sensitiveRequest(http.MethodGet, ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET status = %d，期望 200: %s", rec.Code, rec.Body.String())
	}
	var resp sensitiveProtectionResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("解析 GET 响应失败: %v", err)
	}
	if len(resp.Scope.Products) != 1 || resp.Scope.Products[0] != "cursor" {
		t.Fatalf("GET scope.products = %v，期望 [cursor]", resp.Scope.Products)
	}
	if len(resp.Rules) != 1 || resp.Rules[0].Action != "redact" {
		t.Fatalf("GET rules = %+v", resp.Rules)
	}
}

func TestParseSensitiveEventLimit(t *testing.T) {
	cases := []struct {
		query string
		want  int
	}{
		{"", 100},
		{"limit=10", 10},
		{"limit=9999", 500},
		{"limit=0", 100},
		{"limit=abc", 100},
	}
	for _, tc := range cases {
		r := httptest.NewRequest("GET", "/api/v1/sensitive-events?"+tc.query, strings.NewReader(""))
		if got := parseSensitiveEventLimit(r); got != tc.want {
			t.Fatalf("query %q: limit = %d，期望 %d", tc.query, got, tc.want)
		}
	}
}
