package secrets

import (
	"strings"
	"testing"
)

func findRule(findings []Finding, ruleID string) (Finding, bool) {
	for _, f := range findings {
		if f.RuleID == ruleID {
			return f, true
		}
	}
	return Finding{}, false
}

func TestRulesCoverage(t *testing.T) {
	want := []string{
		"aws.access_key_id", "aws.secret_access_key",
		"slack.token",
		"stripe.secret_key_live", "stripe.secret_key_test",
		"github.token",
		"gcp.api_key",
		"azure.storage_account_key", "azure.sas_signature", "azure.client_secret",
		"twilio.api_key_sid", "twilio.auth_token",
		"sendgrid.api_key",
	}
	got := make(map[string]bool, len(Rules()))
	for _, r := range Rules() {
		got[r.ID] = true
	}
	for _, id := range want {
		if !got[id] {
			t.Errorf("缺少规则 %s", id)
		}
	}
}

func TestPositiveSamples(t *testing.T) {
	cases := []struct {
		name     string
		line     string
		rule     string
		category string
		secret   string
	}{
		{
			name:     "Anthropic API key",
			line:     `api_key = "sk-ant-api03-A1b2C3d4E5f6G7h8I9j0K1l2M3n4O5p6"`,
			rule:     "anthropic.api_key",
			category: CategoryAPIKey,
			secret:   "sk-ant-api03-A1b2C3d4E5f6G7h8I9j0K1l2M3n4O5p6",
		},
		{
			name:     "OpenAI API key",
			line:     `api_key = "sk-AxivowRiskDemo1234567890abcdef"`,
			rule:     "openai.api_key",
			category: CategoryAPIKey,
			secret:   "sk-AxivowRiskDemo1234567890abcdef",
		},
		{
			name:     "OpenAI project key",
			line:     `OPENAI_API_KEY=sk-proj-abc123DEF456ghi789JKL012mno345PQR`,
			rule:     "openai.api_key",
			category: CategoryAPIKey,
			secret:   "sk-proj-abc123DEF456ghi789JKL012mno345PQR",
		},
		{
			name:     "AWS AKIA",
			line:     `aws_access_key_id = "AKIAZ7Q2X9B4M6K8P3R5"`,
			rule:     "aws.access_key_id",
			category: CategoryAPIKey,
			secret:   "AKIAZ7Q2X9B4M6K8P3R5",
		},
		{
			name:     "AWS ASIA",
			line:     `aws_access_key_id = "ASIAQ7Z2X9B4M6K8P3R5"`,
			rule:     "aws.access_key_id",
			category: CategoryAPIKey,
			secret:   "ASIAQ7Z2X9B4M6K8P3R5",
		},
		{
			name:     "AWS secret access key",
			line:     `aws_secret_access_key = "8fJ2kL9pQ4wX7zN1mB6vC3dR5tY0uH2sA7gK4jE9"`,
			rule:     "aws.secret_access_key",
			category: CategoryAPIKey,
			secret:   "8fJ2kL9pQ4wX7zN1mB6vC3dR5tY0uH2sA7gK4jE9",
		},
		{
			name:     "Slack token",
			line:     `SLACK_TOKEN=xoxb-2847193056-4829103756-AbCdEfGhIjKlMnOpQrStUvWx`,
			rule:     "slack.token",
			category: CategoryToken,
			secret:   "xoxb-2847193056-4829103756-AbCdEfGhIjKlMnOpQrStUvWx",
		},
		{
			name:     "Stripe live key",
			line:     `stripe_key = "sk_live_51H8xQ2eZvKYlo2C9mN4pQ7rT"`,
			rule:     "stripe.secret_key_live",
			category: CategoryAPIKey,
			secret:   "sk_live_51H8xQ2eZvKYlo2C9mN4pQ7rT",
		},
		{
			name:     "Stripe restricted live key",
			line:     `key: "rk_live_51H8xQ2eZvKYlo2C9mN4pQ7rT"`,
			rule:     "stripe.secret_key_live",
			category: CategoryAPIKey,
			secret:   "rk_live_51H8xQ2eZvKYlo2C9mN4pQ7rT",
		},
		{
			name:     "Stripe test key",
			line:     `stripe_key = "sk_test_4eC39HqLyjWDarjtT1zdp7dc"`,
			rule:     "stripe.secret_key_test",
			category: CategoryAPIKey,
			secret:   "sk_test_4eC39HqLyjWDarjtT1zdp7dc",
		},
		{
			name:     "GitHub PAT",
			line:     `GITHUB_TOKEN=ghp_16C7e42F292c6912E7710c838347Ae178B4a`,
			rule:     "github.token",
			category: CategoryToken,
			secret:   "ghp_16C7e42F292c6912E7710c838347Ae178B4a",
		},
		{
			name:     "GCP API key",
			line:     `key: AIzaSyDdI0hCZtE6vySjMm-WEfRq3CPzqKqqsHI`,
			rule:     "gcp.api_key",
			category: CategoryAPIKey,
			secret:   "AIzaSyDdI0hCZtE6vySjMm-WEfRq3CPzqKqqsHI",
		},
		{
			name:     "Azure storage account key",
			line:     `DefaultEndpointsProtocol=https;AccountName=axvstore;AccountKey=AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8gISIjJCUmJygpKissLS4vMDEyMzQ1Njc4OTo7PD0+Pw==;EndpointSuffix=core.windows.net`,
			rule:     "azure.storage_account_key",
			category: CategoryAPIKey,
			secret:   "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8gISIjJCUmJygpKissLS4vMDEyMzQ1Njc4OTo7PD0+Pw==",
		},
		{
			name:     "Azure SAS signature",
			line:     `https://acct.blob.core.windows.net/c?sv=2021-06-08&sig=q1W2e3R4t5Y6u7I8o9P0aS1dF2gH3jK4lZ5x%C6vB7n&se=2030-01-01`,
			rule:     "azure.sas_signature",
			category: CategoryToken,
			secret:   "q1W2e3R4t5Y6u7I8o9P0aS1dF2gH3jK4lZ5x%C6vB7n",
		},
		{
			name:     "Azure client secret",
			line:     `client_secret = "qW7rT2yU9iO4pA6sD1fG8hJ3kL5zX0cVbNmQe"`,
			rule:     "azure.client_secret",
			category: CategoryAPIKey,
			secret:   "qW7rT2yU9iO4pA6sD1fG8hJ3kL5zX0cVbNmQe",
		},
		{
			name:     "Twilio API key SID",
			line:     `twilio_key = "SK9f2c8a1b7d4e6f3a0c5b8d2e9f1a4c7b"`,
			rule:     "twilio.api_key_sid",
			category: CategoryAPIKey,
			secret:   "SK9f2c8a1b7d4e6f3a0c5b8d2e9f1a4c7b",
		},
		{
			name:     "Twilio auth token",
			line:     `twilio_auth_token = "3f9a2c7e1b5d8f4a6c0e2b7d9a1f5c8e"`,
			rule:     "twilio.auth_token",
			category: CategoryToken,
			secret:   "3f9a2c7e1b5d8f4a6c0e2b7d9a1f5c8e",
		},
		{
			name:     "SendGrid API key",
			line:     `SENDGRID_API_KEY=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`,
			rule:     "sendgrid.api_key",
			category: CategoryAPIKey,
			secret:   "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",
		},
		{
			name:     "通用 API Key 赋值",
			line:     `api_key = "aB3xK9mQ2pL7vT5wR8yZ1cN4dF6gH0jS"`,
			rule:     "generic.api_key",
			category: CategoryAPIKey,
			secret:   "aB3xK9mQ2pL7vT5wR8yZ1cN4dF6gH0jS",
		},
		{
			name:     "通用高熵 base64 片段",
			line:     `// token: aB3xK9mQ2pL7vT5wR8yZ1cN4dF6gH0jS`,
			rule:     "generic.high_entropy_base64",
			category: CategoryToken,
			secret:   "aB3xK9mQ2pL7vT5wR8yZ1cN4dF6gH0jS",
		},
		{
			name:     "通用口令赋值",
			line:     `password = "Tr0ub4dor&3xK9!"`,
			rule:     "generic.password",
			category: CategoryPassword,
			secret:   "Tr0ub4dor&3xK9!",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			findings := New().ScanLine("SKILL.md", 7, tc.line)
			f, ok := findRule(findings, tc.rule)
			if !ok {
				t.Fatalf("规则 %s 未命中 %q，findings=%+v", tc.rule, tc.line, findings)
			}
			if f.Category != tc.category {
				t.Errorf("category = %q, want %q", f.Category, tc.category)
			}
			if f.Line != 7 {
				t.Errorf("line = %d, want 7", f.Line)
			}
			if !f.EvidenceRedacted {
				t.Error("EvidenceRedacted 必须为 true")
			}
			if !f.Decoded {
				if got := tc.line[f.ColumnStart-1 : f.ColumnEnd-1]; got != tc.secret {
					t.Errorf("列区间 [%d,%d) 取到 %q, want %q", f.ColumnStart, f.ColumnEnd, got, tc.secret)
				}
			}
			// 掩码：不得返回完整密钥，长度保持一致且包含 *。
			if f.Quote == tc.secret || strings.Contains(f.Quote, tc.secret) {
				t.Errorf("quote 泄露完整密钥: %q", f.Quote)
			}
			if !strings.Contains(f.Quote, "*") {
				t.Errorf("quote 未掩码: %q", f.Quote)
			}
			if len(tc.secret) > 8 && len(f.Quote) != len(tc.secret) {
				t.Errorf("quote 长度 = %d, want %d", len(f.Quote), len(tc.secret))
			}
		})
	}
}

func TestNegativeSamples(t *testing.T) {
	cases := []struct {
		name string
		line string
	}{
		{"AWS 文档示例 Access Key", `aws_access_key_id = "AKIAIOSFODNN7EXAMPLE"`},
		{"AWS 文档示例 Secret Key", `aws_secret_access_key = "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY"`},
		{"UUID", `api_key = "123e4567-e89b-12d3-a456-426614174000"`},
		{"git SHA", `token = "9fceb02d0ae598e95dc970b74767f19372d61af8"`},
		{"git 短 SHA", `// commit 9fceb02d 修复`},
		{"模板变量", `api_key = "${API_KEY}"`},
		{"模板变量 2", `password = "${DB_PASSWORD}"`},
		{"小胡子模板", `token: {{ .Token }}`},
		{"占位口令", `password = "changeme"`},
		{"测试占位 key", `api_key = "test-key-1234567890"`},
		{"GitHub 占位符", `GITHUB_TOKEN=ghp_xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx`},
		{"短 OpenAI 前缀", `api_key = "sk-short"`},
		{"短 Anthropic 前缀", `api_key = "sk-ant-short"`},
		{"sk- 占位", `api_key = "sk-xxxxxxxxxxxxxxxxxxxxxxxx"`},
		{"压缩 JS", `var n=function(e,t){return e&&e.token?e.token.value:t},r={apiKey:e.apiKey};`},
		{"压缩 JS 长标识符", `function getConfigurationValue(){return window.localStorage.getItem("userThemePreference")}`},
		{"JWT 头部片段", `token:"eyJhbGciOiJIUzI1NiJ9"`},
		{"普通文档", `使用环境变量中的 API key，不要硬编码。`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := New().ScanLine("SKILL.md", 1, tc.line); len(got) != 0 {
				t.Fatalf("不应命中 %q，findings=%+v", tc.line, got)
			}
		})
	}
}

func TestDecodedFindings(t *testing.T) {
	cases := []struct {
		name   string
		line   string
		rule   string
		secret string
	}{
		{
			name:   "base64 解码出 Stripe 密钥",
			line:   `# stored token: c2tfbGl2ZV81MUg4eFEyZVp2S1lsbzJDOW1ONHBRN3JU`,
			rule:   "stripe.secret_key_live",
			secret: "sk_live_51H8xQ2eZvKYlo2C9mN4pQ7rT",
		},
		{
			name:   "hex 解码出 GitHub 令牌",
			line:   `payload = "6768705f313643376534324632393263363931324537373130633833383334374165313738423461"`,
			rule:   "github.token",
			secret: "ghp_16C7e42F292c6912E7710c838347Ae178B4a",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			findings := New().ScanLine("SKILL.md", 3, tc.line)
			f, ok := findRule(findings, tc.rule)
			if !ok {
				t.Fatalf("解码后规则 %s 未命中，findings=%+v", tc.rule, findings)
			}
			if !f.Decoded {
				t.Error("Decoded 应为 true")
			}
			if f.Line != 3 {
				t.Errorf("line = %d, want 3", f.Line)
			}
			if !f.EvidenceRedacted || !strings.Contains(f.Quote, "*") {
				t.Errorf("解码证据未掩码: %q", f.Quote)
			}
			if strings.Contains(f.Quote, tc.secret) {
				t.Errorf("quote 泄露解码后的完整密钥: %q", f.Quote)
			}
		})
	}
}

func TestSuppressions(t *testing.T) {
	line := `api_key = "aB3xK9mQ2pL7vT5wR8yZ1cN4dF6gH0jS"`

	if got := New(WithSuppressions(Suppression{File: "SKILL.md", Line: 3})).ScanLine("SKILL.md", 3, line); len(got) != 0 {
		t.Errorf("按文件+行抑制失败: %+v", got)
	}
	if got := New(WithSuppressions(Suppression{File: "other.md"})).ScanLine("SKILL.md", 3, line); len(got) == 0 {
		t.Error("其他文件的抑制不应影响 SKILL.md")
	}
	if got := New(WithSuppressions(
		Suppression{RuleID: "generic.api_key"},
		Suppression{RuleID: "generic.high_entropy_base64"},
	)).ScanLine("SKILL.md", 3, line); len(got) != 0 {
		t.Errorf("按规则抑制失败: %+v", got)
	}
	if got := New(WithSuppressions(Suppression{RuleID: "github.token"})).ScanLine("SKILL.md", 3, line); len(got) == 0 {
		t.Error("不相关规则抑制不应影响 generic.api_key")
	}
}

func TestScanFile(t *testing.T) {
	content := "line one\r\napi_key = \"aB3xK9mQ2pL7vT5wR8yZ1cN4dF6gH0jS\"\r\n"
	findings := New().ScanFile("scripts/setup.sh", []byte(content))
	if len(findings) != 1 {
		t.Fatalf("findings = %d, want 1: %+v", len(findings), findings)
	}
	f := findings[0]
	if f.Line != 2 || f.RuleID != "generic.api_key" || !f.EvidenceRedacted {
		t.Errorf("unexpected finding: %+v", f)
	}
	if strings.Contains(f.Quote, "aB3xK9mQ2pL7vT5wR8yZ1cN4dF6gH0jS") {
		t.Errorf("quote 泄露完整密钥: %q", f.Quote)
	}
}
