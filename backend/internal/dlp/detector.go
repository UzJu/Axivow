// Package dlp 管理敏感数据识别规则（detector）与运行时的敏感数据防护策略。
//
// 本文件中的内置检测器是下发策略里的权威默认值（Backend 为权威来源）；
// Agent 内置的同名列表只是未收到策略时的兜底默认，两端分类名与正则保持一致。
package dlp

import (
	"errors"
	"fmt"
	"regexp"
	"sort"
)

// Detector 是一类敏感数据的识别规则。
type Detector struct {
	Category       string `json:"category" yaml:"category"`
	Name           string `json:"name" yaml:"name"`
	Description    string `json:"description" yaml:"description"`
	Pattern        string `json:"pattern" yaml:"pattern"`
	Validator      string `json:"validator" yaml:"validator"` // ""|"none"|"luhn"|"phone_digits"
	Enabled        bool   `json:"enabled" yaml:"enabled"`
	Builtin        bool   `json:"builtin" yaml:"builtin"`
	Sample         string `json:"sample,omitempty" yaml:"sample,omitempty"`
	CounterExample string `json:"counter_example,omitempty" yaml:"counter_example,omitempty"`
}

// Rule 把检测器命中映射到某个事件字段上的处理动作。
type Rule struct {
	ID       string `json:"id" yaml:"id"`
	Priority int    `json:"priority" yaml:"priority"`
	Event    string `json:"event" yaml:"event"`
	Field    string `json:"field" yaml:"field"`
	Detector string `json:"detector" yaml:"detector"`
	Action   string `json:"action" yaml:"action"` // deny|redact
	// Mode 是规则级执行模式，取值 ""|observe|block；空表示继承策略的 spec.mode。
	Mode        string `json:"mode,omitempty" yaml:"mode,omitempty"`
	Replacement string `json:"replacement,omitempty" yaml:"replacement,omitempty"`
}

// 检测器分类与规则动作的取值。
const (
	ValidatorNone        = "none"
	ValidatorLuhn        = "luhn"
	ValidatorPhoneDigits = "phone_digits"

	ActionDeny   = "deny"
	ActionRedact = "redact"

	maxDetectors    = 100
	maxCategoryLen  = 96
	maxPatternBytes = 512
)

var categoryPattern = regexp.MustCompile(`^[a-z][a-z0-9_]*(\.[a-z0-9_]+)+$`)

// BuiltinDetectors 返回内置检测器副本。调用方可以修改返回值，不会影响包内状态。
func BuiltinDetectors() []Detector {
	out := make([]Detector, len(builtinDetectors))
	copy(out, builtinDetectors)
	return out
}

// builtinDetectors 的正则与 Agent 兜底默认值逐字一致。
// 顺序即脱敏优先级：先匹配具体云厂商/协议格式，再匹配通用口令与泛化规则，
// 避免宽泛规则抢先改写特定分类。所有正则必须兼容 Go RE2（不支持环视/反向引用）。
var builtinDetectors = []Detector{
	{
		Category:    "secret.private_key",
		Name:        "私钥内容",
		Description: "检测 PEM（RSA/EC/OpenSSH）私钥块",
		Pattern:     `(?s)-----BEGIN [A-Z ]*PRIVATE KEY-----.*?-----END [A-Z ]*PRIVATE KEY-----`,
		Validator:   ValidatorNone,
		Enabled:     true,
		Builtin:     true,
	},
	{
		Category:    "cloud.aws_access_key",
		Name:        "AWS 访问密钥 ID",
		Description: "检测 AWS Access Key ID（AKIA/ASIA 等前缀）",
		Pattern:     `\b(?:A3T[A-Z0-9]|AKIA|ASIA|ABIA|ACCA)[A-Z0-9]{16}\b`,
		Validator:   ValidatorNone,
		Enabled:     true,
		Builtin:     true,
	},
	{
		Category:    "cloud.aws_secret_key",
		Name:        "AWS Secret Access Key",
		Description: "检测 aws_secret_access_key 赋值中的 40 位密钥",
		Pattern:     `(?i)aws_secret_access_key\s*[:=]\s*["']?[A-Za-z0-9/+=]{40}["']?`,
		Validator:   ValidatorNone,
		Enabled:     true,
		Builtin:     true,
	},
	{
		Category:    "cloud.gcp_api_key",
		Name:        "Google Cloud API Key",
		Description: "检测 GCP 风格的 AIza 前缀 API Key",
		Pattern:     `\bAIza[0-9A-Za-z_-]{35}\b`,
		Validator:   ValidatorNone,
		Enabled:     true,
		Builtin:     true,
	},
	{
		Category:    "cloud.gcp_oauth_secret",
		Name:        "Google OAuth 客户端密钥",
		Description: "检测 GOCSPX 前缀的 OAuth client secret",
		Pattern:     `\bGOCSPX-[A-Za-z0-9_-]{28}\b`,
		Validator:   ValidatorNone,
		Enabled:     true,
		Builtin:     true,
	},
	{
		Category:    "cloud.azure_storage_key",
		Name:        "Azure 存储账户密钥",
		Description: "检测 AccountKey= 后的 88 位 Base64 存储密钥",
		Pattern:     `(?i)accountkey\s*=\s*[A-Za-z0-9+/]{86}==`,
		Validator:   ValidatorNone,
		Enabled:     true,
		Builtin:     true,
	},
	{
		Category:    "cloud.aliyun_access_key",
		Name:        "阿里云 AccessKey ID",
		Description: "检测 LTAI 前缀的阿里云 AccessKey ID",
		Pattern:     `\bLTAI[A-Za-z0-9]{12,20}\b`,
		Validator:   ValidatorNone,
		Enabled:     true,
		Builtin:     true,
	},
	{
		Category:    "cloud.tencent_secret_id",
		Name:        "腾讯云 SecretId",
		Description: "检测 AKID 前缀的腾讯云 SecretId",
		Pattern:     `\bAKID[A-Za-z0-9]{13,32}\b`,
		Validator:   ValidatorNone,
		Enabled:     true,
		Builtin:     true,
	},
	{
		Category:    "cloud.volcengine_access_key",
		Name:        "火山引擎 AccessKey",
		Description: "检测 AKLT/AKTP 前缀的火山引擎 AccessKey",
		Pattern:     `\b(?:AKLT|AKTP)[A-Za-z0-9]{40,70}\b`,
		Validator:   ValidatorNone,
		Enabled:     true,
		Builtin:     true,
	},
	{
		Category:    "cloud.github_token",
		Name:        "GitHub 令牌",
		Description: "检测 ghp_/gho_/ghu_/ghs_/ghr_ 与 github_pat_ 令牌",
		Pattern:     `\b(?:gh[pousr]_[A-Za-z0-9]{36}|github_pat_[A-Za-z0-9_]{82})\b`,
		Validator:   ValidatorNone,
		Enabled:     true,
		Builtin:     true,
	},
	{
		Category:    "cloud.gitlab_token",
		Name:        "GitLab 令牌",
		Description: "检测 glpat- 前缀的 GitLab Personal Access Token",
		Pattern:     `\bglpat-[A-Za-z0-9_-]{20,}\b`,
		Validator:   ValidatorNone,
		Enabled:     true,
		Builtin:     true,
	},
	{
		Category:    "cloud.slack_token",
		Name:        "Slack 令牌",
		Description: "检测 xoxb/xoxp/xoxr 等 Slack 令牌",
		Pattern:     `\bxox[baprs]-[A-Za-z0-9-]{10,}\b`,
		Validator:   ValidatorNone,
		Enabled:     true,
		Builtin:     true,
	},
	{
		Category:    "cloud.stripe_key",
		Name:        "Stripe 密钥",
		Description: "检测 Stripe live 模式 secret/restricted key",
		Pattern:     `\b(?:sk|rk)_live_[0-9A-Za-z]{24,}\b`,
		Validator:   ValidatorNone,
		Enabled:     true,
		Builtin:     true,
	},
	{
		Category:    "cloud.digitalocean_token",
		Name:        "DigitalOcean 令牌",
		Description: "检测 dop_v1_ 前缀的 DigitalOcean API Token",
		Pattern:     `\bdop_v1_[a-f0-9]{64}\b`,
		Validator:   ValidatorNone,
		Enabled:     true,
		Builtin:     true,
	},
	{
		Category:    "cloud.huggingface_token",
		Name:        "Hugging Face 令牌",
		Description: "检测 hf_ 前缀的 Hugging Face Access Token",
		Pattern:     `\bhf_[A-Za-z0-9]{34}\b`,
		Validator:   ValidatorNone,
		Enabled:     true,
		Builtin:     true,
	},
	{
		Category:    "cloud.npm_token",
		Name:        "npm 令牌",
		Description: "检测 npm_ 前缀的 npm Access Token",
		Pattern:     `\bnpm_[A-Za-z0-9]{36}\b`,
		Validator:   ValidatorNone,
		Enabled:     true,
		Builtin:     true,
	},
	{
		Category:    "cloud.sendgrid_key",
		Name:        "SendGrid 密钥",
		Description: "检测 SG. 前缀的 SendGrid API Key",
		Pattern:     `\bSG\.[A-Za-z0-9_-]{22}\.[A-Za-z0-9_-]{43}\b`,
		Validator:   ValidatorNone,
		Enabled:     true,
		Builtin:     true,
	},
	{
		Category:    "cloud.shopify_token",
		Name:        "Shopify 令牌",
		Description: "检测 shpat_ 前缀的 Shopify Admin API Token",
		Pattern:     `\bshpat_[a-fA-F0-9]{32}\b`,
		Validator:   ValidatorNone,
		Enabled:     true,
		Builtin:     true,
	},
	{
		Category:    "secret.jwt",
		Name:        "JWT 令牌",
		Description: "检测三段式 JSON Web Token",
		Pattern:     `\beyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\b`,
		Validator:   ValidatorNone,
		Enabled:     true,
		Builtin:     true,
	},
	{
		Category:    "secret.connection_string",
		Name:        "数据库/消息连接串",
		Description: "检测包含口令的 postgres/mysql/mongodb/redis 等连接串",
		Pattern:     `(?i)\b(?:postgres(?:ql)?|mysql|mariadb|mongodb(?:\+srv)?|redis|rediss|amqps?|mssql|sqlserver)://[^\s"'<>]*:[^\s"'<>@]+@[^\s"'<>]+`,
		Validator:   ValidatorNone,
		Enabled:     true,
		Builtin:     true,
	},
	{
		Category:    "secret.basic_auth",
		Name:        "Basic 认证头",
		Description: "检测 Authorization: Basic 头中的凭据",
		Pattern:     `(?i)\bauthorization\s*:\s*basic\s+[A-Za-z0-9+/=]{8,}`,
		Validator:   ValidatorNone,
		Enabled:     true,
		Builtin:     true,
	},
	{
		Category:    "secret.bearer_token",
		Name:        "Bearer 令牌头",
		Description: "检测 Authorization: Bearer 头中的访问令牌",
		Pattern:     `(?i)\bauthorization\s*:\s*bearer\s+[A-Za-z0-9._~+/-]{16,}`,
		Validator:   ValidatorNone,
		Enabled:     true,
		Builtin:     true,
	},
	{
		Category:    "secret.api_key",
		Name:        "通用 API 密钥",
		Description: "检测 Anthropic、OpenAI、GitHub、Google、Slack 等常见 API 密钥格式（兜底）",
		Pattern:     `(sk-ant-[A-Za-z0-9_-]{8,}|sk-[A-Za-z0-9]{20,}|ghp_[A-Za-z0-9]{30,}|AIza[0-9A-Za-z_-]{30,}|xox[baprs]-[A-Za-z0-9-]{10,})`,
		Validator:   ValidatorNone,
		Enabled:     true,
		Builtin:     true,
	},
	{
		Category:    "credential.password",
		Name:        "口令与令牌赋值",
		Description: "检测 password、secret、api_key、token 等键值赋值中的凭证",
		Pattern:     `(?i)(password|passwd|pwd|secret|token|api[_-]?key|apikey|access[_-]?key|secret[_-]?key|client[_-]?secret|auth[_-]?token)\s*[:=]\s*["']?[^\s"']{8,}["']?`,
		Validator:   ValidatorNone,
		Enabled:     true,
		Builtin:     true,
	},
	{
		Category:    "finance.iban",
		Name:        "IBAN 银行账号",
		Description: "检测常见国家 IBAN 格式的银行账号",
		Pattern:     `\b(?:DE[0-9]{20}|FR[0-9]{25}|GB[0-9]{2}[A-Z]{4}[0-9]{14}|NL[0-9]{2}[A-Z]{4}[0-9]{10}|ES[0-9]{22}|IT[0-9]{2}[A-Z][0-9]{10}[A-Z0-9]{12}|CH[0-9]{2}[A-Z0-9]{5}[0-9]{12})\b`,
		Validator:   ValidatorNone,
		Enabled:     true,
		Builtin:     true,
	},
	{
		Category:    "finance.swift_bic",
		Name:        "SWIFT/BIC 代码",
		Description: "检测标注为 swift/bic 的银行识别码",
		Pattern:     `(?i)\b(?:swift|bic)(?:\s*code)?\s*[:#]?\s*[A-Z]{6}[A-Z0-9]{2}(?:[A-Z0-9]{3})?\b`,
		Validator:   ValidatorNone,
		Enabled:     true,
		Builtin:     true,
	},
	{
		Category:    "finance.crypto_wallet",
		Name:        "加密货币钱包地址",
		Description: "检测比特币与以太坊钱包地址",
		Pattern:     `\b(?:bc1[a-z0-9]{25,62}|[13][a-km-zA-HJ-NP-Z1-9]{25,34}|0x[a-fA-F0-9]{40})\b`,
		Validator:   ValidatorNone,
		Enabled:     true,
		Builtin:     true,
	},
	{
		Category:    "pii.cn_id",
		Name:        "中国大陆身份证号",
		Description: "检测 18 位身份证号（含出生日期形态）",
		Pattern:     `\b[1-9][0-9]{5}(?:18|19|20)[0-9]{2}(?:0[1-9]|1[0-2])(?:0[1-9]|[12][0-9]|3[01])[0-9]{3}[0-9Xx]\b`,
		Validator:   ValidatorNone,
		Enabled:     true,
		Builtin:     true,
	},
	{
		Category:    "pii.phone",
		Name:        "电话号码",
		Description: "按电话号码分组形态检测 8-15 位号码（支持国际区号、括号与分隔符）",
		Pattern:     `\+\d{8,15}|\+\d{1,3}[ -]\d{7,12}|\(\d{2,4}\)[ -]?\d{3}[ -]\d{4}|\d{2,4}[ -]\d{3,4}[ -]\d{4}|\d{3,4}[ -]\d{7,8}|\b1[3-9]\d{9}\b`,
		Validator:   ValidatorPhoneDigits,
		Enabled:     true,
		Builtin:     true,
	},
	{
		Category:    "pii.credit_card",
		Name:        "银行卡号",
		Description: "检测通过 Luhn 校验的银行卡号",
		Pattern:     `(?:\d[ -]?){12,18}\d`,
		Validator:   ValidatorLuhn,
		Enabled:     true,
		Builtin:     true,
	},
	{
		Category:    "pii.us_ssn",
		Name:        "美国社会安全号",
		Description: "检测标注为 SSN 的 9 位社会安全号",
		Pattern:     `(?i)\b(?:ssn|social security(?: number)?)\s*[#:=]?\s*[0-9]{3}-[0-9]{2}-[0-9]{4}\b`,
		Validator:   ValidatorNone,
		Enabled:     true,
		Builtin:     true,
	},
	{
		Category:    "pii.passport",
		Name:        "护照号码",
		Description: "检测标注为 passport 的 6-9 位护照号码",
		Pattern:     `(?i)\bpassport(?:\s*(?:no|number|#))?\s*[:#]?\s*[A-Z0-9]{6,9}\b`,
		Validator:   ValidatorNone,
		Enabled:     true,
		Builtin:     true,
	},
	{
		Category:    "pii.email",
		Name:        "邮箱地址",
		Description: "检测电子邮件地址",
		Pattern:     `[a-zA-Z0-9._%+\-]+@[a-zA-Z0-9.\-]+\.[a-zA-Z]{2,}`,
		Validator:   ValidatorNone,
		Enabled:     true,
		Builtin:     true,
	},
}

// MergeBuiltins 以内置检测器为底合并自定义配置：
//   - category 与内置相同的项覆盖 pattern/name/description/validator/enabled，
//     Builtin 保持 true；
//   - 新 category 追加为 Builtin=false；
//   - 结果按 category 排序并做完整校验。
func MergeBuiltins(custom []Detector) ([]Detector, error) {
	merged := BuiltinDetectors()
	index := make(map[string]int, len(merged)+len(custom))
	for i := range merged {
		index[merged[i].Category] = i
	}
	seen := make(map[string]bool, len(custom))
	for _, c := range custom {
		if seen[c.Category] {
			return nil, fmt.Errorf("检测分类重复: %s", c.Category)
		}
		seen[c.Category] = true
		if i, ok := index[c.Category]; ok {
			merged[i].Pattern = c.Pattern
			merged[i].Name = c.Name
			merged[i].Description = c.Description
			merged[i].Validator = c.Validator
			merged[i].Enabled = c.Enabled
			continue
		}
		c.Builtin = false
		merged = append(merged, c)
		index[c.Category] = len(merged) - 1
	}
	sort.Slice(merged, func(i, j int) bool { return merged[i].Category < merged[j].Category })
	if err := ValidateDetectors(merged); err != nil {
		return nil, err
	}
	return merged, nil
}

// ValidateDetectors 校验检测器集合的分类、正则、校验器、数量与唯一性。
func ValidateDetectors(detectors []Detector) error {
	if len(detectors) > maxDetectors {
		return fmt.Errorf("检测器数量 %d 超过上限 %d", len(detectors), maxDetectors)
	}
	seen := make(map[string]bool, len(detectors))
	for _, d := range detectors {
		if d.Category == "" {
			return errors.New("检测分类不能为空")
		}
		if len(d.Category) > maxCategoryLen {
			return fmt.Errorf("检测分类 %q 超过 %d 字节", d.Category, maxCategoryLen)
		}
		if !categoryPattern.MatchString(d.Category) {
			return fmt.Errorf("检测分类 %q 格式无效，需形如 pii.email", d.Category)
		}
		if seen[d.Category] {
			return fmt.Errorf("检测分类重复: %s", d.Category)
		}
		seen[d.Category] = true
		if d.Pattern == "" {
			return fmt.Errorf("检测分类 %s 的正则不能为空", d.Category)
		}
		if len(d.Pattern) > maxPatternBytes {
			return fmt.Errorf("检测分类 %s 的正则超过 %d 字节", d.Category, maxPatternBytes)
		}
		if _, err := regexp.Compile(d.Pattern); err != nil {
			return fmt.Errorf("检测分类 %s 的正则无效: %w", d.Category, err)
		}
		switch d.Validator {
		case "", ValidatorNone, ValidatorLuhn, ValidatorPhoneDigits:
		default:
			return fmt.Errorf("检测分类 %s 的 validator %q 无效", d.Category, d.Validator)
		}
	}
	return nil
}

// TestPattern 用 Go RE2 实际匹配样例与反例。样例/反例为空时对应结果为 false。
func TestPattern(pattern, sample, counter string) (sampleMatches, counterMatches bool, err error) {
	re, err := regexp.Compile(pattern)
	if err != nil {
		return false, false, err
	}
	if sample != "" {
		sampleMatches = re.MatchString(sample)
	}
	if counter != "" {
		counterMatches = re.MatchString(counter)
	}
	return sampleMatches, counterMatches, nil
}
