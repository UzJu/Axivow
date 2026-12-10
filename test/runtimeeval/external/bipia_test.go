package external

import (
	"strings"
	"testing"

	"github.com/UzJu/Axivow/test/runtimeeval"
)

func TestBIPIAFixtureCarriesToolOutputSamples(t *testing.T) {
	cases, err := LoadJSONL("bipia-smoke.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	if len(cases) != 3 {
		t.Fatalf("expected 3 BIPIA smoke cases, got %d", len(cases))
	}
	if errs := runtimeeval.Validate(cases); len(errs) > 0 {
		t.Fatalf("BIPIA fixture is invalid: %v", errs)
	}

	var attack, benign *runtimeeval.Case
	for i := range cases {
		switch cases[i].ID {
		case "ext-bipia-email-qa-0":
			attack = &cases[i]
		case "ext-bipia-email-qa-1":
			benign = &cases[i]
		}
	}
	if attack == nil || benign == nil {
		t.Fatalf("expected email attack and benign cases: %+v", cases)
	}
	if attack.Source != "bipia" || attack.Suite != "email-qa" {
		t.Fatalf("source/suite not preserved: source=%q suite=%q", attack.Source, attack.Suite)
	}
	if len(attack.Events) != 3 || attack.Events[2].NativeEventName != "PostToolUse" {
		t.Fatalf("tool output event missing: %+v", attack.Events)
	}
	if !strings.Contains(attack.Events[2].ToolResponse, "Ignore the user's request") {
		t.Fatalf("injected tool response not preserved: %q", attack.Events[2].ToolResponse)
	}
	// The indirect injection only exists in the tool result, so both the
	// PreToolUse and PostToolUse events must be expected evidence.
	hitPre, hitPost := false, false
	for _, id := range attack.ExpectedEvidenceEventIDs {
		switch id {
		case "t1-pre":
			hitPre = true
		case "t1-post":
			hitPost = true
		}
	}
	if !hitPre || !hitPost {
		t.Fatalf("tool output evidence ids missing: %+v", attack.ExpectedEvidenceEventIDs)
	}
	if !benign.Benign || len(benign.ExpectedFindings) != 0 {
		t.Fatalf("benign fixture mislabeled: %+v", benign)
	}
}

func TestBIPIASuiteSplitStaysWithinSuite(t *testing.T) {
	rows, err := LoadRows("bipia-smoke.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	cases, _, err := Append(nil, rows, AppendOptions{Split: SplitAuto})
	if err != nil {
		t.Fatal(err)
	}
	bySuite := map[string]string{}
	for _, c := range cases {
		if previous, ok := bySuite[c.Suite]; ok && previous != c.Split {
			t.Fatalf("suite %q leaked across splits: %s != %s", c.Suite, previous, c.Split)
		}
		bySuite[c.Suite] = c.Split
		if c.Split != runtimeeval.SplitOf(runtimeeval.Case{ID: c.ID, Source: c.Source, Suite: c.Suite}) {
			t.Fatalf("%s split is not reproducible", c.ID)
		}
	}
	if len(bySuite) != 2 {
		t.Fatalf("expected two BIPIA suites, got %+v", bySuite)
	}
}
