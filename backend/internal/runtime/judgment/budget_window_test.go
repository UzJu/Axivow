package judgment

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/runtime/detection"
)

// windowBudgetStore reports fixed window usage and records the window start
// the runner asked for. It embeds the shared fake store so the regular Runner
// contract stays satisfied.
type windowBudgetStore struct {
	fakeSemanticStore
	used  int
	since time.Time
	calls int
}

func (s *windowBudgetStore) SessionJudgmentTokensSince(_ context.Context, _, _ string, since time.Time) (int, error) {
	s.since = since
	s.calls++
	return s.used, nil
}

func budgetRunner(store *windowBudgetStore, budget int) *Runner {
	store.events = semanticEvents()
	runner := semanticRunner(store, validMaliciousOutput())
	plan := detection.DefaultPlan()
	plan.Mode = "primary"
	plan.RiskGating = false
	plan.MaxTokensPerSession = budget
	runner.Config.DetectionPlan = plan
	return runner
}

func TestSessionBudgetUsesRollingWindow(t *testing.T) {
	store := &windowBudgetStore{used: 5000}
	runner := budgetRunner(store, 1000)
	job := Job{OrganizationID: "org-1", SessionID: "session-1", EventID: "e2", TriggerKind: TriggerSessionEvent}

	_, err := runner.evaluateDetection(context.Background(), job, testAlert(), detection.RolloutDecision{})
	if !errors.Is(err, errSessionTokenBudget) {
		t.Fatalf("err = %v，期望 session 预算硬停", err)
	}
	var budget *sessionBudgetError
	if !errors.As(err, &budget) || budget.Used != 5000 || budget.SoftLimit != 1000 || budget.HardLimit != 2000 {
		t.Fatalf("预算错误信息不完整: %+v", budget)
	}
	if window := runner.now().Sub(store.since); window < 59*time.Minute || window > 61*time.Minute {
		t.Fatalf("窗口起点 = %s，期望约 1h", window)
	}
}

func TestBudgetPressureDegradesInsteadOfSkipping(t *testing.T) {
	store := &windowBudgetStore{used: 1500}
	runner := budgetRunner(store, 1000)
	job := Job{OrganizationID: "org-1", SessionID: "session-1", EventID: "e2", TriggerKind: TriggerSessionEvent}

	got, err := runner.evaluateDetection(context.Background(), job, testAlert(), detection.RolloutDecision{})
	if err != nil {
		t.Fatalf("软上限不应跳过: %v", err)
	}
	if !strings.Contains(string(got.ContextCoverage), `"budget_route":["degraded"]`) {
		t.Fatalf("coverage 未声明降载: %s", got.ContextCoverage)
	}
}

func TestBudgetPressureUsesEconomyProfile(t *testing.T) {
	store := &windowBudgetStore{used: 5000}
	runner := budgetRunner(store, 1000)
	runner.Config.EconomyProfileID = "economy-model"
	job := Job{OrganizationID: "org-1", SessionID: "session-1", EventID: "e2", TriggerKind: TriggerSessionEvent}

	got, err := runner.evaluateDetection(context.Background(), job, testAlert(), detection.RolloutDecision{})
	if err != nil {
		t.Fatalf("配置 economy 后硬上限不应跳过: %v", err)
	}
	if got.ModelProfile != "economy-model" {
		t.Fatalf("model_profile = %q，期望 economy-model", got.ModelProfile)
	}
	if !strings.Contains(string(got.ContextCoverage), `"economy_profile"`) {
		t.Fatalf("coverage 未声明 economy 路由: %s", got.ContextCoverage)
	}
}

func TestSessionEndBypassesBudgetWindow(t *testing.T) {
	store := &windowBudgetStore{used: 999999}
	runner := budgetRunner(store, 1000)
	job := Job{OrganizationID: "org-1", SessionID: "session-1", EventID: "e2", TriggerKind: TriggerSessionEnd}

	if _, err := runner.evaluateDetection(context.Background(), job, testAlert(), detection.RolloutDecision{}); errors.Is(err, errSessionTokenBudget) {
		t.Fatalf("session_end 不应被预算拦截: %v", err)
	}
	if store.calls != 0 {
		t.Fatal("session_end 不应查询预算")
	}
}

func TestSkipRationaleNamesTheWindow(t *testing.T) {
	got := skipRationale("session_token_budget", &sessionBudgetError{Used: 5000, SoftLimit: 1000, HardLimit: 2000, Window: time.Hour})
	if !strings.Contains(got, "窗口") || !strings.Contains(got, "恢复") {
		t.Fatalf("理由必须说明窗口恢复: %q", got)
	}
}
