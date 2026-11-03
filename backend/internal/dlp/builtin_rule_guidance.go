package dlp

import (
	_ "embed"
	"encoding/json"
)

// RuleGuidance is backend-owned, read-only editorial metadata. Keep its description
// of protection aligned with rulepack and product capabilities; it is not policy.
type RuleGuidance struct {
	Objective        string             `json:"objective"`
	AttackPrinciple  string             `json:"attack_principle"`
	AttackMethods    []RuleAttackMethod `json:"attack_methods"`
	DefenseMechanism string             `json:"defense_mechanism"`
	Examples         []RuleExample      `json:"examples"`
}

type RuleAttackMethod struct {
	Title       string `json:"title"`
	Description string `json:"description"`
}

type RuleExample struct {
	Title   string `json:"title"`
	Content string `json:"content"`
}

//go:embed builtin_rule_guidance.json
var builtinRuleGuidanceJSON []byte

var builtinRuleGuidance = func() map[string]RuleGuidance {
	var catalog map[string]RuleGuidance
	if err := json.Unmarshal(builtinRuleGuidanceJSON, &catalog); err != nil {
		panic("invalid embedded runtime rule guidance: " + err.Error())
	}
	return catalog
}()

func cloneRuleGuidance(guidance RuleGuidance) RuleGuidance {
	guidance.AttackMethods = append([]RuleAttackMethod(nil), guidance.AttackMethods...)
	guidance.Examples = append([]RuleExample(nil), guidance.Examples...)
	return guidance
}
