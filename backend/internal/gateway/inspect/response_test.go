package inspect

import (
	"strings"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/dlp"
)

func phoneDetector() dlp.Detector {
	return dlp.Detector{Category: "pii.phone", Name: "phone", Pattern: `\b1[3-9]\d{9}\b`, Validator: "phone_digits", Enabled: true}
}

func TestRedactJSONBlockedFlag(t *testing.T) {
	c, err := Compile([]dlp.Detector{phoneDetector()}, []Rule{{ID: "resp", Detector: "pii.phone", Direction: "response", Action: "block"}})
	if err != nil {
		t.Fatal(err)
	}
	out, blocked, findings, err := c.RedactJSON([]byte(`{"text":"call 13800138000"}`))
	if err != nil {
		t.Fatal(err)
	}
	if !blocked {
		t.Fatal("block rule must report blocked")
	}
	if strings.Contains(string(out), "13800138000") {
		t.Fatalf("blocked payload must not keep the raw value: %s", out)
	}
	if len(findings) != 1 || findings[0].EffectiveAction != "block" {
		t.Fatalf("findings = %+v", findings)
	}
}

func TestRedactJSONObserveLeavesBodyUntouched(t *testing.T) {
	c, err := Compile([]dlp.Detector{phoneDetector()}, []Rule{{ID: "resp", Detector: "pii.phone", Direction: "response", Action: "alert", Mode: "observe"}})
	if err != nil {
		t.Fatal(err)
	}
	body := []byte(`{"text":"call 13800138000"}`)
	out, blocked, findings, err := c.RedactJSON(body)
	if err != nil || blocked {
		t.Fatalf("err=%v blocked=%v", err, blocked)
	}
	if string(out) != string(body) {
		t.Fatalf("observe must not modify body: %s", out)
	}
	if len(findings) != 1 || findings[0].EffectiveAction != "alert" {
		t.Fatalf("findings = %+v", findings)
	}
}

func TestRedactJSONAlertReturnsFindingsWithoutModifying(t *testing.T) {
	c, err := Compile([]dlp.Detector{
		phoneDetector(),
		{Category: "secret.aws_access_key", Name: "aws", Pattern: `AKIA[0-9A-Z]{16}`, Validator: "none", Enabled: true},
	}, []Rule{
		{ID: "alert-phone", Detector: "pii.phone", Direction: "response", Action: "alert"},
		{ID: "alert-aws", Detector: "secret.aws_access_key", Direction: "response", Action: "alert"},
	})
	if err != nil {
		t.Fatal(err)
	}
	body := []byte(`{"choices":[{"message":{"content":"call 13800138000 key AKIAIOSFODNN7EXAMPLE"}}]}`)
	out, blocked, findings, err := c.RedactJSON(body)
	if err != nil || blocked {
		t.Fatalf("err=%v blocked=%v", err, blocked)
	}
	if string(out) != string(body) {
		t.Fatalf("alert must not modify body: %s", out)
	}
	if len(findings) != 2 {
		t.Fatalf("findings = %+v", findings)
	}
	phone := findings[0]
	if phone.RuleID != "alert-phone" || phone.Detector != "pii.phone" ||
		phone.FieldPath != "$.choices[0].message.content" || phone.EffectiveAction != "alert" {
		t.Fatalf("phone finding = %+v", phone)
	}
	if phone.Start != 5 || phone.End != 16 {
		t.Fatalf("phone offsets = %d..%d", phone.Start, phone.End)
	}
	if phone.MaskedEvidence != "138****8000" {
		t.Fatalf("masked evidence = %q", phone.MaskedEvidence)
	}
	aws := findings[1]
	if aws.RuleID != "alert-aws" || strings.Contains(aws.MaskedEvidence, "AKIAIOSFODNN7EXAMPLE") {
		t.Fatalf("aws finding = %+v", aws)
	}
}

func TestRedactJSONRedactReturnsFindingsAndModifies(t *testing.T) {
	c, err := Compile([]dlp.Detector{phoneDetector()}, []Rule{{ID: "resp", Detector: "pii.phone", Direction: "response", Action: "redact"}})
	if err != nil {
		t.Fatal(err)
	}
	body := []byte(`{"text":"call 13800138000"}`)
	out, blocked, findings, err := c.RedactJSON(body)
	if err != nil || blocked {
		t.Fatalf("err=%v blocked=%v", err, blocked)
	}
	if strings.Contains(string(out), "13800138000") || !strings.Contains(string(out), "[[PII_PHONE]]") {
		t.Fatalf("redact must modify body: %s", out)
	}
	if len(findings) != 1 || findings[0].EffectiveAction != "redact" || findings[0].MaskedEvidence == "13800138000" {
		t.Fatalf("findings = %+v", findings)
	}
}

func TestRedactJSONObserveBlockKeepsBlockedSemantics(t *testing.T) {
	// RedactJSON historically reports blocked for action=block regardless of
	// mode; findings still expose the observe-mode would_block result.
	c, err := Compile([]dlp.Detector{phoneDetector()}, []Rule{{ID: "resp", Detector: "pii.phone", Direction: "response", Action: "block", Mode: "observe"}})
	if err != nil {
		t.Fatal(err)
	}
	body := []byte(`{"text":"call 13800138000"}`)
	out, blocked, findings, err := c.RedactJSON(body)
	if err != nil {
		t.Fatal(err)
	}
	if !blocked {
		t.Fatal("blocked semantics must be preserved")
	}
	if string(out) != string(body) {
		t.Fatalf("observe-mode block must not rewrite: %s", out)
	}
	if len(findings) != 1 || findings[0].EffectiveAction != "would_block" {
		t.Fatalf("findings = %+v", findings)
	}
}
