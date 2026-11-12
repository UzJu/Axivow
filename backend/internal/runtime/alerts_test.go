package runtime

import "testing"

func TestFindingStatusForAlertTriage(t *testing.T) {
	cases := []struct {
		status          AlertStatus
		wantStatus      string
		wantOverwrite   bool
		wantSynchronize bool
	}{
		{AlertFalsePositive, "false_positive", true, true},
		{AlertResolved, "confirmed", false, true},
		{AlertAcceptedRisk, "confirmed", false, true},
		{AlertTriaged, "", false, false},
		{AlertRemediationRequested, "", false, false},
		{AlertOpen, "", false, false},
		{AlertStatus("bogus"), "", false, false},
	}
	for _, tc := range cases {
		gotStatus, gotOverwrite, gotOK := FindingStatusForAlertTriage(tc.status)
		if gotStatus != tc.wantStatus || gotOverwrite != tc.wantOverwrite || gotOK != tc.wantSynchronize {
			t.Fatalf("FindingStatusForAlertTriage(%q) = (%q, %v, %v)，期望 (%q, %v, %v)",
				tc.status, gotStatus, gotOverwrite, gotOK,
				tc.wantStatus, tc.wantOverwrite, tc.wantSynchronize)
		}
	}
}

func TestAlertStatusForFindingTriage(t *testing.T) {
	cases := []struct {
		status     string
		wantStatus AlertStatus
		wantOK     bool
	}{
		{"false_positive", AlertFalsePositive, true},
		{"confirmed", AlertResolved, true},
		{"open", "", false},
		{"needs_review", "", false},
		{"insufficient_context", "", false},
		{"conflict", "", false},
		{"bogus", "", false},
	}
	for _, tc := range cases {
		gotStatus, gotOK := AlertStatusForFindingTriage(tc.status)
		if gotStatus != tc.wantStatus || gotOK != tc.wantOK {
			t.Fatalf("AlertStatusForFindingTriage(%q) = (%q, %v)，期望 (%q, %v)",
				tc.status, gotStatus, gotOK, tc.wantStatus, tc.wantOK)
		}
	}
}
