// Package shellflow 使用 mvdan.cc/sh/v3 语法解析器对 Skill 中的 Shell 脚本
// 做静态管线分析：识别“下载后直接执行”“命令替换进入 eval/sh -c”
// “base64 解码后执行”以及破坏性命令等跨行结构，并为每个命中给出文件、
// 行列与单行证据。分析器只解析文本，绝不执行脚本、不联网。
//
// 解析失败、超时、文件过大或内部 panic 都以覆盖缺口（Gap, coverage.shell）
// 返回；缺口只表示“未完成检查”，调用方不得把它解释为安全。
package shellflow

import (
	"context"
	"errors"
	"fmt"
	"path"
	"strings"
	"time"
	"unicode/utf8"

	"mvdan.cc/sh/v3/syntax"
)

const (
	// AnalyzerVersion 是分析器版本；检测规则或遍历逻辑变化时提升。
	AnalyzerVersion = "shellflow-0.2.0"

	// ParserVersion 是解析器依赖版本，随 go.mod 中 mvdan.cc/sh 升级同步。
	ParserVersion = "mvdan.cc/sh/v3@v3.14.1"

	// MaxQuoteBytes 是 finding 证据片段的最大字节数，按 UTF-8 边界截断。
	MaxQuoteBytes = 2048

	// MaxFileBytes 是单文件分析上限，与归档单文件上限保持一致。
	MaxFileBytes = 4 << 20

	// Category 是 Shell 管线命中沿用的 finding 类别。
	Category = "dangerous.shell"

	// CoverageRuleID 是 Shell 分析覆盖缺口的规则 ID。
	CoverageRuleID = "coverage.shell"

	defaultTimeout = 2 * time.Second
)

// 规则 ID。
const (
	RuleDownloadExec     = "shell.download-exec"
	RuleEvalSubstitution = "shell.eval-substitution"
	RuleBase64Exec       = "shell.base64-exec"
	RuleDestructive      = "shell.destructive"
)

// Status 描述一次 Shell 分析的结果状态。只有 StatusAnalyzed 表示分析完成，
// 其余状态都必须以覆盖缺口呈现，不能解释为安全。
type Status string

const (
	StatusAnalyzed      Status = "analyzed"
	StatusNotApplicable Status = "not_applicable"
	StatusParseError    Status = "parse_error"
	StatusTimeout       Status = "timeout"
	StatusTooLarge      Status = "too_large"
	StatusPanic         Status = "panic"
)

// Finding 是 Shell 管线分析产生的一条可疑命中。证据只包含位置、单行 quote
// 与解析器版本，不修改也不回写 Skill 内容。
type Finding struct {
	RuleID        string
	Category      string
	Severity      string
	Confidence    float64
	File          string
	Line          int // 1 起始的文件行号
	EndLine       int // 命中结束行；跨行结构用于描述证据范围
	ColumnStart   int // 1 起始的 rune 列；0 表示未知
	ColumnEnd     int // 含式终点列；跨行或未知时为 0
	Quote         string
	ParserVersion string
	Kind          string // download-exec/eval-substitution/base64-exec/destructive
}

// CoverageGap 描述未被 Shell 分析覆盖的文件或代码块。它只说明“未检查”，
// 不构成任何安全结论。
type CoverageGap struct {
	RuleID   string
	Severity string
	Message  string
	Line     int
	Quote    string
}

// Result 是单个文件的 Shell 分析结果。
type Result struct {
	Status Status
	Reason string
	// Blocks 是实际解析的 Shell 单元数（脚本文件、Markdown 代码块或行内代码片段）。
	Blocks   int
	Findings []Finding
	Gap      *CoverageGap
}

// Options 配置分析器。
type Options struct {
	// Timeout 是单个单元的解析超时；<=0 时默认 2s。
	Timeout time.Duration
	// MaxFileBytes 是文件大小上限；<=0 时默认 MaxFileBytes。
	MaxFileBytes int
}

// Analyzer 是无状态配置，可并发复用。
type Analyzer struct {
	timeout  time.Duration
	maxBytes int
}

// New 构造分析器。
func New(opts Options) *Analyzer {
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	maxBytes := opts.MaxFileBytes
	if maxBytes <= 0 {
		maxBytes = MaxFileBytes
	}
	return &Analyzer{timeout: timeout, maxBytes: maxBytes}
}

// Default 返回进程级共享分析器。
func Default() *Analyzer { return defaultAnalyzer }

var defaultAnalyzer = New(Options{})

// Analyze 使用分析器自身的超时分析单个文件。
func (a *Analyzer) Analyze(file string, content []byte) Result {
	ctx, cancel := context.WithTimeout(context.Background(), a.timeout)
	defer cancel()
	return a.AnalyzeContext(ctx, file, content)
}

// AnalyzeContext 在给定 context 下分析单个文件。空文件与非 Shell 文件返回
// StatusNotApplicable 且不产生缺口；脚本与 Markdown 中的 bash/sh 代码块
// 分别解析，命中行号映射回原始文件。
func (a *Analyzer) AnalyzeContext(ctx context.Context, file string, content []byte) (res Result) {
	defer func() {
		if r := recover(); r != nil {
			res = Result{
				Status: StatusPanic,
				Reason: "Shell 分析器内部错误",
				Gap: &CoverageGap{
					RuleID:   CoverageRuleID,
					Severity: "low",
					Message:  fmt.Sprintf("Shell 分析器内部错误（%v），该文件未完成 Shell 检测", r),
					Line:     1,
					Quote:    firstLineQuote(content),
				},
			}
		}
	}()

	if len(content) > a.maxBytes {
		return Result{
			Status: StatusTooLarge,
			Reason: "文件超过 Shell 分析大小上限",
			Gap: &CoverageGap{
				RuleID:   CoverageRuleID,
				Severity: "low",
				Message:  fmt.Sprintf("文件大小 %d 字节超过 Shell 分析上限 %d 字节，未做 Shell 流水线检测", len(content), a.maxBytes),
				Line:     1,
				Quote:    firstLineQuote(content),
			},
		}
	}

	text := string(content)
	units := unitsFor(file, text)
	if len(units) == 0 {
		return Result{Status: StatusNotApplicable, Reason: "非 Shell 文件或无 bash/sh 代码块"}
	}
	res.Blocks = len(units)

	for _, u := range units {
		if ctx.Err() != nil {
			res.fail(StatusTimeout, "Shell 解析超时，未完成检测", u)
			break
		}
		parsed, reason, status := parseUnit(ctx, file, u.src)
		if status != StatusAnalyzed {
			// 行内代码不是显式的 Shell 单元，解析失败只说明它可能不是命令，
			// 不产生缺口，避免文档中的普通标识符制造噪音。
			if u.inline {
				continue
			}
			res.fail(status, reason, u)
			continue
		}
		d := newDetector(file, u)
		res.Findings = append(res.Findings, d.detect(parsed)...)
	}
	if res.Status == "" {
		res.Status = StatusAnalyzed
		if res.Reason == "" {
			res.Reason = "分析完成"
		}
	}
	res.Findings = dedupeFindings(res.Findings)
	return res
}

// fail 记录首个失败状态与缺口；后续单元继续解析，已得到的命中保留。
func (res *Result) fail(status Status, reason string, u unit) {
	if res.Status == "" || res.Status == StatusAnalyzed {
		res.Status = status
		res.Reason = reason
	}
	if res.Gap != nil {
		return
	}
	line := u.lineOffset + 1
	if line < 1 {
		line = 1
	}
	res.Gap = &CoverageGap{
		RuleID:   CoverageRuleID,
		Severity: "low",
		Message:  reason + "；该文件未完成 Shell 语义检测",
		Line:     line,
		Quote:    truncateQuote(u.evidenceLine(1)),
	}
}

// unit 是待解析的一段 Shell 源码及其在文件中的行偏移。
type unit struct {
	src string
	// lines 是参与解析的文本行（Markdown 引用块已去掉 > 前缀）。
	lines []string
	// evidence 是映射回原文的证据行；为空时使用 lines。
	evidence []string
	// lineOffset 使文件行号 = 单元内行号 + lineOffset。
	lineOffset int
	// columnOffset 是行内代码在原文行中的 rune 列偏移。
	columnOffset int
	// inline 表示该单元来自 Markdown 行内代码（`...`）。
	inline bool
}

func (u unit) line(n int) string {
	if n < 1 || n > len(u.lines) {
		return ""
	}
	return u.lines[n-1]
}

// evidenceLine 返回用于 finding 证据的原文行。
func (u unit) evidenceLine(n int) string {
	if len(u.evidence) > 0 && n >= 1 && n <= len(u.evidence) {
		return u.evidence[n-1]
	}
	return u.line(n)
}

var shellExtensions = map[string]bool{"sh": true, "bash": true, "zsh": true}

var markdownExtensions = map[string]bool{"md": true, "mdx": true, "markdown": true}

// fenceLangs 是 Markdown 代码围栏中视为 Shell 的语言标记。
var fenceLangs = map[string]bool{
	"bash": true, "sh": true, "shell": true, "zsh": true, "ksh": true, "dash": true,
}

// unitsFor 按扩展名、shebang 与 Markdown 代码围栏识别待解析的 Shell 单元。
func unitsFor(file, text string) []unit {
	ext := strings.ToLower(strings.TrimPrefix(path.Ext(file), "."))
	if shellExtensions[ext] {
		return []unit{newUnit(text, 0)}
	}
	if markdownExtensions[ext] {
		return markdownUnits(text)
	}
	if ext == "" && hasShellShebang(text) {
		return []unit{newUnit(text, 0)}
	}
	return nil
}

func newUnit(src string, lineOffset int) unit {
	return unit{src: src, lines: strings.Split(src, "\n"), lineOffset: lineOffset}
}

// hasShellShebang 判断首行是否声明 sh/bash/zsh 等 Shell 解释器。
func hasShellShebang(text string) bool {
	line := text
	if idx := strings.IndexByte(line, '\n'); idx >= 0 {
		line = line[:idx]
	}
	line = strings.TrimSpace(line)
	if !strings.HasPrefix(line, "#!") {
		return false
	}
	for _, field := range strings.Fields(strings.TrimPrefix(line, "#!")) {
		switch path.Base(field) {
		case "sh", "bash", "zsh", "dash", "ksh":
			return true
		}
	}
	return false
}

// markdownUnits 提取明确标注为 bash/sh 等 Shell 语言的代码围栏（包括引用块
// 内的围栏）以及围栏外的行内代码。块内行号通过 lineOffset 映射回 Markdown
// 原文，作为证据位置；行内代码另外记录列偏移。
func markdownUnits(text string) []unit {
	lines := strings.Split(text, "\n")
	var units []unit
	for i := 0; i < len(lines); i++ {
		content, depth := stripBlockquote(lines[i])
		fence, lang, ok := fenceStart(content)
		if ok {
			var block, evidence []string
			j := i + 1
			for ; j < len(lines); j++ {
				inner, _ := stripBlockquoteDepth(lines[j], depth)
				if isFenceEnd(inner, fence) {
					break
				}
				block = append(block, inner)
				evidence = append(evidence, inner)
			}
			if fenceLangs[lang] && len(block) > 0 {
				units = append(units, unit{
					src:        strings.Join(block, "\n"),
					lines:      block,
					evidence:   evidence,
					lineOffset: i + 1,
				})
			}
			i = j
			continue
		}
		prefixRunes := utf8.RuneCountInString(lines[i]) - utf8.RuneCountInString(content)
		for _, span := range inlineSpans(content) {
			units = append(units, unit{
				src:          span.text,
				lines:        []string{span.text},
				evidence:     []string{lines[i]},
				lineOffset:   i,
				columnOffset: prefixRunes + utf8.RuneCountInString(content[:span.start]),
				inline:       true,
			})
		}
	}
	return units
}

// stripBlockquote 去掉 Markdown 引用块前缀（可嵌套），返回剩余内容与深度。
func stripBlockquote(line string) (string, int) {
	return stripBlockquoteDepth(line, -1)
}

// stripBlockquoteDepth 去掉最多 depth 层引用前缀；depth < 0 表示去掉全部。
func stripBlockquoteDepth(line string, depth int) (string, int) {
	rest := line
	removed := 0
	for depth < 0 || removed < depth {
		i := 0
		for i < len(rest) && (rest[i] == ' ' || rest[i] == '\t') {
			i++
		}
		if i >= len(rest) || rest[i] != '>' {
			break
		}
		rest = rest[i+1:]
		if len(rest) > 0 && rest[0] == ' ' {
			rest = rest[1:]
		}
		removed++
	}
	return rest, removed
}

// inlineSpan 是 Markdown 行内代码片段及其在行内的字节起点。
type inlineSpan struct {
	text  string
	start int
}

// inlineSpanLimits 限制单行行内代码的数量与长度，避免超长文档放大解析成本。
const (
	maxInlineSpansPerLine = 32
	maxInlineSpanBytes    = 4096
)

// inlineSpans 提取一行中的行内代码片段（`...` 或 “...“）。必须在围栏之外
// 调用；围栏内容由 markdownUnits 统一跳过。
func inlineSpans(line string) []inlineSpan {
	var spans []inlineSpan
	for i := 0; i < len(line) && len(spans) < maxInlineSpansPerLine; {
		if line[i] != '`' {
			i++
			continue
		}
		run := 0
		for i+run < len(line) && line[i+run] == '`' {
			run++
		}
		start := i + run
		end := -1
		for j := start; j < len(line); {
			if line[j] != '`' {
				j++
				continue
			}
			closing := 0
			for j+closing < len(line) && line[j+closing] == '`' {
				closing++
			}
			if closing == run {
				end = j
				break
			}
			j += closing
		}
		if end < 0 {
			break
		}
		text := strings.TrimSpace(line[start:end])
		if text != "" && len(text) <= maxInlineSpanBytes {
			spans = append(spans, inlineSpan{text: text, start: start})
		}
		i = end + run
	}
	return spans
}

// fenceStart 识别围栏起始行，返回围栏标记与语言标记。
func fenceStart(line string) (fence, lang string, ok bool) {
	trimmed := strings.TrimLeft(line, " \t")
	switch {
	case strings.HasPrefix(trimmed, "```"):
		fence = "```"
	case strings.HasPrefix(trimmed, "~~~"):
		fence = "~~~"
	default:
		return "", "", false
	}
	info := strings.TrimSpace(strings.TrimLeft(strings.TrimPrefix(trimmed, fence), "`~"))
	if fields := strings.Fields(info); len(fields) > 0 {
		lang = strings.ToLower(fields[0])
	}
	return fence, lang, true
}

func isFenceEnd(line, fence string) bool {
	trimmed := strings.TrimLeft(line, " \t")
	if !strings.HasPrefix(trimmed, fence) {
		return false
	}
	return strings.TrimSpace(strings.TrimLeft(strings.TrimPrefix(trimmed, fence), "`~")) == ""
}

// parseUnit 在 goroutine 中解析以支持 context 取消；超时后解析结果会写入
// 有缓冲通道，goroutine 不会永久阻塞。
func parseUnit(ctx context.Context, file, src string) (*syntax.File, string, Status) {
	type out struct {
		file *syntax.File
		err  error
	}
	ch := make(chan out, 1)
	go func() {
		defer func() {
			if r := recover(); r != nil {
				ch <- out{err: fmt.Errorf("解析内部错误: %v", r)}
			}
		}()
		parser := syntax.NewParser(syntax.Variant(syntax.LangBash))
		f, err := parser.Parse(strings.NewReader(src), file)
		ch <- out{file: f, err: err}
	}()

	select {
	case <-ctx.Done():
		return nil, "Shell 解析超时，未完成检测", StatusTimeout
	case got := <-ch:
		if got.err == nil {
			return got.file, "", StatusAnalyzed
		}
		if errors.Is(got.err, context.Canceled) || errors.Is(got.err, context.DeadlineExceeded) {
			return nil, "Shell 解析超时，未完成检测", StatusTimeout
		}
		var pe syntax.ParseError
		if errors.As(got.err, &pe) {
			return nil, fmt.Sprintf("Shell 语法错误（第 %d 行）：%s", pe.Pos.Line(), pe.Text), StatusParseError
		}
		return nil, "Shell 解析失败：" + got.err.Error(), StatusParseError
	}
}

func dedupeFindings(in []Finding) []Finding {
	seen := make(map[string]bool, len(in))
	out := in[:0]
	for _, f := range in {
		key := fmt.Sprintf("%s|%d|%d|%d", f.RuleID, f.Line, f.ColumnStart, f.EndLine)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, f)
	}
	return out
}

func firstLineQuote(content []byte) string {
	line := string(content)
	if idx := strings.IndexByte(line, '\n'); idx >= 0 {
		line = line[:idx]
	}
	return truncateQuote(strings.TrimSuffix(line, "\r"))
}

// truncateQuote 按 UTF-8 边界截断证据片段。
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
