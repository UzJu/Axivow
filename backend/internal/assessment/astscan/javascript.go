package astscan

import (
	"strings"

	ts "github.com/tree-sitter/go-tree-sitter"
)

// handleJSImport 解析 ES import 的默认导入、命名空间导入与命名导入。
func (f *fileAnalysis) handleJSImport(n *ts.Node) {
	source := n.ChildByFieldName("source")
	if source == nil {
		return
	}
	module := strings.Trim(nodeText(f.source, source), `"'`)
	for i := uint(0); i < n.NamedChildCount(); i++ {
		if clause := n.NamedChild(i); clause.Kind() == "import_clause" {
			f.registerImportClause(clause, module)
		}
	}
}

// registerImportClause 登记 import 子句：命名导入、命名空间导入与默认导入。
func (f *fileAnalysis) registerImportClause(clause *ts.Node, module string) {
	isChildProcess := module == "child_process" || module == "node:child_process"
	for i := uint(0); i < clause.NamedChildCount(); i++ {
		child := clause.NamedChild(i)
		switch child.Kind() {
		case "identifier":
			local := nodeText(f.source, child)
			if local == "" {
				continue
			}
			if isChildProcess {
				f.moduleAliases[local] = "child_process"
				continue
			}
			f.addBinding(importBinding{local: local, module: module, namespace: true, line: f.lineOf(child)})
		case "namespace_import":
			for j := uint(0); j < child.NamedChildCount(); j++ {
				id := child.NamedChild(j)
				if id.Kind() != "identifier" {
					continue
				}
				local := nodeText(f.source, id)
				if isChildProcess {
					f.moduleAliases[local] = "child_process"
					continue
				}
				f.addBinding(importBinding{local: local, module: module, namespace: true, line: f.lineOf(id)})
			}
		case "named_imports":
			for j := uint(0); j < child.NamedChildCount(); j++ {
				spec := child.NamedChild(j)
				if spec.Kind() != "import_specifier" {
					continue
				}
				name := nodeText(f.source, spec.ChildByFieldName("name"))
				alias := nodeText(f.source, spec.ChildByFieldName("alias"))
				if name == "" {
					continue
				}
				local := alias
				if local == "" {
					local = name
				}
				if isChildProcess && isChildProcessFunc(name) {
					f.funcAliases[local] = "child_process." + name
					continue
				}
				f.addBinding(importBinding{local: local, module: module, member: name, line: f.lineOf(spec)})
			}
		}
	}
}

func isChildProcessFunc(name string) bool {
	return name == "exec" || name == "execSync"
}

// resolveJSCallee 把被调函数名解析为规范名（child_process 别名/解构/require 链）。
func (f *fileAnalysis) resolveJSCallee(text string) string {
	if text == "" {
		return ""
	}
	if canonical, ok := f.funcAliases[text]; ok {
		return canonical
	}
	idx := strings.LastIndexByte(text, '.')
	if idx <= 0 {
		return text
	}
	recv, name := text[:idx], text[idx+1:]
	if !isChildProcessFunc(name) {
		return text
	}
	if recv == "child_process" || strings.Contains(recv, "child_process") {
		return "child_process." + name
	}
	if module, ok := f.moduleAliases[recv]; ok && module == "child_process" {
		return "child_process." + name
	}
	return text
}

// handleJSSink 识别 JS/TS 的动态执行与数据外传 sink。
func (f *fileAnalysis) handleJSSink(n *ts.Node, fi *funcInfo) {
	if n.Kind() == "new_expression" {
		if nodeText(f.source, n.ChildByFieldName("constructor")) != "Function" {
			return
		}
		fl := f.evalFlow(n.ChildByFieldName("arguments"), fi)
		f.addFinding("ast.js.eval-code", "unsafe.execution", "high", confidenceFor(!fl.empty(), 0.8), n, fl, "new Function")
		return
	}
	callee := f.calleeText(n)
	if callee == "" {
		return
	}
	canonical := f.resolveJSCallee(callee)
	args := n.ChildByFieldName("arguments")
	switch {
	case canonical == "eval" || canonical == "Function" || canonical == "globalThis.eval" || canonical == "window.eval":
		fl := f.evalFlow(args, fi)
		f.addFinding("ast.js.eval-code", "unsafe.execution", "high", confidenceFor(!fl.empty(), 0.75), n, fl, "eval")
	case isChildProcessExec(canonical):
		fl := f.evalFlow(firstPositional(args), fi)
		f.addFinding("ast.js.child-process-exec", "unsafe.execution", "high", confidenceFor(!fl.empty(), 0.75), n, fl, "child_process.exec")
	case canonical == "fetch":
		// fetch 是外传上下文：只有参数被外部输入污染时才上报。
		fl := f.evalFlow(args, fi)
		if !fl.empty() {
			f.addFinding("ast.js.fetch-exfiltration", "data.exfiltration", "medium", 0.6, n, fl, "fetch")
		}
	}
}

// isChildProcessExec 判断调用是否指向 child_process 的 exec/execSync。
func isChildProcessExec(callee string) bool {
	return callee == "child_process.exec" || callee == "child_process.execSync"
}

func jsSourceMember(text string) (string, bool) {
	if text == "process.env" || strings.HasPrefix(text, "process.env.") {
		return "env", true
	}
	if text == "process.argv" || strings.HasPrefix(text, "process.argv.") {
		return "argv", true
	}
	return "", false
}

func jsSourceCall(fn string) (string, bool) {
	if fn == "fetch" {
		return "network", true
	}
	name := fn
	if idx := strings.LastIndexByte(fn, '.'); idx >= 0 {
		name = fn[idx+1:]
	}
	switch name {
	case "readFileSync", "readFile", "createReadStream":
		return "read", true
	}
	for _, prefix := range []string{"http.", "https.", "axios."} {
		if strings.HasPrefix(fn, prefix) {
			return "network", true
		}
	}
	return "", false
}

// sourceMember 识别已知外部输入成员。
func (f *fileAnalysis) sourceMember(text string) (string, bool) {
	if f.spec.language == Python {
		return pythonSourceAttribute(f.resolvePythonCallee(text))
	}
	return jsSourceMember(text)
}

// sourceCall 识别已知外部输入来源的调用。
func (f *fileAnalysis) sourceCall(canonical string) (string, bool) {
	if f.spec.language == Python {
		return pythonSourceCall(canonical)
	}
	return jsSourceCall(canonical)
}

// resolveCallee 按语言解析被调函数规范名。
func (f *fileAnalysis) resolveCallee(text string) string {
	if f.spec.language == Python {
		return f.resolvePythonCallee(text)
	}
	return f.resolveJSCallee(text)
}
