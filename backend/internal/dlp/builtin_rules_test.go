package dlp

import (
	"slices"
	"strings"
	"testing"
)

// builtinRuleIDs 是目录固定的全部已实现规则 ID（M3a 12 条 + M3b 5 条 +
// M5c 3 条），顺序与目录声明一致。
var builtinRuleIDs = []string{
	"rt.command.download_exec",
	"rt.command.recursive_delete",
	"rt.command.privilege",
	"rt.command.obfuscated_exec",
	"rt.command.reverse_shell",
	"rt.path.sensitive_read",
	"rt.path.outside_workspace_write",
	"rt.egress.ip_literal",
	"rt.egress.private_network",
	"rt.egress.userinfo",
	"rt.injection.hidden_unicode",
	"rt.injection.role_marker",
	RuleMCPToolPolicy,
	RuleModelSwitchAllowlist,
	RuleSessionTaint,
	RuleInjectionClassifier,
	RuleResourceAbuse,
	RuleSessionGoalDrift,
	RuleSessionDelegation,
	RuleModelUsageBudget,
}

func TestBuiltinRuleCatalogMatchesM3Contract(t *testing.T) {
	rules := BuiltinRules()
	if len(rules) != 20 {
		t.Fatalf("内置规则总数 = %d，期望 20 条已实现规则", len(rules))
	}
	var implemented []string
	for _, rule := range rules {
		if rule.ID == "" || rule.Category == "" || rule.Title == "" || rule.Description == "" {
			t.Fatalf("规则元数据不完整: %+v", rule)
		}
		if len(rule.ControlPoints) == 0 {
			t.Fatalf("规则 %s 缺少控制点", rule.ID)
		}
		if rule.DefaultMode != ModeObserve {
			t.Fatalf("规则 %s 默认模式 = %q，期望 observe", rule.ID, rule.DefaultMode)
		}
		switch rule.Severity {
		case SeverityLow, SeverityMedium, SeverityHigh, SeverityCritical:
		default:
			t.Fatalf("规则 %s 严重度 %q 无效", rule.ID, rule.Severity)
		}
		if rule.Implemented {
			implemented = append(implemented, rule.ID)
			if !rule.Configurable {
				t.Fatalf("已实现规则 %s 应可配置", rule.ID)
			}
			continue
		}
		if rule.Configurable {
			t.Fatalf("未实现规则 %s 不应可配置", rule.ID)
		}
	}
	if !slices.Equal(implemented, builtinRuleIDs) {
		t.Fatalf("已实现规则 ID 与契约不一致:\n got %v\nwant %v", implemented, builtinRuleIDs)
	}

	// 自保护（配置篡改）不在规则表内。
	for _, rule := range rules {
		if strings.Contains(rule.ID, "self_protect") || strings.Contains(rule.ID, "config.tamper") {
			t.Fatalf("自保护不应出现在内置规则目录: %s", rule.ID)
		}
	}

	// 返回副本：修改不影响包内目录。
	rules[0].ControlPoints[0] = "mutated"
	if got := BuiltinRules()[0].ControlPoints[0]; got == "mutated" {
		t.Fatal("BuiltinRules 应返回副本")
	}
	if _, ok := BuiltinRuleByID("rt.command.download_exec"); !ok {
		t.Fatal("BuiltinRuleByID 应命中已实现规则")
	}
	if _, ok := BuiltinRuleByID("rt.not.exists"); ok {
		t.Fatal("BuiltinRuleByID 不应命中未知规则")
	}
}

func boolPtr(v bool) *bool { return &v }

func TestRenderPolicyWithBuiltinRulesRoundTrip(t *testing.T) {
	detectors := testDetectors(t)
	overrides := []BuiltinRuleOverride{
		// 顺序与目录相反，验证渲染按目录顺序规范化。
		{ID: "rt.command.privilege", Enabled: boolPtr(false)},
		{ID: "rt.command.download_exec", Mode: ModeBlock},
		// 与默认值等价的覆盖应被丢弃。
		{ID: "rt.path.sensitive_read", Enabled: boolPtr(true), Mode: ModeObserve},
		{ID: "rt.mcp.tool_policy", Enabled: boolPtr(false)},
	}
	text, err := RenderPolicyYAMLWithBuiltins("sensitive-protection", ModeObserve, nil, detectors, nil, overrides, false)
	if err != nil {
		t.Fatalf("RenderPolicyYAMLWithBuiltins: %v", err)
	}
	if !strings.Contains(text, "builtinRules:") {
		t.Fatalf("渲染 YAML 缺少 builtinRules:\n%s", text)
	}
	if strings.Contains(text, "rt.path.sensitive_read") {
		t.Fatalf("与默认值等价的覆盖不应写入 YAML:\n%s", text)
	}
	if !strings.Contains(text, "enabled: false") {
		t.Fatalf("禁用覆盖应写入 enabled: false:\n%s", text)
	}

	mode, _, parsedDetectors, parsedRules, parsedOverrides, err := ParsePolicyConfigWithBuiltins(text)
	if err != nil {
		t.Fatalf("ParsePolicyConfigWithBuiltins: %v", err)
	}
	if mode != ModeObserve || len(parsedDetectors) != len(detectors) {
		t.Fatalf("往返后 mode/detectors = (%q, %d)", mode, len(parsedDetectors))
	}
	if len(parsedRules) != 0 {
		t.Fatalf("往返后规则数量 = %d，期望 0", len(parsedRules))
	}
	if len(parsedOverrides) != 3 {
		t.Fatalf("往返后覆盖数量 = %d，期望 3: %+v", len(parsedOverrides), parsedOverrides)
	}
	if parsedOverrides[0].ID != "rt.command.download_exec" || parsedOverrides[0].Mode != ModeBlock {
		t.Fatalf("首个覆盖 = %+v，期望 download_exec block", parsedOverrides[0])
	}
	if parsedOverrides[1].ID != "rt.command.privilege" ||
		parsedOverrides[1].Enabled == nil || *parsedOverrides[1].Enabled {
		t.Fatalf("第二个覆盖 = %+v，期望 privilege disabled", parsedOverrides[1])
	}
	if parsedOverrides[2].ID != RuleMCPToolPolicy ||
		parsedOverrides[2].Enabled == nil || *parsedOverrides[2].Enabled {
		t.Fatalf("第三个覆盖 = %+v，期望 MCP 禁用", parsedOverrides[2])
	}
}

func TestRenderPolicyOmitsDefaultBuiltinOverrides(t *testing.T) {
	detectors := testDetectors(t)
	overrides := []BuiltinRuleOverride{
		{ID: "rt.command.download_exec", Enabled: boolPtr(true), Mode: ModeObserve},
		// 默认 ttlSeconds 等价于无 params，应与默认覆盖一起被丢弃。
		{ID: RuleSessionTaint, Enabled: boolPtr(true), Mode: ModeObserve, Params: map[string]any{ParamTTLSeconds: float64(DefaultTaintTTLSeconds)}},
		{ID: "rt.command.privilege"},
	}
	text, err := RenderPolicyYAMLWithBuiltins("sensitive-protection", ModeObserve, nil, detectors, nil, overrides, false)
	if err != nil {
		t.Fatalf("RenderPolicyYAMLWithBuiltins: %v", err)
	}
	if strings.Contains(text, "builtinRules") {
		t.Fatalf("全为默认值的覆盖不应写入 YAML:\n%s", text)
	}
	_, _, _, _, parsedOverrides, err := ParsePolicyConfigWithBuiltins(text)
	if err != nil {
		t.Fatalf("ParsePolicyConfigWithBuiltins: %v", err)
	}
	if len(parsedOverrides) != 0 {
		t.Fatalf("解析默认策略的覆盖 = %+v，期望空", parsedOverrides)
	}
}

func TestParseLegacyPolicyWithoutBuiltinRules(t *testing.T) {
	legacy := `apiVersion: axivow/v1
kind: RuntimePolicy
metadata:
  name: legacy
spec:
  mode: observe
  detectors:
    - category: pii.email
      pattern: '[a-z]+@[a-z]+\.[a-z]+'
      validator: none
      enabled: true
  rules: []
`
	_, _, _, _, overrides, err := ParsePolicyConfigWithBuiltins(legacy)
	if err != nil {
		t.Fatalf("旧策略应可解析: %v", err)
	}
	if overrides != nil {
		t.Fatalf("旧策略覆盖 = %+v，期望 nil", overrides)
	}
	states, err := BuiltinRuleStates(overrides)
	if err != nil {
		t.Fatalf("BuiltinRuleStates: %v", err)
	}
	for _, state := range states {
		if state.Source != BuiltinRuleSourceDefault {
			t.Fatalf("旧策略规则 %s source = %q，期望 default", state.ID, state.Source)
		}
		if state.Implemented != state.Enabled {
			t.Fatalf("旧策略规则 %s enabled = %v，期望等于 implemented %v", state.ID, state.Enabled, state.Implemented)
		}
		if state.Mode != ModeObserve {
			t.Fatalf("旧策略规则 %s mode = %q，期望默认 observe", state.ID, state.Mode)
		}
	}
}

func TestValidateBuiltinRuleOverridesRejectsInvalid(t *testing.T) {
	cases := []struct {
		name      string
		overrides []BuiltinRuleOverride
	}{
		{"未知 ID", []BuiltinRuleOverride{{ID: "rt.unknown.rule"}}},
		{"空 ID", []BuiltinRuleOverride{{ID: ""}}},
		{"重复 ID", []BuiltinRuleOverride{{ID: "rt.command.privilege"}, {ID: "rt.command.privilege"}}},
		{"非法 mode", []BuiltinRuleOverride{{ID: "rt.command.privilege", Mode: "audit"}}},
		{"MCP block 缺少 allowlist", []BuiltinRuleOverride{{ID: RuleMCPToolPolicy, Mode: ModeBlock}}},
		{"模型切换 block 缺少 allowlist", []BuiltinRuleOverride{{ID: RuleModelSwitchAllowlist, Mode: ModeBlock}}},
		{"模型切换 block 空 allowlist", []BuiltinRuleOverride{{
			ID: RuleModelSwitchAllowlist, Mode: ModeBlock,
			Params: map[string]any{ParamAllowedModels: []any{}},
		}}},
		{"模型切换 block 缺少同步控制点", []BuiltinRuleOverride{{
			ID: RuleModelSwitchAllowlist, Mode: ModeBlock,
			Params: map[string]any{ParamAllowedModels: []any{"claude-*"}},
		}}},
		{"无参数 schema 的规则不接受 params", []BuiltinRuleOverride{{
			ID: "rt.command.privilege", Params: map[string]any{"anything": "x"},
		}}},
		{"未知参数键", []BuiltinRuleOverride{{
			ID: RuleSessionTaint, Params: map[string]any{"ttlSeconds": 300, "extra": 1},
		}}},
		{"参数类型错误", []BuiltinRuleOverride{{
			ID: RuleMCPToolPolicy, Params: map[string]any{ParamAllowedServers: "github"},
		}}},
		{"参数范围错误", []BuiltinRuleOverride{{
			ID: RuleSessionTaint, Params: map[string]any{ParamTTLSeconds: MinTaintTTLSeconds - 1},
		}}},
		{"委托规则 block 缺少同步控制点", []BuiltinRuleOverride{{
			ID: RuleSessionDelegation, Mode: ModeBlock,
		}}},
		{"用量预算 block 未完成实机验证", []BuiltinRuleOverride{{
			ID: RuleModelUsageBudget, Mode: ModeBlock,
		}}},
		{"用量预算 block 带参数仍被拒绝", []BuiltinRuleOverride{{
			ID: RuleModelUsageBudget, Mode: ModeBlock,
			Params: map[string]any{ParamMaxTokens: 2000, ParamMaxCostUSD: 12.5},
		}}},
		{"委托深度越界", []BuiltinRuleOverride{{
			ID: RuleSessionDelegation, Params: map[string]any{ParamMaxDepth: MaxDelegationMaxDepth + 1},
		}}},
		{"委托深度类型错误", []BuiltinRuleOverride{{
			ID: RuleSessionDelegation, Params: map[string]any{ParamMaxDepth: "3"},
		}}},
		{"用量 maxTokens 越界", []BuiltinRuleOverride{{
			ID: RuleModelUsageBudget, Params: map[string]any{ParamMaxTokens: MinUsageMaxTokens - 1},
		}}},
		{"用量 maxCostUsd 越界", []BuiltinRuleOverride{{
			ID: RuleModelUsageBudget, Params: map[string]any{ParamMaxCostUSD: MaxUsageMaxCostUSD + 1},
		}}},
		{"用量参数未知键", []BuiltinRuleOverride{{
			ID: RuleModelUsageBudget, Params: map[string]any{ParamMaxTokens: 2000, "extra": true},
		}}},
		{"目标漂移不接受参数", []BuiltinRuleOverride{{
			ID: RuleSessionGoalDrift, Params: map[string]any{ParamMaxDepth: 3},
		}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := ValidateBuiltinRuleOverrides(tc.overrides); err == nil {
				t.Fatal("应被拒绝")
			}
			if _, err := NormalizeBuiltinRuleOverrides(tc.overrides); err == nil {
				t.Fatal("规范化也应拒绝")
			}
		})
	}

	// 已实现规则可以禁用；MCP 配置非空 allowlist 后可以 block；goal_drift 在
	// Claude Code（端到端）与 Codex（hook 级）可 block；usage_budget 在矩阵中
	// 尚无任何产品完成阻断验证，block 被拒绝；delegation 只能 observe 但可以
	// 配置 maxDepth。
	ok := []BuiltinRuleOverride{
		{ID: RuleResourceAbuse, Enabled: boolPtr(false), Mode: ModeObserve},
		{ID: RuleMCPToolPolicy, Mode: ModeBlock, Params: map[string]any{
			ParamAllowedServers: []any{"github"},
		}},
		{ID: RuleSessionGoalDrift, Mode: ModeBlock},
		{ID: RuleSessionDelegation, Mode: ModeObserve, Params: map[string]any{ParamMaxDepth: 5}},
	}
	if err := ValidateBuiltinRuleOverrides(ok); err != nil {
		t.Fatalf("合法覆盖应被接受: %v", err)
	}
}

// TestValidateBuiltinRuleOverridePlannedRule 覆盖目录中已无计划项后仍保留的
// 未实现规则校验分支。
func TestValidateBuiltinRuleOverridePlannedRule(t *testing.T) {
	planned := BuiltinRule{ID: "rt.future.rule", Implemented: false}
	if _, err := validateBuiltinRuleOverride(planned, BuiltinRuleOverride{
		ID: planned.ID, Enabled: boolPtr(false), Mode: ModeObserve,
	}); err != nil {
		t.Fatalf("未实现规则允许禁用覆盖: %v", err)
	}
	for name, override := range map[string]BuiltinRuleOverride{
		"启用":     {ID: planned.ID, Enabled: boolPtr(true)},
		"block":  {ID: planned.ID, Mode: ModeBlock},
		"params": {ID: planned.ID, Params: map[string]any{"x": 1}},
	} {
		if _, err := validateBuiltinRuleOverride(planned, override); err == nil {
			t.Fatalf("未实现规则的 %s 覆盖应被拒绝", name)
		}
	}
}

// TestDelegationRuleCannotBlock 明确验证 ModsAgentSpawn 不是同步控制点：
// block 必须被拒绝，而 observe 与 maxDepth 参数可以保存。
func TestDelegationRuleCannotBlock(t *testing.T) {
	err := ValidateBuiltinRuleOverrides([]BuiltinRuleOverride{{
		ID: RuleSessionDelegation, Mode: ModeBlock,
	}})
	if err == nil {
		t.Fatal("delegation 的 block 应被拒绝")
	}
	if !strings.Contains(err.Error(), "ModsAgentSpawn") || !strings.Contains(err.Error(), "同步控制点") {
		t.Fatalf("拒绝原因 = %q，期望指出 ModsAgentSpawn 不是同步控制点", err)
	}
	if err := ValidateBuiltinRuleOverrides([]BuiltinRuleOverride{{
		ID: RuleSessionDelegation, Mode: ModeObserve,
		Params: map[string]any{ParamMaxDepth: MaxDelegationMaxDepth},
	}}); err != nil {
		t.Fatalf("delegation observe 与最大深度应被接受: %v", err)
	}
}

func TestParseRejectsInvalidBuiltinRuleOverrides(t *testing.T) {
	cases := []struct {
		name string
		text string
	}{
		{
			name: "未知 ID",
			text: `apiVersion: axivow/v1
kind: RuntimePolicy
metadata:
  name: bad
spec:
  mode: observe
  builtinRules:
    - id: rt.unknown.rule
      enabled: false
`,
		},
		{
			name: "MCP block 缺少 allowlist",
			text: `apiVersion: axivow/v1
kind: RuntimePolicy
metadata:
  name: bad
spec:
  mode: observe
  builtinRules:
    - id: rt.mcp.tool_policy
      mode: block
`,
		},
		{
			name: "参数越界",
			text: `apiVersion: axivow/v1
kind: RuntimePolicy
metadata:
  name: bad
spec:
  mode: observe
  builtinRules:
    - id: rt.session.taint
      params:
        ttlSeconds: 59
`,
		},
		{
			name: "未知参数键",
			text: `apiVersion: axivow/v1
kind: RuntimePolicy
metadata:
  name: bad
spec:
  mode: observe
  builtinRules:
    - id: rt.resource.abuse
      params:
        maxEventsPerMinute: 100
        extra: true
`,
		},
		{
			name: "非法 mode",
			text: `apiVersion: axivow/v1
kind: RuntimePolicy
metadata:
  name: bad
spec:
  mode: observe
  builtinRules:
    - id: rt.command.privilege
      mode: audit
`,
		},
		{
			name: "委托规则 block",
			text: `apiVersion: axivow/v1
kind: RuntimePolicy
metadata:
  name: bad
spec:
  mode: observe
  builtinRules:
    - id: rt.session.delegation
      mode: block
`,
		},
		{
			name: "用量预算越界",
			text: `apiVersion: axivow/v1
kind: RuntimePolicy
metadata:
  name: bad
spec:
  mode: observe
  builtinRules:
    - id: rt.model.usage_budget
      params:
        maxCostUsd: 0.001
`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, _, _, _, err := ParsePolicyConfig(tc.text); err == nil {
				t.Fatal("旧 ParsePolicyConfig 也应校验并拒绝")
			}
		})
	}
}

func TestBuiltinRuleStatesDefaultsAndOverrides(t *testing.T) {
	states, err := BuiltinRuleStates(nil)
	if err != nil {
		t.Fatalf("BuiltinRuleStates: %v", err)
	}
	if len(states) != 20 {
		t.Fatalf("默认状态数量 = %d，期望 20", len(states))
	}
	enabledImplemented := 0
	for _, state := range states {
		if !state.Implemented || !state.Enabled || state.Source != BuiltinRuleSourceDefault || state.Mode != ModeObserve {
			t.Fatalf("规则默认状态 = %+v，期望已实现、启用、observe 且来自默认", state)
		}
		enabledImplemented++
	}
	if enabledImplemented != 20 {
		t.Fatalf("默认启用规则数量 = %d，期望 20", enabledImplemented)
	}
	byID := builtinStateIndex(states)
	if got := byID[RuleSessionTaint].Params[ParamTTLSeconds]; got != DefaultTaintTTLSeconds {
		t.Fatalf("taint 默认 ttlSeconds = %v，期望 %d", got, DefaultTaintTTLSeconds)
	}
	if got := byID[RuleSessionDelegation].Params[ParamMaxDepth]; got != DefaultDelegationMaxDepth {
		t.Fatalf("delegation 默认 maxDepth = %v，期望 %d", got, DefaultDelegationMaxDepth)
	}
	if got := byID[RuleModelUsageBudget].Params[ParamMaxTokens]; got != DefaultUsageMaxTokens {
		t.Fatalf("usage_budget 默认 maxTokens = %v，期望 %d", got, DefaultUsageMaxTokens)
	}
	if got := byID[RuleModelUsageBudget].Params[ParamMaxCostUSD]; got != DefaultUsageMaxCostUSD {
		t.Fatalf("usage_budget 默认 maxCostUsd = %v，期望 %v", got, DefaultUsageMaxCostUSD)
	}
	if byID[RuleSessionGoalDrift].Params != nil {
		t.Fatalf("goal_drift 没有参数 schema，不应返回 params: %+v", byID[RuleSessionGoalDrift].Params)
	}
	if got := byID[RuleResourceAbuse].Params[ParamMaxEventsPerMinute]; got != DefaultMaxEventsPerMinute {
		t.Fatalf("resource 默认 maxEventsPerMinute = %v，期望 %d", got, DefaultMaxEventsPerMinute)
	}
	if got := byID[RuleInjectionClassifier].Params[ParamThreshold]; got != DefaultClassifierThreshold {
		t.Fatalf("classifier 默认 threshold = %v，期望 %v", got, DefaultClassifierThreshold)
	}
	if got := byID[RuleMCPToolPolicy].Params[ParamAllowedServers]; !slices.Equal(got.([]string), []string{}) {
		t.Fatalf("MCP 默认 allowedServers = %v，期望空数组", got)
	}
	if byID["rt.command.privilege"].Params != nil {
		t.Fatalf("无参数 schema 的规则不应返回 params: %+v", byID["rt.command.privilege"].Params)
	}

	states, err = BuiltinRuleStates([]BuiltinRuleOverride{
		{ID: "rt.command.privilege", Enabled: boolPtr(false)},
		{ID: "rt.command.download_exec", Mode: ModeBlock},
		{ID: RuleSessionTaint, Params: map[string]any{ParamTTLSeconds: 600}},
	})
	if err != nil {
		t.Fatalf("BuiltinRuleStates: %v", err)
	}
	byID = builtinStateIndex(states)
	if got := byID["rt.command.privilege"]; got.Enabled || got.Mode != ModeObserve || got.Source != BuiltinRuleSourcePolicy {
		t.Fatalf("privilege 覆盖状态 = %+v，期望禁用、默认 observe 且来自策略", got)
	}
	if got := byID["rt.command.download_exec"]; !got.Enabled || got.Mode != ModeBlock || got.Source != BuiltinRuleSourcePolicy {
		t.Fatalf("download_exec 覆盖状态 = %+v，期望 block 且来自策略", got)
	}
	if got := byID["rt.path.sensitive_read"]; !got.Enabled || got.Source != BuiltinRuleSourceDefault || got.Mode != ModeObserve {
		t.Fatalf("未覆盖规则状态 = %+v，期望默认", got)
	}
	if got := byID[RuleSessionTaint]; got.Source != BuiltinRuleSourcePolicy || got.Params[ParamTTLSeconds] != 600 {
		t.Fatalf("taint 覆盖状态 = %+v，期望 ttlSeconds=600 且来自策略", got)
	}
}

func builtinStateIndex(states []BuiltinRuleState) map[string]BuiltinRuleState {
	index := make(map[string]BuiltinRuleState, len(states))
	for _, state := range states {
		index[state.ID] = state
	}
	return index
}
