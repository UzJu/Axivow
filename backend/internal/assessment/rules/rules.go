// Package rules 提供由 YAML 驱动的静态检测规则引擎。
//
// 规则文件在编译期内嵌，加载时严格拒绝未知字段、重复 ID、非法严重度和
// 空样本，并验证每条规则的正/负样本确实命中或不命中。引擎只解析文本，
// 不执行任何 Skill 内容。
package rules

import (
	"bytes"
	"embed"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"regexp"
	"strings"
	"sync"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
)

// MaxQuoteBytes 是 finding 证据片段的最大字节数，按 UTF-8 边界截断。
const MaxQuoteBytes = 2048

// Message 是 finding 展示给复核者的说明文本。
type Message struct {
	Trigger        string `yaml:"trigger"`
	Impact         string `yaml:"impact"`
	Recommendation string `yaml:"recommendation"`
}

// Match 描述规则的匹配方式。目前支持逐行 case-insensitive 的 line_contains
// 和 Go 正则（可配合 multiline 对整个文件使用）。
type Match struct {
	Regex        string   `yaml:"regex"`
	Multiline    bool     `yaml:"multiline"`
	LineContains []string `yaml:"line_contains"`
}

// Tests 是规则自带的正/负样本，用于加载时自检和回归测试。
type Tests struct {
	Positive []string `yaml:"positive"`
	Negative []string `yaml:"negative"`
}

// Rule 是一条可版本化的静态检测规则。
type Rule struct {
	ID         string   `yaml:"id"`
	Category   string   `yaml:"category"`
	Severity   string   `yaml:"severity"`
	Confidence float64  `yaml:"confidence"`
	Languages  []string `yaml:"languages"`
	Context    string   `yaml:"context"`
	Match      Match    `yaml:"match"`
	Message    Message  `yaml:"message"`
	Tests      Tests    `yaml:"tests"`

	regex *regexp.Regexp
}

// Hit 是规则对文件内容的一次命中。列号从 1 开始，end 为包含式列号；
// 0 表示无法精确定位（例如跨行匹配）。
type Hit struct {
	Rule        *Rule
	Line        int
	ColumnStart int
	ColumnEnd   int
	Quote       string
}

// Engine 是编译后的只读规则集合，可以并发复用于不同文件。
type Engine struct {
	rules []Rule
}

//go:embed *.yaml
var embeddedFS embed.FS

var (
	defaultOnce   sync.Once
	defaultEngine *Engine
)

// Default 返回由内嵌规则构建的共享引擎。内嵌规则无效属于构建缺陷，直接 panic。
func Default() *Engine {
	defaultOnce.Do(func() {
		engine, err := Load(embeddedFS)
		if err != nil {
			panic("assessment/rules: 加载内嵌规则失败: " + err.Error())
		}
		defaultEngine = engine
	})
	return defaultEngine
}

// Load 读取目录下所有 *.yaml 规则文件并完成严格校验。
func Load(fsys fs.FS) (*Engine, error) {
	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return nil, fmt.Errorf("读取规则目录失败: %w", err)
	}
	var loaded []Rule
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".yaml") {
			continue
		}
		data, err := fs.ReadFile(fsys, name)
		if err != nil {
			return nil, fmt.Errorf("读取规则文件 %s 失败: %w", name, err)
		}
		batch, err := decodeRules(data)
		if err != nil {
			return nil, fmt.Errorf("规则文件 %s: %w", name, err)
		}
		loaded = append(loaded, batch...)
	}
	if err := validate(loaded); err != nil {
		return nil, err
	}
	return &Engine{rules: loaded}, nil
}

func decodeRules(data []byte) ([]Rule, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var out []Rule
	for {
		var doc []Rule
		err := dec.Decode(&doc)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		out = append(out, doc...)
	}
	return out, nil
}

func validate(rs []Rule) error {
	if len(rs) == 0 {
		return errors.New("规则包为空")
	}
	seen := make(map[string]bool, len(rs))
	for i := range rs {
		r := &rs[i]
		if strings.TrimSpace(r.ID) == "" {
			return fmt.Errorf("第 %d 条规则缺少 id", i+1)
		}
		if seen[r.ID] {
			return fmt.Errorf("规则 ID %q 重复", r.ID)
		}
		seen[r.ID] = true
		if strings.TrimSpace(r.Category) == "" {
			return fmt.Errorf("规则 %q 缺少 category", r.ID)
		}
		if !validSeverity(r.Severity) {
			return fmt.Errorf("规则 %q 的严重度 %q 非法", r.ID, r.Severity)
		}
		if r.Confidence <= 0 || r.Confidence > 1 {
			return fmt.Errorf("规则 %q 的 confidence 必须在 (0,1] 内", r.ID)
		}
		if r.Context != "line" && r.Context != "file" {
			return fmt.Errorf("规则 %q 的 context 必须是 line 或 file", r.ID)
		}
		if strings.TrimSpace(r.Message.Trigger) == "" {
			return fmt.Errorf("规则 %q 缺少 message.trigger", r.ID)
		}
		for _, lang := range r.Languages {
			if strings.TrimSpace(lang) == "" {
				return fmt.Errorf("规则 %q 的 languages 含空值", r.ID)
			}
		}
		if len(r.Tests.Positive) == 0 || len(r.Tests.Negative) == 0 {
			return fmt.Errorf("规则 %q 必须同时提供正/负样本", r.ID)
		}
		for _, sample := range append(append([]string{}, r.Tests.Positive...), r.Tests.Negative...) {
			if strings.TrimSpace(sample) == "" {
				return fmt.Errorf("规则 %q 含空样本", r.ID)
			}
		}
		if r.Match.Regex == "" && len(r.Match.LineContains) == 0 {
			return fmt.Errorf("规则 %q 没有 match 条件", r.ID)
		}
		if r.Match.Multiline && r.Context != "file" {
			return fmt.Errorf("规则 %q 的 multiline 只适用于 context=file", r.ID)
		}
		if len(r.Match.LineContains) > 0 && r.Context != "line" {
			return fmt.Errorf("规则 %q 的 line_contains 只适用于 context=line", r.ID)
		}
		if r.Match.Regex != "" {
			pattern := r.Match.Regex
			if r.Match.Multiline {
				pattern = "(?m)" + pattern
			}
			re, err := regexp.Compile(pattern)
			if err != nil {
				return fmt.Errorf("规则 %q 的正则非法: %w", r.ID, err)
			}
			r.regex = re
		}
		for _, sample := range r.Tests.Positive {
			if !r.matchesSample(sample) {
				return fmt.Errorf("规则 %q 的正样本未命中: %q", r.ID, sample)
			}
		}
		for _, sample := range r.Tests.Negative {
			if r.matchesSample(sample) {
				return fmt.Errorf("规则 %q 的负样本被误命中: %q", r.ID, sample)
			}
		}
	}
	return nil
}

func validSeverity(s string) bool {
	switch s {
	case "critical", "high", "medium", "low", "info":
		return true
	}
	return false
}

func (r *Rule) matchesSample(sample string) bool {
	if r.Context == "file" {
		return r.regex != nil && r.regex.MatchString(sample)
	}
	for _, line := range strings.Split(sample, "\n") {
		if _, _, ok := r.matchLine(line); ok {
			return true
		}
	}
	return false
}

func (r *Rule) matchLine(line string) (int, int, bool) {
	if r.regex != nil && r.Context == "line" {
		if loc := r.regex.FindStringIndex(line); loc != nil {
			return loc[0], loc[1], true
		}
	}
	if len(r.Match.LineContains) > 0 {
		lower := strings.ToLower(line)
		for _, phrase := range r.Match.LineContains {
			needle := strings.ToLower(phrase)
			if needle == "" {
				continue
			}
			idx := strings.Index(lower, needle)
			if idx < 0 {
				continue
			}
			end := idx + len(needle)
			if end > len(line) {
				// 大小写折叠改变了长度时退回保守范围。
				end = len(line)
			}
			return idx, end, true
		}
	}
	return 0, 0, false
}

// Scan 返回文件内容上的全部命中。逐行规则先按行、再按规则顺序匹配，
// 保持与旧版静态扫描相近的输出顺序。
func (e *Engine) Scan(file string, content []byte) []Hit {
	text := string(content)
	lines := strings.Split(text, "\n")
	var hits []Hit
	for lineIdx, line := range lines {
		for ruleIdx := range e.rules {
			r := &e.rules[ruleIdx]
			if r.Context != "line" || !ruleAppliesToFile(r, file) {
				continue
			}
			start, end, ok := r.matchLine(line)
			if !ok {
				continue
			}
			hits = append(hits, newHit(r, lineIdx+1, line, start, end))
		}
	}
	for ruleIdx := range e.rules {
		r := &e.rules[ruleIdx]
		if r.Context != "file" || r.regex == nil || !ruleAppliesToFile(r, file) {
			continue
		}
		for _, loc := range r.regex.FindAllStringIndex(text, -1) {
			line, lineStart := lineAt(text, loc[0])
			columnStart := utf8.RuneCountInString(text[lineStart:loc[0]]) + 1
			columnEnd := 0
			if !strings.ContainsRune(text[loc[0]:loc[1]], '\n') {
				columnEnd = columnStart + utf8.RuneCountInString(text[loc[0]:loc[1]]) - 1
			}
			hits = append(hits, Hit{
				Rule:        r,
				Line:        line,
				ColumnStart: columnStart,
				ColumnEnd:   columnEnd,
				Quote:       truncateQuote(text[loc[0]:loc[1]]),
			})
		}
	}
	return hits
}

func newHit(r *Rule, line int, text string, start, end int) Hit {
	start = clamp(start, 0, len(text))
	end = clamp(end, start, len(text))
	columnStart := utf8.RuneCountInString(text[:start]) + 1
	columnEnd := columnStart + utf8.RuneCountInString(text[start:end]) - 1
	return Hit{
		Rule:        r,
		Line:        line,
		ColumnStart: columnStart,
		ColumnEnd:   columnEnd,
		Quote:       truncateQuote(text[start:end]),
	}
}

// languageExtensions 把常见语言名映射到文件扩展名；规则也可以直接写扩展名。
var languageExtensions = map[string][]string{
	"python":     {"py"},
	"javascript": {"js", "mjs", "cjs", "jsx"},
	"typescript": {"ts", "tsx"},
	"shell":      {"sh", "bash", "zsh"},
	"go":         {"go"},
	"markdown":   {"md", "mdx"},
}

func ruleAppliesToFile(r *Rule, file string) bool {
	if len(r.Languages) == 0 {
		return true
	}
	ext := ""
	if idx := strings.LastIndexByte(file, '.'); idx >= 0 {
		ext = strings.ToLower(file[idx+1:])
	}
	for _, lang := range r.Languages {
		if lang == "*" || strings.EqualFold(lang, ext) {
			return true
		}
		for _, alias := range languageExtensions[strings.ToLower(lang)] {
			if ext == alias {
				return true
			}
		}
	}
	return false
}

func lineAt(text string, offset int) (line, lineStart int) {
	line = 1 + strings.Count(text[:offset], "\n")
	lineStart = strings.LastIndexByte(text[:offset], '\n') + 1
	return line, lineStart
}

func truncateQuote(s string) string {
	if len(s) <= MaxQuoteBytes {
		return s
	}
	cut := MaxQuoteBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

func clamp(v, low, high int) int {
	if v < low {
		return low
	}
	if v > high {
		return high
	}
	return v
}
