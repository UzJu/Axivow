package inspect

import (
	"reflect"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/dlp"
	"github.com/UzJu/Axivow/backend/internal/gateway/protocol"
)

func TestExtractRequiredLiteral(t *testing.T) {
	cases := []struct {
		name    string
		pattern string
		want    string
		fold    bool
		ok      bool
	}{
		{"phone", `\b1[3-9]\d{9}\b`, "1", false, true},
		{"aws-key", `AKIA[0-9A-Z]{16}`, "AKIA", false, true},
		// regexp/syntax 会把 (?i) 字面量归一化为折叠轨道最小成员（ASCII 大写）。
		{"fold-prefix", `(?i)aws_secret_access_key\s*[:=]`, "AWS_SECRET_ACCESS_KEY", true, true},
		{"fold-assignment", `(?i)accountkey\s*=\s*[A-Za-z0-9+/]{86}==`, "ACCOUNTKEY", true, true},
		{"no-common-alternation", `(?:foo|bar)`, "", false, false},
		{"common-prefix-alternation", `(?:abc|abd)`, "ab", false, true},
		{"aws-alternation", `\b(?:A3T[A-Z0-9]|AKIA|ASIA|ABIA|ACCA)[A-Z0-9]{16}\b`, "A", false, true},
		{"case-only-alternation", `(?:AKIA|akia)`, "", false, false},
		{"optional-branch", `(?:abc)?def`, "def", false, true},
		{"plus-branch", `(?:abc)+`, "abc", false, true},
		{"no-literal", `\d{16}`, "", false, false},
		{"case-switch", `a(?i)bc`, "BC", true, true},
		{"anchored", `^foo$`, "foo", false, true},
		{"class-branch", `(?:a|b)c`, "c", false, true},
		{"private-key", `(?s)-----BEGIN [A-Z ]*PRIVATE KEY-----.*?-----END [A-Z ]*PRIVATE KEY-----`, "PRIVATE KEY-----", false, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := extractRequiredLiteral(tc.pattern)
			if ok != tc.ok {
				t.Fatalf("ok = %v, want %v (literal=%q)", ok, tc.ok, got.lit)
			}
			if !tc.ok {
				return
			}
			if got.lit != tc.want || got.fold != tc.fold {
				t.Fatalf("literal = %q fold=%v, want %q fold=%v", got.lit, got.fold, tc.want, tc.fold)
			}
		})
	}
}

func TestRequiredLiteralUnicodeFold(t *testing.T) {
	// 长 s（ſ）与 s 在 Unicode 简单折叠下等价，预过滤必须同样视为包含。
	lit := requiredLiteral{lit: "secret", fold: true}
	norm := foldNormalize(lit.lit)
	if !strings.Contains(foldNormalize("ſecret = x"), norm) {
		t.Fatal("fold normalization must treat long s as s")
	}
	if strings.Contains(foldNormalize("secre"), norm) {
		t.Fatal("fold normalization must not match a partial literal")
	}
}

func TestPrefilterPreservesHits(t *testing.T) {
	detectors := dlp.BuiltinDetectors()
	rules := make([]Rule, 0, len(detectors)*2)
	for _, d := range detectors {
		rules = append(rules,
			Rule{ID: "req-" + d.Category, Detector: d.Category, Direction: "request", Action: "alert", Mode: "observe"},
			Rule{ID: "resp-" + d.Category, Detector: d.Category, Direction: "response", Action: "redact"},
		)
	}
	c, err := Compile(detectors, rules)
	if err != nil {
		t.Fatal(err)
	}
	filtered := 0
	for i := range c.rules {
		if c.rules[i].required != "" {
			filtered++
		}
	}
	t.Logf("%d/%d rules have a required literal prefilter, MaxLen=%d", filtered, len(c.rules), c.MaxLen())
	if filtered < len(detectors)/2 {
		t.Fatalf("prefilter covers only %d/%d rules", filtered, len(c.rules))
	}
	corpus := []string{
		"",
		"plain text without any sensitive value at all",
		"the quick brown fox jumps over the lazy dog",
		"call 13800138000 or +1 415-555-2671",
		"AKIAIOSFODNN7EXAMPLE and ASIAIOSFODNN7EXAMPLE",
		"AWS_SECRET_ACCESS_KEY = abcdefghijklmnopqrstuvwxyz0123456789ABCD",
		"key AIzaSyA1234567890abcdefghijklmnopqrstuv",
		"GOCSPX-abcdefghijklmnopqrstuvwxyz0123",
		"AccountKey=abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789+/abcdefghijklmnopqrstuv==",
		"LTAI5tAbCdEfGhIjKlMn",
		"AKIDz8krbsJ5yKBZQpn74WFkmLPx3gnPhESA",
		"AKLTabcdefghijklmnopqrstuvwxyz0123456789ABCDEFGH",
		"github ghp_1234567890abcdefghijklmnopqrstuvwxyz",
		"gitlab glpat-abcdefghijklmnopqrst",
		"slack xoxb-1234567890-abcdefghij",
		"stripe sk_live_1234567890abcdefghijklmnop",
		"doppler dop_v1_0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		"huggingface hf_abcdefghijklmnopqrstuvwxyz0123456789",
		"npm npm_abcdefghijklmnopqrstuvwxyz0123456789",
		"sendgrid SG.abcdefghijklmnopqrstuv.abcdefghijklmnopqrstuvwxyz0123456789abc",
		"shopify shpat_0123456789abcdef0123456789abcdef",
		"jwt eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.abcdefghijklmnop",
		"postgres://user:password@host:5432/db",
		"Authorization: Basic dXNlcjpwYXNzd29yZA==",
		"Authorization: Bearer abcdefghijklmnopqrstuvwxyz0123456789",
		"anthropic sk-ant-api03-abcdefghijklmnop",
		"password = SuperSecret123",
		"IBAN DE89370400440532013000",
		"SWIFT: DEUTDEFF",
		"wallet 0x1234567890abcdef1234567890abcdef12345678",
		"id 11010519491231002X",
		"card 4111111111111111",
		"ssn 123-45-6789",
		"passport: AB1234567",
		"email user.name+tag@example.co.uk",
		"-----BEGIN RSA PRIVATE KEY-----\nMIIEowIBAAKCAQEA\n-----END RSA PRIVATE KEY-----",
		"ſecret = mixed fold",
		"SECRET = UPPERCASE",
	}
	for _, dir := range []string{"request", "response", ""} {
		for _, text := range corpus {
			field := protocol.TextField{Path: "$.messages[0].content", Value: text}
			withFilter := c.scan(field, dir, true)
			withoutFilter := c.scan(field, dir, false)
			if !reflect.DeepEqual(withFilter, withoutFilter) {
				t.Fatalf("direction %q text %q: prefilter changed hits\nwith=%+v\nwithout=%+v",
					dir, text, withFilter, withoutFilter)
			}
		}
	}
}

func TestMaxLenBounds(t *testing.T) {
	cases := []struct {
		pattern string
		want    int
	}{
		{`\d{16}`, 16},
		{`[A-Za-z0-9]{40}`, 40},
		{`\b1[3-9]\d{9}\b`, 11},
		{`a|bcde`, 4},
		{`(?:ab){3}`, 6},
		{`(?i)abc`, 3},
		{`[A-Z]{2,5}`, 5},
		{`abc?`, 3},
		{`a{0}`, 0},
		{`.*`, maxHoldbackLen},
		{`[^\s"']{8,}`, maxHoldbackLen},
		{`(?:ab)*`, maxHoldbackLen},
	}
	for _, tc := range cases {
		if got := measurePatternMaxLen(t, tc.pattern); got != tc.want {
			t.Errorf("maxLen(%q) = %d, want %d", tc.pattern, got, tc.want)
		}
	}
}

func measurePatternMaxLen(t *testing.T, pattern string) int {
	t.Helper()
	_, _, n := analyzePattern(pattern)
	return n
}

func TestMaxLenDoesNotUnderestimateQuantifier(t *testing.T) {
	c, err := Compile([]dlp.Detector{
		{Category: "pii.test", Name: "digits", Pattern: `\d{16}`, Validator: "none", Enabled: true},
	}, []Rule{{ID: "r", Detector: "pii.test", Direction: "response", Action: "redact"}})
	if err != nil {
		t.Fatal(err)
	}
	if got := c.MaxLen(); got != 16 {
		t.Fatalf("MaxLen = %d, want 16 (old string-length approximation was 6)", got)
	}
}

func TestHasResponseRules(t *testing.T) {
	detectors := []dlp.Detector{
		{Category: "pii.test", Name: "digits", Pattern: `\d{4}`, Validator: "none", Enabled: true},
	}
	var nilCompiled *Compiled
	if nilCompiled.HasResponseRules("response") {
		t.Fatal("nil Compiled must report false")
	}
	empty, err := Compile(detectors, nil)
	if err != nil {
		t.Fatal(err)
	}
	if empty.HasResponseRules("") {
		t.Fatal("compiled without rules must report false")
	}

	alert, err := Compile(detectors, []Rule{
		{ID: "a", Detector: "pii.test", Direction: "response", Action: "alert", Mode: "observe"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !alert.HasResponseRules("response") {
		t.Fatal("alert rule must count as a response rule")
	}
	if alert.HasRedaction("response") {
		t.Fatal("alert-only rule must not report redaction")
	}
	if alert.HasResponseRules("request") {
		t.Fatal("direction mismatch must not report rules")
	}
	if !alert.HasResponseRules("") {
		t.Fatal("empty direction means any direction")
	}

	requestOnly, err := Compile(detectors, []Rule{
		{ID: "r", Detector: "pii.test", Direction: "request", Action: "redact"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if requestOnly.HasResponseRules("response") {
		t.Fatal("request-only rule must not count as a response rule")
	}
	if !requestOnly.HasResponseRules("request") {
		t.Fatal("request rule must count")
	}
}

func TestHasRedaction(t *testing.T) {
	compile := func(t *testing.T, rules ...Rule) *Compiled {
		t.Helper()
		detectors := []dlp.Detector{
			{Category: "pii.test", Name: "digits", Pattern: `\d{4}`, Validator: "none", Enabled: true},
		}
		c, err := Compile(detectors, rules)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	var nilCompiled *Compiled
	if nilCompiled.HasRedaction("request") {
		t.Fatal("nil Compiled must report false")
	}
	alert := compile(t, Rule{ID: "a", Detector: "pii.test", Direction: "request", Action: "alert"})
	if alert.HasRedaction("request") {
		t.Fatal("alert-only rules must not redirect")
	}
	observe := compile(t, Rule{ID: "o", Detector: "pii.test", Direction: "request", Action: "redact", Mode: "observe"})
	if observe.HasRedaction("request") {
		t.Fatal("observe mode must not redirect")
	}
	redact := compile(t, Rule{ID: "r", Detector: "pii.test", Direction: "request", Action: "redact", Mode: "block"})
	if !redact.HasRedaction("request") {
		t.Fatal("redact rule must redirect")
	}
	if redact.HasRedaction("response") {
		t.Fatal("direction mismatch must not redirect")
	}
	if !redact.HasRedaction("") {
		t.Fatal("empty direction checks all rules")
	}
	block := compile(t, Rule{ID: "b", Detector: "pii.test", Direction: "response", Action: "block"})
	if !block.HasRedaction("response") {
		t.Fatal("block rule must redirect")
	}
}
