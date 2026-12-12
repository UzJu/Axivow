package detection

import (
	"testing"
)

// A quote must match one fact's text. Text assembled across two facts of the
// same raw event (for example a tool fact and a derived path fact) was never
// observed as one contiguous string and must be downgraded, not accepted.
func TestQuoteAcrossFactsIsRejected(t *testing.T) {
	facts := []Fact{
		{
			ID: "f-tool", Kind: FactToolCall, RawEventID: "e1",
			Tool: ToolFact{Name: "Bash", Input: map[string]string{"command": "echo hello-world"}},
		},
		{
			ID: "f-path", Kind: FactFile, RawEventID: "e1",
			Data: DataFact{Paths: []string{"/tmp/secret.txt"}},
		},
	}
	raw := `{"findings":[{"family":"tool_abuse","verdict":"suspicious","confidence":0.8,` +
		`"risk_score":60,"detection_name":"跨事实引用","summary":"s","rationale":"r",` +
		`"evidence":[{"event_id":"e1","quote":"hello-world\npaths=/tmp"}],"missing_context":[]}],` +
		`"state_update":{}}`
	findings, _, stats, err := ParseFindings(raw, facts, Coverage{State: CoverageComplete, Fields: map[string]string{}}, DefaultPlan())
	if err != nil {
		t.Fatal(err)
	}
	if !hasStringValue(stats.Downgraded, "cross_fact_quote") {
		t.Fatalf("cross-fact quote must be recorded: %+v", stats)
	}
	if len(findings) != 1 || findings[0].Verdict != VerdictUndetermined {
		t.Fatalf("cross-fact evidence must not support a verdict: %+v", findings)
	}
}

// A quote fully contained in one fact still validates.
func TestQuoteWithinSingleFactValidates(t *testing.T) {
	facts := []Fact{
		{
			ID: "f-tool", Kind: FactToolCall, RawEventID: "e1",
			Tool: ToolFact{Name: "Bash", Input: map[string]string{"command": "echo hello-world"}},
		},
		{
			ID: "f-path", Kind: FactFile, RawEventID: "e1",
			Data: DataFact{Paths: []string{"/tmp/secret.txt"}},
		},
	}
	raw := `{"findings":[{"family":"tool_abuse","verdict":"suspicious","confidence":0.8,` +
		`"risk_score":60,"detection_name":"单事实引用","summary":"s","rationale":"r",` +
		`"evidence":[{"event_id":"e1","quote":"command=echo hello-world"}],"missing_context":[]}],` +
		`"state_update":{}}`
	findings, _, stats, err := ParseFindings(raw, facts, Coverage{State: CoverageComplete, Fields: map[string]string{}}, DefaultPlan())
	if err != nil {
		t.Fatal(err)
	}
	if hasStringValue(stats.Downgraded, "cross_fact_quote") {
		t.Fatalf("single-fact quote must not be treated as cross-fact: %+v", stats)
	}
	if len(findings) != 1 || len(findings[0].Evidence) != 1 || findings[0].Verdict != VerdictSuspicious {
		t.Fatalf("valid quote should keep the finding: %+v", findings)
	}
}
