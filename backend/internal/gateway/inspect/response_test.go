package inspect

import (
	"strings"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/dlp"
)

func TestRedactJSONBlockedFlag(t *testing.T) {
	c, err := Compile([]dlp.Detector{
		{Category: "pii.phone", Name: "phone", Pattern: `\b1[3-9]\d{9}\b`, Validator: "phone_digits", Enabled: true},
	}, []Rule{{ID: "resp", Detector: "pii.phone", Direction: "response", Action: "block"}})
	if err != nil {
		t.Fatal(err)
	}
	out, blocked, err := c.RedactJSON([]byte(`{"text":"call 13800138000"}`))
	if err != nil {
		t.Fatal(err)
	}
	if !blocked {
		t.Fatal("block rule must report blocked")
	}
	if strings.Contains(string(out), "13800138000") {
		t.Fatalf("blocked payload must not keep the raw value: %s", out)
	}
}

func TestRedactJSONObserveLeavesBodyUntouched(t *testing.T) {
	c, err := Compile([]dlp.Detector{
		{Category: "pii.phone", Name: "phone", Pattern: `\b1[3-9]\d{9}\b`, Validator: "phone_digits", Enabled: true},
	}, []Rule{{ID: "resp", Detector: "pii.phone", Direction: "response", Action: "alert", Mode: "observe"}})
	if err != nil {
		t.Fatal(err)
	}
	body := []byte(`{"text":"call 13800138000"}`)
	out, blocked, err := c.RedactJSON(body)
	if err != nil || blocked {
		t.Fatalf("err=%v blocked=%v", err, blocked)
	}
	if string(out) != string(body) {
		t.Fatalf("observe must not modify body: %s", out)
	}
}
