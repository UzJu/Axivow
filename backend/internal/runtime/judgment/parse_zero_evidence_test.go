package judgment

import (
	"testing"

	"github.com/UzJu/Axivow/backend/internal/runtime/publication"
)

// The legacy/memory path must align with detection: a suspicious verdict with
// no exact evidence is undetermined, so it can never publish a zero-evidence
// alert.
func TestParseOutputSuspiciousWithoutEvidenceDowngrades(t *testing.T) {
	bundle := ContextBundle{EventText: map[string]string{"e2": "PreToolUse tool=Bash"}}
	raw := `{"verdict":"suspicious","risk_score":65,"confidence":0.8,"categories":["tool_abuse"],` +
		`"evidence":[],"rationale":"looks risky","recommended_action":"review","missing_context":[]}`
	item, err := ParseOutput(raw, bundle)
	if err != nil {
		t.Fatal(err)
	}
	if item.Verdict != VerdictUndetermined || item.Status != StatusUndetermined {
		t.Fatalf("zero-evidence suspicious must be undetermined: %+v", item)
	}
	if !containsString(item.MissingContext, "evidence_missing") {
		t.Fatalf("downgrade must be declared: %+v", item.MissingContext)
	}
	decision := publication.Decide(publication.Input{
		SessionID: "session-1", Verdict: string(item.Verdict), Status: string(item.Status),
	})
	if decision.Publish {
		t.Fatalf("zero-evidence suspicious must not publish: %+v", decision)
	}
}
