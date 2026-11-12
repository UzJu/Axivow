package inspect

import (
	"testing"

	"github.com/UzJu/Axivow/backend/internal/dlp"
)

func TestHasBlock(t *testing.T) {
	detectors := []dlp.Detector{
		{Category: "pii.phone_cn", Name: "phone", Pattern: `\b1[3-9]\d{9}\b`, Validator: "phone_digits", Enabled: true},
	}
	compile := func(t *testing.T, rules ...Rule) *Compiled {
		t.Helper()
		c, err := Compile(detectors, rules)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}

	var nilCompiled *Compiled
	if nilCompiled.HasBlock("response") {
		t.Fatal("nil Compiled must not report a block rule")
	}

	alert := compile(t, Rule{ID: "r1", Detector: "pii.phone_cn", Direction: "response", Action: "alert"})
	if alert.HasBlock("response") {
		t.Fatal("alert rule must not be a block rule")
	}

	observe := compile(t, Rule{ID: "r1", Detector: "pii.phone_cn", Direction: "response", Action: "block", Mode: "observe"})
	if observe.HasBlock("response") {
		t.Fatal("observe-mode block must not count as an enforceable block")
	}

	block := compile(t, Rule{ID: "r1", Detector: "pii.phone_cn", Direction: "response", Action: "block"})
	if !block.HasBlock("response") {
		t.Fatal("response block rule not detected")
	}
	if block.HasBlock("request") {
		t.Fatal("request direction must not inherit the response block rule")
	}
}
