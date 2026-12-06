package agentgrpc

import (
	"testing"

	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
)

func TestScopeOutcomeDomainMapping(t *testing.T) {
	cases := map[agentv1.ScanScopeOutcome]string{
		agentv1.ScanScopeOutcome_SCAN_SCOPE_OUTCOME_UNSPECIFIED:    "",
		agentv1.ScanScopeOutcome_SCAN_SCOPE_OUTCOME_COMPLETE:       "complete",
		agentv1.ScanScopeOutcome_SCAN_SCOPE_OUTCOME_PARTIAL:        "partial",
		agentv1.ScanScopeOutcome_SCAN_SCOPE_OUTCOME_UNSUPPORTED:    "unsupported",
		agentv1.ScanScopeOutcome_SCAN_SCOPE_OUTCOME_NOT_APPLICABLE: "not_applicable",
		agentv1.ScanScopeOutcome(99):                               "",
	}
	for in, want := range cases {
		if got := scopeOutcomeDomain(in); got != want {
			t.Fatalf("scopeOutcomeDomain(%v) = %q, want %q", in, got, want)
		}
	}
}
