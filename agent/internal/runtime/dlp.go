// Package runtime 的端点 DLP：只检查 Hook/Mods 实际暴露的字段，检测凭证、隐私数据
// 与自定义模式；命中后在事件离开端点前不可逆脱敏，并记录分类、字段与覆盖状态。
// 无法观察的字段显式标记 not_observed/unknown，绝不当作已检查。
package runtime

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// CoverageState 表示字段的观察/检查状态。
type CoverageState string

const (
	CoverageObserved     CoverageState = "observed"
	CoverageNotObserved  CoverageState = "not_observed"
	CoverageNotCollected CoverageState = "not_collected"
	CoverageUnknown      CoverageState = "unknown"
	// CoverageTruncated 表示字段已观察但按上限截断；调用方不得把截断内容
	// 当作完整正文，下游投影需要显式处理缺口。
	CoverageTruncated CoverageState = "truncated"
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
	// Original 是首个命中的原文样本（最多 512 字节）；仅当策略启用
	// captureOriginal 时填充，供有权限的控制台用户查看“脱敏前”内容。
	Original string `json:"original,omitempty"`
	// Truncated 表示 Original 因长度上限被截断。
	Truncated bool `json:"truncated,omitempty"`
	// Spans 是按出现顺序聚合的命中位置（相对字段原文的 rune 偏移），
	// 最多 maxDetectionSpans 个；Count 仍是完整命中次数。span 只含位置，
	// 不含原文。无法映射回原文时不记录，绝不输出错误偏移。
	Spans []Span `json:"spans,omitempty"`
}

// DLPResult 是脱敏后的字段、覆盖状态与检测摘要。
type DLPResult struct {
	Fields     map[string]any
	Coverage   []FieldCoverage
	Detections []Detection
	// Scan 汇总本次扫描量；零值表示未截断、未复用。调用方在
	// BytesSkipped>0 或 Coverage 含 truncated/not_collected 时不得把结果
	// 表述为“已检查干净”。
	Scan ScanStats
}

// Metadata 汇总命中分类，作为受控元数据（normalized_fields._axivow_dlp）随
// 事件上报，供控制台“敏感数据事件”查询。applied 表示策略改写是否实际执行，
// 仅观察或仅脱敏上报时为 false。无命中返回 nil。
func (r DLPResult) Metadata(applied bool) map[string]any {
	if len(r.Detections) == 0 {
		return nil
	}
	cats := make([]string, 0, len(r.Detections))
	seen := make(map[string]bool, len(r.Detections))
	detections := make([]any, 0, len(r.Detections))
	for _, d := range r.Detections {
		if !seen[d.Category] {
			seen[d.Category] = true
			cats = append(cats, d.Category)
		}
		item := map[string]any{
			"category": d.Category,
			"field":    d.Field,
			"count":    d.Count,
		}
		if d.Original != "" {
			item["original"] = d.Original
		}
		if d.Truncated {
			item["truncated"] = true
		}
		if len(d.Spans) > 0 {
			spans := make([]any, 0, len(d.Spans))
			for _, sp := range d.Spans {
				spans = append(spans, map[string]any{"start": sp.Start, "end": sp.End})
			}
			item["spans"] = spans
		}
		detections = append(detections, item)
	}
	return map[string]any{
		"categories": cats,
		"detections": detections,
		"scrubbed":   true,
		"applied":    applied,
	}
}

type detector struct {
	category string
	re       *regexp.Regexp
	validate func(string) bool
	// gate 是从同一 pattern 推导的必然条件门；空门表示总是执行正则。
	// 门只跳过必然不匹配的规则，不改变任何匹配结果。
	gate prefilter
	// context 用于需要检查匹配周边字符的规则（例如裸手机号不能出现在
	// UUID、版本号或哈希片段里）。start/end 是匹配在 source 中的字节区间。
	context func(match, source string, start, end int) bool
}

// scrubRegexRunHook 仅供同包测试观测实际执行的正则次数；生产环境恒为 nil。
var scrubRegexRunHook func()

// dateLike rejects ISO/date-shaped candidates such as 2026-10-31. Without this
// guard the broad phone pattern classifies every timestamp date as pii.phone.
var dateLike = regexp.MustCompile(`^(?:19|20)\d{2}[-/.]\d{1,2}[-/.]\d{1,2}$`)

// maxCapturedOriginalBytes 限制单个命中原文样本的大小，避免事件体积失控。
const maxCapturedOriginalBytes = 512

// captureOriginalSample 截取命中原文样本；按 UTF-8 字符边界截断。
func captureOriginalSample(value string) (string, bool) {
	if len(value) <= maxCapturedOriginalBytes {
		return value, false
	}
	cut := maxCapturedOriginalBytes
	for cut > 0 && !utf8.RuneStart(value[cut]) {
		cut--
	}
	return value[:cut], true
}

// assignmentValueOK 排除把环境变量引用或函数调用误当成口令赋值的情况。
func assignmentValueOK(match, _ string, _, _ int) bool {
	idx := strings.IndexAny(match, ":=")
	if idx < 0 {
		return true
	}
	value := strings.Trim(strings.TrimSpace(match[idx+1:]), `"'`)
	lower := strings.ToLower(value)
	for _, prefix := range []string{"process.env", "env.", "os.environ", "${", "$("} {
		if strings.HasPrefix(lower, prefix) {
			return false
		}
	}
	return !strings.ContainsAny(value, "()")
}

// phoneContextOK rejects bare digit runs that sit inside identifiers: UUID
// segments, version strings, hashes and URLs. Formatted numbers (with +, spaces,
// parentheses or hyphens) are handled by the shape validator instead.
func phoneContextOK(match, source string, start, end int) bool {
	formatted := strings.ContainsAny(match, "+()- ")
	checkPrev, checkNext := start > 0, end < len(source)
	var prev, next rune
	if checkPrev {
		prev, _ = utf8.DecodeLastRuneInString(source[:start])
	}
	if checkNext {
		next, _ = utf8.DecodeRuneInString(source[end:])
	}
	if formatted {
		// URL 路径、查询参数和版本后缀里的“带分隔符数字段”不是电话号码。
		for _, r := range []rune{prev, next} {
			if r == '/' || r == '?' || r == '&' || r == '=' || r == '%' || r == '#' || r == '_' || r == ':' || r == '-' {
				return false
			}
			if (r >= '0' && r <= '9') || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
				return false
			}
		}
		return true
	}
	if checkPrev && isIdentifierRune(prev) {
		return false
	}
	if checkNext && isIdentifierRune(next) {
		return false
	}
	return true
}

func isIdentifierRune(r rune) bool {
	return (r >= '0' && r <= '9') ||
		(r >= 'a' && r <= 'z') ||
		(r >= 'A' && r <= 'Z') ||
		r == '.' || r == '_' || r == '-' || r == '/' || r == ':'
}

// identifierContextOK rejects matches embedded in UUIDs, hashes and version
// strings. Used by numeric rules such as credit-card detection where Luhn may
// accidentally succeed on a slice of an identifier.
func identifierContextOK(_ string, source string, start, end int) bool {
	if start > 0 {
		r, _ := utf8.DecodeLastRuneInString(source[:start])
		if isIdentifierRune(r) {
			return false
		}
	}
	if end < len(source) {
		r, _ := utf8.DecodeRuneInString(source[end:])
		if isIdentifierRune(r) {
			return false
		}
	}
	return true
}

// looksLikePhone accepts candidates with at least 8 digits, rejecting long
// digit runs that are more likely identifiers (handled by Luhn/credit-card),
// dates, times, and bare 8-digit tokens.
func looksLikePhone(s string) bool {
	trimmed := strings.TrimSpace(s)
	if dateLike.MatchString(trimmed) {
		return false
	}
	digits := countDigits(trimmed)
	if digits < 8 || digits > 15 {
		return false
	}
	// 纯 8 位数字更可能是日期/编号；带区号或分隔符的电话仍会保留。
	if digits == 8 && !strings.ContainsAny(trimmed, "+() -") {
		return false
	}
	// 4-4-4 分组是银行卡的典型格式，不按电话处理。
	groups := strings.FieldsFunc(trimmed, func(r rune) bool {
		return r == ' ' || r == '-' || r == '(' || r == ')'
	})
	if len(groups) >= 3 {
		allFour := true
		for _, group := range groups {
			if len(group) != 4 {
				allFour = false
				break
			}
		}
		if allFour {
			return false
		}
	}
	return true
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
// producing coverage for the Claude Code known field set. The input map is not
// mutated. 使用内置默认规则；运行时请使用 ScrubFieldsWith 传入平台策略的规则集。
func ScrubFields(fields map[string]any) DLPResult {
	return ScrubFieldsFor("claude-code", fields)
}

// ScrubFieldsFor 按产品已知字段集脱敏，使用内置默认规则集。
func ScrubFieldsFor(product string, fields map[string]any) DLPResult {
	return ScrubFieldsWithFor(DefaultDetectorSet(), product, fields)
}

// ScrubFieldsWith 按给定规则集脱敏 Claude Code 字段。规则集来自当前平台策略
// （Policy.DetectorSet），内置规则只是策略未声明分类时的兜底。
func ScrubFieldsWith(set DetectorSet, fields map[string]any) DLPResult {
	return ScrubFieldsWithFor(set, "claude-code", fields)
}

// ScrubFieldsWithFor 按给定规则集与产品已知字段集脱敏。规则集与字段集相互独立：
// 平台策略的新增 detector 对所有产品生效，覆盖声明仍只按该产品自己的字段集生成。
func ScrubFieldsWithFor(set DetectorSet, product string, fields map[string]any) DLPResult {
	return scrubFieldsWithProduct(set, product, fields, nil)
}

// ScrubFieldsWithMemo 等价于 ScrubFieldsWith，但在请求内复用 memo 的扫描结果与
// 总扫描预算。相同 (值, isURLField) 的字符串只全量扫描一次。
func ScrubFieldsWithMemo(set DetectorSet, memo *ScanMemo, fields map[string]any) DLPResult {
	return scrubFieldsWithProduct(set, "claude-code", fields, memo)
}

// scrubFieldsWithProduct 是产品化脱敏实现：规则集与已知字段集相互独立，任一产品
// 都不会借用其他产品的字段覆盖声明。
