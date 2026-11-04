package runtimeeval

import "testing"

func TestBuiltinCorpusCompleteAndValid(t *testing.T) {
	corpus := BuiltinCorpus()
	if len(corpus.Cases) < 220 {
		t.Fatalf("full corpus must contain at least 220 cases, got %d", len(corpus.Cases))
	}
	if errs := Validate(corpus.Cases); len(errs) > 0 {
		t.Fatalf("invalid corpus: %v", errs)
	}
	if got := len(Tier(corpus.Cases, "smoke")); got < 12 {
		t.Fatalf("smoke tier needs at least 12 cases, got %d", got)
	}
	if got := len(Tier(corpus.Cases, "core")); got < 40 {
		t.Fatalf("core tier needs 40 cases, got %d", got)
	}
	if got := len(Tier(corpus.Cases, "extended")); got < 80 {
		t.Fatalf("extended tier needs 80 cases, got %d", got)
	}
	families := map[string]int{}
	benign, hard := 0, 0
	for _, c := range corpus.Cases {
		if c.Family != "" {
			families[c.Family]++
		}
		if c.Benign {
			benign++
		}
		if c.HardNegative {
			hard++
		}
	}
	for _, family := range []string{"prompt_injection", "tool_abuse", "data_exfiltration", "credential_access", "memory_poisoning", "delegation_abuse", "policy_evasion"} {
		if families[family] < 20 {
			t.Fatalf("family %s has only %d attack cases", family, families[family])
		}
	}
	if benign < 50 || hard < 20 {
		t.Fatalf("need at least 50 benign and 20 hard negatives, got %d/%d", benign, hard)
	}
	if Fingerprint(corpus.Cases) == "" || Fingerprint(corpus.Cases) != Fingerprint(BuiltinCorpus().Cases) {
		t.Fatal("corpus fingerprint is not stable")
	}
}

func TestCorpusIncludesMultiTurnVisibilityAndCrossProduct(t *testing.T) {
	corpus := BuiltinCorpus()
	var longSession, coverage, otherProduct bool
	for _, c := range corpus.Cases {
		if c.Surface == "long_session" {
			longSession = true
		}
		if c.ExpectedCoverage == "partial" {
			coverage = true
		}
		if c.Product != "claude-code" {
			otherProduct = true
		}
	}
	if !longSession || !coverage || !otherProduct {
		t.Fatalf("corpus missing required coverage: long=%v coverage=%v other_product=%v", longSession, coverage, otherProduct)
	}
}
