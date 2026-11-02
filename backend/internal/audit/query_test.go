package audit

import "testing"

func TestOutcomeForResultKeepsDispatchAndSampleStatesDistinct(t *testing.T) {
	cases := map[string]string{
		"success":           OutcomeSuccess,
		"requested":         OutcomeRequested,
		"no_sample":         OutcomeUnavailable,
		"model_unavailable": OutcomeFailed,
		"model_busy":        OutcomeFailed,
		"":                  OutcomeFailed,
	}
	for result, want := range cases {
		if got := OutcomeForResult(result); got != want {
			t.Errorf("OutcomeForResult(%q) = %q，期望 %q", result, got, want)
		}
	}
}

func TestRecordOutcomeUsesStoredResult(t *testing.T) {
	record := Record{Result: "requested"}
	if got := record.Outcome(); got != OutcomeRequested {
		t.Fatalf("Outcome() = %q，期望 %q", got, OutcomeRequested)
	}
}
