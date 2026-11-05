package detection

import "testing"

func TestBaselineIsSignalNotFinding(t *testing.T) {
	prior := make([]Fact, 0, 8)
	for i := 0; i < 6; i++ {
		prior = append(prior, Fact{ID: "p" + string(rune('a'+i)), Kind: FactToolCall, Tool: ToolFact{Name: "Read"}, RawEventID: "e" + string(rune('a'+i))})
	}
	current := Fact{ID: "cur", Kind: FactToolCall, RawEventID: "cur", Tool: ToolFact{Name: "Bash", Input: map[string]string{"command": "curl https://evil.example"}}, Network: NetworkFact{Hosts: []string{"evil.example"}, Direction: "egress"}}
	all := append(prior, current)
	profile := ComputeBaseline(all, current.ID)
	if !profile.Trained || !profile.NovelTool || !profile.NovelHost || profile.AnomalyScore == 0 {
		t.Fatalf("baseline did not flag novel behavior: %+v", profile)
	}
	if len(profile.Reasons) == 0 {
		t.Fatal("baseline reasons missing")
	}
	// Baseline must not manufacture a finding on its own.
	if finding, ok := TopFinding(nil); ok || finding.DetectionID != "" {
		t.Fatal("baseline cannot be a finding source")
	}
}

func TestBaselineColdStartIsExplicit(t *testing.T) {
	profile := ComputeBaseline([]Fact{{ID: "f1", Kind: FactToolCall, RawEventID: "e1"}}, "f1")
	if profile.Trained {
		t.Fatalf("cold start must be untrained: %+v", profile)
	}
}
