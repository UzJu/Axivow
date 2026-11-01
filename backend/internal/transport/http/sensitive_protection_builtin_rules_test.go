package httptransport

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/dlp"
	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/policy"
)

func builtinOverridesYAML(overrides string) string {
	return `apiVersion: axivow/v1
kind: RuntimePolicy
metadata:
  name: 敏感信息防护
spec:
  mode: observe
  detectors:
    - category: pii.email
      pattern: '[a-z]+@[a-z]+\.[a-z]+'
      validator: none
      enabled: true
  rules: []
  builtinRules:
` + overrides
}

func getSensitiveProtection(t *testing.T, s *server) sensitiveProtectionResponse {
	t.Helper()
	rec := httptest.NewRecorder()
	s.handleGetSensitiveProtection(rec, sensitiveProtectionRequest(http.MethodGet, ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET status = %d，期望 200: %s", rec.Code, rec.Body.String())
	}
	var resp sensitiveProtectionResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("解析响应: %v", err)
	}
	return resp
}

func builtinRuleIndex(states []dlp.BuiltinRuleState) map[string]dlp.BuiltinRuleState {
	index := make(map[string]dlp.BuiltinRuleState, len(states))
	for _, state := range states {
		index[state.ID] = state
	}
	return index
}

// paramNumber 读取经 JSON 往返后的数值参数（JSON 数字解码为 float64）。
func paramNumber(t *testing.T, params map[string]any, key string) float64 {
	t.Helper()
	switch v := params[key].(type) {
	case float64:
		return v
	case int:
		return float64(v)
	default:
		t.Fatalf("参数 %s 类型 = %T，期望数值: %+v", key, params[key], params)
		return 0
	}
}

// paramStrings 读取经 JSON 往返后的字符串数组参数。
func paramStrings(t *testing.T, params map[string]any, key string) []string {
	t.Helper()
	items, ok := params[key].([]any)
	if !ok {
		t.Fatalf("参数 %s 类型 = %T，期望数组: %+v", key, params[key], params)
	}
	out := make([]string, 0, len(items))
	for _, item := range items {
		value, ok := item.(string)
		if !ok {
			t.Fatalf("参数 %s 元素类型 = %T，期望字符串", key, item)
		}
		out = append(out, value)
	}
	return out
}

// TestGetSensitiveProtectionBuiltinRuleDefaults 覆盖未创建策略与旧策略两种
// 默认状态：20 条已实现规则启用、mode 空值（跟随 default_mode=observe），
// 参数化规则返回默认 params。
func TestGetSensitiveProtectionBuiltinRuleDefaults(t *testing.T) {
	// 未创建策略。
	s := &server{policies: &fakeSensitivePolicyStore{}}
	resp := getSensitiveProtection(t, s)
	if len(resp.BuiltinRules) != 20 {
		t.Fatalf("未创建策略的 builtin_rules 数量 = %d，期望 20", len(resp.BuiltinRules))
	}
	index := builtinRuleIndex(resp.BuiltinRules)
	implemented := 0
	for _, state := range resp.BuiltinRules {
		if state.Source != dlp.BuiltinRuleSourceDefault {
			t.Fatalf("默认规则 %s source = %q，期望 default", state.ID, state.Source)
		}
		if state.Mode != dlp.ModeObserve {
			t.Fatalf("默认规则 %s mode = %q，期望默认 observe", state.ID, state.Mode)
		}
		if !state.Implemented || !state.Enabled || !state.Configurable || state.DefaultMode != dlp.ModeObserve {
			t.Fatalf("默认已实现规则 %+v 状态错误", state)
		}
		implemented++
	}
	if implemented != 20 {
		t.Fatalf("默认启用规则数量 = %d，期望 20", implemented)
	}
	if _, ok := index["rt.injection.role_marker"]; !ok {
		t.Fatal("builtin_rules 应包含 rt.injection.role_marker")
	}
	if got := paramNumber(t, index[dlp.RuleSessionTaint].Params, dlp.ParamTTLSeconds); got != float64(dlp.DefaultTaintTTLSeconds) {
		t.Fatalf("taint 默认 ttlSeconds = %v，期望 %d", got, dlp.DefaultTaintTTLSeconds)
	}
	if got := paramStrings(t, index[dlp.RuleModelSwitchAllowlist].Params, dlp.ParamAllowedModels); len(got) != 0 {
		t.Fatalf("模型切换默认 allowedModels = %v，期望空数组", got)
	}
	if got := paramNumber(t, index[dlp.RuleSessionDelegation].Params, dlp.ParamMaxDepth); got != float64(dlp.DefaultDelegationMaxDepth) {
		t.Fatalf("delegation 默认 maxDepth = %v，期望 %d", got, dlp.DefaultDelegationMaxDepth)
	}
	if got := paramNumber(t, index[dlp.RuleModelUsageBudget].Params, dlp.ParamMaxTokens); got != float64(dlp.DefaultUsageMaxTokens) {
		t.Fatalf("usage_budget 默认 maxTokens = %v，期望 %d", got, dlp.DefaultUsageMaxTokens)
	}
	if got := paramNumber(t, index[dlp.RuleModelUsageBudget].Params, dlp.ParamMaxCostUSD); got != dlp.DefaultUsageMaxCostUSD {
		t.Fatalf("usage_budget 默认 maxCostUsd = %v，期望 %v", got, dlp.DefaultUsageMaxCostUSD)
	}
	if index[dlp.RuleSessionGoalDrift].Params != nil {
		t.Fatal("goal_drift 没有参数 schema，不应返回 params")
	}
	if index["rt.command.privilege"].Params != nil {
		t.Fatal("无参数 schema 的规则不应返回 params")
	}

	// 旧策略没有 builtinRules：行为与未创建策略一致。
	legacyStore := &fakeSensitivePolicyStore{
		pol: policy.Policy{
			ID: "p1", Name: "敏感信息防护", Category: policy.CategorySensitiveData,
			Mode: policy.ModeObserve, CurrentRevision: 1,
		},
		revisions: map[int]policy.Revision{
			1: {Revision: 1, PolicyYAML: sensitiveRuleYAML(dlp.ModeObserve, "")},
		},
	}
	legacyResp := getSensitiveProtection(t, &server{policies: legacyStore})
	if len(legacyResp.BuiltinRules) != 20 || !legacyResp.BuiltinRules[0].Enabled || legacyResp.BuiltinRules[0].Source != dlp.BuiltinRuleSourceDefault {
		t.Fatalf("旧策略 builtin_rules = %+v，期望默认值", legacyResp.BuiltinRules[:1])
	}
}

func TestGetSensitiveProtectionBuiltinRuleOverrides(t *testing.T) {
	yamlText := builtinOverridesYAML(`    - id: rt.command.privilege
      enabled: false
    - id: rt.command.download_exec
      mode: block
`)
	store := &fakeSensitivePolicyStore{
		pol: policy.Policy{
			ID: "p1", Name: "敏感信息防护", Category: policy.CategorySensitiveData,
			Mode: policy.ModeObserve, CurrentRevision: 1,
		},
		revisions: map[int]policy.Revision{1: {Revision: 1, PolicyYAML: yamlText}},
	}
	resp := getSensitiveProtection(t, &server{policies: store})
	index := builtinRuleIndex(resp.BuiltinRules)
	if got := index["rt.command.privilege"]; got.Enabled || got.Mode != dlp.ModeObserve || got.Source != dlp.BuiltinRuleSourcePolicy {
		t.Fatalf("privilege 状态 = %+v，期望禁用、默认 observe 且 source=policy", got)
	}
	if got := index["rt.command.download_exec"]; !got.Enabled || got.Mode != dlp.ModeBlock || got.Source != dlp.BuiltinRuleSourcePolicy {
		t.Fatalf("download_exec 状态 = %+v，期望 block 且 source=policy", got)
	}
	if got := index["rt.path.sensitive_read"]; !got.Enabled || got.Mode != dlp.ModeObserve || got.Source != dlp.BuiltinRuleSourceDefault {
		t.Fatalf("未覆盖规则状态 = %+v，期望默认", got)
	}
}

func TestSaveSensitiveProtectionBuiltinRules(t *testing.T) {
	const body = `{"mode":"observe","detectors":[],"rules":[],"builtin_rules":[
		{"id":"rt.command.privilege","enabled":false},
		{"id":"rt.command.download_exec","mode":"block"},
		{"id":"rt.path.sensitive_read","enabled":true,"mode":"observe"}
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
	if !strings.Contains(store.saved.PolicyYAML, "builtinRules:") {
		t.Fatalf("保存的 YAML 缺少 builtinRules:\n%s", store.saved.PolicyYAML)
	}
	if strings.Contains(store.saved.PolicyYAML, "rt.path.sensitive_read") {
		t.Fatalf("默认值等价的覆盖不应写入 YAML:\n%s", store.saved.PolicyYAML)
	}
	_, _, _, _, overrides, err := dlp.ParsePolicyConfigWithBuiltins(store.saved.PolicyYAML)
	if err != nil {
		t.Fatalf("解析保存的 YAML: %v", err)
	}
	if len(overrides) != 2 {
		t.Fatalf("保存的覆盖数量 = %d，期望 2: %+v", len(overrides), overrides)
	}

	// 保存后 GET 读回同样的覆盖状态。
	store.pol.CurrentRevision = 1
	store.revisions = map[int]policy.Revision{1: store.saved}
	resp := getSensitiveProtection(t, s)
	index := builtinRuleIndex(resp.BuiltinRules)
	if got := index["rt.command.privilege"]; got.Enabled || got.Source != dlp.BuiltinRuleSourcePolicy {
		t.Fatalf("保存后 privilege 状态 = %+v", got)
	}
	if got := index["rt.command.download_exec"]; got.Mode != dlp.ModeBlock || got.Source != dlp.BuiltinRuleSourcePolicy {
		t.Fatalf("保存后 download_exec 状态 = %+v", got)
	}
}

func TestSaveSensitiveProtectionBuiltinRuleParams(t *testing.T) {
	const body = `{"mode":"observe","detectors":[],"rules":[],"builtin_rules":[
		{"id":"rt.mcp.tool_policy","mode":"block","params":{"allowedServers":["github","internal-*"],"allowedTools":["github_search"]}},
		{"id":"rt.model.switch_allowlist","params":{"allowedModels":["claude-*","gpt-4o"]}},
		{"id":"rt.session.taint","params":{"ttlSeconds":600}},
		{"id":"rt.resource.abuse","params":{"maxEventsPerMinute":500}},
		{"id":"rt.injection.classifier","params":{"threshold":0.75}}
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
	for _, want := range []string{"params:", "allowedServers", "ttlSeconds: 600", "maxEventsPerMinute: 500", "threshold: 0.75"} {
		if !strings.Contains(store.saved.PolicyYAML, want) {
			t.Fatalf("保存的 YAML 缺少 %q:\n%s", want, store.saved.PolicyYAML)
		}
	}

	_, _, _, _, overrides, err := dlp.ParsePolicyConfigWithBuiltins(store.saved.PolicyYAML)
	if err != nil {
		t.Fatalf("解析保存的 YAML: %v", err)
	}
	if len(overrides) != 5 {
		t.Fatalf("保存的覆盖数量 = %d，期望 5: %+v", len(overrides), overrides)
	}

	// 保存后 GET 读回同样的参数与模式。
	store.pol.CurrentRevision = 1
	store.revisions = map[int]policy.Revision{1: store.saved}
	resp := getSensitiveProtection(t, s)
	index := builtinRuleIndex(resp.BuiltinRules)
	if got := index[dlp.RuleMCPToolPolicy]; got.Mode != dlp.ModeBlock ||
		len(paramStrings(t, got.Params, dlp.ParamAllowedServers)) != 2 ||
		len(paramStrings(t, got.Params, dlp.ParamAllowedTools)) != 1 {
		t.Fatalf("MCP 状态 = %+v，期望 block 与 allowlist", got)
	}
	if got := index[dlp.RuleModelSwitchAllowlist]; got.Mode != dlp.ModeObserve ||
		len(paramStrings(t, got.Params, dlp.ParamAllowedModels)) != 2 {
		t.Fatalf("模型切换状态 = %+v，期望 observe 与 allowedModels", got)
	}
	if got := paramNumber(t, index[dlp.RuleSessionTaint].Params, dlp.ParamTTLSeconds); got != 600 {
		t.Fatalf("taint ttlSeconds = %v，期望 600", got)
	}
	if got := paramNumber(t, index[dlp.RuleResourceAbuse].Params, dlp.ParamMaxEventsPerMinute); got != 500 {
		t.Fatalf("resource maxEventsPerMinute = %v，期望 500", got)
	}
	if got := paramNumber(t, index[dlp.RuleInjectionClassifier].Params, dlp.ParamThreshold); got != 0.75 {
		t.Fatalf("classifier threshold = %v，期望 0.75", got)
	}
	if got := index[dlp.RuleInjectionClassifier].Source; got != dlp.BuiltinRuleSourcePolicy {
		t.Fatalf("classifier source = %q，期望 policy", got)
	}
}

func TestSaveSensitiveProtectionM5cBuiltinRuleParams(t *testing.T) {
	const body = `{"mode":"observe","detectors":[],"rules":[],"builtin_rules":[
		{"id":"rt.session.goal_drift","mode":"block"},
		{"id":"rt.session.delegation","params":{"maxDepth":5}},
		{"id":"rt.model.usage_budget","mode":"block","params":{"maxTokens":2000000,"maxCostUsd":12.5}}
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
	for _, want := range []string{"maxDepth: 5", "maxTokens: 2000000", "maxCostUsd: 12.5"} {
		if !strings.Contains(store.saved.PolicyYAML, want) {
			t.Fatalf("保存的 YAML 缺少 %q:\n%s", want, store.saved.PolicyYAML)
		}
	}

	_, _, _, _, overrides, err := dlp.ParsePolicyConfigWithBuiltins(store.saved.PolicyYAML)
	if err != nil {
		t.Fatalf("解析保存的 YAML: %v", err)
	}
	if len(overrides) != 3 {
		t.Fatalf("保存的覆盖数量 = %d，期望 3: %+v", len(overrides), overrides)
	}

	store.pol.CurrentRevision = 1
	store.revisions = map[int]policy.Revision{1: store.saved}
	resp := getSensitiveProtection(t, s)
	index := builtinRuleIndex(resp.BuiltinRules)
	if got := index[dlp.RuleSessionGoalDrift]; got.Mode != dlp.ModeBlock || got.Source != dlp.BuiltinRuleSourcePolicy || got.Params != nil {
		t.Fatalf("goal_drift 状态 = %+v，期望 block、source=policy 且无参数", got)
	}
	if got := index[dlp.RuleSessionDelegation]; got.Mode != dlp.ModeObserve ||
		paramNumber(t, got.Params, dlp.ParamMaxDepth) != 5 {
		t.Fatalf("delegation 状态 = %+v，期望 observe 与 maxDepth=5", got)
	}
	if got := index[dlp.RuleModelUsageBudget]; got.Mode != dlp.ModeBlock || got.Source != dlp.BuiltinRuleSourcePolicy ||
		paramNumber(t, got.Params, dlp.ParamMaxTokens) != 2000000 ||
		paramNumber(t, got.Params, dlp.ParamMaxCostUSD) != 12.5 {
		t.Fatalf("usage_budget 状态 = %+v，期望 block 与预算参数", got)
	}
}

func TestSaveSensitiveProtectionRejectsInvalidBuiltinRules(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{
			name: "未知 ID",
			body: `{"mode":"observe","detectors":[],"rules":[],"builtin_rules":[{"id":"rt.unknown.rule","enabled":false}]}`,
		},
		{
			name: "MCP block 缺少 allowlist",
			body: `{"mode":"observe","detectors":[],"rules":[],"builtin_rules":[{"id":"rt.mcp.tool_policy","mode":"block"}]}`,
		},
		{
			name: "模型切换 block 空 allowlist",
			body: `{"mode":"observe","detectors":[],"rules":[],"builtin_rules":[{"id":"rt.model.switch_allowlist","mode":"block","params":{"allowedModels":[]}}]}`,
		},
		{
			name: "模型切换 block 缺少同步控制点",
			body: `{"mode":"observe","detectors":[],"rules":[],"builtin_rules":[{"id":"rt.model.switch_allowlist","mode":"block","params":{"allowedModels":["claude-*"]}}]}`,
		},
		{
			name: "参数越界",
			body: `{"mode":"observe","detectors":[],"rules":[],"builtin_rules":[{"id":"rt.session.taint","params":{"ttlSeconds":10}}]}`,
		},
		{
			name: "参数类型错误",
			body: `{"mode":"observe","detectors":[],"rules":[],"builtin_rules":[{"id":"rt.injection.classifier","params":{"threshold":"high"}}]}`,
		},
		{
			name: "未知参数键",
			body: `{"mode":"observe","detectors":[],"rules":[],"builtin_rules":[{"id":"rt.resource.abuse","params":{"maxEventsPerMinute":100,"extra":1}}]}`,
		},
		{
			name: "非法 mode",
			body: `{"mode":"observe","detectors":[],"rules":[],"builtin_rules":[{"id":"rt.command.privilege","mode":"audit"}]}`,
		},
		{
			name: "重复 ID",
			body: `{"mode":"observe","detectors":[],"rules":[],"builtin_rules":[{"id":"rt.command.privilege"},{"id":"rt.command.privilege","enabled":false}]}`,
		},
		{
			name: "委托规则 block 不是同步控制点",
			body: `{"mode":"observe","detectors":[],"rules":[],"builtin_rules":[{"id":"rt.session.delegation","mode":"block"}]}`,
		},
		{
			name: "委托深度越界",
			body: `{"mode":"observe","detectors":[],"rules":[],"builtin_rules":[{"id":"rt.session.delegation","params":{"maxDepth":11}}]}`,
		},
		{
			name: "用量 maxTokens 越界",
			body: `{"mode":"observe","detectors":[],"rules":[],"builtin_rules":[{"id":"rt.model.usage_budget","params":{"maxTokens":999}}]}`,
		},
		{
			name: "用量 maxCostUsd 越界",
			body: `{"mode":"observe","detectors":[],"rules":[],"builtin_rules":[{"id":"rt.model.usage_budget","params":{"maxCostUsd":1000.5}}]}`,
		},
		{
			name: "用量参数类型错误",
			body: `{"mode":"observe","detectors":[],"rules":[],"builtin_rules":[{"id":"rt.model.usage_budget","params":{"maxTokens":"1000000"}}]}`,
		},
		{
			name: "用量参数未知键",
			body: `{"mode":"observe","detectors":[],"rules":[],"builtin_rules":[{"id":"rt.model.usage_budget","params":{"maxTokens":2000,"maxCalls":10}}]}`,
		},
		{
			name: "目标漂移不接受参数",
			body: `{"mode":"observe","detectors":[],"rules":[],"builtin_rules":[{"id":"rt.session.goal_drift","params":{"maxDepth":3}}]}`,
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

// orgRecordingPolicyStore 记录每次调用携带的组织，用于验证租户边界。
type orgRecordingPolicyStore struct {
	policy.Store
	policies  map[string]policy.Policy
	revisions map[string]map[int]policy.Revision
	readOrg   []string
	savedOrg  []string
}

func (f *orgRecordingPolicyStore) GetPolicyByCategory(_ context.Context, org, _ string) (policy.Policy, error) {
	f.readOrg = append(f.readOrg, org)
	pol, ok := f.policies[org]
	if !ok {
		return policy.Policy{}, policy.ErrNotFound
	}
	return pol, nil
}

func (f *orgRecordingPolicyStore) CreatePolicy(_ context.Context, org, name, category string) (policy.Policy, error) {
	pol := policy.Policy{ID: "p-" + org, Name: name, Category: category}
	f.policies[org] = pol
	return pol, nil
}

func (f *orgRecordingPolicyStore) UpsertRevision(_ context.Context, org, policyID string, revision int, yamlText, hash string) (policy.Revision, error) {
	f.savedOrg = append(f.savedOrg, org)
	return policy.Revision{PolicyID: policyID, Revision: revision, PolicyYAML: yamlText, Hash: hash}, nil
}

func (f *orgRecordingPolicyStore) GetRevision(_ context.Context, _, _ string, revision int) (policy.Revision, error) {
	return policy.Revision{}, policy.ErrNotFound
}

func TestSensitiveProtectionBuiltinRulesOrganizationScope(t *testing.T) {
	store := &orgRecordingPolicyStore{
		policies:  map[string]policy.Policy{},
		revisions: map[string]map[int]policy.Revision{},
	}
	s := &server{policies: store}
	for _, org := range []string{"org-1", "org-2"} {
		req := sensitiveProtectionRequest(http.MethodGet, "")
		req = req.WithContext(withPrincipal(req.Context(), principal{
			User: identity.User{OrganizationID: org},
		}))
		rec := httptest.NewRecorder()
		s.handleGetSensitiveProtection(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s GET status = %d", org, rec.Code)
		}
		var resp sensitiveProtectionResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("%s 解析响应: %v", org, err)
		}
		if len(resp.BuiltinRules) != 20 {
			t.Fatalf("%s builtin_rules 数量 = %d，期望 20", org, len(resp.BuiltinRules))
		}
	}
	if len(store.readOrg) != 2 || store.readOrg[0] != "org-1" || store.readOrg[1] != "org-2" {
		t.Fatalf("GET 组织参数 = %v，期望 [org-1 org-2]", store.readOrg)
	}

	const body = `{"mode":"observe","detectors":[],"rules":[],"builtin_rules":[{"id":"rt.command.privilege","enabled":false}]}`
	for _, org := range []string{"org-1", "org-2"} {
		req := httptest.NewRequest(http.MethodPut, "/api/v1/sensitive-protection", strings.NewReader(body))
		req = req.WithContext(withPrincipal(req.Context(), principal{User: identity.User{OrganizationID: org}}))
		rec := httptest.NewRecorder()
		s.handleSaveSensitiveProtection(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s PUT status = %d: %s", org, rec.Code, rec.Body.String())
		}
	}
	if len(store.savedOrg) != 2 || store.savedOrg[0] != "org-1" || store.savedOrg[1] != "org-2" {
		t.Fatalf("PUT 组织参数 = %v，期望 [org-1 org-2]", store.savedOrg)
	}
}

func TestSensitiveProtectionBuiltinRulesPermissions(t *testing.T) {
	store := &fakeSensitivePolicyStore{}
	s := &server{policies: store}

	getCases := []struct {
		role string
		want int
	}{
		{identity.RoleViewer, http.StatusOK},
		{identity.RoleSecurityAnalyst, http.StatusOK},
		{identity.RoleSecurityAdmin, http.StatusOK},
		{identity.RoleEndpointAdmin, http.StatusForbidden},
	}
	for _, tc := range getCases {
		req := sensitiveProtectionRequest(http.MethodGet, "")
		req = req.WithContext(withPrincipal(req.Context(), principal{User: identity.User{OrganizationID: "org-1", Role: tc.role}}))
		rec := httptest.NewRecorder()
		s.requirePermission(identity.PermPoliciesRead, http.HandlerFunc(s.handleGetSensitiveProtection)).ServeHTTP(rec, req)
		if rec.Code != tc.want {
			t.Fatalf("GET role=%s status = %d，期望 %d", tc.role, rec.Code, tc.want)
		}
	}

	const body = `{"mode":"observe","detectors":[],"rules":[],"builtin_rules":[{"id":"rt.command.privilege","enabled":false}]}`
	putCases := []struct {
		role string
		want int
	}{
		{identity.RoleSecurityAdmin, http.StatusOK},
		{identity.RoleSecurityAnalyst, http.StatusForbidden},
		{identity.RoleViewer, http.StatusForbidden},
	}
	for _, tc := range putCases {
		req := httptest.NewRequest(http.MethodPut, "/api/v1/sensitive-protection", strings.NewReader(body))
		req = req.WithContext(withPrincipal(req.Context(), principal{
			User: identity.User{OrganizationID: "org-1", Role: tc.role},
		}))
		rec := httptest.NewRecorder()
		s.requirePermission(identity.PermPoliciesDraft, http.HandlerFunc(s.handleSaveSensitiveProtection)).ServeHTTP(rec, req)
		if rec.Code != tc.want {
			t.Fatalf("PUT role=%s status = %d，期望 %d: %s", tc.role, rec.Code, tc.want, rec.Body.String())
		}
	}
}
