package httptransport

import (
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

func TestParseSensitiveEventPage(t *testing.T) {
	cases := []struct {
		page, pageSize, limit, offset string
		wantLimit, wantOffset         int
	}{
		{"", "", "", "", 20, 0},
		{"2", "10", "", "", 10, 10},
		{"", "", "50", "", 50, 0},
		{"", "", "9999", "", 100, 0},
		{"", "", "", "100", 20, 100},
		{"0", "0", "", "", 20, 0},
	}
	for _, tc := range cases {
		limit, offset := parseSensitiveEventPage(tc.page, tc.pageSize, tc.limit, tc.offset)
		if limit != tc.wantLimit || offset != tc.wantOffset {
			t.Fatalf("page=%q pageSize=%q limit=%q offset=%q: got (%d,%d), want (%d,%d)",
				tc.page, tc.pageSize, tc.limit, tc.offset, limit, offset, tc.wantLimit, tc.wantOffset)
		}
	}
}
