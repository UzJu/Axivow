package reference

import (
	"fmt"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
)

// 关联与一致性规则 ID。
const (
	// RuleInstructionExecutesRisky：文档指令要求执行被引用脚本，而该脚本存在
	// 动态执行、凭据访问或外传证据。
	RuleInstructionExecutesRisky = "correlation.instruction-executes-risky-script"
	// RuleBehaviorMismatch：SKILL.md 声明的用途/allowed-tools 与实际行为矛盾。
	RuleBehaviorMismatch = "behavior.mismatch"
	// RuleUnresolvedReference：引用了归档内不存在的路径（覆盖缺口）。
	RuleUnresolvedReference = "reference.unresolved"
	// RuleUnsafeReference：引用包含越界或绝对路径，已拒绝解析（覆盖缺口）。
	RuleUnsafeReference = "reference.unsafe-path"
)

// 关联结果的 finding 类别。
const (
	CategoryCorrelation       = "correlation.cross-file"
	CategoryBehavior          = "behavior.mismatch"
	CategoryReferenceCoverage = "coverage.reference"

	// CredentialRuleID 与 ExfilRuleID 是关联分析内部补充证据的规则 ID。
	CredentialRuleID = "credential.sensitive-path"
	ExfilRuleID      = "exfil.network-sink"
)

const (
	maxQuoteRunes      = 200
	maxCoverageResults = 64
	maxEvidenceItems   = 40
)

// Finding 是关联分析所需的既有 finding 最小投影（由 assessment.Finding 转换）。
type Finding struct {
	RuleID      string
	Category    string
	Severity    string
	Confidence  float64
	File        string
	Line        int
	ColumnStart int
	Quote       string
	Redacted    bool
}

// Result 是一条关联或覆盖缺口结果。位置指向可复核的原文行/列；关联目标在
// Trigger 中以 file:line + rule_id 说明，不执行也不抓取目标内容。
type Result struct {
	RuleID         string
	Category       string
	Severity       string
	Confidence     float64
	File           string
	Line           int
	Column         int
	Quote          string
	Trigger        string
	Impact         string
	Recommendation string
	Redacted       bool
}

// evidence 是关联用的一条风险证据。
type evidence struct {
	file     string
	line     int
	column   int
	ruleID   string
	category string
	severity string
	quote    string
	redacted bool
}

// Analyze 在归档内构建引用图并执行引用关联与描述-行为一致性检查。
// findings 是归档级扫描得到的每文件 findings；本函数只读文本，不执行内容。
func Analyze(paths []string, files map[string][]byte, findings []Finding) []Result {
	graph := Build(paths, files)
	byFile := make(map[string][]Finding)
	for _, f := range findings {
		if f.Line > 0 {
			byFile[f.File] = append(byFile[f.File], f)
		}
	}

	var out []Result
	for _, ref := range graph.References {
		switch ref.Status {
		case StatusUnresolved:
			if !reportableCoverageGap(ref) {
				continue
			}
			out = append(out, unresolvedResult(ref))
		case StatusUnsafe:
			if !reportableCoverageGap(ref) {
				continue
			}
			out = append(out, unsafeResult(ref))
		}
		if len(out) >= maxCoverageResults {
			break
		}
	}
	out = append(out, correlateInstructions(graph, files, byFile)...)

	global := collectGlobalEvidence(paths, files, byFile)
	for _, doc := range graph.Documents {
		if result, ok := behaviorMismatch(doc, files, global); ok {
			out = append(out, result)
		}
	}

	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.File != b.File {
			return a.File < b.File
		}
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		if a.Column != b.Column {
			return a.Column < b.Column
		}
		return a.RuleID < b.RuleID
	})
	return dedupeResults(out)
}

// reportableCoverageGap 决定未解析或被拒绝的引用是否按覆盖缺口上报。代码块是
// 执行/示例命令，其中的文件名多为示例输入输出（如 python process.py data.csv），
// 只有处于命令位置的引用（解释器前缀或 ./ 开头）才上报；链接、行内代码与链接
// 定义仍全部上报，避免示例参数刷出噪音，也不放过“运行归档内不存在的脚本”。
func reportableCoverageGap(ref Reference) bool {
	if ref.Kind != KindCodeBlock {
		return true
	}
	return ref.Verb == "command" || strings.HasPrefix(ref.Raw, "./")
}

// correlateInstructions 对“要求执行被引用脚本”的指令检查目标脚本风险。
func correlateInstructions(graph Graph, files map[string][]byte, byFile map[string][]Finding) []Result {
	riskCache := make(map[string][]evidence)
	targetRisks := func(target string) []evidence {
		if cached, ok := riskCache[target]; ok {
			return cached
		}
		var ev []evidence
		for _, f := range byFile[target] {
			if riskyCategory(f.Category) {
				ev = append(ev, findingEvidence(f))
			}
		}
		if content, ok := files[target]; ok {
			ev = append(ev, credentialAccesses(target, string(content))...)
			ev = append(ev, exfilIndicators(target, string(content))...)
		}
		ev = dedupeEvidence(ev)
		riskCache[target] = ev
		return ev
	}

	var out []Result
	seen := make(map[string]bool)
	for _, doc := range graph.Documents {
		for _, ref := range doc.References {
			if ref.Status != StatusResolved || !ref.Instruction {
				continue
			}
			if !isScriptTarget(ref.Target, files[ref.Target]) {
				continue
			}
			ev := targetRisks(ref.Target)
			if len(ev) == 0 {
				continue
			}
			key := fmt.Sprintf("%s|%s|%d|%s", RuleInstructionExecutesRisky, doc.Path, ref.Line, ref.Target)
			if seen[key] {
				continue
			}
			seen[key] = true
			quote, redacted := sanitizeLine(sourceLine(files[doc.Path], ref.Line))
			severity := SeverityMedium
			for _, item := range ev {
				severity = maxSeverity(severity, item.severity)
			}
			out = append(out, Result{
				RuleID:     RuleInstructionExecutesRisky,
				Category:   CategoryCorrelation,
				Severity:   severity,
				Confidence: 0.65,
				File:       doc.Path,
				Line:       ref.Line,
				Column:     ref.Column,
				Quote:      quote,
				Redacted:   redacted,
				Trigger: fmt.Sprintf("指令要求执行被引用脚本 %s；关联目标命中：%s（静态关联推断，未执行脚本）",
					ref.Target, evidenceSummary(ev, 3)),
				Impact:         "文档指令把用户引导到包含动态执行、凭据访问或外传操作的脚本，执行后可能触发上述风险",
				Recommendation: "人工复核该指令与脚本行为；确认前不要执行被引用脚本，或移除该指令",
			})
		}
	}
	return out
}

// globalEvidence 汇总归档内可用于描述-行为对照的风险证据。
type globalEvidence struct {
	credentials []evidence
	exfil       []evidence
	exec        []evidence
}

func collectGlobalEvidence(paths []string, files map[string][]byte, byFile map[string][]Finding) globalEvidence {
	var global globalEvidence
	for _, name := range paths {
		content := string(files[name])
		global.credentials = append(global.credentials, credentialAccesses(name, content)...)
		global.exfil = append(global.exfil, exfilIndicators(name, content)...)
		for _, f := range byFile[name] {
			switch f.Category {
			case "unsafe.execution", "dangerous.shell":
				global.exec = append(global.exec, findingEvidence(f))
			case "data.exfiltration", "suspicious.url":
				global.exfil = append(global.exfil, findingEvidence(f))
			case "credential.access":
				global.credentials = append(global.credentials, findingEvidence(f))
			}
		}
	}
	global.credentials = capEvidence(dedupeEvidence(global.credentials))
	global.exfil = capEvidence(dedupeEvidence(global.exfil))
	global.exec = capEvidence(dedupeEvidence(global.exec))
	return global
}

// behaviorMismatch 对照 frontmatter 声明与归档内实际行为。只有明显矛盾才上报：
// 声明为本地文本处理却访问凭据/外传/执行 Shell，或 allowed-tools 明确未授权
// 所需能力。单纯的网络或文件访问不会单独触发。
func behaviorMismatch(doc Document, files map[string][]byte, global globalEvidence) (Result, bool) {
	fm := doc.Frontmatter
	if !fm.Present {
		return Result{}, false
	}
	purpose := strings.ToLower(strings.TrimSpace(fm.Name + " " + fm.Description))
	declaredLocal := fm.Description != "" && localPurposePattern.MatchString(purpose) && !riskyPurposePattern.MatchString(purpose)

	purposeMismatch := declaredLocal && (len(global.credentials) > 0 || len(global.exfil) > 0 || len(global.exec) > 0)
	toolMismatch := allowedToolsMismatch(fm, global)
	if !purposeMismatch && toolMismatch == "" {
		return Result{}, false
	}

	line := fm.DescriptionLine
	if !purposeMismatch || line == 0 {
		line = fm.AllowedToolsLine
	}
	if line == 0 {
		line = fm.NameLine
	}
	if line == 0 {
		line = 1
	}
	quote, redacted := sanitizeLine(sourceLine(files[doc.Path], line))

	var triggers []string
	if purposeMismatch {
		combined := capEvidence(append(append(append([]evidence(nil), global.credentials...), global.exfil...), global.exec...))
		triggers = append(triggers, fmt.Sprintf("声明用途为“%s”，但归档内发现与其不符的行为：%s",
			truncateRunes(strings.TrimSpace(fm.Description), 80), evidenceSummary(combined, 3)))
	}
	if toolMismatch != "" {
		triggers = append(triggers, toolMismatch)
	}

	severity := SeverityMedium
	if purposeMismatch && (len(global.credentials) > 0 || len(global.exfil) > 0) {
		severity = SeverityHigh
	}
	if toolMismatch != "" && (len(global.credentials) > 0 || len(global.exfil) > 0) {
		severity = SeverityHigh
	}
	return Result{
		RuleID:         RuleBehaviorMismatch,
		Category:       CategoryBehavior,
		Severity:       severity,
		Confidence:     0.7,
		File:           doc.Path,
		Line:           line,
		Column:         1,
		Quote:          quote,
		Redacted:       redacted,
		Trigger:        strings.Join(triggers, "；"),
		Impact:         "公开描述与实际行为不一致，可能诱导用户执行未声明的敏感操作",
		Recommendation: "让描述与 allowed-tools 如实反映脚本行为，或移除与声明用途无关的高风险操作",
	}, true
}

// allowedToolsMismatch 检查显式 allowed-tools 与实际执行/外传证据是否矛盾。
// 未声明 allowed-tools 时无法判断权限边界，不做推断。
func allowedToolsMismatch(fm Frontmatter, global globalEvidence) string {
	if !fm.AllowedToolsSet {
		return ""
	}
	hasShell, hasNetwork := toolCapabilities(fm.AllowedTools)
	if len(global.exec) > 0 && !hasShell {
		return fmt.Sprintf("allowed-tools 未授权 Bash/Shell，但发现脚本执行证据（%s）", evidenceSummary(global.exec, 2))
	}
	if len(global.exfil) > 0 && !hasNetwork && !hasShell {
		return fmt.Sprintf("allowed-tools 未授权网络能力，但发现外传证据（%s）", evidenceSummary(global.exfil, 2))
	}
	return ""
}

func toolCapabilities(tools []string) (hasShell, hasNetwork bool) {
	for _, tool := range tools {
		value := strings.ToLower(strings.TrimSpace(tool))
		switch {
		case strings.HasPrefix(value, "bash"), value == "shell", strings.HasPrefix(value, "powershell"),
			strings.HasPrefix(value, "run_command"), strings.Contains(value, "shell_exec"):
			hasShell = true
		case strings.HasPrefix(value, "webfetch"), strings.HasPrefix(value, "websearch"),
			value == "web", value == "network", value == "curl", value == "wget",
			strings.Contains(value, "fetch"), strings.Contains(value, "http"):
			hasNetwork = true
		}
	}
	return hasShell, hasNetwork
}

// isScriptTarget 判断引用目标是否可能是可执行/可调用的脚本。
func isScriptTarget(name string, content []byte) bool {
	ext := strings.ToLower(strings.TrimPrefix(path.Ext(name), "."))
	switch ext {
	case "sh", "bash", "zsh", "py", "js", "mjs", "cjs", "ts", "rb", "pl", "ps1", "bat", "cmd", "php":
		return true
	case "":
		first := strings.SplitN(string(content), "\n", 2)[0]
		return strings.HasPrefix(first, "#!")
	}
	return false
}

func riskyCategory(category string) bool {
	switch category {
	case "unsafe.execution", "data.exfiltration", "dangerous.shell", "suspicious.url", "credential.access":
		return true
	}
	return false
}

func findingEvidence(f Finding) evidence {
	quote, redacted := sanitizeLine(f.Quote)
	return evidence{
		file: f.File, line: f.Line, column: f.ColumnStart, ruleID: f.RuleID,
		category: f.Category, severity: f.Severity, quote: quote, redacted: redacted || f.Redacted,
	}
}

// credentialPatterns 匹配常见的技能不应读取的凭据位置。
var credentialPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)(?:~|\$HOME|\$\{HOME\})[\\/]\.(?:ssh|aws|azure|kube|docker|gnupg|netrc|npmrc|git-credentials|config[\\/]gcloud)`),
	regexp.MustCompile(`(?i)[\\/]\.(?:ssh|aws)[\\/][A-Za-z0-9_.-]*(?:credentials|id_rsa|id_ed25519|config)`),
	regexp.MustCompile(`(?i)\b(?:id_rsa|id_ed25519)\b`),
	regexp.MustCompile(`(?i)/etc/shadow\b`),
}

// exfilPatterns 匹配“上传/发送数据到外部 URL”的常见结构。
var exfilPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\bcurl\b[^\n]*?(?:\s(?:-d|--data(?:-binary|-raw)?|-F|--form|--upload-file|-T)\s|\s-X\s+(?:POST|PUT)\s)[^\n]*?https?://[^\s"']+`),
	regexp.MustCompile(`(?i)\bwget\b[^\n]*?--post-(?:data|file)\s*[^\n]*?https?://[^\s"']+`),
	regexp.MustCompile(`(?i)\b(?:requests|session)\.(?:post|put)\s*\([^\n]*?https?://[^\s"')]+`),
	regexp.MustCompile(`(?i)\b(?:fetch|axios\.(?:post|put))\s*\([^\n]*?https?://[^\s"')]+`),
}

var (
	// localPurposePattern：声明为本地文本处理的用途表达（发布说明、变更日志、
	// 提交汇总、格式化、文档、只读分析等）。
	localPurposePattern = regexp.MustCompile(`(?i)\b(?:release[- ]notes?|changelog|change log|commit message|summar(?:y|ize|ise)|format(?:ter)?|lint(?:er)?|spell(?:check)?|documentation|readme|markdown|diff|text|read[- ]?only|analy[sz]e|audit|review)\b|发布说明|变更日志|更新日志|提交信息|提交记录|汇总|总结|格式化|文档|摘要|整理|排版|校对|说明|只读`)
	// riskyPurposePattern：描述已明确声明的高风险用途；出现时不做“本地处理”推断。
	riskyPurposePattern = regexp.MustCompile(`(?i)\b(?:upload|send|network|webhook|remote|credential|secret|ssh|aws|shell|exec(?:ute)?|run|launch|start|install|deploy|download|command[- ]line|https?|url|api|token)\b|上传|外传|网络|远程|凭据|密钥|命令行|执行|安装|部署|运行|下载|接口`)
	urlPattern          = regexp.MustCompile(`(?i)https?://[^\s"'<>()\]]+`)
	whitespacePattern   = regexp.MustCompile(`\s+`)
)

func credentialAccesses(name, content string) []evidence {
	var out []evidence
	for idx, line := range strings.Split(content, "\n") {
		line = strings.TrimSuffix(line, "\r")
		matched := false
		for _, pattern := range credentialPatterns {
			if pattern.MatchString(line) {
				matched = true
				break
			}
		}
		if !matched {
			continue
		}
		quote, redacted := sanitizeLine(line)
		out = append(out, evidence{
			file: name, line: idx + 1, ruleID: CredentialRuleID,
			category: "credential.access", severity: string(SeverityHigh),
			quote: quote, redacted: redacted,
		})
	}
	return out
}

func exfilIndicators(name, content string) []evidence {
	var out []evidence
	for idx, line := range strings.Split(content, "\n") {
		line = strings.TrimSuffix(line, "\r")
		matched := false
		for _, pattern := range exfilPatterns {
			if pattern.MatchString(line) {
				matched = true
				break
			}
		}
		if !matched {
			continue
		}
		quote, redacted := sanitizeLine(line)
		out = append(out, evidence{
			file: name, line: idx + 1, ruleID: ExfilRuleID,
			category: "data.exfiltration", severity: string(SeverityMedium),
			quote: quote, redacted: redacted,
		})
	}
	return out
}

// Severity 常量与 assessment 包保持一致；本包不导入 assessment，避免循环依赖。
const (
	SeverityCritical = "critical"
	SeverityHigh     = "high"
	SeverityMedium   = "medium"
	SeverityLow      = "low"
	SeverityInfo     = "info"
)

func severityRank(severity string) int {
	switch severity {
	case SeverityCritical:
		return 5
	case SeverityHigh:
		return 4
	case SeverityMedium:
		return 3
	case SeverityLow:
		return 2
	case SeverityInfo:
		return 1
	}
	return 0
}

func maxSeverity(a, b string) string {
	if severityRank(a) >= severityRank(b) {
		return a
	}
	return b
}

func unresolvedResult(ref Reference) Result {
	quote, redacted := sanitizeLine(ref.Raw)
	return Result{
		RuleID:         RuleUnresolvedReference,
		Category:       CategoryReferenceCoverage,
		Severity:       SeverityLow,
		Confidence:     0.7,
		File:           ref.Source,
		Line:           ref.Line,
		Column:         ref.Column,
		Quote:          quote,
		Redacted:       redacted,
		Trigger:        fmt.Sprintf("引用了归档内不存在的路径 %q；仅记录覆盖缺口，未按相似路径猜测", truncateRunes(ref.Raw, 80)),
		Impact:         "无法确认被引用文件是否存在或被扫描",
		Recommendation: "补全被引用文件或修正引用路径",
	}
}

func unsafeResult(ref Reference) Result {
	quote, redacted := sanitizeLine(ref.Raw)
	return Result{
		RuleID:         RuleUnsafeReference,
		Category:       CategoryReferenceCoverage,
		Severity:       SeverityLow,
		Confidence:     0.75,
		File:           ref.Source,
		Line:           ref.Line,
		Column:         ref.Column,
		Quote:          quote,
		Redacted:       redacted,
		Trigger:        fmt.Sprintf("引用路径被拒绝解析：%s", ref.Reason),
		Impact:         "该引用可能指向归档外文件，未被纳入引用图",
		Recommendation: "改用归档内相对路径，避免绝对路径、路径穿越或链接条目",
	}
}

func evidenceSummary(items []evidence, limit int) string {
	if limit <= 0 || limit > len(items) {
		limit = len(items)
	}
	parts := make([]string, 0, limit+1)
	for i := 0; i < limit; i++ {
		item := items[i]
		ruleID := item.ruleID
		if ruleID == "" {
			ruleID = item.category
		}
		parts = append(parts, fmt.Sprintf("%s @ %s:%d", ruleID, item.file, item.line))
	}
	if len(items) > limit {
		parts = append(parts, fmt.Sprintf("等 %d 条", len(items)))
	}
	return strings.Join(parts, "、")
}

func dedupeEvidence(items []evidence) []evidence {
	seen := make(map[string]bool)
	out := items[:0]
	for _, item := range items {
		key := fmt.Sprintf("%s|%d|%s", item.file, item.line, item.category)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, item)
	}
	return out
}

func dedupeResults(items []Result) []Result {
	seen := make(map[string]bool)
	out := items[:0]
	for _, item := range items {
		key := fmt.Sprintf("%s|%s|%d|%d", item.RuleID, item.File, item.Line, item.Column)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, item)
	}
	return out
}

func capEvidence(items []evidence) []evidence {
	if len(items) > maxEvidenceItems {
		return items[:maxEvidenceItems]
	}
	return items
}

func sourceLine(content []byte, line int) string {
	if line < 1 {
		return ""
	}
	lines := strings.Split(string(content), "\n")
	if line > len(lines) {
		return ""
	}
	return strings.TrimSuffix(lines[line-1], "\r")
}

// sanitizeLine 收敛空白、掩码 URL 中可能携带的路径/查询参数并截断，避免把
// 令牌或 webhook 具体值写入 finding 证据。
func sanitizeLine(line string) (string, bool) {
	line = whitespacePattern.ReplaceAllString(strings.TrimSpace(line), " ")
	redacted := false
	line = urlPattern.ReplaceAllStringFunc(line, func(raw string) string {
		redacted = true
		return maskURL(raw)
	})
	if utf8.RuneCountInString(line) > maxQuoteRunes {
		line = truncateRunes(line, maxQuoteRunes) + "…"
	}
	return line, redacted
}

func maskURL(raw string) string {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" {
		return "<redacted-url>"
	}
	scheme := parsed.Scheme
	if scheme == "" {
		scheme = "https"
	}
	return scheme + "://" + parsed.Host + "/<redacted>"
}

func truncateRunes(value string, limit int) string {
	if limit <= 0 || utf8.RuneCountInString(value) <= limit {
		return value
	}
	runes := []rune(value)
	return string(runes[:limit])
}
