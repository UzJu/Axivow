package astscan

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	ts "github.com/tree-sitter/go-tree-sitter"
)

// analyzeFile 解析并分析单个已识别语言的文件。解析与查询都受 context 约束，
// 解析失败、超时和 panic 由调用方转换为覆盖缺口。
func (a *Analyzer) analyzeFile(ctx context.Context, file string, content []byte, lang Language, extras *analysisExtras) (Result, fileSummary) {
	spec := a.specs[lang]
	res := Result{Language: string(lang), Status: StatusAnalyzed}
	if ctx.Err() != nil {
		return timeoutResult(res, content), fileSummary{}
	}
	parser, err := a.pool.acquire(ctx)
	if err != nil {
		return timeoutResult(res, content), fileSummary{}
	}
	defer a.pool.release(parser)

	if err := parser.SetLanguage(spec.tsLanguage); err != nil {
		return Result{
			Language: string(lang),
			Status:   StatusParseError,
			Reason:   "grammar 加载失败",
			Gap: &CoverageGap{
				RuleID:   "ast.parse-incomplete",
				Severity: "low",
				Message:  fmt.Sprintf("grammar %s 与绑定版本不兼容（%v），该文件未完成 AST 检测", spec.grammarVersion, err),
				Line:     1,
				Quote:    firstLineQuote(content),
			},
		}, fileSummary{}
	}

	// 使用进度回调取消解析。go-tree-sitter v0.25.0 的 ParseCtx 在 cancellation
	// flag 未设置时会空指针崩溃，这里不依赖它。
	tree := parser.ParseWithOptions(func(offset int, _ ts.Point) []byte {
		if offset < len(content) {
			return content[offset:]
		}
		return nil
	}, nil, &ts.ParseOptions{
		ProgressCallback: func(ts.ParseState) bool { return ctx.Err() != nil },
	})
	if tree == nil {
		if ctx.Err() != nil {
			return timeoutResult(res, content), fileSummary{}
		}
		return parseGapResult(res, content, 1, "解析器未返回语法树"), fileSummary{}
	}
	defer tree.Close()

	cursor := ts.NewQueryCursor()
	defer cursor.Close()
	if deadline, ok := ctx.Deadline(); ok {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return timeoutResult(res, content), fileSummary{}
		}
		// tree-sitter 把 0 解释为“无超时”，因此至少保留 1 微秒。
		micros := uint64(remaining.Microseconds())
		if micros == 0 {
			micros = 1
		}
		cursor.SetTimeoutMicros(micros)
	} else {
		cursor.SetTimeoutMicros(uint64(a.timeout.Microseconds()))
	}

	root := tree.RootNode()
	analysis := newFileAnalysis(spec, file, content, root, extras)
	analysis.collect(cursor, content)
	res.Findings = analysis.run(ctx)
	summary := analysis.summary()

	if errNode := firstErrorNode(root); errNode != nil {
		line, _, _ := location(content, errNode)
		quote := snippet(content, errNode)
		if quote == "" {
			quote = "<" + errNode.Kind() + ">"
		}
		res = parseGapResult(res, content, line, "语法解析不完整，该文件可能存在未被检测的代码")
		res.Gap.Quote = quote
	}
	if ctx.Err() != nil || analysis.canceled {
		// 查询/遍历可能在 ctx 到期后提前停止；保留已有命中，同时标记覆盖缺口。
		timeout := timeoutResult(res, content)
		timeout.Findings = res.Findings
		return timeout, summary
	}
	return res, summary
}

func timeoutResult(res Result, content []byte) Result {
	res.Status = StatusTimeout
	res.Reason = "语法分析超时"
	res.Gap = &CoverageGap{
		RuleID:   "ast.timeout",
		Severity: "low",
		Message:  "语法分析超时，该文件未完成 AST 检测",
		Line:     1,
		Quote:    firstLineQuote(content),
	}
	return res
}

func parseGapResult(res Result, content []byte, line int, message string) Result {
	if line < 1 {
		line = 1
	}
	res.Status = StatusParseError
	res.Reason = "语法解析不完整"
	res.Gap = &CoverageGap{
		RuleID:   "ast.parse-incomplete",
		Severity: "low",
		Message:  message,
		Line:     line,
		Quote:    firstLineQuote(content),
	}
	return res
}

// firstErrorNode 返回语法树中第一个错误或缺失节点。
func firstErrorNode(n *ts.Node) *ts.Node {
	if n == nil {
		return nil
	}
	if n.IsError() || n.IsMissing() {
		return n
	}
	for i := uint(0); i < n.ChildCount(); i++ {
		if found := firstErrorNode(n.Child(i)); found != nil {
			return found
		}
	}
	return nil
}

// analysisExtras 是跨文件分析注入的输入：函数参数种子与外部函数返回值摘要。
type analysisExtras struct {
	seeds    map[string][]flow
	external map[string]externalFunc
}

// fileAnalysis 在单个文件内做 source→sink 判定、跨函数参数传播与对象字段传播。
type fileAnalysis struct {
	spec   *languageSpec
	file   string
	source []byte
	root   *ts.Node
	extras *analysisExtras

	// 查询收集到的节点（按源码顺序）。
	calls     []ts.Node
	assigns   []ts.Node
	decls     []ts.Node
	imports   []ts.Node
	funcNodes []ts.Node

	// moduleAliases 记录模块别名（JS child_process / Python 模块），
	// funcAliases 记录直接得到的函数别名（exec/execSync/os.system 等）。
	moduleAliases map[string]string
	funcAliases   map[string]string

	functions map[string]*funcInfo
	funcsByID map[uintptr]*funcInfo
	funcOrder []*funcInfo

	// 跨文件导入绑定与外部函数摘要。
	importBindings   []importBinding
	bindingsByLocal  map[string][]importBinding
	namespaceByLocal map[string]importBinding
	bindingSeen      map[string]bool
	extFuncs         map[string]externalFunc
	importCalls      []importCall

	moduleEnv map[string]flow

	findings []Finding
	seen     map[string]bool

	emit     bool
	visited  int
	canceled bool
}

func newFileAnalysis(spec *languageSpec, file string, source []byte, root *ts.Node, extras *analysisExtras) *fileAnalysis {
	f := &fileAnalysis{
		spec:             spec,
		file:             file,
		source:           source,
		root:             root,
		extras:           extras,
		moduleAliases:    map[string]string{},
		funcAliases:      map[string]string{},
		functions:        map[string]*funcInfo{},
		funcsByID:        map[uintptr]*funcInfo{},
		bindingsByLocal:  map[string][]importBinding{},
		namespaceByLocal: map[string]importBinding{},
		extFuncs:         map[string]externalFunc{},
		seen:             map[string]bool{},
	}
	if extras != nil {
		f.extFuncs = extras.external
	}
	return f
}

// collect 执行内嵌查询，按捕获名收集后续遍历需要的节点。
func (f *fileAnalysis) collect(cursor *ts.QueryCursor, content []byte) {
	matches := cursor.Matches(f.spec.query, f.root, content)
	for match := matches.Next(); match != nil; match = matches.Next() {
		for i := range match.Captures {
			capture := &match.Captures[i]
			switch f.spec.captureName(capture.Index) {
			case "call":
				f.calls = append(f.calls, capture.Node)
			case "assign":
				f.assigns = append(f.assigns, capture.Node)
			case "decl":
				f.decls = append(f.decls, capture.Node)
			case "import":
				f.imports = append(f.imports, capture.Node)
			case "func":
				f.funcNodes = append(f.funcNodes, capture.Node)
			}
		}
	}
}

// run 做不动点迭代：先传播函数参数/返回值来源，再在最终一轮发射 finding。
func (f *fileAnalysis) run(ctx context.Context) []Finding {
	f.prepare()
	for i := 0; i < maxTaintIterations; i++ {
		before := f.stateSignature()
		f.walk(ctx, false)
		if f.canceled || f.stateSignature() == before {
			break
		}
	}
	if !f.canceled {
		f.walk(ctx, true)
	}
	return f.findings
}

// stateSignature 汇总所有函数的参数/返回值来源，用于判断不动点是否收敛。
func (f *fileAnalysis) stateSignature() string {
	var b strings.Builder
	for _, info := range f.funcOrder {
		b.WriteString(info.name)
		b.WriteByte('(')
		for _, fl := range info.paramSrc {
			fmt.Fprintf(&b, "%s:%d:%s:%d;", fl.kind, fl.param, fl.file, fl.line)
		}
		fmt.Fprintf(&b, ")->%s:%d:%s:%d\n", info.ret.kind, info.ret.param, info.ret.file, info.ret.line)
	}
	return b.String()
}

// walk 从根节点遍历整个文件；函数参数在进入函数时写入作用域环境。
func (f *fileAnalysis) walk(ctx context.Context, emit bool) {
	f.emit = emit
	f.moduleEnv = make(map[string]flow)
	f.visited = 0
	if emit {
		f.importCalls = nil
	}
	for _, info := range f.funcOrder {
		info.env = make(map[string]flow)
	}
	f.walkNode(ctx, f.root, nil)
}

func (f *fileAnalysis) walkNode(ctx context.Context, n *ts.Node, fi *funcInfo) {
	if n == nil || f.canceled {
		return
	}
	f.visited++
	if f.visited&8191 == 0 && ctx.Err() != nil {
		f.canceled = true
		return
	}
	if info := f.funcsByID[n.Id()]; info != nil {
		fi = info
		f.seedParams(info)
	}
	f.handleNode(n, fi)
	for i := uint(0); i < n.NamedChildCount(); i++ {
		f.walkNode(ctx, n.NamedChild(i), fi)
	}
}

// seedParams 在进入函数时把形参写入函数作用域：已知来源的参数直接携带
// 来源，未知参数使用占位 flow 遮蔽同名模块级变量。已知来源会追加参数节点。
func (f *fileAnalysis) seedParams(info *funcInfo) {
	for i, name := range info.params {
		if name == "" {
			continue
		}
		if fl := info.paramSrc[i]; !fl.empty() {
			label := name
			if info.name != "" {
				label = info.name + "(" + name + ")"
			}
			info.env[name] = fl.withStep(traceStep{
				kind: "parameter", file: f.file, line: info.line, label: label,
			})
		} else {
			info.env[name] = flow{param: i + 1}
		}
	}
}

// handleNode 处理赋值、声明、return 与调用节点；其余节点由递归遍历覆盖。
func (f *fileAnalysis) handleNode(n *ts.Node, fi *funcInfo) {
	switch n.Kind() {
	case "assignment", "augmented_assignment", "assignment_expression", "augmented_assignment_expression":
		right := n.ChildByFieldName("right")
		if right == nil {
			return
		}
		augmented := strings.HasPrefix(n.Kind(), "augmented")
		f.assignTargets(n.ChildByFieldName("left"), f.evalFlow(right, fi), augmented, fi)
	case "variable_declarator":
		name := n.ChildByFieldName("name")
		value := n.ChildByFieldName("value")
		if name == nil || value == nil {
			return
		}
		f.assignTargets(name, f.evalFlow(value, fi), false, fi)
	case "return_statement":
		if !f.emit {
			f.handleReturn(n, fi)
		}
	case "call", "call_expression", "new_expression":
		if f.emit {
			f.handleSink(n, fi)
			f.recordImportCall(n, fi)
			return
		}
		f.propagateLocalCall(n, fi)
	}
}

func (f *fileAnalysis) addFinding(ruleID, category, severity string, confidence float64, node *ts.Node, taint flow, sinkKind string) {
	line, start, end := location(f.source, node)
	key := fmt.Sprintf("%s:%d:%d", ruleID, line, start)
	if f.seen[key] {
		return
	}
	f.seen[key] = true
	f.findings = append(f.findings, Finding{
		RuleID:          ruleID,
		Category:        category,
		Severity:        severity,
		Confidence:      confidence,
		File:            f.file,
		Line:            line,
		ColumnStart:     start,
		ColumnEnd:       end,
		Quote:           snippet(f.source, node),
		Language:        string(f.spec.language),
		GrammarVersion:  f.spec.grammarVersion,
		AnalyzerVersion: AnalyzerVersion,
		SourceKind:      taint.kind,
		SinkKind:        sinkKind,
		OriginFile:      taint.file,
		OriginLine:      taint.line,
		Trace:           buildTrace(f.file, line, start, taint, sinkKind, severity),
	})
}

func severityFor(tainted bool, base string) string {
	if tainted {
		return "high"
	}
	return base
}

func confidenceFor(tainted bool, base float64) float64 {
	if tainted {
		return 0.9
	}
	return base
}

func nodeText(source []byte, n *ts.Node) string {
	if n == nil {
		return ""
	}
	return n.Utf8Text(source)
}

// snippet 返回节点文本的首行，作为单行证据。
func snippet(source []byte, n *ts.Node) string {
	if n == nil {
		return ""
	}
	start, end := int(n.StartByte()), int(n.EndByte())
	if start < 0 || end > len(source) || start >= end {
		return ""
	}
	if idx := bytes.IndexByte(source[start:end], '\n'); idx >= 0 {
		end = start + idx
	}
	return truncateQuote(strings.TrimSpace(string(source[start:end])))
}

// firstLineQuote 返回文件首个非空行，作为文件级覆盖缺口的证据。
func firstLineQuote(content []byte) string {
	for _, line := range strings.Split(string(content), "\n") {
		if s := strings.TrimSpace(strings.TrimSuffix(line, "\r")); s != "" {
			return truncateQuote(s)
		}
	}
	return ""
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
