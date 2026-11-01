package astscan

import (
	"strings"
	"testing"
)

func findIn(t *testing.T, res Result, ruleID string) Finding {
	t.Helper()
	return findFinding(t, res, ruleID)
}

func TestArchivePythonCrossFileParam(t *testing.T) {
	files := map[string][]byte{
		"scripts/helpers.py": []byte("import os\n\ndef run(cmd):\n    os.system(cmd)\n"),
		"scripts/main.py":    []byte("import sys\nfrom helpers import run\n\nrun(sys.argv[1])\n"),
	}
	result, err := Default().AnalyzeArchive(files)
	if err != nil {
		t.Fatalf("AnalyzeArchive 失败：%v", err)
	}
	res := result.Files["scripts/helpers.py"]
	if res.Status != StatusAnalyzed {
		t.Fatalf("helpers.py 应完成分析：%+v", res)
	}
	f := findIn(t, res, "ast.python.os-system")
	if f.SourceKind != "argv" || f.Confidence != 0.9 {
		t.Fatalf("跨文件参数传播错误：%+v", f)
	}
	if f.OriginFile != "scripts/main.py" || f.OriginLine != 4 {
		t.Fatalf("来源应指向 main.py 第 4 行，实际 %s:%d", f.OriginFile, f.OriginLine)
	}
	if len(result.Gaps) != 0 {
		t.Fatalf("不应产生跨文件缺口：%+v", result.Gaps)
	}
}

func TestArchiveJavaScriptRequireBinding(t *testing.T) {
	files := map[string][]byte{
		"scripts/lib.js":  []byte("const cp = require('child_process');\nfunction run(cmd) {\n  cp.exec(cmd);\n}\n"),
		"scripts/main.js": []byte("const { run } = require('./lib');\nrun(process.env.CMD);\n"),
	}
	result, err := Default().AnalyzeArchive(files)
	if err != nil {
		t.Fatalf("AnalyzeArchive 失败：%v", err)
	}
	f := findIn(t, result.Files["scripts/lib.js"], "ast.js.child-process-exec")
	if f.SourceKind != "env" || f.OriginFile != "scripts/main.js" || f.OriginLine != 2 {
		t.Fatalf("JS require 解构跨文件传播错误：%+v", f)
	}
}

func TestArchiveJavaScriptNamespaceImport(t *testing.T) {
	files := map[string][]byte{
		"scripts/lib.js":  []byte("const cp = require('child_process');\nexports.run = function (cmd) {\n  cp.execSync(cmd);\n};\n"),
		"scripts/main.js": []byte("import * as util from './lib';\nutil.run(process.argv[2]);\n"),
	}
	result, err := Default().AnalyzeArchive(files)
	if err != nil {
		t.Fatalf("AnalyzeArchive 失败：%v", err)
	}
	f := findIn(t, result.Files["scripts/lib.js"], "ast.js.child-process-exec")
	if f.SourceKind != "argv" || f.OriginFile != "scripts/main.js" {
		t.Fatalf("命名空间导入跨文件传播错误：%+v", f)
	}
}

func TestArchivePythonCrossFileReturn(t *testing.T) {
	files := map[string][]byte{
		"scripts/helpers.py": []byte("import os\n\ndef get_cmd():\n    return os.environ['CMD']\n"),
		"scripts/main.py":    []byte("import os\nfrom helpers import get_cmd\n\ncmd = get_cmd()\nos.system(cmd)\n"),
	}
	result, err := Default().AnalyzeArchive(files)
	if err != nil {
		t.Fatalf("AnalyzeArchive 失败：%v", err)
	}
	f := findIn(t, result.Files["scripts/main.py"], "ast.python.os-system")
	if f.SourceKind != "env" || f.Confidence != 0.9 {
		t.Fatalf("跨文件返回值传播错误：%+v", f)
	}
	if f.OriginFile != "scripts/helpers.py" || f.OriginLine != 4 {
		t.Fatalf("来源应指向 helpers.py 第 4 行，实际 %s:%d", f.OriginFile, f.OriginLine)
	}
}

func TestArchiveCrossFileChainKeepsOrigin(t *testing.T) {
	files := map[string][]byte{
		"scripts/helpers.py": []byte("import os\ndef run(cmd):\n    os.system(cmd)\n"),
		"scripts/middle.py":  []byte("from helpers import run as start\ndef launch(value):\n    start(value)\n"),
		"scripts/main.py":    []byte("import sys\nfrom middle import launch\nlaunch(sys.argv[1])\n"),
	}
	result, err := Default().AnalyzeArchive(files)
	if err != nil {
		t.Fatalf("AnalyzeArchive 失败：%v", err)
	}
	f := findIn(t, result.Files["scripts/helpers.py"], "ast.python.os-system")
	if f.SourceKind != "argv" || f.OriginFile != "scripts/main.py" || f.OriginLine != 3 {
		t.Fatalf("跨文件链式传播来源错误：%+v", f)
	}
}

func TestArchiveUnknownModuleSkipped(t *testing.T) {
	files := map[string][]byte{
		"scripts/main.py": []byte("import sys\nfrom somewhere import run\nrun(sys.argv[1])\n"),
	}
	result, err := Default().AnalyzeArchive(files)
	if err != nil {
		t.Fatalf("AnalyzeArchive 失败：%v", err)
	}
	if len(result.Gaps) != 0 {
		t.Fatalf("未知模块不应产生缺口：%+v", result.Gaps)
	}
	if len(result.Files["scripts/main.py"].Findings) != 0 {
		t.Fatalf("未知模块不应产出 finding：%+v", result.Files["scripts/main.py"].Findings)
	}
}

func TestArchiveEscapedImportProducesGap(t *testing.T) {
	files := map[string][]byte{
		"scripts/main.js": []byte("const passwd = require('../../etc/passwd');\n"),
	}
	result, err := Default().AnalyzeArchive(files)
	if err != nil {
		t.Fatalf("AnalyzeArchive 失败：%v", err)
	}
	if len(result.Gaps) == 0 {
		t.Fatalf("越界导入应产生覆盖缺口")
	}
	gap := result.Gaps[0]
	if gap.RuleID != crossFileGapRuleID || gap.File != "scripts/main.js" || !strings.Contains(gap.Message, "归档外") {
		t.Fatalf("缺口内容错误：%+v", gap)
	}
}

func TestArchiveRejectsUnsafeKeys(t *testing.T) {
	cases := []map[string][]byte{
		{"../evil.py": []byte("print(1)\n")},
		{"/abs/evil.py": []byte("print(1)\n")},
		{"C:/evil.py": []byte("print(1)\n")},
		{"a/../../evil.py": []byte("print(1)\n")},
		{"a\\evil.py": []byte("print(1)\n")},
	}
	for _, files := range cases {
		if _, err := Default().AnalyzeArchive(files); err == nil {
			t.Fatalf("非法归档路径应返回错误：%v", files)
		}
	}
}

func TestArchiveCrossFileParseFailureGap(t *testing.T) {
	files := map[string][]byte{
		"scripts/helpers.py": []byte("def broken(:\n    pass\n"),
		"scripts/main.py":    []byte("from helpers import run\nrun('ls')\n"),
	}
	result, err := Default().AnalyzeArchive(files)
	if err != nil {
		t.Fatalf("AnalyzeArchive 失败：%v", err)
	}
	if result.Files["scripts/helpers.py"].Status != StatusParseError {
		t.Fatalf("helpers.py 应为 parse_error：%+v", result.Files["scripts/helpers.py"])
	}
	found := false
	for _, gap := range result.Gaps {
		if gap.RuleID == crossFileGapRuleID && gap.File == "scripts/main.py" && strings.Contains(gap.Message, "parse_error") {
			found = true
		}
	}
	if !found {
		t.Fatalf("跨文件解析失败应产生明确缺口：%+v", result.Gaps)
	}
}

func TestArchiveSelfFileAnalysisUnchanged(t *testing.T) {
	files := map[string][]byte{
		"scripts/run.py": []byte("import os, sys\ndef run(cmd):\n    os.system(cmd)\nrun(sys.argv[1])\n"),
	}
	result, err := Default().AnalyzeArchive(files)
	if err != nil {
		t.Fatalf("AnalyzeArchive 失败：%v", err)
	}
	f := findIn(t, result.Files["scripts/run.py"], "ast.python.os-system")
	if f.SourceKind != "argv" || f.OriginLine != 4 {
		t.Fatalf("同文件传播在归档入口下应保持：%+v", f)
	}
}

func TestArchivePythonRelativeModuleImport(t *testing.T) {
	files := map[string][]byte{
		"pkg/__init__.py": []byte(""),
		"pkg/helpers.py":  []byte("import os\ndef run(cmd):\n    os.system(cmd)\n"),
		"pkg/main.py":     []byte("import sys\nfrom . import helpers\nhelpers.run(sys.argv[1])\n"),
	}
	result, err := Default().AnalyzeArchive(files)
	if err != nil {
		t.Fatalf("AnalyzeArchive 失败：%v", err)
	}
	f := findIn(t, result.Files["pkg/helpers.py"], "ast.python.os-system")
	if f.SourceKind != "argv" || f.OriginFile != "pkg/main.py" || f.OriginLine != 3 {
		t.Fatalf("相对导入子模块传播错误：%+v", f)
	}
	if len(result.Gaps) != 0 {
		t.Fatalf("相对导入子模块不应产生缺口：%+v", result.Gaps)
	}
}
