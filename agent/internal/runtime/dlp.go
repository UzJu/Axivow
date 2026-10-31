// Package runtime 的端点 DLP：只检查 Hook/Mods 实际暴露的字段，检测凭证、隐私数据
// 与自定义模式；命中后在事件离开端点前不可逆脱敏，并记录分类、字段与覆盖状态。
// 无法观察的字段显式标记 not_observed/unknown，绝不当作已检查。
package runtime

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"sort"
	"strings"
)

// CoverageState 表示字段的观察/检查状态。
type CoverageState string

const (
	CoverageObserved     CoverageState = "observed"
	CoverageNotObserved  CoverageState = "not_observed"
	CoverageNotCollected CoverageState = "not_collected"
	CoverageUnknown      CoverageState = "unknown"
)

// FieldCoverage 记录单个字段的覆盖状态与原因。
type FieldCoverage struct {
	Path   string        `json:"field_path"`
	State  CoverageState `json:"state"`
	Reason string        `json:"reason,omitempty"`
}

// Detection 是某字段命中的一类数据。
type Detection struct {
	Category string `json:"category"`
	Field    string `json:"field"`
	Count    int    `json:"count"`
}

// DLPResult 是脱敏后的字段、覆盖状态与检测摘要。
type DLPResult struct {
	Fields     map[string]any
	Coverage   []FieldCoverage
	Detections []Detection
	// Matches 用于策略匹配：键为分类，以及 "字段路径\x00分类"。
	Matches map[string]bool
}

// KnownFieldNames 是 Hook/Mods 适配器实际会暴露的字段；未出现的字段会显式标记
// not_observed，而不是静默视为已检查。只列出 normalize 确实会产生的字段，
// 避免出现永远 not_observed 的伪覆盖项。
var KnownFieldNames = []string{"prompt", "tool_name", "tool_input", "tool_response", "cwd"}

// KnownDetectorCategories 返回策略可引用的检测分类清单（排序后的副本）。
// 调用方可据此校验策略中的 detector 字段，避免引用不存在的分类。
func KnownDetectorCategories() []string {
	out := make([]string, 0, len(detectors))
	for _, d := range detectors {
		out = append(out, d.category)
	}
	sort.Strings(out)
	return out
}

// RedactionPlaceholder 生成不可逆脱敏占位符。
func RedactionPlaceholder(category string) string { return "[已脱敏:" + category + "]" }

type detector struct {
	category string
	re       *regexp.Regexp
	validate func(string) bool
}

var detectors = []detector{
	{
		category: "secret.api_key",
		re:       regexp.MustCompile(`(sk-ant-[A-Za-z0-9_-]{8,}|sk-[A-Za-z0-9]{20,}|ghp_[A-Za-z0-9]{30,}|AIza[0-9A-Za-z_-]{30,}|xox[baprs]-[A-Za-z0-9-]{10,})`),
	},
	{
		category: "secret.private_key",
		re:       regexp.MustCompile(`(?s)-----BEGIN [A-Z ]*PRIVATE KEY-----.*?-----END [A-Z ]*PRIVATE KEY-----`),
	},
	{
		category: "credential.password",
		re:       regexp.MustCompile(`(?i)(password|passwd|secret|token)\s*[:=]\s*["']?[^\s"']{8,}["']?`),
	},
	{
		category: "pii.email",
		re:       regexp.MustCompile(`[a-zA-Z0-9._%+\-]+@[a-zA-Z0-9.\-]+\.[a-zA-Z]{2,}`),
	},
	{
		category: "pii.phone",
		re:       regexp.MustCompile(`(?:\+?\d{1,3}[ -]?)?(?:\d[ -]?){7,14}\d`),
		validate: looksLikePhone,
	},
	{
		category: "pii.credit_card",
		re:       regexp.MustCompile(`(?:\d[ -]?){12,18}\d`),
		validate: luhn,
	},
}

// looksLikePhone accepts candidates with at least 8 digits, rejecting long
// digit runs that are more likely identifiers (handled by Luhn/credit-card).
func looksLikePhone(s string) bool {
	digits := countDigits(s)
	return digits >= 8 && digits <= 15
}

func countDigits(s string) int {
	n := 0
	for _, r := range s {
		if r >= '0' && r <= '9' {
			n++
		}
	}
	return n
}

// luhn validates a credit-card candidate (digits only after stripping separators).
func luhn(s string) bool {
	var digits []int
	for _, r := range s {
		if r >= '0' && r <= '9' {
			digits = append(digits, int(r-'0'))
		}
	}
	if len(digits) < 13 || len(digits) > 19 {
		return false
	}
	sum := 0
	double := false
	for i := len(digits) - 1; i >= 0; i-- {
		d := digits[i]
		if double {
			d *= 2
			if d > 9 {
				d -= 9
			}
		}
		sum += d
		double = !double
	}
	return sum%10 == 0
}

// ScrubFields deep-copies fields, redacting every detected value in place and
// producing coverage for the known field set. The input map is not mutated.
func ScrubFields(fields map[string]any) DLPResult {
	detections := map[string]*Detection{}
	out := make(map[string]any, len(fields))
	keys := make([]string, 0, len(fields))
	for k := range fields {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		out[k] = scrubValue(fields[k], k, detections)
	}

	result := DLPResult{Fields: out, Matches: map[string]bool{}}
	for _, name := range KnownFieldNames {
		if _, ok := fields[name]; ok {
			result.Coverage = append(result.Coverage, FieldCoverage{Path: name, State: CoverageObserved})
		} else {
			result.Coverage = append(result.Coverage, FieldCoverage{
				Path: name, State: CoverageNotObserved, Reason: "该事件不提供此字段",
			})
		}
	}
	for _, d := range detections {
		result.Detections = append(result.Detections, *d)
	}
	sort.Slice(result.Detections, func(i, j int) bool {
		if result.Detections[i].Field == result.Detections[j].Field {
			return result.Detections[i].Category < result.Detections[j].Category
		}
		return result.Detections[i].Field < result.Detections[j].Field
	})
	for _, d := range result.Detections {
		result.Matches[d.Category] = true
		result.Matches[d.Field+"\x00"+d.Category] = true
	}
	return result
}

func scrubValue(v any, path string, detections map[string]*Detection) any {
	switch t := v.(type) {
	case string:
		return scrubString(t, path, detections)
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, val := range t {
			out[k] = scrubValue(val, path+"."+k, detections)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, val := range t {
			out[i] = scrubValue(val, path, detections)
		}
		return out
	case json.Number, float64, bool, nil:
		return v
	default:
		return v
	}
}

func scrubString(s, path string, detections map[string]*Detection) string {
	out := s
	for _, d := range detectors {
		out = d.re.ReplaceAllStringFunc(out, func(match string) string {
			if d.validate != nil && !d.validate(match) {
				return match
			}
			key := path + "\x00" + d.category
			if detections[key] == nil {
				detections[key] = &Detection{Category: d.category, Field: path}
			}
			detections[key].Count++
			return RedactionPlaceholder(d.category)
		})
	}
	return out
}

// ScrubJSON parses raw JSON, scrubs its string values, and returns the
// re-encoded JSON. Unknown fields are preserved. On parse failure the input is
// dropped (nil) so unparsed payloads cannot leak secrets.
func ScrubJSON(raw []byte) ([]byte, map[string]*Detection, bool) {
	if len(raw) == 0 {
		return nil, nil, true
	}
	var v any
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		return nil, nil, false
	}
	detections := map[string]*Detection{}
	scrubbed := scrubValue(v, "native_payload", detections)
	out, err := json.Marshal(scrubbed)
	if err != nil {
		return nil, nil, false
	}
	return out, detections, true
}

// TransformHash is a stable hash of a transformed value, recorded instead of
// the transformed content itself.
func TransformHash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:8])
}
