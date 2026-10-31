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
	ID          string `json:"id" yaml:"id"`
	Priority    int    `json:"priority" yaml:"priority"`
	Event       string `json:"event" yaml:"event"`
	Field       string `json:"field" yaml:"field"`
	Detector    string `json:"detector" yaml:"detector"`
	Action      string `json:"action" yaml:"action"` // deny|redact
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
var builtinDetectors = []Detector{
	{
		Category:    "secret.api_key",
		Name:        "API 密钥",
		Description: "检测 Anthropic、OpenAI、GitHub、Google、Slack 等常见 API 密钥格式",
		Pattern:     `(sk-ant-[A-Za-z0-9_-]{8,}|sk-[A-Za-z0-9]{20,}|ghp_[A-Za-z0-9]{30,}|AIza[0-9A-Za-z_-]{30,}|xox[baprs]-[A-Za-z0-9-]{10,})`,
		Validator:   ValidatorNone,
		Enabled:     true,
		Builtin:     true,
	},
	{
		Category:    "secret.private_key",
		Name:        "私钥内容",
		Description: "检测 PEM 编码的私钥块",
		Pattern:     `(?s)-----BEGIN [A-Z ]*PRIVATE KEY-----.*?-----END [A-Z ]*PRIVATE KEY-----`,
		Validator:   ValidatorNone,
		Enabled:     true,
		Builtin:     true,
	},
	{
		Category:    "credential.password",
		Name:        "口令与令牌赋值",
		Description: "检测 password、secret、token 等键值赋值中的凭证",
		Pattern:     `(?i)(password|passwd|secret|token)\s*[:=]\s*["']?[^\s"']{8,}["']?`,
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
