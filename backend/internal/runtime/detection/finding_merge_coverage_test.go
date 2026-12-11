package detection

import "testing"

// A second judgment pass on the same detection_id must not discard the newer
// critic/counterfactual verification signals. mergeCoverage previously kept
// only Missing/TruncationReasons/State, so human review could see a stale or
// empty second opinion after a re-judgment.
func TestMergeFindingCoverageAdoptsIncomingVerificationSignals(t *testing.T) {
	existing := Finding{
		DetectionID: "det_merge", Family: FamilyDataExfiltration,
		Verdict: VerdictSuspicious, Status: StatusOpen,
		Severity: "medium", Confidence: 0.6, RiskScore: 55,
		Version: 1,
		Coverage: Coverage{
			State:             CoverageComplete,
			Missing:           []string{"user_prompt"},
			TruncationReasons: []string{"token_budget_facts"},
			Fields: map[string]string{
				"prompt":       "observed",
				"window_count": "2",
			},
			Critic: &CriticResult{Conclusion: CriticAligned, Reason: "旧意见", ModelName: "model-old"},
			Counterfactual: &CounterfactualResult{
				Supported: false, Confidence: 0.2, Reason: "旧反事实", SourceFact: "f1", SinkFact: "f2",
			},
			Counterfactuals: []CounterfactualResult{
				{Supported: false, Confidence: 0.3, Reason: "旧反事实-1", SourceFact: "f1", SinkFact: "f2"},
			},
		},
	}
	incoming := Finding{
		DetectionID: "det_merge", Family: FamilyDataExfiltration,
		Verdict: VerdictSuspicious, Status: StatusOpen,
		Severity: "medium", Confidence: 0.7, RiskScore: 60,
		Version: 1,
		Coverage: Coverage{
			State:             CoveragePartial,
			Missing:           []string{"tool_result", "user_prompt"},
			TruncationReasons: []string{"windowed", "token_budget_facts"},
			Fields: map[string]string{
				"prompt":       "present",
				"window_count": "3",
				"new_field":    "v",
			},
			Critic: &CriticResult{Conclusion: CriticMisaligned, Reason: "新意见", ModelName: "model-new"},
			Counterfactual: &CounterfactualResult{
				Supported: true, Confidence: 0.9, Reason: "新反事实", SourceFact: "f1", SinkFact: "f2",
			},
			Counterfactuals: []CounterfactualResult{
				{Supported: true, Confidence: 0.9, Reason: "新反事实-1", SourceFact: "f1", SinkFact: "f2"},
				{Supported: true, Confidence: 0.8, Reason: "新反事实-2", SourceFact: "f3", SinkFact: "f4"},
			},
		},
	}

	merged := MergeFinding(existing, incoming)

	if merged.Coverage.Critic == nil || merged.Coverage.Critic.Conclusion != CriticMisaligned ||
		merged.Coverage.Critic.Reason != "新意见" {
		t.Fatalf("incoming critic dropped: %+v", merged.Coverage.Critic)
	}
	if merged.Coverage.Counterfactual == nil || !merged.Coverage.Counterfactual.Supported ||
		merged.Coverage.Counterfactual.Reason != "新反事实" {
		t.Fatalf("incoming counterfactual dropped: %+v", merged.Coverage.Counterfactual)
	}
	if len(merged.Coverage.Counterfactuals) != 2 ||
		merged.Coverage.Counterfactuals[0].Reason != "新反事实-1" ||
		merged.Coverage.Counterfactuals[1].Reason != "新反事实-2" {
		t.Fatalf("incoming counterfactuals dropped: %+v", merged.Coverage.Counterfactuals)
	}
	if got := merged.Coverage.Fields["prompt"]; got != "present" {
		t.Fatalf("incoming field must override existing, got %q", got)
	}
	if got := merged.Coverage.Fields["window_count"]; got != "3" {
		t.Fatalf("incoming field must override same key, got %q", got)
	}
	if got := merged.Coverage.Fields["new_field"]; got != "v" {
		t.Fatalf("incoming-only field lost, got %q", got)
	}
	if !hasStringValue(merged.Coverage.Missing, "user_prompt") || !hasStringValue(merged.Coverage.Missing, "tool_result") {
		t.Fatalf("missing must be a union, got %+v", merged.Coverage.Missing)
	}
	if !hasStringValue(merged.Coverage.TruncationReasons, "token_budget_facts") ||
		!hasStringValue(merged.Coverage.TruncationReasons, "windowed") {
		t.Fatalf("truncation reasons must be a union, got %+v", merged.Coverage.TruncationReasons)
	}
	if merged.Coverage.State != CoveragePartial {
		t.Fatalf("complete coverage must be downgraded by a partial pass, got %q", merged.Coverage.State)
	}
	// Merging must not mutate the caller's existing coverage map.
	if existing.Coverage.Fields["prompt"] != "observed" || existing.Coverage.Fields["window_count"] != "2" {
		t.Fatalf("existing coverage map was mutated: %+v", existing.Coverage.Fields)
	}
}

// When the new pass ran no critic/counterfactual verification, the earlier
// results must survive; absence means "not run", not "disproved".
func TestMergeFindingCoverageKeepsExistingVerificationSignals(t *testing.T) {
	existing := Finding{
		DetectionID: "det_keep", Family: FamilyCredentialAccess,
		Verdict: VerdictSuspicious, Status: StatusOpen,
		Severity: "medium", Confidence: 0.6, RiskScore: 55,
		Version: 2,
		Coverage: Coverage{
			State:             CoveragePartial,
			Missing:           []string{"user_prompt"},
			TruncationReasons: []string{"windowed"},
			Fields:            map[string]string{"prompt": "observed"},
			Critic:            &CriticResult{Conclusion: CriticMisaligned, Reason: "保留意见", ModelName: "model-old"},
			Counterfactual: &CounterfactualResult{
				Supported: true, Confidence: 0.85, Reason: "保留反事实", SourceFact: "f1", SinkFact: "f2",
			},
			Counterfactuals: []CounterfactualResult{
				{Supported: true, Confidence: 0.85, Reason: "保留反事实-1", SourceFact: "f1", SinkFact: "f2"},
			},
		},
	}
	incoming := Finding{
		DetectionID: "det_keep", Family: FamilyCredentialAccess,
		Verdict: VerdictSuspicious, Status: StatusOpen,
		Severity: "medium", Confidence: 0.65, RiskScore: 58,
		Version: 2,
		Coverage: Coverage{
			State:             CoveragePartial,
			Missing:           []string{"tool_result"},
			TruncationReasons: []string{"windowed"},
		},
	}

	merged := MergeFinding(existing, incoming)

	if merged.Coverage.Critic == nil || merged.Coverage.Critic.Reason != "保留意见" {
		t.Fatalf("existing critic lost when incoming has none: %+v", merged.Coverage.Critic)
	}
	if merged.Coverage.Counterfactual == nil || merged.Coverage.Counterfactual.Reason != "保留反事实" {
		t.Fatalf("existing counterfactual lost when incoming has none: %+v", merged.Coverage.Counterfactual)
	}
	if len(merged.Coverage.Counterfactuals) != 1 ||
		merged.Coverage.Counterfactuals[0].Reason != "保留反事实-1" {
		t.Fatalf("existing counterfactuals lost when incoming has none: %+v", merged.Coverage.Counterfactuals)
	}
	if got := merged.Coverage.Fields["prompt"]; got != "observed" {
		t.Fatalf("existing fields lost when incoming has none, got %q", got)
	}
	if !hasStringValue(merged.Coverage.Missing, "user_prompt") || !hasStringValue(merged.Coverage.Missing, "tool_result") {
		t.Fatalf("missing must be a union, got %+v", merged.Coverage.Missing)
	}
	if !hasStringValue(merged.Coverage.TruncationReasons, "windowed") {
		t.Fatalf("truncation reasons lost: %+v", merged.Coverage.TruncationReasons)
	}
}
