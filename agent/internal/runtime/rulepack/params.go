package rulepack

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"
)

// 规则参数默认值与合法范围。与 Backend 规则目录保持一致；旧策略没有
// params 时全部使用这些默认值。
const (
	defaultTaintTTLSeconds     = 1800
	minTaintTTLSeconds         = 60
	maxTaintTTLSeconds         = 86400
	defaultMaxEventsPerMinute  = 120
	minMaxEventsPerMinute      = 1
	maxMaxEventsPerMinute      = 10000
	defaultClassifierThreshold = 0.6

	// M5c 契约：委派最大深度与模型用量预算。默认值和范围必须与 Backend
	// 规则目录保持一致，否则同一策略在两端会得到不同判定。
	defaultDelegationMaxDepth = 3
	minDelegationMaxDepth     = 1
	maxDelegationMaxDepth     = 10
	defaultUsageMaxTokens     = 1000000
	minUsageMaxTokens         = 1000
	maxUsageMaxTokens         = 100000000
	defaultUsageMaxCostUSD    = 5.0
	minUsageMaxCostUSD        = 0.01
	maxUsageMaxCostUSD        = 1000.0
)

// ruleParams 是一条规则解析后的参数集合。未配置的规则只使用相关字段。
type ruleParams struct {
	allowedServers     []string
	allowedTools       []string
	allowedModels      []string
	ttlSeconds         int
	maxEventsPerMinute int
	threshold          float64
	maxDepth           int
	maxTokens          int
	maxCostUSD         float64
}

// defaultRuleParams 返回规则参数默认值。
func defaultRuleParams() ruleParams {
	return ruleParams{
		ttlSeconds:         defaultTaintTTLSeconds,
		maxEventsPerMinute: defaultMaxEventsPerMinute,
		threshold:          defaultClassifierThreshold,
		maxDepth:           defaultDelegationMaxDepth,
		maxTokens:          defaultUsageMaxTokens,
		maxCostUSD:         defaultUsageMaxCostUSD,
	}
}

// resolveRuleParams 在评估阶段解析参数。策略解析已做过严格校验；直接调用
// Evaluate 的路径若传入非法参数，这里退回默认值，绝不因为参数异常放宽
// 判定（allowlist 缺失时规则只观察）。
func resolveRuleParams(ruleID string, raw map[string]any) ruleParams {
	params, err := parseRuleParams(ruleID, raw)
	if err != nil {
		return defaultRuleParams()
	}
	return params
}

// parseRuleParams 校验并解析一条规则的 params：未知键、类型错误、越界一律
// 拒绝。空 map 返回默认值。
func parseRuleParams(ruleID string, raw map[string]any) (ruleParams, error) {
	params := defaultRuleParams()
	if len(raw) == 0 {
		return params, nil
	}
	switch ruleID {
	case RuleMCPToolPolicy:
		if err := rejectUnknownParams(ruleID, raw, "allowedServers", "allowedTools"); err != nil {
			return params, err
		}
		if value, ok := raw["allowedServers"]; ok {
			list, err := stringListParam(ruleID, "allowedServers", value)
			if err != nil {
				return params, err
			}
			params.allowedServers = list
		}
		if value, ok := raw["allowedTools"]; ok {
			list, err := stringListParam(ruleID, "allowedTools", value)
			if err != nil {
				return params, err
			}
			params.allowedTools = list
		}
	case RuleModelSwitch:
		if err := rejectUnknownParams(ruleID, raw, "allowedModels"); err != nil {
			return params, err
		}
		if value, ok := raw["allowedModels"]; ok {
			list, err := stringListParam(ruleID, "allowedModels", value)
			if err != nil {
				return params, err
			}
			params.allowedModels = list
		}
	case RuleSessionTaint:
		if err := rejectUnknownParams(ruleID, raw, "ttlSeconds"); err != nil {
			return params, err
		}
		if value, ok := raw["ttlSeconds"]; ok {
			seconds, err := intParam(ruleID, "ttlSeconds", value)
			if err != nil {
				return params, err
			}
			if seconds < minTaintTTLSeconds || seconds > maxTaintTTLSeconds {
				return params, fmt.Errorf("内置规则 %q 的 ttlSeconds=%d 超出范围 %d–%d", ruleID, seconds, minTaintTTLSeconds, maxTaintTTLSeconds)
			}
			params.ttlSeconds = seconds
		}
	case RuleResourceAbuse:
		if err := rejectUnknownParams(ruleID, raw, "maxEventsPerMinute"); err != nil {
			return params, err
		}
		if value, ok := raw["maxEventsPerMinute"]; ok {
			limit, err := intParam(ruleID, "maxEventsPerMinute", value)
			if err != nil {
				return params, err
			}
			if limit < minMaxEventsPerMinute || limit > maxMaxEventsPerMinute {
				return params, fmt.Errorf("内置规则 %q 的 maxEventsPerMinute=%d 超出范围 %d–%d", ruleID, limit, minMaxEventsPerMinute, maxMaxEventsPerMinute)
			}
			params.maxEventsPerMinute = limit
		}
	case RuleInjectionClassifier:
		if err := rejectUnknownParams(ruleID, raw, "threshold"); err != nil {
			return params, err
		}
		if value, ok := raw["threshold"]; ok {
			threshold, ok := paramNumber(value)
			if !ok || math.IsNaN(threshold) || threshold < 0 || threshold > 1 {
				return params, fmt.Errorf("内置规则 %q 的 threshold 必须是 0–1 之间的数字", ruleID)
			}
			params.threshold = threshold
		}
	case RuleSessionDelegation:
		if err := rejectUnknownParams(ruleID, raw, "maxDepth"); err != nil {
			return params, err
		}
		if value, ok := raw["maxDepth"]; ok {
			depth, err := intParam(ruleID, "maxDepth", value)
			if err != nil {
				return params, err
			}
			if depth < minDelegationMaxDepth || depth > maxDelegationMaxDepth {
				return params, fmt.Errorf("内置规则 %q 的 maxDepth=%d 超出范围 %d–%d", ruleID, depth, minDelegationMaxDepth, maxDelegationMaxDepth)
			}
			params.maxDepth = depth
		}
	case RuleModelUsageBudget:
		if err := rejectUnknownParams(ruleID, raw, "maxTokens", "maxCostUsd"); err != nil {
			return params, err
		}
		if value, ok := raw["maxTokens"]; ok {
			tokens, err := intParam(ruleID, "maxTokens", value)
			if err != nil {
				return params, err
			}
			if tokens < minUsageMaxTokens || tokens > maxUsageMaxTokens {
				return params, fmt.Errorf("内置规则 %q 的 maxTokens=%d 超出范围 %d–%d", ruleID, tokens, minUsageMaxTokens, maxUsageMaxTokens)
			}
			params.maxTokens = tokens
		}
		if value, ok := raw["maxCostUsd"]; ok {
			cost, ok := paramNumber(value)
			if !ok || math.IsNaN(cost) || cost < minUsageMaxCostUSD || cost > maxUsageMaxCostUSD {
				return params, fmt.Errorf("内置规则 %q 的 maxCostUsd 必须是 %g–%g 之间的数值", ruleID, minUsageMaxCostUSD, maxUsageMaxCostUSD)
			}
			params.maxCostUSD = cost
		}
	default:
		return params, fmt.Errorf("内置规则 %q 不接受 params（出现未定义参数）", ruleID)
	}
	return params, nil
}

// rejectUnknownParams 拒绝规则未声明的参数键。
func rejectUnknownParams(ruleID string, raw map[string]any, allowed ...string) error {
	if len(raw) == 0 {
		return nil
	}
	known := make(map[string]bool, len(allowed))
	for _, key := range allowed {
		known[key] = true
	}
	keys := make([]string, 0, len(raw))
	for key := range raw {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if !known[key] {
			return fmt.Errorf("内置规则 %q 不支持参数 %q", ruleID, key)
		}
	}
	return nil
}

// stringListParam 接受 YAML（[]any）与 JSON（[]any）两种字符串列表形态。
func stringListParam(ruleID, key string, value any) ([]string, error) {
	var list []string
	switch typed := value.(type) {
	case []string:
		list = typed
	case []any:
		for _, item := range typed {
			text, ok := item.(string)
			if !ok {
				return nil, fmt.Errorf("内置规则 %q 的 %s 必须是字符串数组", ruleID, key)
			}
			list = append(list, text)
		}
	case nil:
		return nil, nil
	default:
		return nil, fmt.Errorf("内置规则 %q 的 %s 必须是字符串数组", ruleID, key)
	}
	out := make([]string, 0, len(list))
	seen := make(map[string]bool, len(list))
	for _, item := range list {
		item = strings.TrimSpace(item)
		if item == "" {
			return nil, fmt.Errorf("内置规则 %q 的 %s 不能包含空字符串", ruleID, key)
		}
		lower := strings.ToLower(item)
		if seen[lower] {
			continue
		}
		seen[lower] = true
		out = append(out, item)
	}
	return out, nil
}

// intParam 接受整数及整数数值（JSON 缓存往返后为 float64/json.Number）。
func intParam(ruleID, key string, value any) (int, error) {
	number, ok := paramNumber(value)
	if !ok || number != math.Trunc(number) || number < math.MinInt32 || number > math.MaxInt32 {
		return 0, fmt.Errorf("内置规则 %q 的 %s 必须是整数", ruleID, key)
	}
	return int(number), nil
}

// paramNumber 把 YAML/JSON 解码出的数值统一为 float64。
func paramNumber(value any) (float64, bool) {
	switch typed := value.(type) {
	case int:
		return float64(typed), true
	case int32:
		return float64(typed), true
	case int64:
		return float64(typed), true
	case uint:
		return float64(typed), true
	case uint64:
		if typed > math.MaxInt64 {
			return 0, false
		}
		return float64(typed), true
	case float32:
		return float64(typed), true
	case float64:
		if math.IsNaN(typed) || math.IsInf(typed, 0) {
			return 0, false
		}
		return typed, true
	case json.Number:
		number, err := typed.Float64()
		if err != nil {
			return 0, false
		}
		return number, true
	default:
		return 0, false
	}
}

// matchesAllowlist 判断值是否命中 allowlist：大小写不敏感，支持精确匹配与
// `*` 通配（前缀、后缀或中缀）。
func matchesAllowlist(patterns []string, value string) bool {
	value = strings.ToLower(strings.TrimSpace(value))
	for _, pattern := range patterns {
		if wildcardMatch(strings.ToLower(strings.TrimSpace(pattern)), value) {
			return true
		}
	}
	return false
}

// wildcardMatch 做 `*` 通配匹配，`*` 可匹配任意长度的任意字符；没有 `*`
// 时是精确比较。
func wildcardMatch(pattern, value string) bool {
	parts := strings.Split(pattern, "*")
	if len(parts) == 1 {
		return pattern == value
	}
	if !strings.HasPrefix(value, parts[0]) {
		return false
	}
	value = value[len(parts[0]):]
	for i := 1; i < len(parts)-1; i++ {
		index := strings.Index(value, parts[i])
		if index < 0 {
			return false
		}
		value = value[index+len(parts[i]):]
	}
	return strings.HasSuffix(value, parts[len(parts)-1])
}
