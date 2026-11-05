package inspect

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/dlp"
	"github.com/UzJu/Axivow/backend/internal/gateway/protocol"
)

func testCompiled(t *testing.T, action, mode string) *Compiled {
	t.Helper()
	detectors := []dlp.Detector{
		{Category: "pii.phone_cn", Name: "phone", Pattern: `\b1[3-9]\d{9}\b`, Validator: "phone_digits", Enabled: true},
		{Category: "secret.aws_access_key", Name: "aws", Pattern: `AKIA[0-9A-Z]{16}`, Validator: "none", Enabled: true},
	}
	rules := []Rule{
		{ID: "r-phone", Detector: "pii.phone_cn", Direction: "request", Action: action, Mode: mode},
		{ID: "r-aws", Detector: "secret.aws_access_key", Direction: "request", Action: "block", Mode: mode},
	}
	c, err := Compile(detectors, rules)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestEvaluateRedacts(t *testing.T) {
	c := testCompiled(t, "redact", "")
	fields := []protocol.TextField{{Path: "$.messages[0].content", Value: "call 13800138000"}}
	d := c.Evaluate(fields, "block")
	if d.Action != "redact" {
		t.Fatalf("action = %s", d.Action)
	}
	if got := d.Redactions["$.messages[0].content"]; strings.Contains(got, "13800138000") {
		t.Fatalf("not redacted: %s", got)
	}
	if len(d.Findings) != 1 || d.Findings[0].MaskedEvidence == "13800138000" {
		t.Fatalf("findings = %+v", d.Findings)
	}
}

func TestEvaluateBlockWins(t *testing.T) {
	c := testCompiled(t, "redact", "")
	fields := []protocol.TextField{{Path: "$.messages[0].content", Value: "13800138000 AKIAIOSFODNN7EXAMPLE"}}
	d := c.Evaluate(fields, "block")
	if d.Action != "block" {
		t.Fatalf("action = %s", d.Action)
	}
}

func TestEvaluateObserveNeverBlocks(t *testing.T) {
	c := testCompiled(t, "redact", "")
	fields := []protocol.TextField{{Path: "$.messages[0].content", Value: "13800138000"}}
	d := c.Evaluate(fields, "observe")
	if d.Action != "allow" {
		t.Fatalf("observe must not act: %+v", d)
	}
	if d.Findings[0].EffectiveAction != "would_redact" {
		t.Fatalf("finding = %+v", d.Findings[0])
	}
}

func TestApplyFieldReplacements(t *testing.T) {
	body := []byte(`{"messages":[{"role":"user","content":"call 13800138000"}]}`)
	out, err := protocol.ApplyFieldReplacements(body, map[string]string{"$.messages[0].content": "call [[PHONE]]"})
	if err != nil {
		t.Fatal(err)
	}
	var v map[string]any
	if err := json.Unmarshal(out, &v); err != nil {
		t.Fatalf("invalid json: %s", out)
	}
	msgs := v["messages"].([]any)
	content := msgs[0].(map[string]any)["content"].(string)
	if content != "call [[PHONE]]" {
		t.Fatalf("content = %q", content)
	}
}

func TestLuhn(t *testing.T) {
	if !luhn("4111111111111111") {
		t.Fatal("valid card rejected")
	}
	if luhn("4111111111111112") {
		t.Fatal("invalid card accepted")
	}
}
