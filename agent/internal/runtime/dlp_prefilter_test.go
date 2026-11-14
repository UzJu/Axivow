package runtime

import (
	"math/rand"
	"regexp"
	"regexp/syntax"
	"strings"
	"testing"
)

// prefilterSamples 为每条内置规则提供“命中样本”。预过滤是必要条件门：
// 任何匹配出现的文本都必须通过门；否则就是漏检缺陷。
var prefilterSamples = map[string][]string{
	"secret.private_key":          {"-----BEGIN RSA PRIVATE KEY-----\nMIIEow\n-----END RSA PRIVATE KEY-----"},
	"cloud.aws_access_key":        {"AKIAABCDEFGHIJKLMNOP", "ASIAABCDEFGHIJKLMNOP"},
	"cloud.aws_secret_key":        {"AWS_SECRET_ACCESS_KEY = abcdefghijklmnopqrstuvwxyz0123456789ABCD"},
	"cloud.gcp_api_key":           {"AIzaabcdefghijklmnopqrstuvwxyz012345678"},
	"cloud.gcp_oauth_secret":      {"GOCSPX-abcdefghijklmnopqrstuvwxyz01"}, // 前缀后恰好 28 位
	"cloud.azure_storage_key":     {"AccountKey=abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789+/abcdefghijklmnopqrstuv=="},
	"cloud.aliyun_access_key":     {"LTAI5tAbcdefghijklmn"},
	"cloud.tencent_secret_id":     {"AKIDabcdefghijklmnopqrstuvwx"},
	"cloud.volcengine_access_key": {"AKLTabcdefghijklmnopqrstuvwxyz0123456789ABCDEFGH"},
	// github_pat_ 后必须恰好 82 位。
	"cloud.github_token":       {"ghp_abcdefghijklmnopqrstuvwxyz0123456789", "github_pat_abcdefghijklmnopqrstuvwxyz0123456789abcdefghijklmnopqrstuvwxyz0123456789abcdefghij"},
	"cloud.gitlab_token":       {"glpat-abcdefghijklmnopqrst"},
	"cloud.slack_token":        {"xoxb-1234567890-abcdef"},
	"cloud.stripe_key":         {"sk_live_1234567890abcdefghijklmnop"},
	"cloud.digitalocean_token": {"dop_v1_0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"},
	"cloud.huggingface_token":  {"hf_abcdefghijklmnopqrstuvwxyz01234567"}, // 前缀后恰好 34 位
	"cloud.npm_token":          {"npm_abcdefghijklmnopqrstuvwxyz0123456789"},
	"cloud.sendgrid_key":       {"SG.abcdefghijklmnopqrstuv.abcdefghijklmnopqrstuvwxyz0123456789abcdefg"}, // 22 + 43 位
	"cloud.shopify_token":      {"shpat_0123456789abcdef0123456789abcdef"},
	"secret.jwt":               {"eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.dozjgNryP4J3jVmNHl0w5N_XgL0n3I9PlFUP0THsR8U"},
	"secret.connection_string": {"postgres://app:hunter2hunter2@db.internal:5432/app", "redis://:secretpass@cache:6379/0"},
	"secret.basic_auth":        {"Authorization: Basic dXNlcjpwYXNzd29yZA=="},
	"secret.bearer_token":      {"Authorization: Bearer abcdefghijklmnop1234"},
	"secret.api_key":           {"sk-ant-abcdefgh12345678", "xoxb-1234567890-abcdef"},
	"credential.password":      {`password = "hunter2hunter2"`, `token: "abcdefgh1234"`, `client_secret=abcdefgh1234`},
	"finance.iban":             {"DE89370400440532013000", "GB82WEST12345698765432"},
	"finance.swift_bic":        {"swift code: DEUTDEFF500"},
	"finance.crypto_wallet":    {"0x52908400098527886E0F7030069857D2E4169EE7", "bc1qw508d6qejxtdg4y5r3zarvary0c5xw7kv8f3t4"},
	"pii.cn_id":                {"110101199003071234"},
	"pii.phone":                {"call +8613812345678 now", "13812345678", "(415) 555-2671"},
	"pii.credit_card":          {"card 4111 1111 1111 1111"},
	"pii.us_ssn":               {"ssn: 123-45-6789"},
	"pii.passport":             {"passport no: E12345678"},
	"pii.email":                {"contact alice@example.com for details"},
}

// prefilterCounterExamples 是每条规则“看起来像但不该命中”的文本；用于确认
// 门不会误开（允许开，只要求不误关）以及回归 corpus 语义。
var prefilterCounterExamples = map[string][]string{
	"pii.phone":       {"released 2026-11-01", "id 550e8400-e29b-41d4-a716-446655440000"},
	"pii.credit_card": {"number 1234 5678 9012 3456", "commit 9fceb02d0ae598e95dc970b74767f19372d61af8"},
	"pii.cn_id":       {"version v1.2.3", "2026-11-01T12:34:56Z"},
	"pii.email":       {"http://127.0.0.1:8080/healthz"},
}

func TestPrefilterNecessityAllRules(t *testing.T) {
	set := DefaultDetectorSet()
	if got, want := len(set.detectors), 33; got != want {
		t.Fatalf("内置启用规则数=%d，期望 %d；新增/删除规则时必须同步样本表", got, want)
	}
	for _, d := range set.detectors {
		samples, ok := prefilterSamples[d.category]
		if !ok {
			t.Fatalf("%s 缺少命中样本", d.category)
		}
		var sc scanScratch
		for _, s := range samples {
			sc.reset()
			matches := d.re.FindAllStringIndex(s, -1)
			if len(matches) == 0 {
				t.Fatalf("%s 的样本 %q 未被规则命中，样本表失效", d.category, s)
			}
			if !d.gate.empty() && !d.gate.mayMatch(s, &sc) {
				t.Fatalf("%s 的必然条件门拒绝了已知命中文本 %q（漏检缺陷）", d.category, s)
			}
			// 更强的结构断言：每个 group 都必须在该匹配文本内部成立。
			for i, loc := range matches {
				match := s[loc[0]:loc[1]]
				for _, group := range d.gate.groups {
					hit := false
					var gsc scanScratch
					for _, lit := range group {
						if gsc.contains(match, lit) {
							hit = true
							break
						}
					}
					if !hit {
						t.Fatalf("%s 第 %d 个匹配 %q 不满足 group %v", d.category, i, match, group)
					}
				}
			}
		}
		for _, s := range prefilterCounterExamples[d.category] {
			sc.reset()
			for _, loc := range d.re.FindAllStringIndex(s, -1) {
				if !d.gate.empty() && !d.gate.mayMatch(s, &sc) {
					t.Fatalf("%s 门拒绝了真实匹配 %q", d.category, s[loc[0]:loc[1]])
				}
			}
		}
	}
}

// TestPrefilterCoverageAtLeast 固化门覆盖率回归门槛：除按设计回退全量的
// finance.crypto_wallet 外，所有内置规则都必须有必然条件门。
func TestPrefilterCoverageAtLeast(t *testing.T) {
	set := DefaultDetectorSet()
	guarded, total := set.PrefilterCoverage()
	t.Logf("prefilter coverage %d/%d", guarded, total)
	if total != 33 || guarded < 32 {
		t.Fatalf("门覆盖率 %d/%d 低于预期", guarded, total)
	}
	var ungated []string
	for _, d := range set.detectors {
		if d.gate.empty() {
			ungated = append(ungated, d.category)
		}
	}
	if len(ungated) != 1 || ungated[0] != "finance.crypto_wallet" {
		t.Fatalf("按设计只允许 finance.crypto_wallet 回退全量，实际无门规则: %v", ungated)
	}
}

// TestPrefilterFollowsPolicyOverride 确认平台策略覆盖 pattern 后，门从新
// pattern 重新推导，不复用内置规则的字面量。
func TestPrefilterFollowsPolicyOverride(t *testing.T) {
	custom := []DetectorSpec{{Category: "pii.email", Pattern: `\bzzz-[a-z]{4}\b`}}
	set, err := CompileDetectorSet(custom)
	if err != nil {
		t.Fatal(err)
	}
	var email *detector
	for i := range set.detectors {
		if set.detectors[i].category == "pii.email" {
			email = &set.detectors[i]
		}
	}
	if email == nil {
		t.Fatal("策略覆盖后缺少 pii.email 规则")
	}
	// 门必须来自覆盖后的 pattern。
	if len(email.gate.groups) == 0 || email.gate.groups[0][0].lit != "zzz-" {
		t.Fatalf("门未跟随策略覆盖: %+v", email.gate.groups)
	}
	var sc scanScratch
	if email.gate.mayMatch("contact alice@example.com", &sc) {
		t.Fatal("旧 email 字面量仍在门里（缓存未失效）")
	}
	sc.reset()
	if !email.gate.mayMatch("id zzz-abcd", &sc) {
		t.Fatal("覆盖后的门拒绝了命中文本")
	}
}

func TestFoldNormalizeCoversSimpleFoldOrbits(t *testing.T) {
	cases := map[string]string{
		"s":   "S", // U+017F 长 s 与 s 同轨道
		"ſ":   "S", // 直接断言 ſ → 'S'
		"k":   "K", // U+212A 开尔文符号与 k 同轨道
		"K":   "K",
		"ABC": "ABC",
	}
	for in, want := range cases {
		if got := foldNormalize(in); got != want {
			t.Fatalf("foldNormalize(%q)=%q want %q", in, got, want)
		}
	}
	// 用真实规则验证 (?i) 绕过不会发生：字面量含 's' 的规则必须接受 ſ 变体。
	set := DefaultDetectorSet()
	var awsSecret *detector
	for i := range set.detectors {
		if set.detectors[i].category == "cloud.aws_secret_key" {
			awsSecret = &set.detectors[i]
		}
	}
	if awsSecret == nil {
		t.Fatal("缺少 cloud.aws_secret_key 规则")
	}
	// awſ_secret_access_key 中的 ſ 在 (?i) 下等价于 s。
	text := "awſ_secret_access_key = " + strings.Repeat("a", 40)
	var sc scanScratch
	if !awsSecret.gate.mayMatch(text, &sc) {
		t.Fatal("折叠门漏掉 ſ 变体")
	}
	matches := awsSecret.re.FindAllStringIndex(text, -1)
	if len(matches) == 0 {
		t.Fatal("正则本身也未命中 ſ 变体，用例前提失效")
	}
}

func TestPhoneGateDigitCount(t *testing.T) {
	set := DefaultDetectorSet()
	var phone, cnid, card *detector
	for i := range set.detectors {
		switch set.detectors[i].category {
		case "pii.phone":
			phone = &set.detectors[i]
		case "pii.cn_id":
			cnid = &set.detectors[i]
		case "pii.credit_card":
			card = &set.detectors[i]
		}
	}
	if phone == nil || cnid == nil || card == nil {
		t.Fatal("缺少 pii.phone / pii.cn_id / pii.credit_card 规则")
	}
	if phone.gate.minDigits != 8 {
		t.Fatalf("pii.phone 门 minDigits=%d，期望 8", phone.gate.minDigits)
	}
	var sc scanScratch
	if phone.gate.mayMatch("call 1234567 now", &sc) { // 7 位数字
		t.Fatal("7 位数字不应通过 phone 门")
	}
	sc.reset()
	if !phone.gate.mayMatch("call 12345678 now", &sc) {
		t.Fatal("8 位数字必须通过 phone 门")
	}
	if cnid.gate.minDigits != 17 {
		t.Fatalf("pii.cn_id 门 minDigits=%d，期望 17", cnid.gate.minDigits)
	}
	if card.gate.minDigits != 13 {
		t.Fatalf("pii.credit_card 门 minDigits=%d，期望 13", card.gate.minDigits)
	}
}

// TestGuaranteedLiteralsNeverDowngradesAlternation 固化语义：guaranteedLiterals
// 只能返回“每次匹配都必然包含”的单个字面量；多选一（alternation）必须返回
// nil，由调用方按组处理或回退全量扫描。
func TestGuaranteedLiteralsNeverDowngradesAlternation(t *testing.T) {
	expr, err := syntax.Parse(`(?:foo|bar)baz`, syntax.Perl)
	if err != nil {
		t.Fatal(err)
	}
	lits := guaranteedLiterals(expr)
	if len(lits) != 1 || lits[0].lit != "baz" {
		t.Fatalf(`(?:foo|bar)baz 的必然字面量应为 "baz"，得到 %+v`, lits)
	}
	alt, err := syntax.Parse(`(?:foo|bar)`, syntax.Perl)
	if err != nil {
		t.Fatal(err)
	}
	if lits := guaranteedLiterals(alt); len(lits) != 0 {
		t.Fatalf("纯 alternation 不得产出“必然”字面量，得到 %+v", lits)
	}
}

// TestPrefilterNestedAlternationMustNotDropMatches 是漏检缺陷的回归测试：
// `(?:foo|bar)baz|qux` 的门曾经是 ["foo","qux"]，把 barbaz 误判为不匹配。
func TestPrefilterNestedAlternationMustNotDropMatches(t *testing.T) {
	cases := []struct {
		name    string
		pattern string
		texts   []string
	}{
		{"reported", `(?:foo|bar)baz|qux`, []string{"barbaz", "foobaz", "qux"}},
		{"nested-alternation-fold", `(?i)(?:alpha|beta)_secret|gamma`, []string{"BETA_SECRET", "alpha_secret", "GAMMA"}},
		{"digit-gate-with-alternation", `(?:foo|bar)\d{8}`, []string{"foo12345678", "bar12345678"}},
		{"alternation-of-digit-shapes", `(?:\d{4}-\d{4}|\d{8})`, []string{"1234-5678", "12345678"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			re := regexp.MustCompile(tc.pattern)
			gate := compilePrefilter(tc.pattern)
			for _, text := range tc.texts {
				if !re.MatchString(text) {
					t.Fatalf("用例前提失效：正则不匹配 %q", text)
				}
				var sc scanScratch
				if !gate.empty() && !gate.mayMatch(text, &sc) {
					t.Fatalf("门拒绝了真实匹配 %q（漏检缺陷）: %+v", text, gate)
				}
			}
		})
	}
}

// TestPrefilterNestedAlternationDetection 用真实脱敏路径确认不会漏检。
func TestPrefilterNestedAlternationDetection(t *testing.T) {
	set, err := CompileDetectorSet([]DetectorSpec{{Category: "custom.demo_alt", Pattern: `(?:foo|bar)baz|qux`}})
	if err != nil {
		t.Fatal(err)
	}
	res := ScrubFieldsWith(set, map[string]any{"text": "barbaz"})
	if !strings.Contains(res.Fields["text"].(string), "[已脱敏:custom.demo_alt]") {
		t.Fatalf("barbaz 未被脱敏（漏检）: %v", res.Fields["text"])
	}
}

// TestPrefilterPropertyNoFalseNegatives 是不变量测试：对每条内置规则，只要
// 正则命中文本，条件门也必须放行（门为假 ⇒ 正则必不匹配）。
func TestPrefilterPropertyNoFalseNegatives(t *testing.T) {
	alphabet := []rune("abcABC0123@.:/_-=+?\"' <>()[]{}\\|*\n\tſK")
	set := DefaultDetectorSet()
	rng := rand.New(rand.NewSource(20261113))

	texts := make([]string, 0, 2048)
	for _, samples := range prefilterSamples {
		for _, s := range samples {
			texts = append(texts, s)
			for i := 0; i < 20; i++ {
				texts = append(texts, mutateText(rng, s, alphabet))
			}
		}
	}
	for _, samples := range prefilterCounterExamples {
		texts = append(texts, samples...)
	}
	for i := 0; i < 500; i++ {
		n := rng.Intn(64)
		b := make([]rune, n)
		for j := range b {
			b[j] = alphabet[rng.Intn(len(alphabet))]
		}
		texts = append(texts, string(b))
	}

	for _, text := range texts {
		for _, d := range set.detectors {
			if !d.re.MatchString(text) {
				continue
			}
			var sc scanScratch
			if !d.gate.empty() && !d.gate.mayMatch(text, &sc) {
				t.Fatalf("%s: 文本 %q 被正则命中但门拒绝（漏检缺陷）: %+v", d.category, text, d.gate)
			}
		}
	}
}

// mutateText 对种子文本做 1–3 次随机增删改，构造“接近命中”的对抗样本。
func mutateText(rng *rand.Rand, s string, alphabet []rune) string {
	b := []rune(s)
	for n := rng.Intn(3) + 1; n > 0; n-- {
		if len(b) == 0 {
			b = append(b, alphabet[rng.Intn(len(alphabet))])
			continue
		}
		pos := rng.Intn(len(b))
		switch rng.Intn(3) {
		case 0: // 插入
			b = append(b[:pos], append([]rune{alphabet[rng.Intn(len(alphabet))]}, b[pos:]...)...)
		case 1: // 删除
			b = append(b[:pos], b[pos+1:]...)
		default: // 替换
			b[pos] = alphabet[rng.Intn(len(alphabet))]
		}
	}
	return string(b)
}

// TestPrefilterPropertyCustomPatterns 针对嵌套 alternation 结构做性质测试：
// 只要正则命中，门就必须放行。覆盖折叠、数字门与析取分支的组合。
func TestPrefilterPropertyCustomPatterns(t *testing.T) {
	patterns := []string{
		`(?:foo|bar)baz|qux`,
		`(?i)(?:alpha|beta)_secret|gamma`,
		`(?:a|b)(?:c|d)`,
		`(?:x|y)\d{3}(?:p|q)`,
		`(?:foo|bar)*(?:baz|qux)`,
		`(?:(?:a|ab)c|d)+e`,
		`(?:p|q){2,3}z`,
		`(?i)(?:key|pass)word=\w+`,
		`\b(?:ab|cd)\d{2,4}(?:ef|gh)\b`,
		`(?:abc|abd|xyz)`,
	}
	alphabet := []rune("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-= ſK")
	rng := rand.New(rand.NewSource(20261114))
	for _, pattern := range patterns {
		re := regexp.MustCompile(pattern)
		gate := compilePrefilter(pattern)
		for i := 0; i < 3000; i++ {
			n := rng.Intn(24)
			b := make([]rune, n)
			for j := range b {
				b[j] = alphabet[rng.Intn(len(alphabet))]
			}
			text := string(b)
			if !re.MatchString(text) {
				continue
			}
			var sc scanScratch
			if !gate.empty() && !gate.mayMatch(text, &sc) {
				t.Fatalf("pattern %q 文本 %q 被正则命中但门拒绝（漏检）: %+v", pattern, text, gate)
			}
		}
	}
}

// TestCredentialPasswordGateKeepsFactoredBranches 是漏检缺陷的业务回归：
// regexp/syntax 会把 password/passwd/pwd 的公共前缀 "p" 提出来，旧门只保留
// 其中一个后缀（如 "ASSWORD"），导致 "pwd = ..." 之类真实凭证被跳过。
func TestCredentialPasswordGateKeepsFactoredBranches(t *testing.T) {
	set := DefaultDetectorSet()
	var d *detector
	for i := range set.detectors {
		if set.detectors[i].category == "credential.password" {
			d = &set.detectors[i]
		}
	}
	if d == nil {
		t.Fatal("缺少 credential.password 规则")
	}
	texts := []string{
		`password = "hunter2hunter2"`,
		`passwd = "hunter2hunter2"`,
		`pwd = "hunter2hunter2"`,
		`token: "abcdefgh1234"`,
		`api_key=abcdefgh1234`,
		`access_key=abcdefgh1234`,
		`client_secret=abcdefgh1234`,
		`auth_token=abcdefgh1234`,
	}
	for _, text := range texts {
		if !d.re.MatchString(text) {
			t.Fatalf("用例前提失效：正则不匹配 %q", text)
		}
		var sc scanScratch
		if !d.gate.mayMatch(text, &sc) {
			t.Fatalf("credential.password 门拒绝了真实匹配 %q（漏检）", text)
		}
		res := ScrubFieldsWith(set, map[string]any{"prompt": text})
		if !strings.Contains(res.Fields["prompt"].(string), "[已脱敏:credential.password]") {
			t.Fatalf("%q 未被脱敏: %v", text, res.Fields["prompt"])
		}
	}
}
