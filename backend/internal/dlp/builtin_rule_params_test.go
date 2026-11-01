package dlp

import (
	"reflect"
	"strings"
	"testing"
)

func TestCanonicalBuiltinRuleParams(t *testing.T) {
	cases := []struct {
		name    string
		ruleID  string
		params  map[string]any
		want    map[string]any
		wantErr bool
	}{
		{
			name:   "MCP 字符串数组去空白与去重",
			ruleID: RuleMCPToolPolicy,
			params: map[string]any{
				ParamAllowedServers: []any{" github ", "github", "internal-*"},
				ParamAllowedTools:   []string{"github_search"},
			},
			want: map[string]any{
				ParamAllowedServers: []string{"github", "internal-*"},
				ParamAllowedTools:   []string{"github_search"},
			},
		},
		{name: "MCP 空数组折叠为空", ruleID: RuleMCPToolPolicy, params: map[string]any{
			ParamAllowedServers: []any{},
		}, want: nil},
		{name: "MCP 未知键", ruleID: RuleMCPToolPolicy, params: map[string]any{
			ParamAllowedServers: []any{"github"}, "other": true,
		}, wantErr: true},
		{name: "MCP 非数组", ruleID: RuleMCPToolPolicy, params: map[string]any{
			ParamAllowedServers: "github",
		}, wantErr: true},
		{name: "MCP 数组元素非字符串", ruleID: RuleMCPToolPolicy, params: map[string]any{
			ParamAllowedTools: []any{1},
		}, wantErr: true},
		{name: "MCP 空字符串元素", ruleID: RuleMCPToolPolicy, params: map[string]any{
			ParamAllowedTools: []any{"  "},
		}, wantErr: true},
		{
			name:   "模型 allowlist",
			ruleID: RuleModelSwitchAllowlist,
			params: map[string]any{ParamAllowedModels: []any{"claude-*", "gpt-4o"}},
			want:   map[string]any{ParamAllowedModels: []string{"claude-*", "gpt-4o"}},
		},
		{name: "taint 下限", ruleID: RuleSessionTaint, params: map[string]any{ParamTTLSeconds: float64(60)},
			want: map[string]any{ParamTTLSeconds: 60}},
		{name: "taint 上限", ruleID: RuleSessionTaint, params: map[string]any{ParamTTLSeconds: 86400},
			want: map[string]any{ParamTTLSeconds: 86400}},
		{name: "taint 过小", ruleID: RuleSessionTaint, params: map[string]any{ParamTTLSeconds: 59}, wantErr: true},
		{name: "taint 过大", ruleID: RuleSessionTaint, params: map[string]any{ParamTTLSeconds: 86401}, wantErr: true},
		{name: "taint 非整数", ruleID: RuleSessionTaint, params: map[string]any{ParamTTLSeconds: 60.5}, wantErr: true},
		{name: "taint 字符串", ruleID: RuleSessionTaint, params: map[string]any{ParamTTLSeconds: "300"}, wantErr: true},
		{name: "resource 下限", ruleID: RuleResourceAbuse, params: map[string]any{ParamMaxEventsPerMinute: 1},
			want: map[string]any{ParamMaxEventsPerMinute: 1}},
		{name: "resource 上限", ruleID: RuleResourceAbuse, params: map[string]any{ParamMaxEventsPerMinute: float64(10000)},
			want: map[string]any{ParamMaxEventsPerMinute: 10000}},
		{name: "resource 为 0", ruleID: RuleResourceAbuse, params: map[string]any{ParamMaxEventsPerMinute: 0}, wantErr: true},
		{name: "resource 过大", ruleID: RuleResourceAbuse, params: map[string]any{ParamMaxEventsPerMinute: 10001}, wantErr: true},
		{name: "classifier 0", ruleID: RuleInjectionClassifier, params: map[string]any{ParamThreshold: 0},
			want: map[string]any{ParamThreshold: float64(0)}},
		{name: "classifier 1", ruleID: RuleInjectionClassifier, params: map[string]any{ParamThreshold: float64(1)},
			want: map[string]any{ParamThreshold: float64(1)}},
		{name: "classifier 0.75", ruleID: RuleInjectionClassifier, params: map[string]any{ParamThreshold: 0.75},
			want: map[string]any{ParamThreshold: 0.75}},
		{name: "classifier 负数", ruleID: RuleInjectionClassifier, params: map[string]any{ParamThreshold: -0.1}, wantErr: true},
		{name: "classifier 超过 1", ruleID: RuleInjectionClassifier, params: map[string]any{ParamThreshold: 1.1}, wantErr: true},
		{name: "classifier 非数值", ruleID: RuleInjectionClassifier, params: map[string]any{ParamThreshold: "0.5"}, wantErr: true},
		{name: "无 schema 规则拒绝 params", ruleID: "rt.command.privilege", params: map[string]any{"x": 1}, wantErr: true},
		{name: "空 params", ruleID: RuleSessionTaint, params: map[string]any{}, want: nil},
		{name: "goal_drift 不接受参数", ruleID: RuleSessionGoalDrift, params: map[string]any{ParamMaxDepth: 3}, wantErr: true},
		{name: "delegation 下限", ruleID: RuleSessionDelegation, params: map[string]any{ParamMaxDepth: 1},
			want: map[string]any{ParamMaxDepth: 1}},
		{name: "delegation 上限", ruleID: RuleSessionDelegation, params: map[string]any{ParamMaxDepth: float64(10)},
			want: map[string]any{ParamMaxDepth: 10}},
		{name: "delegation 为 0", ruleID: RuleSessionDelegation, params: map[string]any{ParamMaxDepth: 0}, wantErr: true},
		{name: "delegation 过大", ruleID: RuleSessionDelegation, params: map[string]any{ParamMaxDepth: 11}, wantErr: true},
		{name: "delegation 非整数", ruleID: RuleSessionDelegation, params: map[string]any{ParamMaxDepth: 2.5}, wantErr: true},
		{name: "usage 两个参数", ruleID: RuleModelUsageBudget, params: map[string]any{
			ParamMaxTokens: float64(2000000), ParamMaxCostUSD: 12.5,
		}, want: map[string]any{ParamMaxTokens: 2000000, ParamMaxCostUSD: 12.5}},
		{name: "usage 仅 maxTokens", ruleID: RuleModelUsageBudget, params: map[string]any{ParamMaxTokens: MinUsageMaxTokens},
			want: map[string]any{ParamMaxTokens: MinUsageMaxTokens}},
		{name: "usage 仅 maxCostUsd", ruleID: RuleModelUsageBudget, params: map[string]any{ParamMaxCostUSD: MinUsageMaxCostUSD},
			want: map[string]any{ParamMaxCostUSD: MinUsageMaxCostUSD}},
		{name: "usage maxTokens 过小", ruleID: RuleModelUsageBudget, params: map[string]any{ParamMaxTokens: MinUsageMaxTokens - 1}, wantErr: true},
		{name: "usage maxTokens 过大", ruleID: RuleModelUsageBudget, params: map[string]any{ParamMaxTokens: MaxUsageMaxTokens + 1}, wantErr: true},
		{name: "usage maxTokens 非整数", ruleID: RuleModelUsageBudget, params: map[string]any{ParamMaxTokens: 1000.5}, wantErr: true},
		{name: "usage maxCostUsd 过小", ruleID: RuleModelUsageBudget, params: map[string]any{ParamMaxCostUSD: 0.001}, wantErr: true},
		{name: "usage maxCostUsd 过大", ruleID: RuleModelUsageBudget, params: map[string]any{ParamMaxCostUSD: 1000.01}, wantErr: true},
		{name: "usage maxCostUsd 字符串", ruleID: RuleModelUsageBudget, params: map[string]any{ParamMaxCostUSD: "5"}, wantErr: true},
		{name: "usage 未知键", ruleID: RuleModelUsageBudget, params: map[string]any{ParamMaxTokens: 2000, "maxRequests": 10}, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := canonicalBuiltinRuleParams(tc.ruleID, tc.params)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("应被拒绝，got %+v", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("不应被拒绝: %v", err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("规范化结果 = %#v，期望 %#v", got, tc.want)
			}
		})
	}
}

func TestBuiltinRuleParamsEffectiveDefaults(t *testing.T) {
	cases := []struct {
		ruleID string
		want   map[string]any
	}{
		{RuleMCPToolPolicy, map[string]any{ParamAllowedServers: []string{}, ParamAllowedTools: []string{}}},
		{RuleModelSwitchAllowlist, map[string]any{ParamAllowedModels: []string{}}},
		{RuleSessionTaint, map[string]any{ParamTTLSeconds: DefaultTaintTTLSeconds}},
		{RuleResourceAbuse, map[string]any{ParamMaxEventsPerMinute: DefaultMaxEventsPerMinute}},
		{RuleInjectionClassifier, map[string]any{ParamThreshold: DefaultClassifierThreshold}},
		{RuleSessionGoalDrift, nil},
		{RuleSessionDelegation, map[string]any{ParamMaxDepth: DefaultDelegationMaxDepth}},
		{RuleModelUsageBudget, map[string]any{
			ParamMaxTokens: DefaultUsageMaxTokens, ParamMaxCostUSD: DefaultUsageMaxCostUSD,
		}},
		{"rt.command.privilege", nil},
	}
	for _, tc := range cases {
		if got := effectiveBuiltinRuleParams(tc.ruleID, nil); !reflect.DeepEqual(got, tc.want) {
			t.Fatalf("%s 默认 params = %#v，期望 %#v", tc.ruleID, got, tc.want)
		}
	}
	// 存储值覆盖默认值，未覆盖的键保留默认值。
	storedParams := map[string]any{ParamAllowedServers: []string{"github"}}
	got := effectiveBuiltinRuleParams(RuleMCPToolPolicy, storedParams)
	want := map[string]any{ParamAllowedServers: []string{"github"}, ParamAllowedTools: []string{}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("合并后的 MCP params = %#v，期望 %#v", got, want)
	}
	// 返回副本：修改结果不影响存储 map。
	got[ParamAllowedServers].([]string)[0] = "mutated"
	if storedParams[ParamAllowedServers].([]string)[0] != "github" {
		t.Fatal("不应修改原值")
	}
}

func TestNormalizeBuiltinRuleOverridesFoldsDefaultParams(t *testing.T) {
	cases := []struct {
		name       string
		override   BuiltinRuleOverride
		wantKept   bool
		wantParams map[string]any
	}{
		{
			name:     "taint 默认参数丢弃",
			override: BuiltinRuleOverride{ID: RuleSessionTaint, Params: map[string]any{ParamTTLSeconds: float64(DefaultTaintTTLSeconds)}},
			wantKept: false,
		},
		{
			name:       "禁用覆盖保留但不写默认参数",
			override:   BuiltinRuleOverride{ID: RuleSessionTaint, Enabled: boolPtr(false), Params: map[string]any{ParamTTLSeconds: 1800}},
			wantKept:   true,
			wantParams: nil,
		},
		{
			name:       "非默认参数保留",
			override:   BuiltinRuleOverride{ID: RuleSessionTaint, Params: map[string]any{ParamTTLSeconds: 300}},
			wantKept:   true,
			wantParams: map[string]any{ParamTTLSeconds: 300},
		},
		{
			name:     "MCP 空 allowlist 丢弃",
			override: BuiltinRuleOverride{ID: RuleMCPToolPolicy, Params: map[string]any{ParamAllowedServers: []any{}}},
			wantKept: false,
		},
		{
			name:       "MCP allowlist 保留",
			override:   BuiltinRuleOverride{ID: RuleMCPToolPolicy, Params: map[string]any{ParamAllowedServers: []any{"github"}}},
			wantKept:   true,
			wantParams: map[string]any{ParamAllowedServers: []string{"github"}},
		},
		{
			name:     "classifier 默认阈值丢弃",
			override: BuiltinRuleOverride{ID: RuleInjectionClassifier, Params: map[string]any{ParamThreshold: 0.6}},
			wantKept: false,
		},
		{
			name:     "resource 默认值丢弃",
			override: BuiltinRuleOverride{ID: RuleResourceAbuse, Params: map[string]any{ParamMaxEventsPerMinute: DefaultMaxEventsPerMinute}},
			wantKept: false,
		},
		{
			name:     "delegation 默认深度丢弃",
			override: BuiltinRuleOverride{ID: RuleSessionDelegation, Params: map[string]any{ParamMaxDepth: DefaultDelegationMaxDepth}},
			wantKept: false,
		},
		{
			name:       "delegation 非默认深度保留",
			override:   BuiltinRuleOverride{ID: RuleSessionDelegation, Params: map[string]any{ParamMaxDepth: 5}},
			wantKept:   true,
			wantParams: map[string]any{ParamMaxDepth: 5},
		},
		{
			name: "usage 默认参数丢弃",
			override: BuiltinRuleOverride{ID: RuleModelUsageBudget, Params: map[string]any{
				ParamMaxTokens: DefaultUsageMaxTokens, ParamMaxCostUSD: DefaultUsageMaxCostUSD,
			}},
			wantKept: false,
		},
		{
			name:       "usage 部分非默认参数保留",
			override:   BuiltinRuleOverride{ID: RuleModelUsageBudget, Params: map[string]any{ParamMaxTokens: 2000}},
			wantKept:   true,
			wantParams: map[string]any{ParamMaxTokens: 2000},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			normalized, err := NormalizeBuiltinRuleOverrides([]BuiltinRuleOverride{tc.override})
			if err != nil {
				t.Fatalf("NormalizeBuiltinRuleOverrides: %v", err)
			}
			if !tc.wantKept {
				if len(normalized) != 0 {
					t.Fatalf("应被折叠，got %+v", normalized)
				}
				return
			}
			if len(normalized) != 1 {
				t.Fatalf("覆盖数量 = %d，期望 1: %+v", len(normalized), normalized)
			}
			if !reflect.DeepEqual(normalized[0].Params, tc.wantParams) {
				t.Fatalf("params = %#v，期望 %#v", normalized[0].Params, tc.wantParams)
			}
		})
	}
}

func TestBuiltinRuleParamsYAMLRoundTrip(t *testing.T) {
	detectors := testDetectors(t)
	overrides := []BuiltinRuleOverride{
		{
			ID:   RuleMCPToolPolicy,
			Mode: ModeBlock,
			Params: map[string]any{
				ParamAllowedServers: []any{"github", " internal-* "},
				ParamAllowedTools:   []any{"github_search"},
			},
		},
		{
			ID:      RuleModelSwitchAllowlist,
			Enabled: boolPtr(true),
			Params:  map[string]any{ParamAllowedModels: []any{"claude-*", "gpt-4o"}},
		},
		{ID: RuleSessionTaint, Params: map[string]any{ParamTTLSeconds: float64(300)}},
		{ID: RuleResourceAbuse, Params: map[string]any{ParamMaxEventsPerMinute: 500}},
		{ID: RuleInjectionClassifier, Params: map[string]any{ParamThreshold: 0.75}},
		{ID: RuleSessionDelegation, Params: map[string]any{ParamMaxDepth: 4}},
		{ID: RuleModelUsageBudget, Params: map[string]any{ParamMaxTokens: float64(2000000), ParamMaxCostUSD: 12.5}},
	}
	text, err := RenderPolicyYAMLWithBuiltins("sensitive-protection", ModeObserve, nil, detectors, nil, overrides, false)
	if err != nil {
		t.Fatalf("RenderPolicyYAMLWithBuiltins: %v", err)
	}
	for _, want := range []string{
		"params:",
		ParamAllowedServers,
		"internal-*",
		"ttlSeconds: 300",
		"maxEventsPerMinute: 500",
		"threshold: 0.75",
		"maxDepth: 4",
		"maxTokens: 2000000",
		"maxCostUsd: 12.5",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("渲染 YAML 缺少 %q:\n%s", want, text)
		}
	}

	_, _, _, _, parsed, err := ParsePolicyConfigWithBuiltins(text)
	if err != nil {
		t.Fatalf("ParsePolicyConfigWithBuiltins: %v", err)
	}
	if len(parsed) != len(overrides) {
		t.Fatalf("往返后覆盖数量 = %d，期望 %d: %+v", len(parsed), len(overrides), parsed)
	}
	byID := make(map[string]BuiltinRuleOverride, len(parsed))
	for _, override := range parsed {
		byID[override.ID] = override
	}
	if got := byID[RuleMCPToolPolicy].Params; !reflect.DeepEqual(got, map[string]any{
		ParamAllowedServers: []string{"github", "internal-*"},
		ParamAllowedTools:   []string{"github_search"},
	}) {
		t.Fatalf("MCP params 往返 = %#v", got)
	}
	if got := byID[RuleModelSwitchAllowlist].Params; !reflect.DeepEqual(got, map[string]any{
		ParamAllowedModels: []string{"claude-*", "gpt-4o"},
	}) {
		t.Fatalf("模型 params 往返 = %#v", got)
	}
	if got := byID[RuleSessionTaint].Params; !reflect.DeepEqual(got, map[string]any{ParamTTLSeconds: 300}) {
		t.Fatalf("taint params 往返 = %#v", got)
	}
	if got := byID[RuleResourceAbuse].Params; !reflect.DeepEqual(got, map[string]any{ParamMaxEventsPerMinute: 500}) {
		t.Fatalf("resource params 往返 = %#v", got)
	}
	if got := byID[RuleInjectionClassifier].Params; !reflect.DeepEqual(got, map[string]any{ParamThreshold: 0.75}) {
		t.Fatalf("classifier params 往返 = %#v", got)
	}
	if got := byID[RuleSessionDelegation].Params; !reflect.DeepEqual(got, map[string]any{ParamMaxDepth: 4}) {
		t.Fatalf("delegation params 往返 = %#v", got)
	}
	if got := byID[RuleModelUsageBudget].Params; !reflect.DeepEqual(got, map[string]any{
		ParamMaxTokens: 2000000, ParamMaxCostUSD: 12.5,
	}) {
		t.Fatalf("usage_budget params 往返 = %#v", got)
	}
}

func TestParseLegacyPolicyUsesDefaultParams(t *testing.T) {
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
	byID := builtinStateIndex(states)
	if got := byID[RuleSessionTaint].Params[ParamTTLSeconds]; got != DefaultTaintTTLSeconds {
		t.Fatalf("旧策略 taint ttlSeconds = %v，期望 %d", got, DefaultTaintTTLSeconds)
	}
	if got := byID[RuleResourceAbuse].Params[ParamMaxEventsPerMinute]; got != DefaultMaxEventsPerMinute {
		t.Fatalf("旧策略 resource maxEventsPerMinute = %v，期望 %d", got, DefaultMaxEventsPerMinute)
	}
	if got := byID[RuleInjectionClassifier].Params[ParamThreshold]; got != DefaultClassifierThreshold {
		t.Fatalf("旧策略 classifier threshold = %v，期望 %v", got, DefaultClassifierThreshold)
	}
}
