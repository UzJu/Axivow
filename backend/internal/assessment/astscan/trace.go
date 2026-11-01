package astscan

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/UzJu/Axivow/backend/internal/assessment/secrets"
)

const (
	// MaxTraceNodes 是单条 finding 数据流图的节点上限。
	MaxTraceNodes = 50
	// MaxTraceLabelRunes 是节点标签的最大字符数（rune）。
	MaxTraceLabelRunes = 200
	// maxTracePathSteps 限制单个 flow 携带的中间传播步骤，保证 trace 有界。
	maxTracePathSteps = 8
)

// TraceNode 是数据流图中的一个节点，只描述类型、位置与标签，不包含源码原文。
type TraceNode struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"` // source/assignment/function/import/sink
	File     string `json:"file"`
	Line     int    `json:"line"`
	Column   int    `json:"column,omitempty"`
	Label    string `json:"label,omitempty"`
	Severity string `json:"severity,omitempty"`
}

// TraceEdge 表示节点之间的数据流方向；source/target 与前端图模型一致。
type TraceEdge struct {
	Source string `json:"source"`
	Target string `json:"target"`
	Kind   string `json:"kind"`
}

// Trace 是绑定单条 finding 的有界数据流图。
type Trace struct {
	Truncated bool        `json:"truncated"`
	Nodes     []TraceNode `json:"nodes"`
	Edges     []TraceEdge `json:"edges"`
}

// traceStep 是 flow 在传播过程中记录的一个中间节点。
type traceStep struct {
	kind   string
	file   string
	line   int
	column int
	label  string
}

// withStep 复制并追加一个传播步骤，避免共享底层数组被后续传播改写。
// 传播阶段只做轻量收敛/截断；密钥与 URL 掩码在生成 trace 时统一执行。
func (fl flow) withStep(step traceStep) flow {
	step.label = boundTraceLabel(step.label)
	if step.kind == "" && step.label == "" {
		return fl
	}
	path := make([]traceStep, 0, len(fl.path)+1)
	path = append(path, fl.path...)
	path = append(path, step)
	if len(path) > maxTracePathSteps {
		// 保留最靠近 sink 的步骤；更早的链路以 truncated 明确标记。
		path = path[len(path)-maxTracePathSteps:]
		fl.trimmed = true
	}
	fl.path = path
	return fl
}

// buildTrace 由污染来源与传播路径生成 source→中间节点→sink 的有界图。
// 没有识别到来源时仍返回只含 sink 的图；节点与边都去重。
func buildTrace(file string, line, column int, taint flow, sinkKind, severity string) Trace {
	trace := Trace{Nodes: []TraceNode{}, Edges: []TraceEdge{}, Truncated: taint.trimmed}
	add := func(node TraceNode) {
		if len(trace.Nodes) >= MaxTraceNodes {
			trace.Truncated = true
			return
		}
		if last := len(trace.Nodes) - 1; last >= 0 {
			prev := trace.Nodes[last]
			if prev.Kind == node.Kind && prev.File == node.File && prev.Line == node.Line &&
				prev.Column == node.Column && prev.Label == node.Label && prev.Severity == node.Severity {
				return
			}
		}
		trace.Nodes = append(trace.Nodes, node)
	}

	if taint.kind != "" || taint.file != "" || taint.line > 0 {
		sourceFile := taint.file
		if sourceFile == "" {
			sourceFile = file
		}
		label := taint.kind
		if label == "" {
			label = "source"
		}
		add(TraceNode{Kind: "source", File: sourceFile, Line: taint.line, Label: traceLabel(label), Severity: severity})
	}
	for _, step := range taint.path {
		kind := step.kind
		switch kind {
		case "parameter", "return":
			// 参数与返回值都属于函数边界，统一为前端可识别的 function 节点。
			kind = "function"
		}
		add(TraceNode{
			Kind:   kind,
			File:   step.file,
			Line:   step.line,
			Column: step.column,
			Label:  traceLabel(step.label),
		})
	}
	add(TraceNode{Kind: "sink", File: file, Line: line, Column: column,
		Label: traceLabel(sinkKind), Severity: severity})

	for i := range trace.Nodes {
		trace.Nodes[i].ID = fmt.Sprintf("n%d", i)
	}
	seen := make(map[string]bool, len(trace.Nodes))
	for i := 1; i < len(trace.Nodes); i++ {
		edge := TraceEdge{
			Source: trace.Nodes[i-1].ID,
			Target: trace.Nodes[i].ID,
			Kind:   traceEdgeKind(trace.Nodes[i].Kind),
		}
		key := edge.Source + "|" + edge.Target
		if seen[key] {
			continue
		}
		seen[key] = true
		trace.Edges = append(trace.Edges, edge)
	}
	if len(trace.Edges) > MaxTraceNodes {
		trace.Edges = trace.Edges[:MaxTraceNodes]
		trace.Truncated = true
	}
	return trace
}

// traceEdgeKind 按目标节点类型给出前端可识别的边类型。
func traceEdgeKind(targetKind string) string {
	switch targetKind {
	case "assignment":
		return "assign"
	case "function":
		return "call"
	case "import":
		return "import"
	}
	return "flow"
}

var traceURLPattern = regexp.MustCompile(`(?i)\b(?:https?|ftp)://[^\s"'<>]+`)

var traceSecretScanner = sync.OnceValue(func() *secrets.Scanner { return secrets.New() })

// traceLabel 收敛空白、复用 secrets 掩码规则处理密钥片段、按现有证据规则
// 掩码 URL 并截断，避免把完整源码或凭据写入 trace。
func traceLabel(text string) string {
	text = boundTraceLabel(text)
	if text == "" {
		return ""
	}
	text = redactTraceSecrets(text)
	text = traceURLPattern.ReplaceAllStringFunc(text, maskTraceURL)
	return boundTraceLabel(text)
}

// boundTraceLabel 收敛空白并按 rune 截断，供传播路径与节点标签共用。
func boundTraceLabel(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	if utf8.RuneCountInString(text) > MaxTraceLabelRunes {
		runes := []rune(text)
		text = string(runes[:MaxTraceLabelRunes-1]) + "…"
	}
	return text
}

// redactTraceSecrets 用 secrets 包已脱敏的 quote 替换原始命中片段。
func redactTraceSecrets(text string) string {
	findings := traceSecretScanner().ScanLine("", 1, text)
	// 从右往左替换，保证前面的字节偏移仍然有效。
	for i := len(findings) - 1; i >= 0; i-- {
		f := findings[i]
		start, end := f.ColumnStart-1, f.ColumnEnd-1
		if start < 0 || end > len(text) || start >= end {
			continue
		}
		text = text[:start] + f.Quote + text[end:]
	}
	return text
}

func maskTraceURL(raw string) string {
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
