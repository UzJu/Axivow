package judgment

import "github.com/UzJu/Axivow/backend/internal/runtime/detection"

// analyzerConfigForPolicy 是语义检测正文可见性的唯一派生点。
//
// 顶层 data_policy 始终是上界：只有 redacted_excerpt 允许发送任何正文；
// content_sources 只能在此基础上进一步收窄（bounded 才发送，keys_only/
// digest/off 都不发送）。同步与异步路径必须共用本函数，避免两处实现分叉。
func analyzerConfigForPolicy(dataPolicy DataPolicy, sources ContentSources, maxInputTokens int, profileID string) detection.AnalyzerConfig {
	cfg := detection.DefaultAnalyzerConfig()
	cfg.ProfileID = profileID
	if maxInputTokens > 0 {
		cfg.MaxInputTokens = maxInputTokens
	}
	if sources == (ContentSources{}) {
		sources = DefaultContentSources()
	}
	allowContent := dataPolicy == DataPolicyRedactedExcerpt
	cfg.AllowPrompt = allowContent && sources.UserPrompt == "bounded"
	cfg.AllowToolInput = allowContent && sources.ToolInput == "bounded"
	cfg.AllowToolResult = allowContent && sources.ToolResult == "bounded"
	return cfg
}

// EffectiveContentSources 返回实际生效的正文来源（供控制台显示真实外发范围）。
func EffectiveContentSources(dataPolicy DataPolicy, sources ContentSources) ContentSources {
	cfg := analyzerConfigForPolicy(dataPolicy, sources, 0, "")
	effective := func(enabled bool, requested string) string {
		if enabled {
			return requested
		}
		if requested == "bounded" || requested == "keys_only" {
			return "off"
		}
		return requested
	}
	return ContentSources{
		UserPrompt:      effective(cfg.AllowPrompt, sourcesOrDefault(sources).UserPrompt),
		ToolInput:       effective(cfg.AllowToolInput, sourcesOrDefault(sources).ToolInput),
		ToolResult:      effective(cfg.AllowToolResult, sourcesOrDefault(sources).ToolResult),
		MemoryExcerpt:   sourcesOrDefault(sources).MemoryExcerpt,
		MemorySummary:   sourcesOrDefault(sources).MemorySummary,
		RuleObservation: sourcesOrDefault(sources).RuleObservation,
	}
}

func sourcesOrDefault(sources ContentSources) ContentSources {
	if sources == (ContentSources{}) {
		return DefaultContentSources()
	}
	return sources
}
