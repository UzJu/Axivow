// Package secrets 在 Skill 文本中检测疑似硬编码凭证。
//
// 该包不读写文件、不执行代码：调用方提供文件路径和文本内容。所有 Finding 的
// Quote 都是掩码后的证据，完整密钥不会出现在返回值、日志或 JSON 中。
// 包独立于 assessment 扫描器，后续由调用方显式接入。
package secrets

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Version 标识本包的规则与判定逻辑版本。
const Version = "secrets-0.1.0"

// Severity 与 assessment.Severity 使用相同的字符串取值，便于接入时转换。
type Severity string

const (
	SeverityCritical Severity = "critical"
	SeverityHigh     Severity = "high"
	SeverityMedium   Severity = "medium"
	SeverityLow      Severity = "low"
)

// Finding 类别常量。
const (
	CategoryAPIKey   = "secret.api_key"
	CategoryToken    = "secret.token"
	CategoryPassword = "secret.password"
)

// Finding 是一条密钥发现。ColumnStart/ColumnEnd 是行内字节区间：
// ColumnStart 从 1 开始且包含，ColumnEnd 不包含，因此区间长度为 ColumnEnd-ColumnStart。
// 解码命中的 finding 指向原文中编码串的位置，Quote 则是解码后密钥的掩码。
type Finding struct {
	RuleID           string   `json:"rule_id"`
	Category         string   `json:"category"`
	Severity         Severity `json:"severity"`
	Confidence       float64  `json:"confidence"`
	Line             int      `json:"line"`
	ColumnStart      int      `json:"column_start"`
	ColumnEnd        int      `json:"column_end"`
	Quote            string   `json:"quote"`
	EvidenceRedacted bool     `json:"evidence_redacted"`
	Decoded          bool     `json:"decoded"`
}

// Suppression 按文件/行/规则抑制发现；零值字段表示不限制。
type Suppression struct {
	File   string
	Line   int
	RuleID string
}

// Option 配置 Scanner。
type Option func(*Scanner)

// WithSuppressions 追加抑制项（例如基线或人工确认的误报）。
func WithSuppressions(list ...Suppression) Option {
	return func(s *Scanner) {
		s.suppressions = append(s.suppressions, list...)
	}
}

// Scanner 是可复用的并发安全扫描器：只读规则表与抑制列表。
type Scanner struct {
	rules        []rule
	suppressions []Suppression
}

// New 创建扫描器。
func New(opts ...Option) *Scanner {
	s := &Scanner{rules: allRules}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// ScanFile 按行扫描整个文件。行号从 1 开始，\r\n 的行尾 \r 会被去除。
func (s *Scanner) ScanFile(file string, content []byte) []Finding {
	var out []Finding
	for i, raw := range bytes.Split(content, []byte("\n")) {
		line := strings.TrimSuffix(string(raw), "\r")
		out = append(out, s.ScanLine(file, i+1, line)...)
	}
	return out
}

// ScanLine 扫描单行文本。
func (s *Scanner) ScanLine(file string, line int, text string) []Finding {
	if text == "" || s.suppressed(file, line, "") {
		return nil
	}
	var out []Finding
	var emitted []span
	for i := range s.rules {
		r := &s.rules[i]
		if s.suppressed(file, line, r.id) {
			continue
		}
		for _, loc := range r.re.FindAllStringSubmatchIndex(text, -1) {
			start, end, ok := submatchBounds(loc, r.group)
			if !ok || end-start > MaxCandidateLength {
				continue
			}
			value := text[start:end]
			if allowlisted(r, value, text) || !r.entropyOK(value) {
				continue
			}
			if r.requireKeyword && !keywordNear(text, start, end) {
				continue
			}
			// 区间重叠时只保留先匹配的（更具体的）规则，避免同一密钥重复上报。
			cur := span{start, end}
			if overlapsAny(emitted, cur) {
				continue
			}
			emitted = append(emitted, cur)
			out = append(out, newFinding(r, line, start, end, value))
		}
	}
	out = append(out, s.scanDecoded(file, line, text)...)
	sortFindings(out)
	return out
}

func newFinding(r *rule, line, start, end int, value string) Finding {
	return Finding{
		RuleID:           r.id,
		Category:         r.category,
		Severity:         r.severity,
		Confidence:       r.confidence,
		Line:             line,
		ColumnStart:      start + 1,
		ColumnEnd:        end + 1,
		Quote:            maskSecret(value),
		EvidenceRedacted: true,
	}
}

// scanDecoded 对行内疑似 base64/hex 编码串解码（深度 1），在解码文本上重跑规则。
// 每个编码串最多产出一条 finding，避免同一载荷被多条规则重复上报。
func (s *Scanner) scanDecoded(file string, line int, text string) []Finding {
	var out []Finding
	var emitted []span
	for _, cand := range encodedCandidates(text) {
		cur := span{cand.start, cand.end}
		if overlapsAny(emitted, cur) {
			continue
		}
		decoded, ok := decodeCandidate(cand.value)
		if !ok {
			continue
		}
		for i := range s.rules {
			r := &s.rules[i]
			if r.skipDecoded || s.suppressed(file, line, r.id) {
				continue
			}
			matched := false
			for _, loc := range r.re.FindAllStringSubmatchIndex(decoded, -1) {
				start, end, ok := submatchBounds(loc, r.group)
				if !ok {
					continue
				}
				value := decoded[start:end]
				if allowlisted(r, value, decoded) || !r.entropyOK(value) {
					continue
				}
				// 关键词可出现在解码文本，也可出现在原文编码串附近。
				if r.requireKeyword &&
					!keywordNear(decoded, start, end) &&
					!keywordNear(text, cand.start, cand.end) {
					continue
				}
				emitted = append(emitted, cur)
				f := newFinding(r, line, cand.start, cand.end, value)
				f.Decoded = true
				out = append(out, f)
				matched = true
				break
			}
			if matched {
				break
			}
		}
	}
	return out
}

type span struct{ start, end int }

func overlapsAny(list []span, s span) bool {
	for _, x := range list {
		if x.start < s.end && s.start < x.end {
			return true
		}
	}
	return false
}

// submatchBounds 返回捕获组（或整段匹配）的字节区间。
func submatchBounds(loc []int, group int) (int, int, bool) {
	g := 2 * group
	if g+1 >= len(loc) || loc[g] < 0 || loc[g+1] <= loc[g] {
		return 0, 0, false
	}
	return loc[g], loc[g+1], true
}

func sortFindings(list []Finding) {
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].ColumnStart != list[j].ColumnStart {
			return list[i].ColumnStart < list[j].ColumnStart
		}
		return list[i].RuleID < list[j].RuleID
	})
}

// suppressed 判断文件/行/规则组合是否被抑制。
func (s *Scanner) suppressed(file string, line int, ruleID string) bool {
	for _, sp := range s.suppressions {
		if sp.File != "" && sp.File != file {
			continue
		}
		if sp.Line != 0 && sp.Line != line {
			continue
		}
		if ruleID == "" {
			if sp.RuleID != "" {
				continue
			}
		} else if sp.RuleID != "" && sp.RuleID != ruleID {
			continue
		}
		return true
	}
	return false
}

// maskSecret 保留首尾各 4 个字符，中间以 * 替代；短值整体掩码。
func maskSecret(value string) string {
	n := len(value)
	if n == 0 {
		return ""
	}
	if n <= 8 {
		return strings.Repeat("*", n)
	}
	return value[:4] + strings.Repeat("*", n-8) + value[n-4:]
}

// ---- 编码串识别与解码 ----

var (
	b64CandidateRe = regexp.MustCompile(`\b[A-Za-z0-9+/]{16,256}={0,2}`)
	hexCandidateRe = regexp.MustCompile(`\b[0-9A-Fa-f]{32,256}\b`)
)

type candidate struct {
	start, end int
	value      string
}

// encodedCandidates 收集行内疑似 base64/hex 的片段，按出现位置去重。
func encodedCandidates(text string) []candidate {
	var out []candidate
	seen := make(map[[2]int]bool)
	add := func(m []int) {
		key := [2]int{m[0], m[1]}
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, candidate{start: m[0], end: m[1], value: text[m[0]:m[1]]})
	}
	for _, m := range hexCandidateRe.FindAllStringIndex(text, -1) {
		add(m)
	}
	for _, m := range b64CandidateRe.FindAllStringIndex(text, -1) {
		add(m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].start < out[j].start })
	return out
}

// decodeCandidate 依次尝试 hex 与常见 base64 变体；只接受可打印 UTF-8 文本。
func decodeCandidate(value string) (string, bool) {
	if isHexString(value) && len(value)%2 == 0 {
		if raw, err := hex.DecodeString(value); err == nil {
			if text, ok := printableText(raw); ok {
				return text, true
			}
		}
	}
	encodings := []*base64.Encoding{
		base64.StdEncoding,
		base64.RawStdEncoding,
		base64.URLEncoding,
		base64.RawURLEncoding,
	}
	for _, enc := range encodings {
		raw, err := enc.DecodeString(value)
		if err != nil {
			continue
		}
		if text, ok := printableText(raw); ok {
			return text, true
		}
	}
	return "", false
}

// printableText 要求解码结果为合法 UTF-8 且可打印字符占比不低于 90%。
func printableText(raw []byte) (string, bool) {
	if len(raw) < 8 || !utf8.Valid(raw) {
		return "", false
	}
	s := string(raw)
	printable, total := 0, 0
	for _, r := range s {
		total++
		if r == '\n' || r == '\r' || r == '\t' || unicode.IsPrint(r) {
			printable++
		}
	}
	if total == 0 || float64(printable)/float64(total) < 0.9 {
		return "", false
	}
	return s, true
}
