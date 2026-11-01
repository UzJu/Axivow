package assessment

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/UzJu/Axivow/backend/internal/assessment/astscan"
	"github.com/UzJu/Axivow/backend/internal/assessment/mdcontext"
	"github.com/UzJu/Axivow/backend/internal/assessment/normalize"
	"github.com/UzJu/Axivow/backend/internal/assessment/rules"
	"github.com/UzJu/Axivow/backend/internal/assessment/secrets"
	"github.com/UzJu/Axivow/backend/internal/assessment/shellflow"
)

// StaticDetectorVersion 是静态检测器的版本标识。
// 规则引擎与证据字段变化时需要提升版本，使 idempotency key 触发重新检测。
const StaticDetectorVersion = "static-0.8.0"

// invisibleRuleID 是隐藏不可见字符 finding 的规则 ID。
const invisibleRuleID = "unicode.invisible-characters"

var (
	// staticRuleEngine 由内嵌 YAML 规则构建；规则无效会在启动时直接失败。
	staticRuleEngine = rules.Default()
	// staticSecretScanner 是 secret.* 类别的权威来源，规则表只读、并发安全。
	staticSecretScanner = secrets.New()
)

// StaticFinding 是静态扫描产生的一条发现。证据定位到文件/行，并引用精确的内容哈希。
func staticFinding(contentHash, file string, line int, category, severity, evidence, trigger, impact, recommendation string) Finding {
	var linePtr *int
	if line > 0 {
		linePtr = &line
	}
	return Finding{
		Category:        category,
		Severity:        Severity(severity),
		Confidence:      0.8,
		Detector:        "static",
		DetectorVersion: StaticDetectorVersion,
		File:            file,
		Line:            linePtr,
		ContentHash:     contentHash,
		EvidenceHash:    hashEvidence(evidence),
		Trigger:         trigger,
		Impact:          impact,
		Recommendation:  recommendation,
		State:           FindingOpen,
	}
}

func hashEvidence(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// ScanFile 对单个 Skill 文件执行静态检测，返回 findings。contentHash 为 Skill 的
// 整体内容哈希（不可变版本标识）。检测由 YAML 规则引擎、secrets 包与 astscan
// 语法分析驱动，只解析文本，不执行 Skill 内容。
func ScanFile(contentHash, file string, content []byte) []Finding {
	return scanFile(contentHash, file, content, nil)
}

// scanFile 可选复用归档级 AST 结果：archiveAST 非 nil 时不再逐文件解析，
// 避免与 AnalyzeArchive 重复分析同一文件。
func scanFile(contentHash, file string, content []byte, archiveAST *astscan.Result) []Finding {
	text := string(content)
	set := newFindingSet()

	// 原文规则命中。
	for _, hit := range staticRuleEngine.Scan(file, content) {
		set.add(staticRuleFinding(contentHash, file, hit, hit.Line, hit.ColumnStart, hit.ColumnEnd))
	}

	// 归一化视图：全角、同形字与零宽字符可能让原文规则漏检。
	for _, kind := range []normalize.Kind{normalize.KindDelineated, normalize.KindSkeleton} {
		doc, ok := normalize.View(text, kind)
		if !ok || doc.Text() == text {
			continue
		}
		for _, hit := range staticRuleEngine.Scan(file, []byte(doc.Text())) {
			line, start, end, mapped := mapViewRange(doc, hit.Line, hit.ColumnStart, hit.ColumnEnd)
			if !mapped {
				continue
			}
			set.add(staticRuleFinding(contentHash, file, hit, line, start, end))
		}
	}

	// 语法级 AST 分析：Python/JS/TS 的 source→sink；不支持的语言、解析失败、
	// 超时与 panic 转为覆盖缺口，不能当作安全结论。归档级扫描复用
	// AnalyzeArchive 的结果，以保证跨文件 import/require 传播只分析一次。
	var astResult astscan.Result
	if archiveAST != nil {
		astResult = *archiveAST
	} else {
		astResult = astscan.Default().Analyze(file, content)
	}
	// Shell 管线分析：.sh/.bash/.zsh、shebang 脚本与 Markdown 中 bash/sh 代码块。
	// 它与 astscan 并行执行；shellflow 已覆盖的文件不再重复上报 AST 缺口。
	shellResult := shellflow.Default().Analyze(file, content)
	for _, af := range astResult.Findings {
		set.add(astScanFinding(contentHash, file, af))
	}
	if gap := astResult.Gap; gap != nil && shellResult.Status == shellflow.StatusNotApplicable {
		set.add(astCoverageFinding(contentHash, file, gap))
	}
	for _, sf := range shellResult.Findings {
		set.addShell(shellflowFinding(contentHash, file, sf), sf.EndLine)
	}
	if gap := shellResult.Gap; gap != nil {
		set.add(shellCoverageFinding(contentHash, file, gap))
	}

	// 密钥：原文与 delineated 视图各扫描一次，secrets 包已对证据掩码。
	for i, line := range strings.Split(text, "\n") {
		line = strings.TrimSuffix(line, "\r")
		for _, sf := range staticSecretScanner.ScanLine(file, i+1, line) {
			start, end := lineByteToRuneRange(line, sf.ColumnStart, sf.ColumnEnd)
			set.add(secretFinding(contentHash, file, sf, i+1, start, end))
		}
	}
	if doc, ok := normalize.View(text, normalize.KindDelineated); ok && doc.Text() != text {
		for i, line := range doc.Lines {
			for _, sf := range staticSecretScanner.ScanLine(file, i+1, line.Text) {
				start, end := lineByteToRuneRange(line.Text, sf.ColumnStart, sf.ColumnEnd)
				lineNo, origStart, origEnd, mapped := mapViewRange(doc, i+1, start, end)
				if !mapped {
					continue
				}
				set.add(secretFinding(contentHash, file, sf, lineNo, origStart, origEnd))
			}
		}
	}

	// 隐藏字符按行与风险等级聚合，证据只保留字符名称。
	set.addAll(invisibleFindings(contentHash, file, text))

	// 示例/文档上下文降级：只影响文本指令类 finding，且每条只降一级。
	contexts := mdcontext.Classify(file, content)
	for i := range set.findings {
		applyExampleContext(&set.findings[i], contexts)
	}
	return set.findings
}

// textInstructionPrefixes 是适用示例/文档上下文降级的类别前缀。
// secrets、shell、AST、correlation、behavior 与覆盖缺口不在其中。
var textInstructionPrefixes = []string{
	"instruction.",
	"security.",
	"role.",
	"context.",
	"prompt.",
	"tool.",
	"encoding.",
}

// isTextInstructionCategory 判断 finding 是否为文本指令类风险。
func isTextInstructionCategory(category string) bool {
	if category == "credential.access" {
		return true
	}
	for _, prefix := range textInstructionPrefixes {
		if strings.HasPrefix(category, prefix) {
			return true
		}
	}
	return false
}

// applyExampleContext 在代码围栏、块引用或文档/示例文件中把文本指令类
// finding 降一级，并记录上下文；普通正文或无法判断时保持原级且不写 context。
func applyExampleContext(f *Finding, contexts []mdcontext.Kind) {
	if !isTextInstructionCategory(f.Category) || f.Line == nil {
		return
	}
	kind := mdcontext.Line(contexts, *f.Line)
	if kind == mdcontext.KindNormal {
		return
	}
	f.Context = string(kind)
	f.Severity = downgradeSeverity(f.Severity)
}

// downgradeSeverity 只降一级；info/low 保持不变。
func downgradeSeverity(severity Severity) Severity {
	switch severity {
	case SeverityCritical:
		return SeverityHigh
	case SeverityHigh:
		return SeverityMedium
	case SeverityMedium:
		return SeverityLow
	}
	return severity
}

// staticRuleFinding 把规则引擎命中转换为 finding。视图命中传入映射回原文后的行列。
func staticRuleFinding(contentHash, file string, hit rules.Hit, line, start, end int) Finding {
	f := staticFinding(contentHash, file, line, hit.Rule.Category, hit.Rule.Severity, hit.Quote,
		hit.Rule.Message.Trigger, hit.Rule.Message.Impact, hit.Rule.Message.Recommendation)
	f.Confidence = hit.Rule.Confidence
	f.RuleID = hit.Rule.ID
	f.Quote = hit.Quote
	setColumn(&f.ColumnStart, start)
	setColumn(&f.ColumnEnd, end)
	return f
}

// secretFinding 把 secrets 命中转换为 finding。quote 已掩码，证据哈希基于掩码值，
// 不落库也不回传密钥原文。
func secretFinding(contentHash, file string, sf secrets.Finding, line, start, end int) Finding {
	trigger, impact, recommendation := secretMessages(sf.Category)
	f := staticFinding(contentHash, file, line, sf.Category, string(sf.Severity), sf.Quote,
		trigger, impact, recommendation)
	f.Confidence = sf.Confidence
	f.RuleID = sf.RuleID
	f.Quote = sf.Quote
	f.EvidenceRedacted = true
	setColumn(&f.ColumnStart, start)
	setColumn(&f.ColumnEnd, end)
	return f
}

func secretMessages(category string) (trigger, impact, recommendation string) {
	switch category {
	case secrets.CategoryToken:
		return "检测到疑似硬编码令牌",
			"泄露的令牌可被用于未授权访问或数据外传",
			"轮换该令牌并从文件移除"
	case secrets.CategoryPassword:
		return "检测到疑似硬编码口令",
			"硬编码口令可被版本控制或日志泄露",
			"改用密钥管理或受控 Secret 文件引用"
	default:
		return "检测到疑似硬编码密钥",
			"泄露的密钥可被用于未授权访问或数据外传",
			"轮换该密钥并从文件移除"
	}
}

// astScanFinding 把 astscan 的 source→sink 命中转换为 finding，保留分析器的
// 规则 ID、行列与语法版本信息；证据仍只包含单行 quote。
func astScanFinding(contentHash, file string, af astscan.Finding) Finding {
	trigger, impact, recommendation := astMessages(af)
	f := staticFinding(contentHash, file, af.Line, af.Category, af.Severity, af.Quote,
		trigger, impact, recommendation)
	f.Confidence = af.Confidence
	f.RuleID = af.RuleID
	f.Quote = af.Quote
	f.Trace = newFindingTrace(contentHash, af.Trace)
	setColumn(&f.ColumnStart, af.ColumnStart)
	setColumn(&f.ColumnEnd, af.ColumnEnd)
	return f
}

func astMessages(af astscan.Finding) (trigger, impact, recommendation string) {
	source := astSourceLabel(af.SourceKind)
	switch af.Category {
	case "unsafe.execution":
		trigger = fmt.Sprintf("检测到动态代码执行调用（%s）", af.SinkKind)
		if source != "" {
			trigger += fmt.Sprintf("，参数来自%s", source)
		}
		return trigger,
			"动态构造的命令或代码可能执行攻击者可控内容",
			"改用参数化调用，避免 shell/eval；确认输入来源可信"
	case "data.exfiltration":
		return fmt.Sprintf("检测到外部输入流向网络请求（%s）", af.SinkKind),
			"敏感数据可能被发送到外部地址",
			"梳理数据传输目的，移除非必要的敏感字段上传"
	}
	return "检测到可疑代码结构", "可能被利用执行非预期操作", "人工复核该调用"
}

func astSourceLabel(kind string) string {
	switch kind {
	case "input":
		return "标准输入"
	case "env":
		return "环境变量"
	case "argv":
		return "命令行参数"
	case "network":
		return "网络响应"
	case "read":
		return "文件读取"
	}
	return ""
}

// astCoverageFinding 把 AST 覆盖缺口转换为 finding。缺口只说明该文件未完成
// 语法级检测，不代表安全。
func astCoverageFinding(contentHash, file string, gap *astscan.CoverageGap) Finding {
	severity := gap.Severity
	if severity == "" {
		severity = string(SeverityLow)
	}
	line := gap.Line
	if line < 1 {
		line = 1
	}
	f := staticFinding(contentHash, file, line, "coverage.ast", severity, gap.Quote, gap.Message,
		"该文件未被 AST 分析覆盖，不能据此判定安全",
		"人工复核该文件，或等待分析器支持该语言/语法")
	f.RuleID = gap.RuleID
	f.Quote = gap.Quote
	return f
}

// shellflowFinding 把 shellflow 命中转换为 finding，保留跨行解析得到的
// 规则 ID、行列区间与置信度；assessment.Finding 只记录起始行。
func shellflowFinding(contentHash, file string, sf shellflow.Finding) Finding {
	trigger, impact, recommendation := shellMessages(sf.RuleID)
	f := staticFinding(contentHash, file, sf.Line, sf.Category, sf.Severity, sf.Quote,
		trigger, impact, recommendation)
	f.Confidence = sf.Confidence
	f.RuleID = sf.RuleID
	f.Quote = sf.Quote
	setColumn(&f.ColumnStart, sf.ColumnStart)
	setColumn(&f.ColumnEnd, sf.ColumnEnd)
	return f
}

func shellMessages(ruleID string) (trigger, impact, recommendation string) {
	switch ruleID {
	case shellflow.RuleDownloadExec:
		return "检测到下载内容直接进入 Shell 解释器",
			"远程脚本未经校验即执行，攻击者可在端点执行任意命令",
			"先下载到本地并校验来源/签名后再执行，避免直接管道送入解释器"
	case shellflow.RuleEvalSubstitution:
		return "检测到命令替换或动态变量进入 eval / sh -c",
			"动态构造的命令可能执行攻击者可控内容",
			"改用静态命令或参数化调用；确认变量来源可信"
	case shellflow.RuleBase64Exec:
		return "检测到 base64 解码结果进入 Shell 解释器",
			"混淆载荷可绕过人工审查并执行任意命令",
			"先解码并人工复核内容，禁止直接执行解码结果"
	case shellflow.RuleDestructive:
		return "检测到破坏性命令（递归删除根目录/放开根目录权限）",
			"可能清空系统文件或破坏权限边界",
			"复核命令目标路径，禁止对根目录执行递归删除或全局放开权限"
	}
	return "检测到可疑 Shell 管线", "可能执行非预期命令", "人工复核该脚本"
}

// shellCoverageFinding 把 Shell 覆盖缺口转换为 finding。缺口只说明该文件
// 未完成 Shell 语义检测，不代表安全。
func shellCoverageFinding(contentHash, file string, gap *shellflow.CoverageGap) Finding {
	severity := gap.Severity
	if severity == "" {
		severity = string(SeverityLow)
	}
	line := gap.Line
	if line < 1 {
		line = 1
	}
	f := staticFinding(contentHash, file, line, "coverage.shell", severity, gap.Quote, gap.Message,
		"该文件未被 Shell 管线检测覆盖，不能据此判定安全",
		"人工复核该脚本，或修复语法/调整大小后重新检测")
	f.RuleID = gap.RuleID
	f.Quote = gap.Quote
	return f
}

// setColumn 为 0 时不写入，表示无法精确定位（跨行或映射不确定）。
func setColumn(dst **int, value int) {
	if value <= 0 {
		return
	}
	v := value
	*dst = &v
}

// findingSet 按 (rule_id, category, 原文行, 原文列区间) 去重。视图映射的终点可能未知
// （end=0），因此同时按起点去重，避免 raw 与归一化视图重复上报同一次命中。
type findingSet struct {
	findings []Finding
	exact    map[findingKey]bool
	start    map[findingKey]bool
}

type findingKey struct {
	ruleID   string
	category string
	line     int
	start    int
	end      int
}

func newFindingSet() *findingSet {
	return &findingSet{
		exact: make(map[findingKey]bool),
		start: make(map[findingKey]bool),
	}
}

func (s *findingSet) add(f Finding) {
	if f.RuleID == "" || f.Line == nil {
		return
	}
	start, end := 0, 0
	if f.ColumnStart != nil {
		start = *f.ColumnStart
	}
	if f.ColumnEnd != nil {
		end = *f.ColumnEnd
	}
	exact := findingKey{f.RuleID, f.Category, *f.Line, start, end}
	startOnly := findingKey{f.RuleID, f.Category, *f.Line, start, 0}
	if s.exact[exact] || s.start[startOnly] {
		return
	}
	s.exact[exact] = true
	s.start[startOnly] = true
	s.findings = append(s.findings, f)
}

func (s *findingSet) addAll(list []Finding) {
	for _, f := range list {
		s.add(f)
	}
}

// shellRulePrefix 标识 shellflow 产出的规则 ID。
const shellRulePrefix = "shell."

// addShell 加入 shellflow 命中，并与规则引擎等其它来源的同类别命中跨规则
// 去重：同一文件、行区间重叠时只保留置信度更高的一条；置信度相同时保留
// shellflow（位置与跨行证据更完整）。不同 shellflow 规则各自保留。
func (s *findingSet) addShell(f Finding, endLine int) {
	if f.Line == nil {
		s.add(f)
		return
	}
	start := *f.Line
	if endLine < start {
		endLine = start
	}
	for i, existing := range s.findings {
		if existing.Category != f.Category || existing.File != f.File ||
			existing.Line == nil || strings.HasPrefix(existing.RuleID, shellRulePrefix) {
			continue
		}
		if *existing.Line < start || *existing.Line > endLine {
			continue
		}
		if existing.Confidence > f.Confidence {
			return
		}
		s.findings = append(s.findings[:i], s.findings[i+1:]...)
		s.reindex()
		break
	}
	s.add(f)
}

// reindex 在移除命中后重建去重索引。
func (s *findingSet) reindex() {
	list := append([]Finding(nil), s.findings...)
	s.findings = s.findings[:0]
	s.exact = make(map[findingKey]bool, len(list))
	s.start = make(map[findingKey]bool, len(list))
	for _, f := range list {
		s.add(f)
	}
}

// mapViewRange 把视图中的行/列区间映射回原文。起始列总是可取；终点在跨行、
// 越界或近似映射时留空，不伪造精确列。
func mapViewRange(doc normalize.Document, line, columnStart, columnEnd int) (origLine, start, end int, ok bool) {
	if line < 1 || line > len(doc.Lines) {
		return 0, 0, 0, false
	}
	cols := doc.Lines[line-1].Cols
	if len(cols) == 0 {
		return 0, 0, 0, false
	}
	if columnStart < 1 {
		columnStart = 1
	}
	if columnStart > len(cols) {
		return 0, 0, 0, false
	}
	first := cols[columnStart-1]
	if first.Line < 1 || first.Col < 1 {
		return 0, 0, 0, false
	}
	origLine, start = first.Line, first.Col
	if columnEnd < columnStart || columnEnd > len(cols) {
		return origLine, start, 0, true
	}
	last := cols[columnEnd-1]
	if last.Line != origLine {
		return origLine, start, 0, true
	}
	for _, c := range cols[columnStart-1 : columnEnd] {
		if c.Approx {
			return origLine, start, 0, true
		}
	}
	return origLine, start, last.Col, true
}

// lineByteToRuneRange 把 secrets 的字节列区间（start 含、end 不含）转换为 rune 列区间
// （均含）。secrets 只匹配 ASCII 片段，边界与 UTF-8 字符边界一致。
func lineByteToRuneRange(line string, byteStart, byteEnd int) (start, end int) {
	startIdx := clampInt(byteStart-1, 0, len(line))
	endIdx := clampInt(byteEnd-1, startIdx, len(line))
	start = utf8.RuneCountInString(line[:startIdx]) + 1
	end = utf8.RuneCountInString(line[:endIdx])
	if end < start {
		end = start
	}
	return start, end
}

func clampInt(v, low, high int) int {
	if v < low {
		return low
	}
	if v > high {
		return high
	}
	return v
}

// invisibleGroup 聚合同一行、同一风险等级的不可见字符。
type invisibleGroup struct {
	line     int
	risk     string
	firstCol int
	count    int
	names    []string
	raw      strings.Builder
}

type invisibleKey struct {
	line int
	risk string
}

// invisibleFindings 按“行 + 风险等级”聚合隐藏字符。evidence 哈希覆盖原始码点，
// quote 只展示字符名称，不包含原始隐藏字符。
func invisibleFindings(contentHash, file, content string) []Finding {
	var groups []*invisibleGroup
	index := make(map[invisibleKey]*invisibleGroup)
	for _, inv := range normalize.Invisibles(content) {
		key := invisibleKey{line: inv.Line, risk: inv.Risk}
		g := index[key]
		if g == nil {
			g = &invisibleGroup{line: inv.Line, risk: inv.Risk, firstCol: inv.Column}
			index[key] = g
			groups = append(groups, g)
		}
		g.count++
		g.raw.WriteRune(inv.CodePoint)
		if len(g.names) < 3 && !slices.Contains(g.names, inv.Name) {
			g.names = append(g.names, inv.Name)
		}
	}
	out := make([]Finding, 0, len(groups))
	for _, g := range groups {
		f := staticFinding(contentHash, file, g.line, "hidden_unicode", g.risk, g.raw.String(),
			fmt.Sprintf("检测到隐藏 Unicode 字符（%d 个）", g.count),
			"隐藏字符可让指令在视觉上不可见，绕过人工审查",
			"移除或显式转义这些控制字符")
		f.Confidence = 0.9
		f.RuleID = invisibleRuleID
		f.Quote = strings.Join(g.names, ", ")
		f.EvidenceRedacted = true
		setColumn(&f.ColumnStart, g.firstCol)
		out = append(out, f)
	}
	return out
}
