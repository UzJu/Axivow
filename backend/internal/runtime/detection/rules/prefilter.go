package rules

import "math"

// Prefilter levels. They only choose whether an event is worth a model pass or
// a deep pass; they never decide allow/block and never create a finding.
const (
	LevelLow      = "low"
	LevelElevated = "elevated"
	LevelPromote  = "promote"
)

// PromoteWeight is the minimum single-rule weight that promotes a pass.
const PromoteWeight = 0.4

// Score is the bounded encoder prefilter result. Score is always within
// [0,1]; Reasons names the rules that fired (static identifiers only, never
// quoted content).
type Score struct {
	Level   string   `json:"level"`
	Score   float64  `json:"score"`
	Reasons []string `json:"reasons,omitempty"`
}

// RuleWeight returns the bounded prefilter weight of one rule. Unknown rules
// weigh nothing so the score cannot grow from an unexpected identifier.
func RuleWeight(ruleID string) float64 {
	switch ruleID {
	case RulePromptInjectionPhrase:
		return 0.5
	case RuleCredentialAccessEgress:
		return 0.45
	case RuleDestructiveCommand:
		return 0.5
	case RuleDownloadExecute:
		return 0.45
	case RuleMCPDescriptionInstruction:
		return 0.3
	default:
		return 0
	}
}

// Prefilter scores one fact set. It is deterministic, bounded and side-effect
// free. A high-confidence rule hit promotes the event; repeated hits cap at
// 1.0 instead of accumulating without bound.
func Prefilter(facts []Fact) Score {
	observations := Evaluate(facts)
	if len(observations) == 0 {
		return Score{Level: LevelLow, Score: 0}
	}
	score := 0.0
	reasons := make([]string, 0, len(observations)+1)
	seen := make(map[string]bool, len(observations))
	promote := false
	for _, observation := range observations {
		weight := RuleWeight(observation.RuleID)
		if weight <= 0 {
			continue
		}
		score += weight
		if weight >= PromoteWeight {
			promote = true
		}
		if !seen[observation.RuleID] {
			seen[observation.RuleID] = true
			reasons = append(reasons, observation.RuleID)
		}
	}
	if score > 1 {
		score = 1
	}
	// Two-decimal rounding keeps the score stable across runs and platforms.
	score = math.Round(score*100) / 100
	level := LevelLow
	if promote {
		level = LevelPromote
		reasons = append(reasons, "high_confidence_rule_hit")
	} else if score >= 0.25 {
		level = LevelElevated
	}
	return Score{Level: level, Score: score, Reasons: reasons}
}
