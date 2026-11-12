package detection

import "testing"

func TestPlanForProductSelectsCompleteOverride(t *testing.T) {
	base := DefaultPlan()
	base.Mode = "shadow"
	base.MaxTokensPerSession = 240000
	override := DefaultPlan()
	override.Mode = "primary"
	override.MaxTokensPerSession = 5000
	override.SamplingPercent = 25
	plans := map[string]Plan{"claude-code": override}

	for _, product := range []string{"claude-code", " Claude-Code ", "CLAUDE-CODE"} {
		got := PlanForProduct(base, plans, product)
		if got.Mode != "primary" || got.MaxTokensPerSession != 5000 || got.SamplingPercent != 25 {
			t.Fatalf("product %q: got %+v，期望完整覆盖快照", product, got)
		}
	}
}

func TestPlanForProductFallsBackToBase(t *testing.T) {
	base := DefaultPlan()
	base.Mode = "shadow"
	base.SamplingPercent = 50
	overrideWithoutMode := DefaultPlan()
	overrideWithoutMode.Mode = ""
	overrideWithoutMode.SamplingPercent = 1
	plans := map[string]Plan{"claude-code": overrideWithoutMode}

	cases := []struct {
		name    string
		product string
		plans   map[string]Plan
	}{
		{name: "empty product", product: "", plans: plans},
		{name: "unknown product", product: "codex", plans: plans},
		{name: "override without mode", product: "claude-code", plans: plans},
		{name: "nil overrides", product: "claude-code", plans: nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := PlanForProduct(base, tc.plans, tc.product); got != base {
				t.Fatalf("got %+v，期望基础计划", got)
			}
		})
	}
}

func TestPlanForProductDefaultsWhenBaseModeEmpty(t *testing.T) {
	override := DefaultPlan()
	override.Mode = "primary"
	if got := PlanForProduct(Plan{}, nil, "codex"); got != DefaultPlan() {
		t.Fatalf("got %+v，期望默认计划", got)
	}
	if got := PlanForProduct(Plan{}, map[string]Plan{"codex": override}, "codex"); got.Mode != "primary" {
		t.Fatalf("got %+v，期望产品覆盖", got)
	}
}

func TestNormalizeAgentProduct(t *testing.T) {
	if got := NormalizeAgentProduct("  DeepSeek-Harness \n"); got != "deepseek-harness" {
		t.Fatalf("got %q", got)
	}
	if got := NormalizeAgentProduct(" \t "); got != "" {
		t.Fatalf("空白产品应为空串，got %q", got)
	}
}
