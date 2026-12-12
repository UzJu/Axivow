package judgment

import (
	"github.com/UzJu/Axivow/backend/internal/modelprovider"
	"github.com/UzJu/Axivow/backend/internal/runtime/detection"
)

// fallbackAutoInputTokens is used when the judgment model cannot report a
// context window. It matches the previous deployment default.
const fallbackAutoInputTokens = 16000

// maxAutoInputTokens caps the derived prompt budget. Model windows above this
// are still truncated here so one job cannot build an unbounded request.
const maxAutoInputTokens = 1_000_000

// systemPromptReserveTokens reserves room for the judgment system prompt when
// the budget is derived from a known context window.
const systemPromptReserveTokens = 4096

// contextSafetyMarginTokens keeps a margin below the hard window so tokenizer
// approximation differences do not turn a sized request into an upstream 400.
const contextSafetyMarginTokens = 1024

// minAutoInputTokens is the floor for a derived budget. A smaller budget cannot
// carry a useful judgment prompt, so the model call would fail regardless.
const minAutoInputTokens = 1024

// defaultSessionTokenBudget is the rolling one-hour session budget used when
// the judgment model cannot report a context window. It matches the previous
// tuned deployment default.
const defaultSessionTokenBudget = 240_000

// maxAutoSessionTokenBudget caps the model-derived session budget at the same
// upper bound the settings API accepts, so one session cannot spend without
// bound even on unusually large model catalogs.
const maxAutoSessionTokenBudget = 10_000_000

// resolveModelProfile returns the selected judgment profile when the model
// source supports catalog lookup. It is shared by the input and session budget
// derivations so both follow the same authoritative values.
func (r *Runner) resolveModelProfile(profileID string) (modelprovider.Profile, bool) {
	if r.Models == nil {
		return modelprovider.Profile{}, false
	}
	model, err := r.Models()
	if err != nil || model == nil {
		return modelprovider.Profile{}, false
	}
	resolver, ok := model.(interface {
		ResolveProfile(string) (modelprovider.Profile, error)
	})
	if !ok {
		return modelprovider.Profile{}, false
	}
	profile, err := resolver.ResolveProfile(profileID)
	if err != nil {
		return modelprovider.Profile{}, false
	}
	return profile, true
}

// modelInputBudget resolves the prompt token budget for one judgment call.
// It takes the smallest of every authoritative bound: the explicit
// organization limit, the profile's per-request input cap, and the known
// context window minus the completion cap, system prompt reservation and
// safety margin. An explicit organization limit always participates, so a
// small window still lowers it. When no window or input cap is known the
// legacy fallback is returned and no system prompt reserve is deducted.
func (r *Runner) modelInputBudget(profileID string) int {
	budget := 0
	if r.Config.MaxInputTokens > 0 {
		budget = r.Config.MaxInputTokens
	}
	profile, ok := r.resolveModelProfile(profileID)
	if ok {
		if limit := modelprovider.EffectiveInputLimit(profile); limit > 0 && (budget == 0 || limit < budget) {
			budget = limit
		}
		if window := modelprovider.EffectiveContextWindow(profile); window > 0 {
			derived := window - profile.MaxOutputTokens - systemPromptReserveTokens - contextSafetyMarginTokens
			if budget == 0 || derived < budget {
				budget = derived
			}
		}
	}
	if budget == 0 {
		return fallbackAutoInputTokens
	}
	if budget < minAutoInputTokens {
		return minAutoInputTokens
	}
	if budget > maxAutoInputTokens {
		return maxAutoInputTokens
	}
	return budget
}

// sessionTokenBudget resolves the rolling one-hour budget for one session.
// An explicit plan value always wins. Zero means automatic: allow one model
// context window of judgment tokens per hour, never below the tuned legacy
// 240k floor, so a 1M-context model can finish a long session instead of
// silently stopping after a handful of 40k-token full passes.
func (r *Runner) sessionTokenBudget(plan detection.Plan) int {
	if plan.MaxTokensPerSession > 0 {
		return plan.MaxTokensPerSession
	}
	budget := defaultSessionTokenBudget
	if profile, ok := r.resolveModelProfile(r.Config.ProfileID); ok {
		if window := modelprovider.EffectiveContextWindow(profile); window > budget {
			budget = window
		}
	}
	if budget > maxAutoSessionTokenBudget {
		return maxAutoSessionTokenBudget
	}
	return budget
}
