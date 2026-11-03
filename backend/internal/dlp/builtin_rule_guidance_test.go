package dlp

import (
	"encoding/json"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

func TestBuiltinRuleGuidanceCatalog(t *testing.T) {
	rules := BuiltinRules()
	if len(builtinRuleGuidance) != len(rules) {
		t.Fatalf("guidance/catalog count mismatch: %d/%d", len(builtinRuleGuidance), len(rules))
	}
	for _, rule := range rules {
		g := rule.Guidance
		if strings.TrimSpace(g.Objective) == "" || strings.TrimSpace(g.AttackPrinciple) == "" || strings.TrimSpace(g.DefenseMechanism) == "" || len(g.AttackMethods) < 2 || len(g.Examples) == 0 {
			t.Fatalf("incomplete guidance for %s: %+v", rule.ID, g)
		}
		for _, m := range g.AttackMethods {
			if strings.TrimSpace(m.Title) == "" || strings.TrimSpace(m.Description) == "" {
				t.Fatalf("empty attack method for %s", rule.ID)
			}
		}
		for _, e := range g.Examples {
			if strings.TrimSpace(e.Title) == "" || strings.TrimSpace(e.Content) == "" {
				t.Fatalf("empty example for %s", rule.ID)
			}
		}
		data, err := json.Marshal(rule)
		if err != nil || !strings.Contains(string(data), `"guidance"`) {
			t.Fatalf("guidance missing from JSON: %s", rule.ID)
		}
		data, err = yaml.Marshal(rule)
		if err != nil || strings.Contains(string(data), "attack_principle") || strings.Contains(string(data), g.Objective) {
			t.Fatalf("display guidance leaked into YAML: %s", rule.ID)
		}
	}
}

func TestBuiltinRuleGuidanceIsolation(t *testing.T) {
	const id = "rt.command.download_exec"
	first, _ := BuiltinRuleByID(id)
	original := first.Guidance.AttackMethods[0].Description
	first.Guidance.AttackMethods[0].Description = "mutated"
	first.Guidance.Examples[0].Content = "mutated"
	states, err := BuiltinRuleStates(nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, rule := range states {
		if rule.ID == id && (rule.Guidance.AttackMethods[0].Description != original || rule.Guidance.Examples[0].Content == "mutated") {
			t.Fatal("caller mutated backend rule guidance")
		}
	}
	second, _ := BuiltinRuleByID(id)
	if second.Guidance.AttackMethods[0].Description != original {
		t.Fatal("lookup returned shared guidance")
	}
}
