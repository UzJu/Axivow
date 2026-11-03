package dlp

import (
	"fmt"
	"math"
	"reflect"
	"sort"
	"strings"
)

// 参数化内置规则 ID。与 Agent rulepack 目录逐项一致（M3b/M5c 契约）。
const (
	RuleMCPToolPolicy        = "rt.mcp.tool_policy"
	RuleModelSwitchAllowlist = "rt.model.switch_allowlist"
	RuleSessionTaint         = "rt.session.taint"
	RuleResourceAbuse        = "rt.resource.abuse"
	RuleInjectionClassifier  = "rt.injection.classifier"
	RuleSessionGoalDrift     = "rt.session.goal_drift"
	RuleSessionDelegation    = "rt.session.delegation"
	RuleModelUsageBudget     = "rt.model.usage_budget"
)

// 内置规则参数键。
const (
	ParamAllowedServers     = "allowedServers"
	ParamAllowedTools       = "allowedTools"
	ParamAllowedModels      = "allowedModels"
	ParamTTLSeconds         = "ttlSeconds"
	ParamMaxEventsPerMinute = "maxEventsPerMinute"
	ParamThreshold          = "threshold"
	ParamMaxDepth           = "maxDepth"
	ParamMaxTokens          = "maxTokens"
	ParamMaxCostUSD         = "maxCostUsd"
)

// 参数默认值与范围。这些值必须与 Agent rulepack 的默认值保持一致，否则同一
// 策略在两端会得到不同判定。
const (
	DefaultTaintTTLSeconds     = 1800
	MinTaintTTLSeconds         = 60
	MaxTaintTTLSeconds         = 86400
	DefaultMaxEventsPerMinute  = 120
	MinMaxEventsPerMinute      = 1
	MaxMaxEventsPerMinute      = 10000
	DefaultClassifierThreshold = 0.6
	MinClassifierThreshold     = 0.0
	MaxClassifierThreshold     = 1.0

	// M5c 契约：委派最大深度与模型用量预算。
	DefaultDelegationMaxDepth = 3
	MinDelegationMaxDepth     = 1
	MaxDelegationMaxDepth     = 10
	DefaultUsageMaxTokens     = 1000000
	MinUsageMaxTokens         = 1000
	MaxUsageMaxTokens         = 100000000
	DefaultUsageMaxCostUSD    = 5.0
	MinUsageMaxCostUSD        = 0.01
	MaxUsageMaxCostUSD        = 1000.0
)

// canonicalBuiltinRuleParams 按规则校验并规范化 params：
//   - 未知键、类型不符、越界、空字符串都返回错误；
//   - 字符串数组去除首尾空白并去重，空数组不保留；
//   - 整数参数必须是整数值，返回 int；threshold 返回 float64；
//   - 规则没有参数 schema 时，任何非空 params 都被拒绝。
//
// 返回 nil 表示该覆盖没有需要存储的参数。
func canonicalBuiltinRuleParams(ruleID string, params map[string]any) (map[string]any, error) {
	if len(params) == 0 {
		return nil, nil
	}
	switch ruleID {
	case RuleMCPToolPolicy:
		return canonicalStringListParams(ruleID, params, ParamAllowedServers, ParamAllowedTools)
	case RuleModelSwitchAllowlist:
		return canonicalStringListParams(ruleID, params, ParamAllowedModels)
	case RuleSessionTaint:
		return canonicalIntParams(ruleID, params, ParamTTLSeconds, MinTaintTTLSeconds, MaxTaintTTLSeconds)
	case RuleResourceAbuse:
		return canonicalIntParams(ruleID, params, ParamMaxEventsPerMinute, MinMaxEventsPerMinute, MaxMaxEventsPerMinute)
	case RuleInjectionClassifier:
		return canonicalFloatParams(ruleID, params, ParamThreshold, MinClassifierThreshold, MaxClassifierThreshold)
	case RuleSessionDelegation:
		return canonicalIntParams(ruleID, params, ParamMaxDepth, MinDelegationMaxDepth, MaxDelegationMaxDepth)
	case RuleModelUsageBudget:
		return canonicalUsageBudgetParams(ruleID, params)
	default:
		return nil, fmt.Errorf("内置规则 %s 不接受 params", ruleID)
	}
}

func canonicalStringListParams(ruleID string, params map[string]any, allowed ...string) (map[string]any, error) {
	allowedSet := make(map[string]bool, len(allowed))
	for _, key := range allowed {
		allowedSet[key] = true
	}
	out := make(map[string]any, len(params))
	for _, key := range sortedParamKeys(params) {
		if !allowedSet[key] {
			return nil, fmt.Errorf("内置规则 %s 的 params 包含未知键 %q", ruleID, key)
		}
		values, err := paramStringList(params[key])
		if err != nil {
			return nil, fmt.Errorf("内置规则 %s 的 params.%s %w", ruleID, key, err)
		}
		if len(values) > 0 {
			out[key] = values
		}
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

func canonicalIntParams(ruleID string, params map[string]any, key string, min, max int) (map[string]any, error) {
	if err := rejectUnknownParamKeys(ruleID, params, key); err != nil {
		return nil, err
	}
	value, ok := params[key]
	if !ok {
		return nil, nil
	}
	n, err := paramIntInRange(ruleID, key, value, min, max)
	if err != nil {
		return nil, err
	}
	return map[string]any{key: n}, nil
}

func canonicalFloatParams(ruleID string, params map[string]any, key string, min, max float64) (map[string]any, error) {
	if err := rejectUnknownParamKeys(ruleID, params, key); err != nil {
		return nil, err
	}
	value, ok := params[key]
	if !ok {
		return nil, nil
	}
	f, err := paramFloatInRange(ruleID, key, value, min, max)
	if err != nil {
		return nil, err
	}
	return map[string]any{key: f}, nil
}

// canonicalUsageBudgetParams 校验 rt.model.usage_budget 的 maxTokens（整数）
// 与 maxCostUsd（数值）两个参数；两者同属一条规则，未知键任一出现都拒绝。
func canonicalUsageBudgetParams(ruleID string, params map[string]any) (map[string]any, error) {
	if err := rejectUnknownParamKeys(ruleID, params, ParamMaxTokens, ParamMaxCostUSD); err != nil {
		return nil, err
	}
	out := make(map[string]any, 2)
	if value, ok := params[ParamMaxTokens]; ok {
		n, err := paramIntInRange(ruleID, ParamMaxTokens, value, MinUsageMaxTokens, MaxUsageMaxTokens)
		if err != nil {
			return nil, err
		}
		out[ParamMaxTokens] = n
	}
	if value, ok := params[ParamMaxCostUSD]; ok {
		f, err := paramFloatInRange(ruleID, ParamMaxCostUSD, value, MinUsageMaxCostUSD, MaxUsageMaxCostUSD)
		if err != nil {
			return nil, err
		}
		out[ParamMaxCostUSD] = f
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

// paramIntInRange 校验单个整数参数的类型与范围。
func paramIntInRange(ruleID, key string, value any, min, max int) (int, error) {
	n, ok := paramIntegral(value)
	if !ok {
		return 0, fmt.Errorf("内置规则 %s 的 params.%s 必须是整数", ruleID, key)
	}
	if n < min || n > max {
		return 0, fmt.Errorf("内置规则 %s 的 params.%s 必须在 %d–%d 之间（当前 %d）", ruleID, key, min, max, n)
	}
	return n, nil
}

// paramFloatInRange 校验单个数值参数的类型与范围。
func paramFloatInRange(ruleID, key string, value any, min, max float64) (float64, error) {
	f, ok := paramFloat(value)
	if !ok {
		return 0, fmt.Errorf("内置规则 %s 的 params.%s 必须是数值", ruleID, key)
	}
	if f < min || f > max {
		return 0, fmt.Errorf("内置规则 %s 的 params.%s 必须在 %g–%g 之间（当前 %g）", ruleID, key, min, max, f)
	}
	return f, nil
}

func rejectUnknownParamKeys(ruleID string, params map[string]any, allowed ...string) error {
	allowedSet := make(map[string]bool, len(allowed))
	for _, key := range allowed {
		allowedSet[key] = true
	}
	for _, key := range sortedParamKeys(params) {
		if !allowedSet[key] {
			return fmt.Errorf("内置规则 %s 的 params 包含未知键 %q", ruleID, key)
		}
	}
	return nil
}

func sortedParamKeys(params map[string]any) []string {
	keys := make([]string, 0, len(params))
	for key := range params {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func paramStringList(value any) ([]string, error) {
	var items []any
	switch v := value.(type) {
	case []string:
		items = make([]any, len(v))
		for i, item := range v {
			items[i] = item
		}
	case []any:
		items = v
	default:
		return nil, fmt.Errorf("必须是字符串数组")
	}
	seen := make(map[string]bool, len(items))
	out := make([]string, 0, len(items))
	for _, item := range items {
		s, ok := item.(string)
		if !ok {
			return nil, fmt.Errorf("必须是字符串数组")
		}
		s = strings.TrimSpace(s)
		if s == "" {
			return nil, fmt.Errorf("不能包含空字符串")
		}
		if seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out, nil
}

// paramIntegral 接受 YAML 解出的 int/int64 与 JSON 解出的 float64/整数，
// 拒绝带小数部分的数值。
func paramIntegral(value any) (int, bool) {
	switch v := value.(type) {
	case int:
		return v, true
	case int8:
		return int(v), true
	case int16:
		return int(v), true
	case int32:
		return int(v), true
	case int64:
		return int(v), true
	case uint:
		if uint64(v) > math.MaxInt32 {
			return 0, false
		}
		return int(v), true
	case uint64:
		if v > math.MaxInt32 {
			return 0, false
		}
		return int(v), true
	case float32:
		return integralFromFloat(float64(v))
	case float64:
		return integralFromFloat(v)
	case string:
		// YAML/JSON 中带引号的数字不接受，避免宽松隐式转换。
		return 0, false
	default:
		return 0, false
	}
}

func integralFromFloat(f float64) (int, bool) {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, false
	}
	if f != math.Trunc(f) {
		return 0, false
	}
	// 参数范围远小于 int32；超出 int32 的输入直接按非法值拒绝，避免在 32 位
	// 平台上发生 float→int 越界转换。
	if f > math.MaxInt32 || f < math.MinInt32 {
		return 0, false
	}
	return int(f), true
}

func paramFloat(value any) (float64, bool) {
	switch v := value.(type) {
	case int:
		return float64(v), true
	case int64:
		return float64(v), true
	case uint64:
		return float64(v), true
	case float32:
		return float64(v), true
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return 0, false
		}
		return v, true
	case string:
		return 0, false
	default:
		return 0, false
	}
}

// defaultBuiltinRuleParams 返回规则参数 schema 的默认值。没有参数 schema 的
// 规则返回 nil。
func defaultBuiltinRuleParams(ruleID string) map[string]any {
	switch ruleID {
	case RuleMCPToolPolicy:
		return map[string]any{
			ParamAllowedServers: []string{},
			ParamAllowedTools:   []string{},
		}
	case RuleModelSwitchAllowlist:
		return map[string]any{
			ParamAllowedModels: []string{},
		}
	case RuleSessionTaint:
		return map[string]any{ParamTTLSeconds: DefaultTaintTTLSeconds}
	case RuleResourceAbuse:
		return map[string]any{ParamMaxEventsPerMinute: DefaultMaxEventsPerMinute}
	case RuleInjectionClassifier:
		return map[string]any{ParamThreshold: DefaultClassifierThreshold}
	case RuleSessionDelegation:
		return map[string]any{ParamMaxDepth: DefaultDelegationMaxDepth}
	case RuleModelUsageBudget:
		return map[string]any{
			ParamMaxTokens:  DefaultUsageMaxTokens,
			ParamMaxCostUSD: DefaultUsageMaxCostUSD,
		}
	default:
		return nil
	}
}

// effectiveBuiltinRuleParams 返回默认值与存储覆盖合并后的当前有效参数，
// 供 GET 展示。没有参数 schema 的规则返回 nil。
func effectiveBuiltinRuleParams(ruleID string, stored map[string]any) map[string]any {
	defaults := defaultBuiltinRuleParams(ruleID)
	if defaults == nil {
		return nil
	}
	out := cloneBuiltinParams(defaults)
	for key, value := range stored {
		if _, ok := out[key]; ok {
			out[key] = cloneBuiltinParamValue(value)
		}
	}
	return out
}

// builtinParamsEqualDefault 判断规范化后的 params 是否等价于规则默认值，
// 等价时无需持久化。
func builtinParamsEqualDefault(ruleID string, params map[string]any) bool {
	defaults := defaultBuiltinRuleParams(ruleID)
	if defaults == nil {
		return len(params) == 0
	}
	merged := cloneBuiltinParams(defaults)
	for key, value := range params {
		if _, ok := merged[key]; ok {
			merged[key] = cloneBuiltinParamValue(value)
		}
	}
	return reflect.DeepEqual(merged, defaults)
}

// validateBuiltinRuleBlock 校验 block 的模式前置条件：MCP 与模型切换规则必须
// 配置非空 allowlist，委派规则的控制点 ModsAgentSpawn 不是同步控制点因而永远
// 不能 block，且所有规则的 block 仍须落在已验证的同步控制点。此外，block 必须
// 至少有一个产品在能力矩阵中达到 block；矩阵全为 observe/unknown/unsupported
// 时拒绝配置，避免策略展示与配置校验不一致。
// 当前 PreModelSwitch 尚未验证为同步控制点，因此模型切换规则实际上不能 block，
// 与 Agent rulepack 的校验保持一致（否则 Backend 会生成 Agent 拒绝的策略）。
func validateBuiltinRuleBlock(rule BuiltinRule, params map[string]any) error {
	switch rule.ID {
	case RuleMCPToolPolicy:
		if !mcpAllowlistConfigured(params) {
			return fmt.Errorf("内置规则 %s 的 block 需要非空的 allowedServers 或 allowedTools allowlist", rule.ID)
		}
	case RuleModelSwitchAllowlist:
		if len(paramListValue(params, ParamAllowedModels)) == 0 {
			return fmt.Errorf("内置规则 %s 的 block 需要非空的 allowedModels allowlist", rule.ID)
		}
	case RuleSessionDelegation:
		// ModsAgentSpawn 是 Mods 观察事件，不是同步控制点；委派规则只能
		// observe，不能发布 block。
		return fmt.Errorf("内置规则 %s 的控制点 ModsAgentSpawn 不是同步控制点，不能设置为 block", rule.ID)
	}
	if !rule.supportsBlock() {
		return fmt.Errorf("内置规则 %s 没有已验证的同步控制点，不能设置为 block", rule.ID)
	}
	if !ruleHasBlockVerifiedProduct(rule) {
		return fmt.Errorf("内置规则 %s 在全部已注册产品上都未完成实机阻断验证，不能设置为 block", rule.ID)
	}
	return nil
}

// ruleHasBlockVerifiedProduct 报告规则是否至少在一个已注册产品的能力矩阵中
// 达到 block。矩阵未完成实机验证的产品不会出现 block，因此这里直接复用
// builtinRuleProductSupport，保证配置校验与展示一致。
func ruleHasBlockVerifiedProduct(rule BuiltinRule) bool {
	for _, support := range builtinRuleProductSupport(rule) {
		if support.Status == ProductSupportBlock {
			return true
		}
	}
	return false
}

func mcpAllowlistConfigured(params map[string]any) bool {
	return len(paramListValue(params, ParamAllowedServers)) > 0 ||
		len(paramListValue(params, ParamAllowedTools)) > 0
}

func paramListValue(params map[string]any, key string) []string {
	values, _ := params[key].([]string)
	return values
}

func cloneBuiltinParams(params map[string]any) map[string]any {
	if params == nil {
		return nil
	}
	out := make(map[string]any, len(params))
	for key, value := range params {
		out[key] = cloneBuiltinParamValue(value)
	}
	return out
}

func cloneBuiltinParamValue(value any) any {
	if values, ok := value.([]string); ok {
		out := make([]string, len(values))
		copy(out, values)
		return out
	}
	return value
}
