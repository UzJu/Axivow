package astscan

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"
)

func traceKinds(tr Trace) []string {
	kinds := make([]string, 0, len(tr.Nodes))
	for _, n := range tr.Nodes {
		kinds = append(kinds, n.Kind)
	}
	return kinds
}

func findTraceNode(tr Trace, kind, file string, line int) (TraceNode, bool) {
	for _, n := range tr.Nodes {
		if n.Kind == kind && n.File == file && n.Line == line {
			return n, true
		}
	}
	return TraceNode{}, false
}

func TestTracePythonParameterToOSSystem(t *testing.T) {
	files := map[string][]byte{
		"run.py": []byte("import os, sys\n\ndef run(cmd):\n    os.system(cmd)\n\nrun(sys.argv[1])\n"),
	}
	result, err := Default().AnalyzeArchive(files)
	if err != nil {
		t.Fatalf("AnalyzeArchive 失败：%v", err)
	}
	f := findIn(t, result.Files["run.py"], "ast.python.os-system")
	tr := f.Trace
	if len(tr.Nodes) < 3 || len(tr.Edges) != len(tr.Nodes)-1 {
		t.Fatalf("trace 应为链式图：%+v", tr)
	}
	source, ok := findTraceNode(tr, "source", "run.py", 6)
	if !ok || source.Label != "argv" {
		t.Fatalf("缺少 argv 来源节点：%+v", tr.Nodes)
	}
	if _, ok := findTraceNode(tr, "function", "run.py", 3); !ok {
		t.Fatalf("缺少函数参数节点：%+v", tr.Nodes)
	}
	sink := tr.Nodes[len(tr.Nodes)-1]
	if sink.Kind != "sink" || sink.File != "run.py" || sink.Line != 4 || sink.Label != "os.system" || sink.Severity != "high" {
		t.Fatalf("sink 节点错误：%+v", sink)
	}
	for i, edge := range tr.Edges {
		if edge.Source != fmt.Sprintf("n%d", i) || edge.Target != fmt.Sprintf("n%d", i+1) {
			t.Fatalf("边顺序错误：%+v", tr.Edges)
		}
	}
}

func TestTraceJavaScriptCrossFileImportToExec(t *testing.T) {
	files := map[string][]byte{
		"scripts/lib.js":  []byte("const cp = require('child_process');\nfunction run(cmd) {\n  cp.exec(cmd);\n}\n"),
		"scripts/main.js": []byte("const { run } = require('./lib');\nrun(process.env.CMD);\n"),
	}
	result, err := Default().AnalyzeArchive(files)
	if err != nil {
		t.Fatalf("AnalyzeArchive 失败：%v", err)
	}
	f := findIn(t, result.Files["scripts/lib.js"], "ast.js.child-process-exec")
	tr := f.Trace
	source, ok := findTraceNode(tr, "source", "scripts/main.js", 2)
	if !ok || source.Label != "env" {
		t.Fatalf("跨文件来源节点错误：%+v", tr.Nodes)
	}
	if _, ok := findTraceNode(tr, "import", "scripts/main.js", 2); !ok {
		t.Fatalf("缺少跨文件导入节点：%+v", tr.Nodes)
	}
	if _, ok := findTraceNode(tr, "function", "scripts/lib.js", 2); !ok {
		t.Fatalf("缺少目标文件参数节点：%+v", tr.Nodes)
	}
	sink, ok := findTraceNode(tr, "sink", "scripts/lib.js", 3)
	if !ok || sink.Label != "child_process.exec" {
		t.Fatalf("sink 节点错误：%+v", tr.Nodes)
	}
	if len(tr.Nodes) > MaxTraceNodes {
		t.Fatalf("节点超过上限：%d", len(tr.Nodes))
	}
}

func TestTraceUntaintedSinkHasSingleNode(t *testing.T) {
	files := map[string][]byte{
		"run.py": []byte("import os\nos.system('ls')\n"),
	}
	result, err := Default().AnalyzeArchive(files)
	if err != nil {
		t.Fatalf("AnalyzeArchive 失败：%v", err)
	}
	f := findIn(t, result.Files["run.py"], "ast.python.os-system")
	if len(f.Trace.Nodes) != 1 || f.Trace.Nodes[0].Kind != "sink" || len(f.Trace.Edges) != 0 {
		t.Fatalf("无来源时 trace 应只含 sink：%+v", f.Trace)
	}
}

func TestBuildTraceBoundsDedupesAndRedacts(t *testing.T) {
	tr := buildTrace("sink.py", 9, 5, flow{}, "os.system", "high")
	if len(tr.Nodes) != 1 || tr.Nodes[0].ID != "n0" {
		t.Fatalf("单节点 trace 错误：%+v", tr)
	}

	fl := flow{kind: "env", file: "a.py", line: 1}
	longURL := "https://user:token@example.com/path?token=secret-value"
	for i := 0; i < 40; i++ {
		fl = fl.withStep(traceStep{
			kind: "assignment", file: "a.py", line: i + 2,
			label: fmt.Sprintf("%s %s %d", strings.Repeat("x", 300), longURL, i),
		})
	}
	tr = buildTrace("sink.py", 9, 5, fl, "os.system", "high")
	if len(tr.Nodes) > MaxTraceNodes {
		t.Fatalf("节点超过上限：%d", len(tr.Nodes))
	}
	if !tr.Truncated {
		t.Fatal("路径截断应标记 truncated")
	}
	seen := map[string]bool{}
	for _, n := range tr.Nodes {
		if utf8.RuneCountInString(n.Label) > MaxTraceLabelRunes {
			t.Fatalf("标签超过上限：%d", utf8.RuneCountInString(n.Label))
		}
		if strings.Contains(n.Label, "secret-value") || strings.Contains(n.Label, "token@") {
			t.Fatalf("URL 未脱敏：%q", n.Label)
		}
	}
	for _, e := range tr.Edges {
		key := e.Source + "|" + e.Target
		if seen[key] {
			t.Fatalf("重复边：%+v", e)
		}
		seen[key] = true
	}

	dup := flow{kind: "env", file: "a.py", line: 1}
	dup = dup.withStep(traceStep{kind: "assignment", file: "a.py", line: 2, label: "cmd"})
	dup = dup.withStep(traceStep{kind: "assignment", file: "a.py", line: 2, label: "cmd"})
	deduped := buildTrace("a.py", 2, 1, dup, "eval", "high")
	if len(deduped.Nodes) != 3 {
		t.Fatalf("相同节点应合并：%+v", deduped.Nodes)
	}

	secretFlow := flow{kind: "env", file: "a.py", line: 1}
	secretFlow = secretFlow.withStep(traceStep{
		kind: "assignment", file: "a.py", line: 2,
		label: "token = AKIAZ7Q2XW4N6P8R3T5V",
	})
	secretTrace := buildTrace("a.py", 2, 1, secretFlow, "eval", "high")
	for _, n := range secretTrace.Nodes {
		if strings.Contains(n.Label, "AKIAZ7Q2XW4N6P8R3T5V") {
			t.Fatalf("密钥未脱敏：%q", n.Label)
		}
	}
}
