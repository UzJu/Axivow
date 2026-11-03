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
