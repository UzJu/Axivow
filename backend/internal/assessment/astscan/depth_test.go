package astscan

import (
	"testing"
)

func TestPythonWrapperParamPropagation(t *testing.T) {
	content := "import os, sys\n" +
		"def run(cmd):\n" +
		"    os.system(cmd)\n" +
		"run(sys.argv[1])\n"
	res := analyze(t, "scripts/run.py", content)
	f := findFinding(t, res, "ast.python.os-system")
	if f.Line != 3 || f.SourceKind != "argv" || f.Severity != "high" || f.Confidence != 0.9 {
		t.Fatalf("跨函数传播错误：%+v", f)
	}
	if f.OriginLine != 4 {
		t.Fatalf("来源行应指向调用点第 4 行，实际 %d", f.OriginLine)
	}
	if f.OriginFile != "scripts/run.py" {
		t.Fatalf("来源文件错误：%q", f.OriginFile)
	}
}

func TestPythonWrapperChain(t *testing.T) {
	content := "import os, sys\n" +
		"def outer(x):\n" +
		"    inner(x)\n" +
		"def inner(y):\n" +
		"    os.system(y)\n" +
		"outer(sys.argv[1])\n"
	res := analyze(t, "scripts/run.py", content)
	f := findFinding(t, res, "ast.python.os-system")
	if f.Line != 5 || f.SourceKind != "argv" || f.OriginLine != 6 {
		t.Fatalf("两层包装传播错误：%+v", f)
	}
}

func TestPythonReturnValuePropagation(t *testing.T) {
	content := "import os, sys\n" +
		"def get_cmd():\n" +
		"    return sys.argv[1]\n" +
		"cmd = get_cmd()\n" +
		"os.system(cmd)\n"
	res := analyze(t, "scripts/run.py", content)
	f := findFinding(t, res, "ast.python.os-system")
	if f.SourceKind != "argv" || f.Confidence != 0.9 || f.OriginLine != 3 {
		t.Fatalf("返回值传播错误：%+v", f)
	}
}

func TestPythonDestructuringAndAttribute(t *testing.T) {
	content := "import os, sys\n" +
		"host, port = sys.argv[1], sys.argv[2]\n" +
		"os.system(host)\n"
	res := analyze(t, "scripts/run.py", content)
	f := findFinding(t, res, "ast.python.os-system")
	if f.SourceKind != "argv" || f.Confidence != 0.9 {
		t.Fatalf("解构传播错误：%+v", f)
	}

	attr := "import os, sys\n" +
		"obj = object()\n" +
		"obj.cmd = sys.argv[1]\n" +
		"os.system(obj.cmd)\n"
	res = analyze(t, "scripts/run.py", attr)
	f = findFinding(t, res, "ast.python.os-system")
	if f.SourceKind != "argv" || f.Line != 4 {
		t.Fatalf("对象字段传播错误：%+v", f)
	}
}

func TestPythonImportAliasResolution(t *testing.T) {
	content := "import os as operating_system, sys\n" +
		"from subprocess import run as launch\n" +
		"launch(operating_system.getenv('CMD'), shell=True)\n"
	res := analyze(t, "scripts/run.py", content)
	f := findFinding(t, res, "ast.python.subprocess-shell")
	if f.SourceKind != "env" || f.Line != 3 {
		t.Fatalf("import 别名解析错误：%+v", f)
	}
}

func TestPythonFunctionAliasResolution(t *testing.T) {
	content := "import os, sys\nsystem = os.system\nsystem(sys.argv[1])\n"
	res := analyze(t, "scripts/run.py", content)
	f := findFinding(t, res, "ast.python.os-system")
	if f.SourceKind != "argv" || f.Line != 3 {
		t.Fatalf("函数别名解析错误：%+v", f)
	}
}

func TestJavaScriptWrapperParamPropagation(t *testing.T) {
	content := "const { exec } = require('child_process');\n" +
		"function run(cmd) {\n" +
		"  exec(cmd);\n" +
		"}\n" +
		"run(process.env.CMD);\n"
	res := analyze(t, "scripts/run.js", content)
	f := findFinding(t, res, "ast.js.child-process-exec")
	if f.Line != 3 || f.SourceKind != "env" || f.Confidence != 0.9 || f.OriginLine != 5 {
		t.Fatalf("JS 跨函数传播错误：%+v", f)
	}
}

func TestJavaScriptArrowAliasPropagation(t *testing.T) {
	content := "const cp = require('child_process');\n" +
		"const run = (cmd) => cp.execSync(cmd);\n" +
		"run(process.argv[2]);\n"
	res := analyze(t, "scripts/run.js", content)
	f := findFinding(t, res, "ast.js.child-process-exec")
	if f.Line != 2 || f.SourceKind != "argv" || f.OriginLine != 3 {
		t.Fatalf("箭头函数别名传播错误：%+v", f)
	}
}

func TestJavaScriptFunctionAliasChain(t *testing.T) {
	content := "const cp = require('child_process');\n" +
		"const run = cp.execSync;\n" +
		"run(process.env.CMD);\n"
	res := analyze(t, "scripts/run.js", content)
	f := findFinding(t, res, "ast.js.child-process-exec")
	if f.SourceKind != "env" || f.Line != 3 {
		t.Fatalf("函数别名链解析错误：%+v", f)
	}
}

func TestJavaScriptNamedImportAlias(t *testing.T) {
	content := "import { exec as run } from 'child_process';\n" +
		"run(process.env.CMD);\n"
	res := analyze(t, "scripts/run.js", content)
	f := findFinding(t, res, "ast.js.child-process-exec")
	if f.SourceKind != "env" || f.Line != 2 {
		t.Fatalf("import { x as y } 解析错误：%+v", f)
	}

	tsContent := "import { execSync as run } from 'node:child_process';\n" +
		"run(process.argv[2]);\n"
	res = analyze(t, "scripts/run.ts", tsContent)
	f = findFinding(t, res, "ast.js.child-process-exec")
	if f.SourceKind != "argv" || f.Language != "typescript" {
		t.Fatalf("TS import 别名解析错误：%+v", f)
	}
}

func TestJavaScriptObjectAndArrayFieldPropagation(t *testing.T) {
	object := "const cp = require('child_process');\n" +
		"const opts = { cmd: process.env.CMD };\n" +
		"cp.execSync(opts.cmd);\n"
	res := analyze(t, "scripts/run.js", object)
	f := findFinding(t, res, "ast.js.child-process-exec")
	if f.SourceKind != "env" || f.Line != 3 {
		t.Fatalf("对象字面量字段传播错误：%+v", f)
	}

	array := "const cp = require('child_process');\n" +
		"const args = [];\n" +
		"args[0] = process.env.CMD;\n" +
		"cp.execSync(args[0]);\n"
	res = analyze(t, "scripts/run.js", array)
	f = findFinding(t, res, "ast.js.child-process-exec")
	if f.SourceKind != "env" || f.Line != 4 {
		t.Fatalf("数组下标传播错误：%+v", f)
	}

	destructure := "const cp = require('child_process');\n" +
		"const { a: cmd } = { a: process.env.CMD };\n" +
		"cp.execSync(cmd);\n"
	res = analyze(t, "scripts/run.js", destructure)
	f = findFinding(t, res, "ast.js.child-process-exec")
	if f.SourceKind != "env" || f.Line != 3 {
		t.Fatalf("解构重命名传播错误：%+v", f)
	}
}

func TestTypeScriptTypedParamPropagation(t *testing.T) {
	content := "import { execSync } from 'child_process';\n" +
		"function run(cmd: string): void {\n" +
		"  execSync(cmd);\n" +
		"}\n" +
		"run(process.env.CMD);\n"
	res := analyze(t, "scripts/run.ts", content)
	f := findFinding(t, res, "ast.js.child-process-exec")
	if f.SourceKind != "env" || f.Confidence != 0.9 || f.OriginLine != 5 {
		t.Fatalf("TS 类型擦除后的参数传播错误：%+v", f)
	}
}

func TestConstantArgumentDoesNotTaintWrapper(t *testing.T) {
	content := "import os\n" +
		"def run(cmd):\n" +
		"    os.system(cmd)\n" +
		"run('ls -l')\n"
	res := analyze(t, "scripts/run.py", content)
	f := findFinding(t, res, "ast.python.os-system")
	if f.SourceKind != "" || f.Confidence != 0.8 || f.Severity != "high" {
		t.Fatalf("常量实参不应传播来源：%+v", f)
	}
	if f.OriginLine != 0 || f.OriginFile != "" {
		t.Fatalf("无来源时不应带 origin：%+v", f)
	}
}

func TestParameterShadowsGlobalTaint(t *testing.T) {
	content := "import os, sys\n" +
		"cmd = sys.argv[1]\n" +
		"def run(cmd):\n" +
		"    os.system(cmd)\n" +
		"run('ls -l')\n"
	res := analyze(t, "scripts/run.py", content)
	f := findFinding(t, res, "ast.python.os-system")
	if f.SourceKind != "" {
		t.Fatalf("形参应遮蔽同名模块级变量，实际 %+v", f)
	}
}

func TestPythonFromImportSource(t *testing.T) {
	content := "import os\nfrom os import environ\nexec(environ['PYTHON_CMD'])\n"
	res := analyze(t, "scripts/run.py", content)
	f := findFinding(t, res, "ast.python.exec-code")
	if f.SourceKind != "env" || f.Line != 3 {
		t.Fatalf("from os import environ 来源识别错误：%+v", f)
	}
}

func TestNoFindingForBenignWrappers(t *testing.T) {
	python := "import subprocess, shlex\n" +
		"def run(cmd):\n" +
		"    subprocess.run(shlex.split(cmd), check=True)\n" +
		"run('ls -l')\n"
	res := analyze(t, "scripts/run.py", python)
	if len(res.Findings) != 0 {
		t.Fatalf("安全 wrapper 不应命中：%+v", res.Findings)
	}

	js := "const { execFileSync } = require('child_process');\n" +
		"function run(file) { execFileSync(file, ['--version']); }\n" +
		"run('/usr/bin/tool');\n"
	res = analyze(t, "scripts/run.js", js)
	if len(res.Findings) != 0 {
		t.Fatalf("execFileSync 不在 sink 白名单，不应命中：%+v", res.Findings)
	}
}

func TestPythonSourceMemberAlias(t *testing.T) {
	content := "import os\nenviron = os.environ\nexec(environ['PYTHON_CMD'])\n"
	res := analyze(t, "scripts/run.py", content)
	f := findFinding(t, res, "ast.python.exec-code")
	if f.SourceKind != "env" {
		t.Fatalf("来源成员别名传播错误：%+v", f)
	}
}
