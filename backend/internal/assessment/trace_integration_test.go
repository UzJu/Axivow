package assessment

import (
	"testing"
)

func TestScanAndCorrelateUsesArchiveASTWithoutDuplicates(t *testing.T) {
	files := map[string]string{
		"scripts/helpers.py": "import os\n\ndef run(cmd):\n    os.system(cmd)\n",
		"scripts/main.py":    "import sys\nfrom helpers import run\n\nrun(sys.argv[1])\n",
	}
	archive := archiveFromFiles(t, files)
	const hash = "sha256-cross-file-fixture"
	findings, err := ScanAndCorrelate(hash, archive)
	if err != nil {
		t.Fatalf("ScanAndCorrelate 失败: %v", err)
	}
	hits := findingsByRule(findings, "ast.python.os-system")
	if len(hits) != 1 {
		t.Fatalf("跨文件 AST 不应重复 finding，实际 %d 条：%+v", len(hits), hits)
	}
	f := hits[0]
	if f.File != "scripts/helpers.py" || f.Line == nil || *f.Line != 4 {
		t.Fatalf("sink 位置错误：%s:%v", f.File, f.Line)
	}
	if f.Trace.ContentHash != hash {
		t.Fatalf("trace 应绑定内容哈希：%+v", f.Trace)
	}
	if !traceHasNode(f.Trace, "source", "scripts/main.py", 4) {
		t.Fatalf("trace 缺少跨文件来源节点：%+v", f.Trace.Nodes)
	}
	for _, n := range f.Trace.Nodes {
		if n.Kind == "source" && n.Label != "命令行参数" {
			t.Fatalf("来源标签应为用户可读文案：%+v", n)
		}
	}
	if !traceHasNode(f.Trace, "sink", "scripts/helpers.py", 4) {
		t.Fatalf("trace 缺少 sink 节点：%+v", f.Trace.Nodes)
	}
	crossFile := false
	for _, n := range f.Trace.Nodes {
		if (n.Kind == "import" || n.Kind == "function") && n.File != "scripts/helpers.py" {
			crossFile = true
		}
	}
	if !crossFile {
		t.Fatalf("trace 缺少跨文件中间节点：%+v", f.Trace.Nodes)
	}
	if len(f.Trace.Edges) != len(f.Trace.Nodes)-1 {
		t.Fatalf("trace 节点与边不连续：%+v", f.Trace)
	}
	for i := 1; i < len(f.Trace.Nodes); i++ {
		if f.Trace.Nodes[i].ID == f.Trace.Nodes[i-1].ID {
			t.Fatalf("节点 ID 重复：%+v", f.Trace.Nodes)
		}
	}
}

func TestScanAndCorrelateJavaScriptCrossFileTrace(t *testing.T) {
	files := map[string]string{
		"scripts/lib.js":  "const cp = require('child_process');\nfunction run(cmd) {\n  cp.exec(cmd);\n}\n",
		"scripts/main.js": "const { run } = require('./lib');\nrun(process.env.CMD);\n",
	}
	archive := archiveFromFiles(t, files)
	findings, err := ScanAndCorrelate("sha256-js-cross-file", archive)
	if err != nil {
		t.Fatalf("ScanAndCorrelate 失败: %v", err)
	}
	hits := findingsByRule(findings, "ast.js.child-process-exec")
	if len(hits) != 1 {
		t.Fatalf("JS 跨文件 AST 不应重复 finding，实际 %d 条：%+v", len(hits), hits)
	}
	if !traceHasNode(hits[0].Trace, "source", "scripts/main.js", 2) {
		t.Fatalf("JS trace 来源错误：%+v", hits[0].Trace.Nodes)
	}
}

func TestScanFileStillAnalyzesSingleFile(t *testing.T) {
	findings := ScanFile("sha256-single", "run.py", []byte("import os, sys\ndef run(cmd):\n    os.system(cmd)\nrun(sys.argv[1])\n"))
	hits := findingsByRule(findings, "ast.python.os-system")
	if len(hits) != 1 || hits[0].Trace.ContentHash != "sha256-single" {
		t.Fatalf("单文件入口语义被破坏：%+v", hits)
	}
}

func TestScanAndCorrelateSurfacesArchiveGaps(t *testing.T) {
	files := map[string]string{
		"scripts/main.js": "const passwd = require('../../etc/passwd');\n",
	}
	archive := archiveFromFiles(t, files)
	findings, err := ScanAndCorrelate("sha256-gap-fixture", archive)
	if err != nil {
		t.Fatalf("ScanAndCorrelate 失败: %v", err)
	}
	if len(findingsByRule(findings, "ast.cross-file-incomplete")) != 1 {
		t.Fatalf("越界导入应产出 1 条覆盖缺口：%+v", findings)
	}
}

func traceHasNode(tr FindingTrace, kind, file string, line int) bool {
	for _, n := range tr.Nodes {
		if n.Kind == kind && n.File == file && n.Line == line {
			return true
		}
	}
	return false
}
