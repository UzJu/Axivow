package judgment

import (
	"context"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/modelprovider"
	"github.com/UzJu/Axivow/backend/internal/runtime/detection"
)

type profileModel struct {
	profile modelprovider.Profile
}

func (m profileModel) Generate(context.Context, string, string, string) (modelprovider.Result, error) {
	return modelprovider.Result{}, nil
}

func (m profileModel) ResolveProfile(string) (modelprovider.Profile, error) {
	return m.profile, nil
}

func TestModelInputBudgetAutoUsesContextWindow(t *testing.T) {
	runner := Runner{
		Config: Config{MaxInputTokens: 0},
		Models: func() (Model, error) {
			return profileModel{profile: modelprovider.Profile{
				Model:           "deepseek-v4.1-flash",
				MaxOutputTokens: 16384,
				ContextWindow:   1048576,
			}}, nil
		},
	}
	want := maxAutoInputTokens
	if got := runner.modelInputBudget(""); got != want {
		t.Fatalf("auto input budget=%d, want %d", got, want)
	}
}

func TestModelInputBudgetExplicitWins(t *testing.T) {
	runner := Runner{
		Config: Config{MaxInputTokens: 8000},
		Models: func() (Model, error) {
			return profileModel{profile: modelprovider.Profile{ContextWindow: 1048576}}, nil
		},
	}
	if got := runner.modelInputBudget(""); got != 8000 {
		t.Fatalf("explicit input budget=%d, want 8000", got)
	}
}

func TestModelInputBudgetUnknownFallsBack(t *testing.T) {
	runner := Runner{
		Config: Config{MaxInputTokens: 0},
		Models: func() (Model, error) {
			return profileModel{profile: modelprovider.Profile{Model: "unknown-model"}}, nil
		},
	}
	if got := runner.modelInputBudget(""); got != fallbackAutoInputTokens {
		t.Fatalf("fallback input budget=%d, want %d", got, fallbackAutoInputTokens)
	}
}

func TestSessionTokenBudgetAutoUsesContextWindow(t *testing.T) {
	runner := Runner{
		Models: func() (Model, error) {
			return profileModel{profile: modelprovider.Profile{ContextWindow: 1048576}}, nil
		},
	}
	if got := runner.sessionTokenBudget(detection.DefaultPlan()); got != 1048576 {
		t.Fatalf("auto session budget=%d, want one model window", got)
	}
}

func TestSessionTokenBudgetAutoKeepsTunedFloor(t *testing.T) {
	runner := Runner{
		Models: func() (Model, error) {
			return profileModel{profile: modelprovider.Profile{ContextWindow: 65536}}, nil
		},
	}
	if got := runner.sessionTokenBudget(detection.DefaultPlan()); got != defaultSessionTokenBudget {
		t.Fatalf("auto session budget=%d, want floor %d", got, defaultSessionTokenBudget)
	}
}

func TestSessionTokenBudgetExplicitWins(t *testing.T) {
	runner := Runner{
		Models: func() (Model, error) {
			return profileModel{profile: modelprovider.Profile{ContextWindow: 1048576}}, nil
		},
	}
	plan := detection.DefaultPlan()
	plan.MaxTokensPerSession = 5000
	if got := runner.sessionTokenBudget(plan); got != 5000 {
		t.Fatalf("explicit session budget=%d, want 5000", got)
	}
}
