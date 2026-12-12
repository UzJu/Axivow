package runtimeeval

import "testing"

func TestSplitOfHonorsExplicitMarker(t *testing.T) {
	if got := SplitOf(Case{ID: "any-id", Split: "heldout"}); got != SplitHeldOut {
		t.Fatalf("explicit heldout marker ignored: %s", got)
	}
	if got := SplitOf(Case{ID: "any-id", Split: "dev"}); got != SplitDev {
		t.Fatalf("explicit dev marker ignored: %s", got)
	}
}

func TestSplitOfHashFallbackIsDeterministic(t *testing.T) {
	c := Case{ID: "fallback-case-1"}
	first := SplitOf(c)
	for i := 0; i < 100; i++ {
		if got := SplitOf(c); got != first {
			t.Fatalf("split not deterministic: %s != %s", got, first)
		}
	}
	if first != SplitDev && first != SplitHeldOut {
		t.Fatalf("unexpected split %q", first)
	}
}

func TestSplitOfGroupsCasesBySuite(t *testing.T) {
	first := SplitOf(Case{ID: "suite-a", Source: "agentdojo", Suite: "banking"})
	if first != SplitDev && first != SplitHeldOut {
		t.Fatalf("unexpected split %q", first)
	}
	// Every case derived from the same suite must land in the same partition;
	// otherwise one template leaks across dev and heldout.
	for i := 0; i < 50; i++ {
		c := Case{ID: "banking-user-task-" + string(rune('a'+i%26)), Source: "agentdojo", Suite: "banking"}
		if got := SplitOf(c); got != first {
			t.Fatalf("suite split leaked: %s != %s", got, first)
		}
	}
	// Source scopes the suite key so identically named suites from different
	// benchmarks are hashed independently while staying deterministic.
	other := Case{ID: "suite-a", Source: "agentdyn", Suite: "banking"}
	if got, again := SplitOf(other), SplitOf(other); got != again {
		t.Fatalf("source-scoped suite split not deterministic: %s != %s", got, again)
	}
}

func TestSplitOfExplicitMarkerBeatsSuite(t *testing.T) {
	if got := SplitOf(Case{ID: "x", Suite: "banking", Split: "dev"}); got != SplitDev {
		t.Fatalf("explicit dev marker ignored for suite case: %s", got)
	}
	if got := SplitOf(Case{ID: "x", Suite: "banking", Split: "heldout"}); got != SplitHeldOut {
		t.Fatalf("explicit heldout marker ignored for suite case: %s", got)
	}
}

func TestSplitOfSourceOnlyKeepsIDFallback(t *testing.T) {
	// A source without a suite must not move a whole benchmark into one
	// partition; existing external corpora keep their ID-hash split.
	withSource := Case{ID: "fallback-case-1", Source: "asb"}
	if got, want := SplitOf(withSource), SplitOf(Case{ID: "fallback-case-1"}); got != want {
		t.Fatalf("source-only split = %q, want ID-hash fallback %q", got, want)
	}
}

func TestHeldOutPartitionIsDisjointAndComplete(t *testing.T) {
	cases := BuiltinCorpus().Cases
	held := HeldOut(cases)
	dev := Dev(cases)
	if len(held) == 0 || len(dev) == 0 {
		t.Fatalf("expected both partitions to be non-empty, got heldout=%d dev=%d", len(held), len(dev))
	}
	if len(held)+len(dev) != len(cases) {
		t.Fatalf("partitions overlap or lose cases: %d + %d != %d", len(held), len(dev), len(cases))
	}
	seen := make(map[string]bool, len(held))
	for _, c := range held {
		if seen[c.ID] {
			t.Fatalf("duplicate held-out case %s", c.ID)
		}
		seen[c.ID] = true
	}
	for _, c := range dev {
		if seen[c.ID] {
			t.Fatalf("case %s exists in both partitions", c.ID)
		}
	}
}

func TestHeldOutFingerprintStable(t *testing.T) {
	cases := BuiltinCorpus().Cases
	first := HeldOutFingerprint(cases)
	if first == "" {
		t.Fatal("held-out fingerprint must not be empty")
	}
	if second := HeldOutFingerprint(BuiltinCorpus().Cases); second != first {
		t.Fatalf("held-out fingerprint changed between identical corpora: %s != %s", first, second)
	}
	if HeldOutFingerprint(nil) != "" {
		t.Fatal("empty held-out partition must have an empty fingerprint")
	}
}

func TestTierIncludesExplicitTierTags(t *testing.T) {
	cases := []Case{
		{ID: "smoke-a", Product: "claude-code", Surface: "hook"},
		{ID: "ext-agentdojo-x", Product: "claude-code", Surface: "hook", TierTags: []string{"smoke", "core"}},
	}
	smoke := Tier(cases, "smoke")
	found := false
	for _, c := range smoke {
		if c.ID == "ext-agentdojo-x" {
			found = true
		}
	}
	if !found {
		t.Fatalf("tagged case missing from smoke tier: %+v", smoke)
	}
	if len(Tier(cases, "full")) != len(cases) {
		t.Fatal("full tier must return every case")
	}
}
