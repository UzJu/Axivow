package judgment

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/runtime/detection"
)

// budgetSemanticStore reports a fixed session token usage so the per-product
// budget gate can be exercised without the engine running.
type budgetSemanticStore struct {
	fakeSemanticStore
	used int
}

func (s *budgetSemanticStore) SessionJudgmentTokensSince(context.Context, string, string, time.Time) (int, error) {
	return s.used, nil
}

func TestConfigPlanForProductUsesOverrideBudget(t *testing.T) {
	base := detection.DefaultPlan()
	base.Mode = "shadow"
	override := detection.DefaultPlan()
	override.Mode = "primary"
	override.MaxTokensPerSession = 1234
	config := Config{
		DetectionPlan:         base,
		DetectionProductPlans: map[string]detection.Plan{"claude-code": override},
	}

	got := config.PlanForProduct(" Claude-Code ")
	if got.Mode != "primary" || got.MaxTokensPerSession != 1234 {
		t.Fatalf("got mode=%s budget=%d，期望产品覆盖预算 1234", got.Mode, got.MaxTokensPerSession)
	}
	if got := config.PlanForProduct("codex"); got != base {
		t.Fatalf("未知产品应回退基础计划，got %+v", got)
	}
	if got := (Config{DetectionPlan: base}).PlanForProduct("codex"); got != base {
		t.Fatalf("无覆盖时应回退基础计划，got %+v", got)
	}
}

// TestEvaluateDetectionProductPlanBudgetApplied proves the override snapshot's
// MaxTokensPerSession gates the session before any model work, and that a
// product without an override keeps the base budget.
func TestEvaluateDetectionProductPlanBudgetApplied(t *testing.T) {
	store := &budgetSemanticStore{used: 5000}
	runner := semanticRunner(store, validMaliciousOutput())
	override := detection.DefaultPlan()
	override.Mode = "primary"
	override.MaxTokensPerSession = 1000
	runner.Config.DetectionProductPlans = map[string]detection.Plan{"claude-code": override}
	job := Job{
		OrganizationID: "org-1", SessionID: "session-1", EventID: "e2",
		TriggerKind: TriggerPolicyDecision,
	}

	if _, err := runner.evaluateDetection(context.Background(), job, testAlert(), detection.RolloutDecision{}); !errors.Is(err, errSessionTokenBudget) {
		t.Fatalf("产品预算应按覆盖值生效，err=%v", err)
	}

	alert := testAlert()
	alert.Scope.AgentProduct = "codex"
	if _, err := runner.evaluateDetection(context.Background(), job, alert, detection.RolloutDecision{}); errors.Is(err, errSessionTokenBudget) {
		t.Fatalf("无覆盖产品不应应用 claude-code 的预算: %v", err)
	}
}

func TestSettingsPlanForProductRoundTripsOverride(t *testing.T) {
	settings := DefaultSettings()
	override := detection.DefaultPlan()
	override.Mode = "primary"
	override.MinConfidence = 0.7
	settings.DetectionProductPlans = map[string]detection.Plan{"openclaw": override}

	if got := settings.PlanForProduct("OpenClaw"); got.Mode != "primary" || got.MinConfidence != 0.7 {
		t.Fatalf("got %+v，期望产品覆盖", got)
	}
	if got := settings.PlanForProduct(""); got != settings.DetectionPlan {
		t.Fatalf("空产品应使用基础计划，got %+v", got)
	}
}
