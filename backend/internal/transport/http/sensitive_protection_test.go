package httptransport

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func sensitivePolicyYAML(detectorPattern, ruleDetector, action string) string {
	return `apiVersion: axivow/v1
kind: RuntimePolicy
metadata:
  name: sensitive-protection
spec:
  mode: observe
  detectors:
    - category: pii.email
      pattern: '` + detectorPattern + `'
      validator: none
      enabled: true
  rules:
    - id: mask-emails
      priority: 100
      when:
        event: UserPromptSubmit
        field: prompt
        detector: ` + ruleDetector + `
      then:
        action: ` + action + `
`
}

func TestParsePolicyWithDetectors(t *testing.T) {
	if _, err := parsePolicy(sensitivePolicyYAML(`[a-z]+@[a-z]+\.[a-z]+`, "pii.email", "deny")); err != nil {
		t.Fatalf("合法 DLP 策略被拒绝: %v", err)
	}
}

func TestParsePolicyRejectsInvalidDLP(t *testing.T) {
	cases := []struct {
		name string
		text string
	}{
		{"非法正则", sensitivePolicyYAML(`(unclosed`, "pii.email", "deny")},
		{"未知检测器", sensitivePolicyYAML(`[a-z]+@[a-z]+\.[a-z]+`, "pii.iban", "deny")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := parsePolicy(tc.text); err == nil {
				t.Fatal("应被拒绝")
			}
		})
	}
}

func TestParsePolicyKeepsLegacyRedactRejection(t *testing.T) {
	// 通用策略端点仍拒绝改写规则，避免静默降级为不支持的控制点。
	if _, err := parsePolicy(sensitivePolicyYAML(`[a-z]+@[a-z]+\.[a-z]+`, "pii.email", "redact")); err == nil {
		t.Fatal("通用策略端点应继续拒绝 redact")
	}
}

func TestParseSensitiveEventLimit(t *testing.T) {
	cases := []struct {
		query string
		want  int
	}{
		{"", 100},
		{"limit=10", 10},
		{"limit=9999", 500},
		{"limit=0", 100},
		{"limit=abc", 100},
	}
	for _, tc := range cases {
		r := httptest.NewRequest("GET", "/api/v1/sensitive-events?"+tc.query, strings.NewReader(""))
		if got := parseSensitiveEventLimit(r); got != tc.want {
			t.Fatalf("query %q: limit = %d，期望 %d", tc.query, got, tc.want)
		}
	}
}
