package astscan

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func exportTestAnalyzer(t *testing.T) *Analyzer {
	t.Helper()
	analyzer := New(Options{})
	t.Cleanup(analyzer.Close)
	return analyzer
}

func TestExportViewPythonFocusAndEdges(t *testing.T) {
	source := `import os

def run(cmd):
    target = os.environ.get("TARGET")
    os.system(target)
    return target

run("ls")
`
	view, err := exportTestAnalyzer(t).ExportView(context.Background(), "run.py", []byte(source), ViewOptions{FocusLine: 5, Depth: 6})
	if err != nil {
		t.Fatal(err)
	}
	if view.Language != "python" || view.FocusNodeID == "" || len(view.Nodes) == 0 {
		t.Fatalf("子图基本信息错误：%+v", view)
	}
	byID := map[string]ViewNode{}
	labels := map[string]bool{}
	for _, node := range view.Nodes {
		byID[node.ID] = node
		labels[node.Kind+":"+node.Label] = true
	}
	focus, ok := byID[view.FocusNodeID]
	if !ok || focus.Line != 5 {
		t.Fatalf("focus 节点应位于第 5 行：%+v", focus)
	}
	for _, want := range []string{"import:import os", "function:run", "call:os.system"} {
		if !labels[want] {
			t.Fatalf("缺少节点 %q：%+v", want, view.Nodes)
		}
	}
	edgeKinds := map[string]int{}
	for _, edge := range view.Edges {
		edgeKinds[edge.Kind]++
		if _, ok := byID[edge.Source]; !ok {
			t.Fatalf("边的 source 不在节点集：%+v", edge)
		}
		if _, ok := byID[edge.Target]; !ok {
			t.Fatalf("边的 target 不在节点集：%+v", edge)
		}
	}
	for _, kind := range []string{"child", "call", "import"} {
		if edgeKinds[kind] == 0 {
			t.Fatalf("缺少 %s 边：%+v", kind, view.Edges)
		}
	}
}

func TestExportViewJavaScriptAndTypeScript(t *testing.T) {
	source := `import { exec } from "child_process";
function run(cmd) { exec(cmd); }
const handler = (value) => run(value);
`
	analyzer := exportTestAnalyzer(t)
	view, err := analyzer.ExportView(context.Background(), "run.js", []byte(source), ViewOptions{FocusLine: 2, Depth: 4})
	if err != nil {
		t.Fatal(err)
	}
	if view.Language != "javascript" {
		t.Fatalf("language=%q", view.Language)
	}
	kinds := map[string]bool{}
	for _, node := range view.Nodes {
		kinds[node.Kind] = true
	}
	for _, kind := range []string{"import", "function", "call", "assignment"} {
		if !kinds[kind] {
			t.Fatalf("缺少 %s 节点：%+v", kind, view.Nodes)
		}
	}
	tsView, err := analyzer.ExportView(context.Background(), "view.tsx", []byte("const App = () => <div>{run()}</div>;\n"), ViewOptions{Depth: 3})
	if err != nil {
		t.Fatal(err)
	}
	if tsView.Language != "tsx" {
		t.Fatalf("tsx language=%q", tsView.Language)
	}
}

func TestExportViewDepthBoundsNodes(t *testing.T) {
	source := `import os

def run(cmd):
    first = os.environ.get("TARGET")
    second = first.strip()
    os.system(second)
    return second
`
	analyzer := exportTestAnalyzer(t)
	shallow, err := analyzer.ExportView(context.Background(), "run.py", []byte(source), ViewOptions{FocusLine: 4, Depth: 1})
	if err != nil {
		t.Fatal(err)
	}
	deep, err := analyzer.ExportView(context.Background(), "run.py", []byte(source), ViewOptions{FocusLine: 4, Depth: 6})
	if err != nil {
		t.Fatal(err)
	}
	if len(shallow.Nodes) > len(deep.Nodes) {
		t.Fatalf("depth=1 不应多于 depth=6：%d > %d", len(shallow.Nodes), len(deep.Nodes))
	}
	if len(deep.Nodes) < 3 {
		t.Fatalf("depth=6 节点过少：%+v", deep.Nodes)
	}
}

func TestExportViewRejectsUnsupportedAndParseFailure(t *testing.T) {
	analyzer := exportTestAnalyzer(t)
	if _, err := analyzer.ExportView(context.Background(), "run.rb", []byte("puts 1\n"), ViewOptions{}); !errors.Is(err, ErrViewUnsupported) {
		t.Fatalf("不支持的扩展名应返回 ErrViewUnsupported，实际 %v", err)
	}
	if _, err := analyzer.ExportView(context.Background(), "broken.py", []byte("def broken(:\n  pass\n"), ViewOptions{}); !errors.Is(err, ErrViewParse) {
		t.Fatalf("语法错误应返回 ErrViewParse，实际 %v", err)
	}
	view, err := analyzer.ExportView(context.Background(), "empty.py", []byte("  \n"), ViewOptions{})
	if err != nil || view.Language != "python" || len(view.Nodes) != 0 || len(view.Edges) != 0 {
		t.Fatalf("空文件应返回空图：%+v %v", view, err)
	}
}

func TestExportViewCapsNodesAndRedactsLabels(t *testing.T) {
	var source strings.Builder
	source.WriteString("def run():\n")
	for i := 0; i < 400; i++ {
		fmt.Fprintf(&source, "    value%d = %d\n", i, i)
	}
	view, err := exportTestAnalyzer(t).ExportView(context.Background(), "big.py", []byte(source.String()), ViewOptions{FocusLine: 2, Depth: MaxViewDepth})
	if err != nil {
		t.Fatal(err)
	}
	if len(view.Nodes) > MaxViewNodes || !view.Truncated {
		t.Fatalf("超大文件应被截断：nodes=%d truncated=%v", len(view.Nodes), view.Truncated)
	}

	secretLine := "send(\"https://hooks.example.com/T000/B000?token=secretvalue\", \"sk-AxivowRiskDemo1234567890abcdef\")\n"
	redacted, err := exportTestAnalyzer(t).ExportView(context.Background(), "leak.py", []byte(secretLine), ViewOptions{FocusLine: 1, Depth: 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(redacted.Nodes) == 0 {
		t.Fatal("应至少返回 focus 节点")
	}
	joined := ""
	redactedURL := false
	for _, node := range redacted.Nodes {
		joined += "\n" + node.Label
		if strings.Contains(node.Label, "<redacted>") {
			redactedURL = true
		}
		if len([]rune(node.Label)) > MaxViewLabelRunes {
			t.Fatalf("标签超过上限：%d", len([]rune(node.Label)))
		}
	}
	if strings.Contains(joined, "secretvalue") || strings.Contains(joined, "AxiVowRiskDemo1234567890abcdef") {
		t.Fatalf("标签未脱敏：%q", joined)
	}
	if !redactedURL {
		t.Fatalf("URL 应按既有规则掩码：%q", joined)
	}
}
