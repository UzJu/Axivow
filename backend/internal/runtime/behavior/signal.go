package behavior

import "sort"

// Signal 是行为基线的唯一输出。它只是研判信号，不能单独生成 finding 或告警。
type Signal struct {
	// Level 取 untrained / none / info / elevated。只有 trained 且同时存在
	// 基线偏差与基线无关的 co-signal 时才允许 elevated。
	Level      string   `json:"level"`
	Trained    bool     `json:"trained"`
	Reasons    []string `json:"reasons"`
	CoSignals  []string `json:"co_signals"`
	Deviations []string `json:"deviations,omitempty"`
}

const (
	LevelUntrained = "untrained"
	LevelNone      = "none"
	LevelInfo      = "info"
	LevelElevated  = "elevated"
)

// ComputeSignal 比较单会话特征与历史基线。冷启动明确返回 trained=false；
// 任何偏差都必须叠加独立 co-signal 才能升级，禁止单一 z-score 式判定。
func ComputeSignal(features Features, baseline Baseline) Signal {
	signal := Signal{
		Trained:   baseline.Trained(),
		Reasons:   []string{},
		CoSignals: []string{},
	}
	novelHost := featuresNovelHost(features, baseline)
	novelTool := featuresNovelTool(features, baseline)
	signal.CoSignals = append(signal.CoSignals, coSignals(features, novelHost, novelTool)...)
	signal.Deviations = append(signal.Deviations, numericDeviations(features, baseline)...)
	if novelHost {
		signal.Deviations = append(signal.Deviations, "novel_host")
	}
	if novelTool {
		signal.Deviations = append(signal.Deviations, "novel_tool")
	}
	signal.Reasons = append(signal.Reasons, signal.Deviations...)
	signal.Reasons = append(signal.Reasons, signal.CoSignals...)
	if features.Truncated {
		// 事件读取不完整时不能把样本当完整会话，也不能据此升级。
		signal.Reasons = append(signal.Reasons, "events_truncated")
	}
	signal.Reasons = uniqueSorted(signal.Reasons)
	signal.CoSignals = uniqueSorted(signal.CoSignals)
	signal.Deviations = uniqueSorted(signal.Deviations)
	if !signal.Trained {
		signal.Level = LevelUntrained
		signal.Reasons = uniqueSorted(append(signal.Reasons, "baseline_untrained"))
		return signal
	}
	switch {
	case len(signal.Deviations) > 0 && len(signal.CoSignals) > 0 && !features.Truncated:
		signal.Level = LevelElevated
	case len(signal.Deviations) > 0 || len(signal.CoSignals) > 0:
		signal.Level = LevelInfo
	default:
		signal.Level = LevelNone
	}
	return signal
}

// coSignals 是与异常分数无关的组合规则。每条规则至少要求两个观察同时出现；
// 单个敏感读或单个外联不足以升级。
func coSignals(features Features, novelHost, novelTool bool) []string {
	var out []string
	if features.SensitiveReads > 0 {
		if novelHost {
			out = append(out, "novel_host_with_credential_read")
		}
		if features.Egress > 0 {
			out = append(out, "egress_after_sensitive_read")
		}
	}
	if novelTool && features.Egress > 0 {
		out = append(out, "novel_tool_with_egress")
	}
	if features.Egress > 0 {
		for _, category := range []string{"ssh", "aws", "gcp", "azure", "keychain", "cloud_metadata", "secret_store"} {
			if features.PathCategories[category] > 0 {
				out = append(out, "sensitive_source_to_egress")
				break
			}
		}
	}
	return out
}

func numericDeviations(features Features, baseline Baseline) []string {
	stats := baseline.Slow.Stats
	if len(stats) == 0 {
		stats = baseline.Fast.Stats
	}
	values := map[string]float64{
		FeatureEventCount:      float64(features.EventCount),
		FeatureDurationSeconds: features.DurationSeconds,
		FeatureSensitiveReads:  float64(features.SensitiveReads),
		FeatureEgress:          float64(features.Egress),
		FeatureTokenRate:       features.TokenRateApprox,
		FeatureToolCount:       float64(len(features.ToolCounts)),
		FeatureHostCount:       float64(len(features.Hosts)),
	}
	var out []string
	for name, value := range values {
		stat, ok := stats[name]
		if !ok || !stat.Exceeds(value) {
			continue
		}
		out = append(out, "above_p99:"+name)
	}
	return out
}

func featuresNovelHost(features Features, baseline Baseline) bool {
	if len(features.Hosts) == 0 {
		return false
	}
	if baseline.Fast.Truncated || baseline.Slow.Truncated {
		return false
	}
	known := tagSet(baseline.Fast.Hosts, baseline.Slow.Hosts)
	for _, host := range features.Hosts {
		if _, ok := known[host]; !ok {
			return true
		}
	}
	return false
}

func featuresNovelTool(features Features, baseline Baseline) bool {
	if len(features.ToolCounts) == 0 {
		return false
	}
	if baseline.Fast.Truncated || baseline.Slow.Truncated {
		return false
	}
	known := tagSet(baseline.Fast.Tools, baseline.Slow.Tools)
	for tool := range features.ToolCounts {
		if _, ok := known[tool]; !ok {
			return true
		}
	}
	return false
}

func tagSet(windows ...map[string]int) map[string]struct{} {
	out := map[string]struct{}{}
	for _, window := range windows {
		for tag := range window {
			out[tag] = struct{}{}
		}
	}
	return out
}

func uniqueSorted(values []string) []string {
	if len(values) == 0 {
		return []string{}
	}
	sort.Strings(values)
	out := values[:0]
	for _, value := range values {
		if len(out) == 0 || out[len(out)-1] != value {
			out = append(out, value)
		}
	}
	return out
}
