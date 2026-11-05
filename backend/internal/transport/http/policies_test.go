package httptransport

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/policy"
)

// fakePolicyStore implements only the read/rollback methods the rollback
// handler uses; the embedded nil interface is never called by these tests.
type fakePolicyStore struct {
	policy.Store
	pol        policy.Policy
	revisions  map[int]policy.Revision
	rolledBack []int
}

func (f *fakePolicyStore) GetPolicy(_ context.Context, _, _ string) (policy.Policy, error) {
	if f.pol.ID == "" {
		return policy.Policy{}, policy.ErrNotFound
	}
	return f.pol, nil
}

func (f *fakePolicyStore) GetRevision(_ context.Context, _, _ string, revision int) (policy.Revision, error) {
	rev, ok := f.revisions[revision]
	if !ok {
		return policy.Revision{}, policy.ErrNotFound
	}
	return rev, nil
}

func (f *fakePolicyStore) Rollback(_ context.Context, _, _ string, revision int) (policy.Revision, error) {
	f.rolledBack = append(f.rolledBack, revision)
	return policy.Revision{Revision: revision}, nil
}

func rollbackTestRequest(revision int) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/api/v1/policies/p1/rollback",
		strings.NewReader(fmt.Sprintf(`{"revision":%d}`, revision)))
	req.SetPathValue("id", "p1")
	return req.WithContext(withPrincipal(req.Context(), principal{
		User: identity.User{OrganizationID: "org-1"},
	}))
}

func runtimePolicyYAMLForTest(mode string, products ...string) string {
	scope := ""
	if len(products) > 0 {
		scope = fmt.Sprintf("  scope:\n    products: [%s]\n", strings.Join(products, ", "))
	}
	return `apiVersion: axivow/v1
kind: RuntimePolicy
metadata:
  name: runtime-policy
spec:
  mode: ` + mode + `
` + scope
}

func TestValidatePolicyYAMLModeAndScope(t *testing.T) {
	for _, text := range []string{
		runtimePolicyYAMLForTest("observe"),
		runtimePolicyYAMLForTest("block"),
		runtimePolicyYAMLForTest("observe", "claude-code"),
		runtimePolicyYAMLForTest("block", "cursor"),
	} {
		if err := validatePolicyYAML(text); err != nil {
			t.Fatalf("合法运行时策略被拒绝: %v\n%s", err, text)
		}
	}
	for _, text := range []string{
		runtimePolicyYAMLForTest("audit"),
		runtimePolicyYAMLForTest("observe", "not-a-product"),
	} {
		if err := validatePolicyYAML(text); err == nil {
			t.Fatalf("非法运行时策略应被拒绝:\n%s", text)
		}
	}
}

func TestValidatePolicyYAMLRejectsRetiredRuleFields(t *testing.T) {
	cases := map[string]string{
		"rules": `apiVersion: axivow/v1
kind: RuntimePolicy
spec:
  mode: observe
  rules: []
`,
		"detectors": `apiVersion: axivow/v1
kind: RuntimePolicy
spec:
  mode: observe
  detectors: []
`,
		"builtinRules": `apiVersion: axivow/v1
kind: RuntimePolicy
spec:
  mode: observe
  builtinRules:
    - id: rt.command.privilege
      enabled: false
`,
	}
	for name, text := range cases {
		t.Run(name, func(t *testing.T) {
			if err := validatePolicyYAML(text); err == nil {
				t.Fatalf("%s 已退役，应被拒绝", name)
			}
		})
	}
}

func TestRollbackPolicyValidatesTargetRevision(t *testing.T) {
	valid := runtimePolicyYAMLForTest("observe")
	invalid := runtimePolicyYAMLForTest("audit")
	store := &fakePolicyStore{
		pol: policy.Policy{ID: "p1", Category: policy.CategoryRuntime},
		revisions: map[int]policy.Revision{
			1: {Revision: 1, PolicyYAML: valid},
			2: {Revision: 2, PolicyYAML: invalid},
		},
	}
	s := &server{policies: store}

	rec := httptest.NewRecorder()
	s.handleRollbackPolicy(rec, rollbackTestRequest(2))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("非法历史修订回滚 status = %d，期望 400: %s", rec.Code, rec.Body.String())
	}
	if len(store.rolledBack) != 0 {
		t.Fatalf("非法修订不应调用 Rollback: %v", store.rolledBack)
	}

	rec = httptest.NewRecorder()
	s.handleRollbackPolicy(rec, rollbackTestRequest(1))
	if rec.Code != http.StatusAccepted {
		t.Fatalf("合法修订回滚 status = %d，期望 202: %s", rec.Code, rec.Body.String())
	}
	if len(store.rolledBack) != 1 || store.rolledBack[0] != 1 {
		t.Fatalf("rolledBack = %v，期望 [1]", store.rolledBack)
	}
}

func TestRollbackPolicyMissingRevision(t *testing.T) {
	s := &server{policies: &fakePolicyStore{
		pol:       policy.Policy{ID: "p1", Category: policy.CategoryRuntime},
		revisions: map[int]policy.Revision{},
	}}
	rec := httptest.NewRecorder()
	s.handleRollbackPolicy(rec, rollbackTestRequest(9))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("缺失修订回滚 status = %d，期望 404: %s", rec.Code, rec.Body.String())
	}
}

// TestRollbackPolicyReadsScopedProducts proves rollback validation reads
// spec.scope.products back from the stored YAML: a product-specific rewrite
// control point stays valid only when its products were declared.
func TestRollbackPolicyReadsScopedProducts(t *testing.T) {
	sensitiveYAML := func(scope string) string {
		return `apiVersion: axivow/v1
kind: RuntimePolicy
metadata:
  name: sensitive
spec:
  mode: block
` + scope + `  detectors:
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
`
	}
	scoped := sensitiveYAML("  scope:\n    products: [cursor]\n")
	unscoped := sensitiveYAML("")
	store := &fakePolicyStore{
		pol: policy.Policy{ID: "p1", Category: policy.CategorySensitiveData},
		revisions: map[int]policy.Revision{
			1: {Revision: 1, PolicyYAML: scoped},
			2: {Revision: 2, PolicyYAML: unscoped},
		},
	}
	s := &server{policies: store}
	rec := httptest.NewRecorder()
	s.handleRollbackPolicy(rec, rollbackTestRequest(1))
	if rec.Code != http.StatusAccepted {
		t.Fatalf("scoped redact 回滚 status = %d，期望 202: %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	s.handleRollbackPolicy(rec, rollbackTestRequest(2))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("无 products 的 cursor redact 回滚 status = %d，期望 400: %s", rec.Code, rec.Body.String())
	}
}

// TestRollbackPolicyUsesSensitiveValidator proves rollback picks the validator

// matching the policy category: sensitive DLP policies may contain redact rules
// that the generic RuntimePolicy validator intentionally rejects.
func TestRollbackPolicyUsesSensitiveValidator(t *testing.T) {
	sensitiveYAML := `apiVersion: axivow/v1
kind: RuntimePolicy
metadata:
  name: sensitive
spec:
  mode: observe
  detectors:
    - category: pii.email
      pattern: '[a-z]+@[a-z]+\.[a-z]+'
      validator: none
      enabled: true
  rules:
    - id: redact-emails
      priority: 100
      when:
        event: PreToolUse
        field: tool_input
        detector: pii.email
      then:
        action: redact
        replacement: '[redacted]'
`
	store := &fakePolicyStore{
		pol:       policy.Policy{ID: "p1", Category: policy.CategorySensitiveData},
		revisions: map[int]policy.Revision{3: {Revision: 3, PolicyYAML: sensitiveYAML}},
	}
	s := &server{policies: store}
	rec := httptest.NewRecorder()
	s.handleRollbackPolicy(rec, rollbackTestRequest(3))
	if rec.Code != http.StatusAccepted {
		t.Fatalf("敏感数据策略回滚 status = %d，期望 202: %s", rec.Code, rec.Body.String())
	}
	if len(store.rolledBack) != 1 || store.rolledBack[0] != 3 {
		t.Fatalf("rolledBack = %v，期望 [3]", store.rolledBack)
	}
}
