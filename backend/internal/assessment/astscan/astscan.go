// Package astscan 使用 tree-sitter 在 Backend 进程内对 Skill 中的 Python、
// JavaScript、TypeScript/TSX 源码做语法级分析：识别动态执行与数据外传 sink，
// 并在同文件内做跨函数、对象/数组字段的变量传播；AnalyzeArchive 还会在
// 归档内解析 import/require 关系并跨文件传播参数来源。
//
// 分析器只解析文本，不执行 Skill 内容、不联网。不支持的语言、解析失败、超时
// 和 panic 都以覆盖缺口（Gap）返回，调用方不得把缺口当作安全结论。
package astscan

import (
	"context"
	"fmt"
	"runtime"
	"sync"
	"time"

	ts "github.com/tree-sitter/go-tree-sitter"
)

const (
	// AnalyzerVersion 是分析器版本；规则或遍历逻辑变化时提升。
	AnalyzerVersion = "astscan-0.3.0"

	// MaxQuoteBytes 是 finding 证据片段的最大字节数，按 UTF-8 边界截断。
	MaxQuoteBytes = 2048

	// 以下版本与 go.mod 中固定的 grammar 依赖保持一致，随依赖升级同步。
	GrammarPythonVersion     = "v0.25.0"
	GrammarJavaScriptVersion = "v0.25.0"
	GrammarTypeScriptVersion = "v0.23.2"

	// maxPoolSize 限制默认解析器池大小，避免大文件并发解析占用过多内存。
	maxPoolSize = 4
	// defaultTimeout 是单文件解析 + 查询的默认超时。
	defaultTimeout = 2 * time.Second
	// maxTaintIterations 是单文件跨函数传播的不动点迭代上限。
	maxTaintIterations = 8
	// maxArchiveRounds 是跨文件传播的轮数上限（每轮重跑归档内文件）。
	maxArchiveRounds = 3
)

// Status 描述一次 AST 分析的结果状态。只有 StatusAnalyzed 表示分析完成；
// 其余状态都必须以覆盖缺口呈现，不能解释为安全。
type Status string

const (
	StatusAnalyzed      Status = "analyzed"
	StatusNotApplicable Status = "not_applicable"
	StatusUnsupported   Status = "unsupported"
	StatusParseError    Status = "parse_error"
	StatusTimeout       Status = "timeout"
	StatusPanic         Status = "panic"
)

// Finding 是 AST 分析产生的一条可疑命中。证据只包含位置、单行 quote 和
// source/sink 类别，不修改也不回写 Skill 内容。
type Finding struct {
	RuleID          string
	Category        string
	Severity        string
	Confidence      float64
	File            string
	Line            int
	ColumnStart     int // 1 起始的 rune 列；0 表示未知
	ColumnEnd       int // 含式终点列；跨行或未知时为 0
	Quote           string
	Language        string
	GrammarVersion  string
	AnalyzerVersion string
	SourceKind      string // input/env/argv/network/read；空表示未识别到传播来源
	SinkKind        string // exec/eval/shell/os.system/child_process.exec/network
	// OriginFile/OriginLine 指向污染来源（外部输入或跨文件调用点）的文件与行。
	// 同文件直接传播时 OriginFile 与 File 相同；未识别到传播来源时为空/0。
	OriginFile string
	OriginLine int
	// Trace 是有界数据流图（source→赋值/函数→sink）；只含类型、位置与标签。
	Trace Trace
}

// CoverageGap 描述未被 AST 分析覆盖的文件或区域。它只说明“未检查”，
// 不构成任何安全结论。
type CoverageGap struct {
	RuleID   string
	Severity string
	Message  string
	Line     int
	Quote    string
}

// Result 是单个文件的 AST 分析结果。
type Result struct {
	Language string
	Status   Status
	Reason   string
	Findings []Finding
	Gap      *CoverageGap
}

// Options 配置分析器。
type Options struct {
	// MaxConcurrent 是解析器池大小；<=0 时取 GOMAXPROCS 且不超过 4。
	MaxConcurrent int
	// Timeout 是单文件解析 + 查询的超时；<=0 时默认 2s。
	Timeout time.Duration
}

// Analyzer 持有解析器池与按语言编译的查询，可并发复用。
type Analyzer struct {
	timeout time.Duration
	pool    *parserPool
	specs   map[Language]*languageSpec

	closeOnce sync.Once
}

// New 构造分析器。内嵌查询编译失败属于构建缺陷，直接 panic。
func New(opts Options) *Analyzer {
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	concurrency := opts.MaxConcurrent
	if concurrency <= 0 {
		concurrency = runtime.GOMAXPROCS(0)
		if concurrency > maxPoolSize {
			concurrency = maxPoolSize
		}
	}
	if concurrency < 1 {
		concurrency = 1
	}
	return &Analyzer{
		timeout: timeout,
		pool:    newParserPool(concurrency),
		specs:   buildLanguageSpecs(),
	}
}

// Close 释放解析器与查询占用的 C 内存，只能调用一次。
func (a *Analyzer) Close() {
	a.closeOnce.Do(func() {
		for _, spec := range a.specs {
			spec.query.Close()
		}
		a.pool.close()
	})
}

var defaultAnalyzer = sync.OnceValue(func() *Analyzer { return New(Options{}) })

// Default 返回进程级共享分析器；随进程生命周期存活，不关闭。
func Default() *Analyzer { return defaultAnalyzer() }

// Analyze 使用分析器自身的超时分析单个文件。ScanFile 当前没有 context，
// 调用方需要更细粒度的取消时使用 AnalyzeContext。
func (a *Analyzer) Analyze(file string, content []byte) Result {
	ctx, cancel := context.WithTimeout(context.Background(), a.timeout)
	defer cancel()
	return a.AnalyzeContext(ctx, file, content)
}

// AnalyzeContext 在给定 context 下分析单个文件。解析前、解析中与查询前都会
// 检查取消；超时、不支持与解析失败都以覆盖缺口返回。panic 会被捕获并转换为
// 覆盖缺口，不会中断整个归档扫描。
func (a *Analyzer) AnalyzeContext(ctx context.Context, file string, content []byte) Result {
	res, _ := a.analyzeEntry(ctx, file, content, nil)
	return res
}

// analyzeEntry 是单文件分析的完整入口，返回结果与跨文件传播所需的摘要。
func (a *Analyzer) analyzeEntry(ctx context.Context, file string, content []byte, extras *analysisExtras) (res Result, summary fileSummary) {
	defer func() {
		if r := recover(); r != nil {
			res = Result{
				Language: res.Language,
				Status:   StatusPanic,
				Reason:   "语法分析发生内部错误",
				Gap: &CoverageGap{
					RuleID:   "ast.analyzer-panic",
					Severity: "low",
					Message:  fmt.Sprintf("语法分析器内部错误（%v），该文件未完成 AST 检测", r),
					Line:     1,
					Quote:    firstLineQuote(content),
				},
			}
		}
	}()

	lang, status, reason := detect(file, content)
	res = Result{Language: string(lang), Status: status, Reason: reason}
	switch status {
	case StatusAnalyzed:
		res, summary = a.analyzeFile(ctx, file, content, lang, extras)
	case StatusUnsupported:
		res.Gap = &CoverageGap{
			RuleID:   "ast.unsupported-language",
			Severity: "low",
			Message:  reason + "；该文件未做语法级检测",
			Line:     1,
			Quote:    firstLineQuote(content),
		}
	}
	return res, summary
}

// languageSpec 汇总一种语言的 grammar、查询与版本信息。
type languageSpec struct {
	language       Language
	tsLanguage     *ts.Language
	grammarVersion string
	query          *ts.Query
	captures       []string
}
