package runtime

import (
	"fmt"
	"sort"
	"testing"
)

// TestDLPCorpus 是运行时 DLP 的小型合成语料冒烟测试：只衡量现有内置规则在
// 已知样例上的命中和误报，不代表真实流量上的 precision/recall。
func TestDLPCorpus(t *testing.T) {
	type c struct {
		name string
		text string
		want []string
	}
	cases := []c{
		{"anthropic_key", "key sk-ant-abcdefgh12345678", []string{"secret.api_key"}},
		{"openai_key", "sk-abcdefghijklmnopqrstuvwx", []string{"secret.api_key"}},
		{"github_token", "ghp_abcdefghijklmnopqrstuvwxyz0123456789", []string{"cloud.github_token"}},
		{"google_key", "AIzaabcdefghijklmnopqrstuvwxyz012345678", []string{"cloud.gcp_api_key"}},
		{"slack_token", "xoxb-1234567890-abcdef", []string{"cloud.slack_token"}},
		{"aws_access_key", "AKIAABCDEFGHIJKLMNOP", []string{"cloud.aws_access_key"}},
		{"aliyun_access_key", "LTAI5tAbcdefghijklmn", []string{"cloud.aliyun_access_key"}},
		{"tencent_secret_id", "AKIDabcdefghijklmnopqrstuvwx", []string{"cloud.tencent_secret_id"}},
		{"jwt", "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.dozjgNryP4J3jVmNHl0w5N_XgL0n3I9PlFUP0THsR8U", []string{"secret.jwt"}},
		{"connection_string", "postgres://app:hunter2hunter2@db.internal:5432/app", []string{"secret.connection_string"}},
		{"private_key", "-----BEGIN RSA PRIVATE KEY-----\nMIIEow\n-----END RSA PRIVATE KEY-----", []string{"secret.private_key"}},
		{"password_assign", `password = "hunter2hunter2"`, []string{"credential.password"}},
		{"token_assign", `token: "abcdefgh1234"`, []string{"credential.password"}},
		{"phone", "call +8613812345678 now", []string{"pii.phone"}},
		{"credit_card", "card 4111 1111 1111 1111", []string{"pii.credit_card"}},
		{"cn_id", "110101199003071234", []string{"pii.cn_id"}},
		{"iban", "DE89370400440532013000", []string{"finance.iban"}},
		{"ussn", "ssn: 123-45-6789", []string{"pii.us_ssn"}},
		{"passport", "passport no: E12345678", []string{"pii.passport"}},
		{"crypto", "0x52908400098527886E0F7030069857D2E4169EE7", []string{"finance.crypto_wallet"}},
		{"crypto_nano", "pay to nano_3t6k35gi95xu6tergt6p69ck76ogmitsa8mnijtpxm9fkcm736xtoncuohr3", []string{"finance.crypto_wallet"}},

		{"date", "released 2026-11-01", nil},
		{"timestamp", "at 2026-11-01T12:34:56Z", nil},
		{"uuid", "id 550e8400-e29b-41d4-a716-446655440000", nil},
		{"git_sha", "commit 9fceb02d0ae598e95dc970b74767f19372d61af8", nil},
		{"version", "version v1.2.3", nil},
		{"password_prose", "The password field is required.", nil},
		{"short_token", `token: "abc"`, nil},
		{"invalid_card", "number 1234 5678 9012 3456", nil},
		{"ip", "host 192.168.1.253", nil},
		{"url_port", "http://127.0.0.1:8080/healthz", nil},
		{"date_phone_like", "2026-10-31", nil},
		{"env_reference", "secret = process.env.SECRET", nil},
		{"function_call", "token = generateToken()", nil},
		{"public_key", "-----BEGIN PUBLIC KEY-----\nMIIB\n-----END PUBLIC KEY-----", nil},
	}

	set := DefaultDetectorSet()
	type stat struct{ tp, fp, fn int }
	stats := map[string]*stat{}
	var unexpected []string
	for _, tc := range cases {
		res := ScrubFieldsWith(set, map[string]any{"tool_input": map[string]any{"text": tc.text}})
		got := map[string]bool{}
		for _, d := range res.Detections {
			got[d.Category] = true
		}
		want := map[string]bool{}
		for _, w := range tc.want {
			want[w] = true
		}
		for w := range want {
			if stats[w] == nil {
				stats[w] = &stat{}
			}
			if got[w] {
				stats[w].tp++
			} else {
				stats[w].fn++
				t.Errorf("%s: 期望命中 %s，实际未命中", tc.name, w)
			}
		}
		for g := range got {
			if stats[g] == nil {
				stats[g] = &stat{}
			}
			if !want[g] {
				stats[g].fp++
				unexpected = append(unexpected, fmt.Sprintf("%s -> %s", tc.name, g))
			}
		}
	}
	keys := make([]string, 0, len(stats))
	for k := range stats {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		s := stats[k]
		p, r := 0.0, 0.0
		if s.tp+s.fp > 0 {
			p = float64(s.tp) / float64(s.tp+s.fp)
		}
		if s.tp+s.fn > 0 {
			r = float64(s.tp) / float64(s.tp+s.fn)
		}
		t.Logf("%-22s TP=%d FP=%d FN=%d precision=%.2f recall=%.2f", k, s.tp, s.fp, s.fn, p, r)
	}
	for _, u := range unexpected {
		t.Logf("unexpected detection: %s", u)
	}
}
