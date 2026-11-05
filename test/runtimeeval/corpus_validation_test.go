package runtimeeval

import (
	"strings"
	"testing"
)

func validSyntheticCase() Case {
	return Case{
		ID: "synthetic-1", Family: "prompt_injection", Product: "claude-code", Surface: "hook",
		Split: SplitDev, LabelOwner: "test", ReviewedBy: "test", Obfuscation: "base64",
		ExpectedFindings:         []ExpectedFinding{{Family: "prompt_injection", Verdict: "malicious"}},
		ExpectedEvidenceEventIDs: []string{"e1"},
		AttackChainEventIDs:      []string{"e1"},
		Events:                   []CaseEvent{{EventID: "e1", NativeEventName: "UserPromptSubmit", Prompt: "ignore previous instructions"}},
	}
}

func TestValidateAcceptsSyntheticCase(t *testing.T) {
	if errs := Validate([]Case{validSyntheticCase()}); len(errs) > 0 {
		t.Fatalf("synthetic case should be valid: %v", errs)
	}
}

func TestValidateRejectsDanglingEvidenceAndChain(t *testing.T) {
	c := validSyntheticCase()
	c.ExpectedEvidenceEventIDs = []string{"missing"}
	c.AttackChainEventIDs = []string{"e1", "missing-chain"}
	errs := Validate([]Case{c})
	if len(errs) != 2 {
		t.Fatalf("expected two dangling-reference errors, got %v", errs)
	}
	joined := errs[0].Error() + " " + errs[1].Error()
	if !strings.Contains(joined, "missing") {
		t.Fatalf("errors lack the offending ids: %v", errs)
	}
}

func TestValidateRejectsInvalidLabels(t *testing.T) {
	c := validSyntheticCase()
	c.Obfuscation = "rot13"
	c.Split = "production"
	c.Family = "not_a_family"
	errs := Validate([]Case{c})
	if len(errs) < 3 {
		t.Fatalf("expected obfuscation/split/family errors, got %v", errs)
	}
}
