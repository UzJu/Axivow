package stream

import (
	"strings"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/dlp"
	"github.com/UzJu/Axivow/backend/internal/gateway/inspect"
)

func phoneDetector(t *testing.T) *inspect.Compiled {
	t.Helper()
	detectors := []dlp.Detector{
		{Category: "pii.phone_cn", Name: "phone", Pattern: `\b1[3-9]\d{9}\b`, Validator: "phone_digits", Enabled: true},
	}
	rules := []inspect.Rule{{ID: "r1", Detector: "pii.phone_cn", Direction: "response", Action: "redact"}}
	c, err := inspect.Compile(detectors, rules)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestDetectorNeverEmitsFullPhone(t *testing.T) {
	d := NewStreamDetector(phoneDetector(t))
	var out strings.Builder
	for _, chunk := range []string{"138", "0013", "8000"} {
		out.WriteString(d.Feed(chunk))
	}
	out.WriteString(d.Flush())
	if strings.Contains(out.String(), "13800138000") {
		t.Fatalf("phone leaked: %q", out.String())
	}
	if !strings.Contains(out.String(), "[[PII_PHONE_CN]]") {
		t.Fatalf("not redacted: %q", out.String())
	}
}

func TestDetectorMatchSpanningBoundary(t *testing.T) {
	d := NewStreamDetector(phoneDetector(t))
	a := d.Feed("call 1380013")
	b := d.Feed("8000 now")
	if strings.Contains(a+b, "13800138000") {
		t.Fatalf("leaked: %q%q", a, b)
	}
}

func TestDetectorFlushWithoutMatch(t *testing.T) {
	d := NewStreamDetector(phoneDetector(t))
	if got := d.Feed("hello"); got != "" {
		t.Fatalf("should hold tail, got %q", got)
	}
	if got := d.Flush(); got != "hello" {
		t.Fatalf("flush = %q", got)
	}
}

func secretDetector(t *testing.T) *inspect.Compiled {
	t.Helper()
	detectors := []dlp.Detector{
		{Category: "pii.phone_cn", Name: "phone", Pattern: `\b1[3-9]\d{9}\b`, Validator: "phone_digits", Enabled: true},
		{Category: "cloud.aws_access_key", Name: "aws", Pattern: `\bAKIA[A-Z0-9]{16}\b`, Validator: "none", Enabled: true},
	}
	rules := []inspect.Rule{
		{ID: "r-phone", Detector: "pii.phone_cn", Direction: "response", Action: "redact"},
		{ID: "r-aws", Detector: "cloud.aws_access_key", Direction: "response", Action: "redact"},
	}
	c, err := inspect.Compile(detectors, rules)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestDetectorRedactsSplitKeys(t *testing.T) {
	d := NewStreamDetector(secretDetector(t))
	chunks := []string{
		"prefix 1380", "0138", "000 suffix AKIAIOSF", "ODNN7EXAMPLE tail",
	}
	var out strings.Builder
	for _, chunk := range chunks {
		out.WriteString(d.Feed(chunk))
	}
	out.WriteString(d.Flush())
	got := out.String()
	if strings.Contains(got, "13800138000") {
		t.Fatalf("phone leaked: %q", got)
	}
	if strings.Contains(got, "AKIAIOSFODNN7EXAMPLE") {
		t.Fatalf("access key leaked: %q", got)
	}
	if strings.Count(got, "[[") != 2 {
		t.Fatalf("both hits should be redacted: %q", got)
	}
}

func TestDetectorHoldsBackQuantifiedPattern(t *testing.T) {
	detectors := []dlp.Detector{
		{Category: "pii.test_digits", Name: "digits", Pattern: `\d{16}`, Validator: "none", Enabled: true},
	}
	rules := []inspect.Rule{{ID: "r-digits", Detector: "pii.test_digits", Direction: "response", Action: "redact"}}
	c, err := inspect.Compile(detectors, rules)
	if err != nil {
		t.Fatal(err)
	}
	if c.MaxLen() < 16 {
		t.Fatalf("MaxLen = %d, must not underestimate \\d{16}", c.MaxLen())
	}
	d := NewStreamDetector(c)
	chunks := []string{"id=", "12345", "678901", "23456", " done"}
	var out strings.Builder
	for _, chunk := range chunks {
		out.WriteString(d.Feed(chunk))
	}
	out.WriteString(d.Flush())
	got := out.String()
	if strings.Contains(got, "1234567890123456") {
		t.Fatalf("quantified match leaked across chunks: %q", got)
	}
	if !strings.Contains(got, "[[PII_TEST_DIGITS]]") {
		t.Fatalf("not redacted: %q", got)
	}
}
