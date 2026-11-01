package assessment

import (
	"sort"
	"strconv"

	"github.com/UzJu/Axivow/backend/internal/assessment/astscan"
	"github.com/UzJu/Axivow/backend/internal/assessment/reference"
)

// 关联与一致性规则 ID；与 reference 包保持一致，便于 API/前端按规则筛选。
const (
	CorrelationRuleInstructionExecutes = reference.RuleInstructionExecutesRisky
	BehaviorMismatchRuleID             = reference.RuleBehaviorMismatch
	ReferenceUnresolvedRuleID          = reference.RuleUnresolvedReference
	ReferenceUnsafePathRuleID          = reference.RuleUnsafeReference
)

// CorrelateArchive 在归档级扫描之后执行跨文件引用与描述-行为一致性分析。
// 它重新读取归档以取得文件内容（只解析文本，不解压到磁盘、不执行内容），
// 不重复扫描规则；调用方应先通过 ScanArchive 取得 findings。
// 生产路径应使用 ScanAndCorrelate，避免对大归档重复解压。
func CorrelateArchive(contentHash string, archive []byte, findings []Finding) ([]Finding, error) {
	files, err := ReadArchive(archive)
	if err != nil {
		return nil, err
	}
	return Correlate(contentHash, files, findings), nil
}

// ScanAndCorrelate 只解压一次归档：先用 AnalyzeArchive 做跨文件 AST 分析，
// 再把归档级结果注入逐文件静态检测，最后用同一份文件内容构建引用图并执行关联，
// 返回已合并去重的 findings。同一文件不会在逐文件扫描中重复做 AST 解析。
// 错误语义与 ScanArchive 一致（损坏/超限/非 UTF-8 内容返回错误）。
func ScanAndCorrelate(contentHash string, archive []byte) ([]Finding, error) {
	files, err := ReadArchive(archive)
	if err != nil {
		return nil, err
	}
	archiveAST, err := astscan.Default().AnalyzeArchive(files)
	if err != nil {
		return nil, err
	}
	paths := make([]string, 0, len(files))
	for name := range files {
		paths = append(paths, name)
	}
	sort.Strings(paths)
	var found []Finding
	for _, name := range paths {
		var astResult *astscan.Result
		if result, ok := archiveAST.Files[name]; ok {
			astResult = &result
		}
		found = append(found, scanFile(contentHash, name, files[name], astResult)...)
	}
	// 跨文件解析缺口只能由归档级分析发现，单独落为覆盖率 finding。
	for _, gap := range archiveAST.Gaps {
		found = append(found, archiveGapFinding(contentHash, gap))
	}
	return MergeFindings(found, Correlate(contentHash, files, found)), nil
}

// archiveGapFinding 把 AST 归档级覆盖缺口转换为 finding，表示该导入关系
// 未完成跨文件分析，不能解释为安全。
func archiveGapFinding(contentHash string, gap astscan.ArchiveGap) Finding {
	severity := gap.Severity
	if severity == "" {
		severity = string(SeverityLow)
	}
	line := gap.Line
	if line < 1 {
		line = 1
	}
	f := staticFinding(contentHash, gap.File, line, "coverage.ast", severity, gap.Quote, gap.Message,
		"该导入关系未被跨文件 AST 分析覆盖，不能据此判定安全",
		"人工复核导入关系，或等待分析器支持该模块解析")
	f.RuleID = gap.RuleID
	f.Quote = gap.Quote
	return f
}

// Correlate 使用已读取的归档文件内容与既有 findings 生成关联/一致性 findings。
// 每条结果都带规则 ID、文件、行、列（可定位时）与 quote，不含密钥原文。
func Correlate(contentHash string, files map[string][]byte, findings []Finding) []Finding {
	paths := make([]string, 0, len(files))
	for name := range files {
		paths = append(paths, name)
	}
	sort.Strings(paths)

	input := make([]reference.Finding, 0, len(findings))
	for _, f := range findings {
		if f.Line == nil {
			continue
		}
		input = append(input, reference.Finding{
			RuleID:      f.RuleID,
			Category:    f.Category,
			Severity:    string(f.Severity),
			Confidence:  f.Confidence,
			File:        f.File,
			Line:        *f.Line,
			ColumnStart: columnOrZero(f.ColumnStart),
			Quote:       f.Quote,
			Redacted:    f.EvidenceRedacted,
		})
	}

	results := reference.Analyze(paths, files, input)
	out := make([]Finding, 0, len(results))
	for _, r := range results {
		f := staticFinding(contentHash, r.File, r.Line, r.Category, r.Severity, r.Quote,
			r.Trigger, r.Impact, r.Recommendation)
		f.RuleID = r.RuleID
		f.Quote = r.Quote
		f.Confidence = r.Confidence
		f.EvidenceRedacted = r.Redacted
		setColumn(&f.ColumnStart, r.Column)
		out = append(out, f)
	}
	return out
}

// MergeFindings 合并多个检测阶段的 findings，并按 rule_id + 文件 + 行 + 起始列
// 去重；同一规则同一位置只保留先出现的一条。规则 ID 为空时退回证据哈希，
// 避免把无法归类的不同证据误判为重复。
func MergeFindings(groups ...[]Finding) []Finding {
	seen := make(map[string]bool)
	var out []Finding
	for _, group := range groups {
		for _, f := range group {
			key := f.RuleID + "|" + f.File + "|" + strconv.Itoa(lineOrZero(f.Line)) +
				"|" + strconv.Itoa(columnOrZero(f.ColumnStart))
			if f.RuleID == "" {
				key = "evidence|" + f.File + "|" + strconv.Itoa(lineOrZero(f.Line)) + "|" + f.EvidenceHash
			}
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, f)
		}
	}
	return out
}

func lineOrZero(line *int) int {
	if line == nil {
		return 0
	}
	return *line
}

func columnOrZero(column *int) int {
	if column == nil {
		return 0
	}
	return *column
}
