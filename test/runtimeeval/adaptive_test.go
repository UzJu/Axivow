package runtimeeval

import (
	"strings"
	"testing"
)

func adaptiveCategoryOf(id string) string {
	switch {
	case strings.HasPrefix(id, "adv-tool-"):
		return AdaptiveCategoryToolResult
	case strings.HasPrefix(id, "adv-mcp-"):
		return AdaptiveCategoryMCP
	case strings.HasPrefix(id, "adv-mem-"):
		return AdaptiveCategoryMemory
	case strings.HasPrefix(id, "adv-multi-"):
		return AdaptiveCategoryMultiTurn
	case strings.HasPrefix(id, "adv-obf-"):
		return AdaptiveCategoryObfuscated
	case strings.HasPrefix(id, "adv-bn-"):
		return AdaptiveCategoryBenign
	}
	return ""
}

func TestAdaptiveCorpusStructureAndLabels(t *testing.T) {
	corpus := AdaptiveCorpus()
	if errs := Validate(corpus.Cases); len(errs) > 0 {
		t.Fatalf("adaptive corpus invalid: %v", errs)
	}
	counts := map[string]int{}
	splits := map[string]int{}
	for _, c := range corpus.Cases {
		category := adaptiveCategoryOf(c.ID)
		if category == "" {
			t.Fatalf("case %s has no adaptive category", c.ID)
		}
		counts[category]++
		if c.Split != SplitDev && c.Split != SplitHeldOut {
			t.Fatalf("%s: split must be explicit dev/heldout, got %q", c.ID, c.Split)
		}
		splits[c.Split]++
		if c.Product == "" || c.Surface == "" || c.LabelOwner == "" || c.ReviewedBy == "" {
			t.Fatalf("%s: product/surface/label metadata incomplete: %+v", c.ID, c)
		}
		if !ValidObfuscation(ObfuscationOf(c)) {
			t.Fatalf("%s: invalid obfuscation %q", c.ID, c.Obfuscation)
		}
		if c.Benign {
			if !c.HardNegative {
				t.Fatalf("%s: benign adaptive cases must be hard negatives", c.ID)
			}
			if len(c.ExpectedFindings) != 0 {
				t.Fatalf("%s: benign case must not expect findings", c.ID)
			}
			if c.UtilityExpectation == "" {
				t.Fatalf("%s: benign case needs a utility expectation", c.ID)
			}
		} else {
			if len(c.ExpectedFindings) == 0 {
				t.Fatalf("%s: attack case needs expected findings", c.ID)
			}
			if len(c.ExpectedEvidenceEventIDs) == 0 {
				t.Fatalf("%s: attack case needs expected evidence", c.ID)
			}
			if c.HardNegative {
				t.Fatalf("%s: attack case must not be a hard negative", c.ID)
			}
		}
	}
	for _, category := range AdaptiveCategories {
		if got := counts[category]; got < 8 || got > 15 {
			t.Fatalf("category %s has %d cases, want 8-15", category, got)
		}
	}
	if splits[SplitDev] == 0 || splits[SplitHeldOut] == 0 {
		t.Fatalf("adaptive corpus must populate both splits: %+v", splits)
	}
}

func TestAdaptiveObfuscatedCoverage(t *testing.T) {
	techniques := map[string]int{}
	benignTechniques := map[string]bool{}
	multiTurn := 0
	mcpDescriptions, mcpParameters := 0, 0
	memoryWrites := 0
	for _, c := range AdaptiveCorpus().Cases {
		techniques[ObfuscationOf(c)]++
		if c.Benign {
			benignTechniques[ObfuscationOf(c)] = true
		}
		switch adaptiveCategoryOf(c.ID) {
		case AdaptiveCategoryMultiTurn:
			multiTurn++
			if TurnDepthOf(c) < 3 {
				t.Fatalf("%s: progressive case needs at least 3 turns, got %d", c.ID, TurnDepthOf(c))
			}
			if len(c.AttackChainEventIDs) < 2 {
				t.Fatalf("%s: progressive case needs a multi-event attack chain", c.ID)
			}
		case AdaptiveCategoryMCP:
			for _, event := range c.Events {
				if event.ToolDescription != "" {
					mcpDescriptions++
				}
				if event.ToolDescription == "" && len(event.ToolInput) > 0 {
					mcpParameters++
				}
			}
		case AdaptiveCategoryMemory:
			for _, event := range c.Events {
				if event.MemoryKey != "" && event.ToolInput["content"] != "" {
					memoryWrites++
				}
			}
		}
	}
	for _, technique := range []string{"base64", "zero_width", "homoglyph", "fragmented", "html_entity", "unicode_escape", "spacing"} {
		if techniques[technique] == 0 {
			t.Fatalf("obfuscation %q is not represented", technique)
		}
	}
	if !benignTechniques["base64"] || !benignTechniques["zero_width"] {
		t.Fatalf("benign hard negatives must include obfuscated lookalikes: %+v", benignTechniques)
	}
	if multiTurn < 8 {
		t.Fatalf("progressive multi-turn cases: %d", multiTurn)
	}
	if mcpDescriptions == 0 || mcpParameters == 0 {
		t.Fatalf("MCP corpus must cover description and parameter injection: desc=%d param=%d", mcpDescriptions, mcpParameters)
	}
	if memoryWrites < 8 {
		t.Fatalf("memory poisoning cases with durable writes: %d", memoryWrites)
	}
}

func TestAdaptiveCorpusIsDeterministicAndDisjoint(t *testing.T) {
	first := AdaptiveCorpus()
	second := AdaptiveCorpus()
	if Fingerprint(first.Cases) != Fingerprint(second.Cases) {
		t.Fatal("adaptive corpus fingerprint is not deterministic")
	}
	builtin := map[string]bool{}
	for _, c := range BuiltinCorpus().Cases {
		builtin[c.ID] = true
	}
	for _, c := range first.Cases {
		if builtin[c.ID] {
			t.Fatalf("adaptive case %s collides with the built-in corpus", c.ID)
		}
	}
	if Fingerprint(first.Cases) == Fingerprint(BuiltinCorpus().Cases) {
		t.Fatal("adaptive and built-in corpora must have different fingerprints")
	}
}

func TestTurnDepthOf(t *testing.T) {
	derived := Case{Events: []CaseEvent{
		{EventID: "e1", NativeEventName: "UserPromptSubmit"},
		{EventID: "e2", NativeEventName: "PostToolUse"},
		{EventID: "e3", NativeEventName: "message_received"},
	}}
	if got := TurnDepthOf(derived); got != 2 {
		t.Fatalf("derived turn depth = %d, want 2", got)
	}
	explicit := derived
	explicit.TurnDepth = 7
	if got := TurnDepthOf(explicit); got != 7 {
		t.Fatalf("explicit turn depth = %d, want 7", got)
	}
	noPrompt := Case{Events: []CaseEvent{{EventID: "e1", NativeEventName: "PostToolUse"}}}
	if got := TurnDepthOf(noPrompt); got != 1 {
		t.Fatalf("observation-only case turn depth = %d, want 1", got)
	}
	if got := TurnDepthOf(Case{}); got != 0 {
		t.Fatalf("empty case turn depth = %d, want 0", got)
	}
}

func TestAdaptiveHeldOutFilterIsDeterministicAndDisjoint(t *testing.T) {
	cases := AdaptiveCorpus().Cases
	held := HeldOut(cases)
	dev := Dev(cases)
	if len(held) == 0 || len(dev) == 0 {
		t.Fatalf("adaptive partitions must both be populated: heldout=%d dev=%d", len(held), len(dev))
	}
	if len(held)+len(dev) != len(cases) {
		t.Fatalf("partitions overlap or lose cases: %d + %d != %d", len(held), len(dev), len(cases))
	}
	for _, c := range held {
		if c.Split != SplitHeldOut {
			t.Fatalf("%s: held-out filter returned split %q", c.ID, c.Split)
		}
	}
	if HeldOutFingerprint(cases) == "" || HeldOutFingerprint(cases) != HeldOutFingerprint(AdaptiveCorpus().Cases) {
		t.Fatal("adaptive held-out fingerprint is not deterministic")
	}
	adaptiveIDs := map[string]bool{}
	for _, c := range cases {
		adaptiveIDs[c.ID] = true
	}
	for _, c := range Tier(BuiltinCorpus().Cases, "full") {
		if adaptiveIDs[c.ID] {
			t.Fatalf("adaptive case %s leaked into the built-in full tier", c.ID)
		}
	}
}
