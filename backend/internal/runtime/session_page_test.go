package runtime

import "testing"

func TestSessionTraceProfileOnlySingleProfile(t *testing.T) {
	cases := []struct {
		product  string
		wantID   bool
		wantFid  bool
		profiles int
	}{
		{product: "claude-code", profiles: 2, wantID: false, wantFid: false},
		{product: "deepseek-harness", profiles: 2, wantID: false, wantFid: false},
		{product: "codex", profiles: 1, wantID: true, wantFid: true},
		{product: "unknown-product", profiles: 0, wantID: false, wantFid: false},
	}
	for _, tc := range cases {
		t.Run(tc.product, func(t *testing.T) {
			if got := len(ProfilesFor(tc.product)); got != tc.profiles {
				t.Fatalf("ProfilesFor(%q) = %d 个，期望 %d", tc.product, got, tc.profiles)
			}
			id, fidelity := SessionTraceProfile(tc.product)
			if (id != "") != tc.wantID || (fidelity != "") != tc.wantFid {
				t.Fatalf("SessionTraceProfile(%q) = %q/%q，期望空=%v", tc.product, id, fidelity, !tc.wantID)
			}
			if tc.wantID && fidelity != ProfilesFor(tc.product)[0].Fidelity {
				t.Fatalf("fidelity = %q，期望 %q", fidelity, ProfilesFor(tc.product)[0].Fidelity)
			}
			if tc.wantID && id != ProfilesFor(tc.product)[0].ID {
				t.Fatalf("profile_id = %q，期望 %q", id, ProfilesFor(tc.product)[0].ID)
			}
		})
	}
}
