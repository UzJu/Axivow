package secrets

// 规则定义、熵阈值与值级 allowlist。

import (
	"math"
	"regexp"
	"strings"
)

// 熵与邻近关键词阈值。
const (
	// MinEntropyBase64 是明文/编码片段按 base64 字母表估算的最小信息熵（bits/char）。
	MinEntropyBase64 = 4.5
	// MinEntropyHex 是纯十六进制片段的最小信息熵（bits/char）。
	MinEntropyHex = 3.0
	// KeywordWindow 是“密钥关键词”与候选串之间允许的最大字符距离。
	KeywordWindow = 20
	// MaxCandidateLength 限制单条候选串长度，避免对超长文本片段做误判和昂贵计算。
	MaxCandidateLength = 256
)

// proximityKeywords 是邻近关键词。命中任意一个即认为候选串处于凭证语境。
var proximityKeywords = []string{
	"key", "token", "secret", "password", "passwd", "pwd",
	"credential", "passphrase", "auth",
}

type entropySpec struct {
	base64 float64 // 非纯 hex 值的最小熵；0 表示不做熵检查
	hex    float64 // 纯 hex 值的最小熵
}

type rule struct {
	id          string
	category    string
	description string
	severity    Severity
	confidence  float64
	re          *regexp.Regexp
	group       int // 真实密钥值所在的捕获组；0 表示整个匹配
	// requireKeyword 要求候选值 KeywordWindow 范围内出现关键词。
	requireKeyword bool
	entropy        entropySpec
	// generic 表示通用规则，应用 UUID、git SHA、纯数字等额外 allowlist。
	generic bool
	// skipDecoded 表示不在 base64/hex 解码后的文本上重复匹配。
	skipDecoded bool
}

// RuleInfo 是规则的只读元数据，供报告和测试使用。
type RuleInfo struct {
	ID          string
	Category    string
	Severity    Severity
	Confidence  float64
	Description string
}

// Rules 返回全部内置规则的元数据副本。
func Rules() []RuleInfo {
	out := make([]RuleInfo, 0, len(allRules))
	for _, r := range allRules {
		out = append(out, RuleInfo{
			ID:          r.id,
			Category:    r.category,
			Severity:    r.severity,
			Confidence:  r.confidence,
			Description: r.description,
		})
	}
	return out
}

// allRules 的顺序即优先级：供应商专用规则在前，通用规则在后；
// 同一位置只保留最先命中的规则。
var allRules = []rule{
	// ---- 供应商专用 ----
	{
		id: "anthropic.api_key", category: CategoryAPIKey, severity: SeverityCritical, confidence: 0.95,
		description: "Anthropic API Key（sk-ant-）",
		re:          regexp.MustCompile(`\bsk-ant-[A-Za-z0-9_-]{8,}\b`),
	},
	{
		id: "openai.api_key", category: CategoryAPIKey, severity: SeverityCritical, confidence: 0.95,
		description: "OpenAI API Key（sk-/sk-proj-）",
		re:          regexp.MustCompile(`\bsk-(?:proj-[A-Za-z0-9_-]{20,}|[A-Za-z0-9]{20,})\b`),
	},
	{
		id: "aws.access_key_id", category: CategoryAPIKey, severity: SeverityCritical, confidence: 0.95,
		description: "AWS 访问密钥 ID（AKIA/ASIA 等前缀）",
		re:          regexp.MustCompile(`\b(?:AKIA|ASIA|AGPA|AIDA|AROA|AIPA|ANPA|ANVA|ASCA)[0-9A-Z]{16}\b`),
	},
	{
		id: "aws.secret_access_key", category: CategoryAPIKey, severity: SeverityCritical, confidence: 0.85,
		description: "AWS Secret Access Key（40 位 base64，需邻近关键词）",
		re:          regexp.MustCompile(`(?:^|[^A-Za-z0-9+/=])([A-Za-z0-9+/=]{40})(?:$|[^A-Za-z0-9+/=])`),
		group:       1, requireKeyword: true,
		entropy: entropySpec{base64: MinEntropyBase64},
	},
	{
		id: "slack.token", category: CategoryToken, severity: SeverityCritical, confidence: 0.95,
		description: "Slack 令牌（xox[baprs]-）",
		re:          regexp.MustCompile(`\bxox[baprs]-[0-9A-Za-z-]{10,}\b`),
	},
	{
		id: "stripe.secret_key_live", category: CategoryAPIKey, severity: SeverityCritical, confidence: 0.95,
		description: "Stripe 生产密钥（sk_live_/rk_live_）",
		re:          regexp.MustCompile(`\b(?:sk|rk)_live_[0-9A-Za-z]{16,}\b`),
	},
	{
		id: "stripe.secret_key_test", category: CategoryAPIKey, severity: SeverityHigh, confidence: 0.9,
		description: "Stripe 测试密钥（sk_test_/rk_test_）",
		re:          regexp.MustCompile(`\b(?:sk|rk)_test_[0-9A-Za-z]{16,}\b`),
	},
	{
		id: "github.token", category: CategoryToken, severity: SeverityCritical, confidence: 0.95,
		description: "GitHub 令牌（ghp_/gho_/ghu_/ghs_/ghr_）",
		re:          regexp.MustCompile(`\b(?:ghp|gho|ghu|ghs|ghr)_[A-Za-z0-9]{30,}\b`),
	},
	{
		id: "github.fine_grained_token", category: CategoryToken, severity: SeverityCritical, confidence: 0.95,
		description: "GitHub fine-grained PAT（github_pat_）",
		re:          regexp.MustCompile(`\bgithub_pat_[A-Za-z0-9_]{60,}\b`),
	},
	{
		id: "gcp.api_key", category: CategoryAPIKey, severity: SeverityHigh, confidence: 0.95,
		description: "Google Cloud API Key（AIza）",
		re:          regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{35}\b`),
	},
	{
		id: "azure.storage_account_key", category: CategoryAPIKey, severity: SeverityCritical, confidence: 0.95,
		description: "Azure 存储账户密钥（AccountKey=88 位 base64）",
		re:          regexp.MustCompile(`(?i)\bAccountKey\s*=\s*([A-Za-z0-9+/]{86}==)`),
		group:       1,
	},
	{
		id: "azure.sas_signature", category: CategoryToken, severity: SeverityHigh, confidence: 0.8,
		description: "Azure SAS 签名（sig= 参数）",
		re:          regexp.MustCompile(`(?i)[?&;]sig=([A-Za-z0-9%+/=]{40,})`),
		group:       1,
	},
	{
		id: "azure.client_secret", category: CategoryAPIKey, severity: SeverityHigh, confidence: 0.75,
		description: "Azure AD 客户端密钥（client_secret 赋值）",
		re:          regexp.MustCompile(`(?i)\b(?:azure[_-]?)?client[_-]?secret\b\s*[:=]\s*["']?([A-Za-z0-9_~.\-]{30,64})["']?`),
		group:       1,
		entropy:     entropySpec{base64: 3.5},
	},
	{
		id: "twilio.api_key_sid", category: CategoryAPIKey, severity: SeverityHigh, confidence: 0.85,
		description: "Twilio API Key SID（SK + 32 位 hex）",
		re:          regexp.MustCompile(`\bSK[0-9a-fA-F]{32}\b`),
	},
	{
		id: "twilio.auth_token", category: CategoryToken, severity: SeverityHigh, confidence: 0.8,
		description: "Twilio Auth Token（auth_token 赋值的 32 位 hex）",
		re:          regexp.MustCompile(`(?i)\b(?:twilio[_-]?(?:auth[_-]?)?token|auth[_-]?token)\b\s*[:=]\s*["']?([0-9a-fA-F]{32})["']?`),
		group:       1,
	},
	{
		id: "sendgrid.api_key", category: CategoryAPIKey, severity: SeverityCritical, confidence: 0.95,
		description: "SendGrid API Key（SG.<22>.<43>）",
		re:          regexp.MustCompile(`\bSG\.[A-Za-z0-9_-]{22}\.[A-Za-z0-9_-]{43}\b`),
	},

	// ---- 通用 ----
	{
		id: "generic.api_key", category: CategoryAPIKey, severity: SeverityHigh, confidence: 0.6,
		description: "指定式 API Key/Token 赋值（需关键词且满足熵阈值）",
		re:          regexp.MustCompile(`(?i)\b(?:api[_-]?key|apikey|access[_-]?key|secret[_-]?key|client[_-]?secret|private[_-]?key|auth[_-]?token|access[_-]?token)\b\s*[:=]\s*["']?([A-Za-z0-9+/_.\-]{12,256}={0,2})["']?`),
		group:       1, generic: true,
		entropy: entropySpec{base64: MinEntropyBase64, hex: MinEntropyHex},
	},
	{
		id: "generic.password", category: CategoryPassword, severity: SeverityHigh, confidence: 0.7,
		description: "口令赋值（password/passwd/pwd/passphrase）",
		re:          regexp.MustCompile(`(?i)\b(?:password|passwd|pwd|passphrase)\b\s*[:=]\s*["']?([^\s"';,)\]}]{6,256})["']?`),
		group:       1, generic: true,
	},
	{
		id: "generic.high_entropy_base64", category: CategoryToken, severity: SeverityHigh, confidence: 0.5,
		description: "高熵 base64 片段且邻近关键词",
		re:          regexp.MustCompile(`(?:^|[^A-Za-z0-9+/_])([A-Za-z0-9+/]{20,256}={0,2})(?:$|[^A-Za-z0-9+/=])`),
		group:       1, requireKeyword: true, generic: true, skipDecoded: true,
		entropy: entropySpec{base64: MinEntropyBase64},
	},
	{
		id: "generic.high_entropy_hex", category: CategoryToken, severity: SeverityHigh, confidence: 0.5,
		description: "高熵 hex 片段且邻近关键词",
		re:          regexp.MustCompile(`(?:^|[^0-9A-Fa-f])([0-9A-Fa-f]{32,256})(?:$|[^0-9A-Fa-f])`),
		group:       1, requireKeyword: true, generic: true, skipDecoded: true,
		entropy: entropySpec{hex: MinEntropyHex},
	},
}

// shannonEntropy 计算字符串的 Shannon 熵（bits/char）。
func shannonEntropy(s string) float64 {
	if s == "" {
		return 0
	}
	counts := make(map[rune]int, len(s))
	n := 0
	for _, r := range s {
		counts[r]++
		n++
	}
	var e float64
	for _, c := range counts {
		p := float64(c) / float64(n)
		e -= p * math.Log2(p)
	}
	return e
}

func isHexString(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') && (c < 'A' || c > 'F') {
			return false
		}
	}
	return true
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// entropyOK 按值的字符集选择一个熵阈值。
func (r *rule) entropyOK(value string) bool {
	if r.entropy.base64 == 0 && r.entropy.hex == 0 {
		return true
	}
	e := shannonEntropy(value)
	if isHexString(value) && r.entropy.hex > 0 {
		return e >= r.entropy.hex
	}
	if r.entropy.base64 > 0 {
		return e >= r.entropy.base64
	}
	return true
}

// keywordNear 检查 [start,end) 两端 KeywordWindow 内是否出现凭证关键词。
func keywordNear(text string, start, end int) bool {
	lo, hi := start-KeywordWindow, end+KeywordWindow
	if lo < 0 {
		lo = 0
	}
	if hi > len(text) {
		hi = len(text)
	}
	window := strings.ToLower(text[lo:hi])
	for _, k := range proximityKeywords {
		if strings.Contains(window, k) {
			return true
		}
	}
	return false
}

// allowlisted 判断候选值是否应被抑制。context 为候选值所在文本（原文行或解码文本）。
func allowlisted(r *rule, value, context string) bool {
	if value == "" {
		return true
	}
	if isTemplateValue(value) || isPlaceholderValue(value) {
		return true
	}
	// 供应商前缀 + 固定长度已经是很强的证据；顺序数字/重复字符启发式只用于通用规则，
	// 避免把带真实前缀、但恰好包含 1234 的密钥误判为占位符。
	if !r.generic {
		return false
	}
	if hasSequentialDigits(value, 4) || hasRepeatedRun(value, 6) {
		return true
	}
	if isUUIDValue(value) || isAllDigits(value) {
		return true
	}
	if isGitSHAValue(value, context) {
		return true
	}
	// "test" 只在通用规则、低熵值上视为占位符，避免放过真实测试密钥（sk_test_ 等）。
	if strings.Contains(strings.ToLower(value), "test") && shannonEntropy(value) < MinEntropyBase64 {
		return true
	}
	return false
}

// isTemplateValue 识别 shell/模板占位（${VAR}、{{ .Var }}、<% %>、$VAR）。
func isTemplateValue(v string) bool {
	if strings.Contains(v, "${") || strings.Contains(v, "{{") || strings.Contains(v, "<%") ||
		strings.Contains(v, "}}") || strings.Contains(v, "%>") {
		return true
	}
	switch v[0] {
	case '$', '<', '%':
		return true
	}
	return false
}

// isPlaceholderValue 识别文档示例与占位词。
func isPlaceholderValue(v string) bool {
	lower := strings.ToLower(v)
	for _, p := range []string{
		"example", "sample", "placeholder", "dummy", "fake", "changeme",
		"change_me", "redacted", "xxxx", "your_", "your-", "yourkey",
		"insert_", "replace_me", "foobar",
	} {
		if strings.Contains(lower, p) {
			return true
		}
	}
	return false
}

// hasSequentialDigits 检测连续递增或递减的数字串（如 1234、9876）。
func hasSequentialDigits(v string, minRun int) bool {
	if len(v) < minRun {
		return false
	}
	up, down := 1, 1
	for i := 1; i < len(v); i++ {
		a, b := v[i-1], v[i]
		if b == a+1 {
			up++
		} else {
			up = 1
		}
		if b == a-1 {
			down++
		} else {
			down = 1
		}
		if up >= minRun || down >= minRun {
			return true
		}
	}
	return false
}

// hasRepeatedRun 检测同一字符连续出现（如 000000、AAAAAA）。
func hasRepeatedRun(v string, minRun int) bool {
	run := 1
	for i := 1; i < len(v); i++ {
		if v[i] == v[i-1] {
			run++
			if run >= minRun {
				return true
			}
		} else {
			run = 1
		}
	}
	return false
}

var uuidRe = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

func isUUIDValue(v string) bool {
	return uuidRe.MatchString(v)
}

// isGitSHAValue 识别 git commit SHA：40/64 位完整哈希，或带 git 语境的长短哈希。
func isGitSHAValue(v, context string) bool {
	if !isHexString(v) {
		return false
	}
	switch len(v) {
	case 40, 64:
		return true
	case 7, 8, 9, 10, 11, 12:
		lower := strings.ToLower(context)
		for _, w := range []string{"git", "commit", "revision", "sha", "tree"} {
			if strings.Contains(lower, w) {
				return true
			}
		}
	}
	return false
}
