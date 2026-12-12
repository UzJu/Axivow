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

// A rule's own observe mode must behave exactly like the global policy observe
// mode: report would_* only, never block or rewrite the payload.
func TestEvaluatePerRuleObserveNeverActs(t *testing.T) {
	for _, action := range []string{"block", "redact"} {
		t.Run(action, func(t *testing.T) {
			c := testCompiled(t, action, "observe")
			fields := []protocol.TextField{{Path: "$.messages[0].content", Value: "call 13800138000"}}
			d := c.Evaluate(fields, "block")
			if d.Action != "allow" {
				t.Fatalf("per-rule observe 不得执行动作: action=%s", d.Action)
			}
			if len(d.Redactions) != 0 {
				t.Fatalf("per-rule observe 不得改写正文: %+v", d.Redactions)
			}
			if len(d.Findings) != 1 {
				t.Fatalf("findings = %+v", d.Findings)
			}
			want := "would_" + action
			if d.Findings[0].EffectiveAction != want {
				t.Fatalf("effective_action=%s want %s", d.Findings[0].EffectiveAction, want)
			}
		})
	}
}

// An observe-mode hit must not be redacted just because another active rule in
// the same field does redact.
func TestEvaluateMixedObserveAndActiveRules(t *testing.T) {
	detectors := []dlp.Detector{
		{Category: "pii.phone_cn", Name: "phone", Pattern: `\b1[3-9]\d{9}\b`, Validator: "phone_digits", Enabled: true},
		{Category: "secret.aws_access_key", Name: "aws", Pattern: `AKIA[0-9A-Z]{16}`, Validator: "none", Enabled: true},
	}
	rules := []Rule{
		{ID: "r-phone", Detector: "pii.phone_cn", Direction: "request", Action: "redact", Mode: "observe"},
		{ID: "r-aws", Detector: "secret.aws_access_key", Direction: "request", Action: "redact"},
	}
	c, err := Compile(detectors, rules)
	if err != nil {
		t.Fatal(err)
	}
	fields := []protocol.TextField{{Path: "$.messages[0].content", Value: "call 13800138000 AKIAIOSFODNN7EXAMPLE"}}
	d := c.Evaluate(fields, "block")
	if d.Action != "redact" {
		t.Fatalf("action = %s", d.Action)
	}
	got := d.Redactions["$.messages[0].content"]
	if !strings.Contains(got, "13800138000") {
		t.Fatalf("observe 命中的手机号不得被改写: %s", got)
	}
	if strings.Contains(got, "AKIAIOSFODNN7EXAMPLE") {
		t.Fatalf("active 规则的密钥必须被改写: %s", got)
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
