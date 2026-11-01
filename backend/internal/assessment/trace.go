package assessment

import "strings"

const (
	// TraceOriginAST 表示 trace 来自 AST 数据流分析。
	TraceOriginAST = "ast"
	// TraceOriginEvidence 表示 trace 由 finding 的证据字段合成，不是动态数据流。
	TraceOriginEvidence = "evidence"

	traceNodeLabelMax = 160
)

// SynthesizeEvidenceTrace 为没有 AST 数据流的 finding 生成“证据 → 判定依据 →
// 结论”的三节点判定链路。它只使用已落库的结构化字段，不读取或执行 Skill
// 内容。结果是静态判定依据的展示，不是运行时数据流；调用方必须按 Origin 与
// AST 数据流区分文案。
func SynthesizeEvidenceTrace(f Finding, contentHash string) FindingTrace {
	trace := FindingTrace{
		ContentHash: contentHash,
		Origin:      TraceOriginEvidence,
		Nodes:       []TraceNode{},
		Edges:       []TraceEdge{},
	}
	if strings.HasPrefix(f.Category, "coverage.") {
		// 覆盖缺口没有命中原文；只给出“未检查”结论，避免伪造证据链。
		trace.Nodes = append(trace.Nodes, TraceNode{
			ID:     "coverage",
			Kind:   "conclusion",
			File:   f.File,
			Line:   traceLineValue(f.Line),
			Column: traceColumnValue(f.ColumnStart),
			Label:  boundedTraceLabel(firstNonEmpty(f.Trigger, "检测未覆盖该位置，需人工复核")),
			// 缺口不表示风险等级，不继承 finding 严重度。
		})
		return trace
	}
	evidence := TraceNode{
		ID:     "evidence",
		Kind:   "evidence",
		File:   f.File,
		Line:   traceLineValue(f.Line),
		Column: traceColumnValue(f.ColumnStart),
		Label:  boundedTraceLabel(firstNonEmpty(f.Quote, "命中原文未记录")),
	}
	reasoning := TraceNode{
		ID:    "reasoning",
		Kind:  "reasoning",
		File:  f.File,
		Line:  traceLineValue(f.Line),
		Label: boundedTraceLabel(firstNonEmpty(f.Trigger, f.RuleID, "未记录判定依据")),
	}
	conclusion := TraceNode{
		ID:       "conclusion",
		Kind:     "conclusion",
		File:     f.File,
		Line:     traceLineValue(f.Line),
		Label:    boundedTraceLabel(firstNonEmpty(f.Category, "风险结论")),
		Severity: string(f.Severity),
	}
	trace.Nodes = append(trace.Nodes, evidence, reasoning, conclusion)
	trace.Edges = append(trace.Edges,
		TraceEdge{Source: "evidence", Target: "reasoning", Kind: "supports"},
		TraceEdge{Source: "reasoning", Target: "conclusion", Kind: "concludes"},
	)
	return trace
}

// boundedTraceLabel 收敛空白并截断标签，节点不携带多行原文。
func boundedTraceLabel(label string) string {
	label = strings.Join(strings.Fields(label), " ")
	runes := []rune(label)
	if len(runes) <= traceNodeLabelMax {
		return label
	}
	return string(runes[:traceNodeLabelMax]) + "…"
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func traceLineValue(line *int) int {
	if line == nil || *line < 0 {
		return 0
	}
	return *line
}

func traceColumnValue(column *int) int {
	if column == nil || *column < 0 {
		return 0
	}
	return *column
}
