package judgment

import "testing"

// 审计 A03 回归：data_policy 是正文外发的上界，content_sources 只能收窄。
// 修复前 metadata_only 会被默认 bounded 来源覆盖，工具结果正文仍发给模型。

func TestAnalyzerConfigNeverWidensDataPolicy(t *testing.T) {
	bounded := DefaultContentSources()
	cases := []struct {
		name    string
		policy  DataPolicy
		sources ContentSources
		want    bool
	}{
		{"metadata_only + 默认 bounded", DataPolicyMetadataOnly, ContentSources{}, false},
		{"metadata_only + 显式 bounded", DataPolicyMetadataOnly, bounded, false},
		{"redacted_excerpt + 默认", DataPolicyRedactedExcerpt, ContentSources{}, true},
		{"redacted_excerpt + bounded", DataPolicyRedactedExcerpt, bounded, true},
		{
			"redacted_excerpt + keys_only",
			DataPolicyRedactedExcerpt,
			ContentSources{UserPrompt: "keys_only", ToolInput: "keys_only", ToolResult: "keys_only"},
			false,
		},
		{
			"redacted_excerpt + off",
			DataPolicyRedactedExcerpt,
			ContentSources{UserPrompt: "off", ToolInput: "off", ToolResult: "off"},
			false,
		},
		{
			"redacted_excerpt + digest",
			DataPolicyRedactedExcerpt,
			ContentSources{UserPrompt: "digest", ToolInput: "digest", ToolResult: "digest"},
			false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := analyzerConfigForPolicy(tc.policy, tc.sources, 8000, "p1")
			if cfg.AllowPrompt != tc.want || cfg.AllowToolInput != tc.want || cfg.AllowToolResult != tc.want {
				t.Fatalf("allow = %v/%v/%v，期望全部 %v",
					cfg.AllowPrompt, cfg.AllowToolInput, cfg.AllowToolResult, tc.want)
			}
			if cfg.ProfileID != "p1" || cfg.MaxInputTokens != 8000 {
				t.Fatalf("profile/budget 未透传: %#v", cfg)
			}
		})
	}
}

func TestEffectiveContentSourcesReportsRealScope(t *testing.T) {
	bounded := DefaultContentSources()
	effective := EffectiveContentSources(DataPolicyMetadataOnly, bounded)
	for name, value := range map[string]string{
		"user_prompt": effective.UserPrompt,
		"tool_input":  effective.ToolInput,
		"tool_result": effective.ToolResult,
	} {
		if value != "off" {
			t.Fatalf("%s = %q，metadata_only 下必须报告 off", name, value)
		}
	}
	// 记忆与规则观察由各自开关控制，不受本函数改写。
	if effective.MemoryExcerpt != bounded.MemoryExcerpt {
		t.Fatalf("memory_excerpt 被改写: %q", effective.MemoryExcerpt)
	}

	allowed := EffectiveContentSources(DataPolicyRedactedExcerpt, bounded)
	if allowed.UserPrompt != "bounded" || allowed.ToolResult != "bounded" {
		t.Fatalf("redacted_excerpt + bounded 应保持 bounded: %#v", allowed)
	}
}
