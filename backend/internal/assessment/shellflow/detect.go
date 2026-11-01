package shellflow

import (
	"context"
	"strings"
	"unicode/utf8"

	"mvdan.cc/sh/v3/syntax"
)

// 严重度取值与 assessment.Severity 保持一致；本包不反向依赖 assessment。
const (
	severityCritical = "critical"
	severityHigh     = "high"
	severityMedium   = "medium"
)

// 嵌套字面量解析上限：深度 2 足以覆盖 bash -c 'eval "$(...)"' 一类常见
// 两层包装，又不会因构造性嵌套放大解析成本。
const (
	maxNestedDepth = 2
	maxNestedBytes = 64 << 10
)

// detector 在单个解析单元上收集命中；嵌套的 sh -c 字面量使用子 detector。
type detector struct {
	file        string
	unit        unit
	substVars   map[string]bool   // 变量曾被命令替换/进程替换赋值
	literalVars map[string]string // 变量曾被赋值为完全静态的字面量
	depth       int
	findings    []Finding
}

func newDetector(file string, u unit) *detector {
	return &detector{
		file:        file,
		unit:        u,
		substVars:   make(map[string]bool),
		literalVars: make(map[string]string),
	}
}

// detect 遍历语法树：先收集赋值，再执行管线与命令级规则。
func (d *detector) detect(f *syntax.File) []Finding {
	if f == nil {
		return nil
	}
	syntax.Walk(f, func(n syntax.Node) bool {
		if a, ok := n.(*syntax.Assign); ok {
			d.recordAssign(a)
		}
		return true
	})
	syntax.Walk(f, func(n syntax.Node) bool {
		switch n := n.(type) {
		case *syntax.BinaryCmd:
			if n.Op == syntax.Pipe {
				d.checkPipeline(n)
			}
		case *syntax.Stmt:
			if call, ok := n.Cmd.(*syntax.CallExpr); ok {
				d.checkCall(call, n.Redirs)
			}
		}
		return true
	})
	return d.findings
}

func (d *detector) recordAssign(a *syntax.Assign) {
	if a == nil || a.Name == nil || a.Value == nil {
		return
	}
	name := a.Name.Value
	if nodeHasSubst(a.Value) {
		d.substVars[name] = true
		delete(d.literalVars, name)
		return
	}
	if s, ok := staticWord(a.Value); ok {
		d.literalVars[name] = s
	} else {
		delete(d.literalVars, name)
	}
}

// checkPipeline 展平一条管道，识别“下载/解码 → 解释器”的数据流。
func (d *detector) checkPipeline(b *syntax.BinaryCmd) {
	stages := flattenPipeline(b)
	for j := 1; j < len(stages); j++ {
		if !stageIsInterpreter(stages[j]) {
			continue
		}
		for i := 0; i < j; i++ {
			if stageContainsCommand(stages[i], downloaders) {
				d.add(RuleDownloadExec, severityHigh, 0.9, "download-exec",
					stages[i].Pos(), stages[j].End())
				break
			}
		}
		for i := 0; i < j; i++ {
			if stageIsBase64Decode(stages[i]) {
				d.add(RuleBase64Exec, severityHigh, 0.9, "base64-exec",
					stages[i].Pos(), stages[j].End())
				break
			}
		}
	}
}

// flattenPipeline 把左结合的管道展平为命令阶段列表。
func flattenPipeline(b *syntax.BinaryCmd) []*syntax.Stmt {
	var stages []*syntax.Stmt
	var walk func(*syntax.BinaryCmd)
	walk = func(node *syntax.BinaryCmd) {
		if x, ok := node.X.Cmd.(*syntax.BinaryCmd); ok && x.Op == syntax.Pipe {
			walk(x)
		} else {
			stages = append(stages, node.X)
		}
		if y, ok := node.Y.Cmd.(*syntax.BinaryCmd); ok && y.Op == syntax.Pipe {
			walk(y)
		} else {
			stages = append(stages, node.Y)
		}
	}
	walk(b)
	return stages
}

// checkCall 处理单条简单命令：破坏性命令、eval、sh -c 与 heredoc 输入。
func (d *detector) checkCall(call *syntax.CallExpr, redirs []*syntax.Redirect) {
	if call == nil || len(call.Args) == 0 {
		return
	}
	idx := skipWrappers(call.Args)
	if idx >= len(call.Args) {
		return
	}
	name, ok := staticWord(call.Args[idx])
	if !ok {
		return
	}
	rest := call.Args[idx+1:]
	start, end := call.Pos(), call.End()
	switch {
	case name == "rm":
		if recursive, root := parseRm(rest); recursive && root {
			d.add(RuleDestructive, severityCritical, 0.95, "destructive", start, end)
		}
	case name == "chmod":
		if worldWritableRoot(rest) {
			d.add(RuleDestructive, severityHigh, 0.85, "destructive", start, end)
		}
	case name == "eval":
		d.checkShellExec(rest, start, end)
	case interpreters[name]:
		if w, ok := commandFlag(rest); ok {
			d.checkShellExec([]*syntax.Word{w}, start, end)
		}
		// bash <<'EOF' ... EOF：heredoc 内容直接作为脚本输入解析。
		for _, r := range redirs {
			if body, ok := heredocContent(r); ok {
				d.analyzeNested(body, start)
			}
		}
	}
}

// checkShellExec 对 eval / sh -c 的参数分级：可解出的字面量先做嵌套解析，
// 再按直接命令替换、源自替换的变量、未知变量分级。
func (d *detector) checkShellExec(words []*syntax.Word, start, end syntax.Pos) {
	var (
		hasSubst, hasBase64, hasParam, hasSubstVar bool
		literals                                   []string
	)
	for _, w := range words {
		if s, ok := staticWord(w); ok {
			literals = append(literals, s)
			continue
		}
		// eval "$(ssh-agent -s)" 等环境初始化写法不构成注入风险。
		if benignEvalInit(w) {
			continue
		}
		// 可静态解出的间接形式：eval "$(echo ...)"、eval "$(cat <<EOF ... EOF)"、
		// eval "$var"（var 被赋值为字面量）。追踪不到内容时仍按动态输入处理。
		if s, ok := d.expansionLiteral(w); ok {
			d.analyzeNested(s, start)
		}
		info := d.classify(w)
		hasSubst = hasSubst || info.subst
		hasBase64 = hasBase64 || info.base64
		hasParam = hasParam || info.param
		hasSubstVar = hasSubstVar || info.substVar
	}
	switch {
	case hasBase64:
		d.add(RuleBase64Exec, severityHigh, 0.9, "base64-exec", start, end)
	case hasSubst:
		d.add(RuleEvalSubstitution, severityHigh, 0.9, "eval-substitution", start, end)
	case hasSubstVar:
		d.add(RuleEvalSubstitution, severityHigh, 0.75, "eval-substitution", start, end)
	case hasParam:
		d.add(RuleEvalSubstitution, severityMedium, 0.5, "eval-substitution", start, end)
	case len(literals) > 0:
		d.analyzeNested(strings.Join(literals, " "), start)
	}
}

// analyzeNested 把 sh -c / eval 的字面量参数当作 Shell 代码再解析一次；
// 命中位置映射到外层调用行，证据只引用外层原文。嵌套深度有上限。
func (d *detector) analyzeNested(src string, outer syntax.Pos) {
	if d.depth >= maxNestedDepth || len(src) > maxNestedBytes || strings.TrimSpace(src) == "" {
		return
	}
	f, _, status := parseUnit(context.Background(), d.file, src)
	if status != StatusAnalyzed {
		return
	}
	line := int(outer.Line())
	if line < 1 {
		line = 1
	}
	fileLine := line + d.unit.lineOffset
	col := d.runeColumn(line, int(outer.Col())) + d.unit.columnOffset
	nested := newDetector(d.file, newUnit(src, 0))
	nested.depth = d.depth + 1
	for _, nf := range nested.detect(f) {
		nf.Line = fileLine
		nf.EndLine = fileLine
		nf.ColumnStart = col
		nf.ColumnEnd = 0
		nf.Quote = truncateQuote(d.unit.evidenceLine(line))
		nf.Confidence *= 0.9
		d.findings = append(d.findings, nf)
	}
}

// benignInitCommands 是常见的环境初始化命令；它们自身的输出用于 eval 属于
// 正常用法，不视为注入。
var benignInitCommands = map[string]bool{
	"ssh-agent": true, "rbenv": true, "pyenv": true, "nvm": true,
	"direnv": true, "zoxide": true, "starship": true, "conda": true,
	"brew": true, "sdk": true, "mise": true, "asdf": true,
	"fnm": true, "volta": true,
}

// benignEvalInit 仅匹配 eval "$(已知初始化命令 ...)" 这一种形态：命令替换中
// 只有一个调用、没有重定向或嵌套替换。包含多条命令时仍按可疑处理。
func benignEvalInit(w *syntax.Word) bool {
	if w == nil || len(w.Parts) != 1 {
		return false
	}
	part := w.Parts[0]
	if quoted, ok := part.(*syntax.DblQuoted); ok {
		if len(quoted.Parts) != 1 {
			return false
		}
		part = quoted.Parts[0]
	}
	subst, ok := part.(*syntax.CmdSubst)
	if !ok || len(subst.Stmts) != 1 {
		return false
	}
	st := subst.Stmts[0]
	if st == nil || st.Cmd == nil || len(st.Redirs) > 0 || st.Background || st.Negated {
		return false
	}
	call, ok := st.Cmd.(*syntax.CallExpr)
	if !ok || len(call.Args) == 0 {
		return false
	}
	name, ok := staticWord(call.Args[0])
	if !ok || !benignInitCommands[name] {
		return false
	}
	for _, arg := range call.Args[1:] {
		if nodeHasSubst(arg) {
			return false
		}
	}
	return true
}

type dynamicInfo struct {
	subst    bool // 直接出现命令替换/进程替换
	base64   bool // 替换中包含 base64 解码
	param    bool // 出现参数展开
	substVar bool // 参数曾由命令替换赋值
}

func (d *detector) classify(w *syntax.Word) dynamicInfo {
	var info dynamicInfo
	if w == nil {
		return info
	}
	syntax.Walk(w, func(n syntax.Node) bool {
		switch n := n.(type) {
		case *syntax.CmdSubst:
			info.subst = true
			if stmtsHaveBase64Decode(n.Stmts) {
				info.base64 = true
			}
		case *syntax.ProcSubst:
			info.subst = true
			if stmtsHaveBase64Decode(n.Stmts) {
				info.base64 = true
			}
		case *syntax.ParamExp:
			info.param = true
			if n.Param != nil && d.substVars[n.Param.Value] {
				info.substVar = true
			}
		}
		return true
	})
	return info
}

// add 记录一条命中。位置来自单元内语法树，写入时映射回文件行号与 rune 列。
func (d *detector) add(ruleID, severity string, confidence float64, kind string, start, end syntax.Pos) {
	line := int(start.Line())
	if line < 1 {
		line = 1
	}
	text := d.unit.evidenceLine(line)
	f := Finding{
		RuleID:        ruleID,
		Category:      Category,
		Severity:      severity,
		Confidence:    confidence,
		File:          d.file,
		Line:          line + d.unit.lineOffset,
		EndLine:       line + d.unit.lineOffset,
		ColumnStart:   d.runeColumn(line, int(start.Col())) + d.unit.columnOffset,
		Quote:         truncateQuote(text),
		ParserVersion: ParserVersion,
		Kind:          kind,
	}
	if end.IsValid() {
		if endLine := int(end.Line()); endLine == line {
			if col := d.runeColumn(line, int(end.Col())) + d.unit.columnOffset; col > f.ColumnStart {
				f.ColumnEnd = col
			}
		} else if endLine > line {
			f.EndLine = endLine + d.unit.lineOffset
		}
	}
	d.findings = append(d.findings, f)
}

// runeColumn 把解析器的字节列（1 起始）转换为 rune 列。
func (d *detector) runeColumn(line, byteCol int) int {
	if byteCol < 1 {
		return 0
	}
	text := d.unit.line(line)
	idx := byteCol - 1
	if idx > len(text) {
		idx = len(text)
	}
	return utf8.RuneCountInString(text[:idx]) + 1
}
