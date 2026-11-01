package astscan

import (
	"strings"

	ts "github.com/tree-sitter/go-tree-sitter"
)

// handlePythonImport 解析 import 与 from-import，登记模块别名、函数别名
// 以及跨文件导入绑定（支持 `import { x as y }` 等价的 Python 写法）。
func (f *fileAnalysis) handlePythonImport(n *ts.Node) {
	switch n.Kind() {
	case "import_statement":
		f.registerPythonImport(n)
	case "import_from_statement":
		f.registerPythonFromImport(n)
	}
}

func (f *fileAnalysis) registerPythonImport(n *ts.Node) {
	for i := uint(0); i < n.NamedChildCount(); i++ {
		child := n.NamedChild(i)
		switch child.Kind() {
		case "aliased_import":
			name := nodeText(f.source, child.ChildByFieldName("name"))
			alias := nodeText(f.source, child.ChildByFieldName("alias"))
			if name == "" {
				continue
			}
			local := alias
			if local == "" {
				local, _ = splitFirst(name)
			}
			f.moduleAliases[local] = name
			f.addBinding(importBinding{local: local, module: name, namespace: true, line: f.lineOf(child)})
		case "dotted_name":
			name := nodeText(f.source, child)
			local, _ := splitFirst(name)
			f.moduleAliases[local] = local
			f.addBinding(importBinding{local: local, module: local, namespace: true, line: f.lineOf(child)})
		}
	}
}

func (f *fileAnalysis) registerPythonFromImport(n *ts.Node) {
	moduleNode := n.ChildByFieldName("module_name")
	module := ""
	if moduleNode != nil {
		module = nodeText(f.source, moduleNode)
	}
	for i := uint(0); i < n.NamedChildCount(); i++ {
		child := n.NamedChild(i)
		if moduleNode != nil && child.Id() == moduleNode.Id() {
			continue
		}
		switch child.Kind() {
		case "dotted_name":
			name := nodeText(f.source, child)
			local, _ := splitFirst(name)
			if module != "" {
				f.funcAliases[local] = module + "." + name
			}
			f.addBinding(importBinding{local: local, module: module, member: name, line: f.lineOf(child)})
			// `from . import helpers`：helpers 也可能是子模块，支持 helpers.run(...)。
			f.addBinding(importBinding{local: local, module: joinPythonModule(module, name), namespace: true, line: f.lineOf(child)})
		case "aliased_import":
			name := nodeText(f.source, child.ChildByFieldName("name"))
			alias := nodeText(f.source, child.ChildByFieldName("alias"))
			local := alias
			if local == "" {
				local, _ = splitFirst(name)
			}
			if module != "" {
				f.funcAliases[local] = module + "." + name
			}
			f.addBinding(importBinding{local: local, module: module, member: name, line: f.lineOf(child)})
			f.addBinding(importBinding{local: local, module: joinPythonModule(module, name), namespace: true, line: f.lineOf(child)})
		}
	}
}

// joinPythonModule 拼接 from-import 的模块路径（保留相对导入的点前缀）。
func joinPythonModule(module, name string) string {
	if module == "" {
		return name
	}
	if strings.HasSuffix(module, ".") {
		return module + name
	}
	return module + "." + name
}

// resolvePythonCallee 把被调函数名解析为规范名（os 别名、from-import 别名）。
func (f *fileAnalysis) resolvePythonCallee(text string) string {
	if text == "" {
		return ""
	}
	if canonical, ok := f.funcAliases[text]; ok {
		return canonical
	}
	if first, rest := splitFirst(text); rest != "" {
		if module, ok := f.moduleAliases[first]; ok {
			return module + "." + rest
		}
	}
	if module, ok := f.moduleAliases[text]; ok {
		return module
	}
	return text
}

// handlePythonSink 识别 Python 的动态执行 sink。
func (f *fileAnalysis) handlePythonSink(n *ts.Node, fi *funcInfo) {
	callee := f.calleeText(n)
	if callee == "" {
		return
	}
	canonical := f.resolvePythonCallee(callee)
	args := n.ChildByFieldName("arguments")
	switch canonical {
	case "exec", "eval":
		fl := f.evalFlow(args, fi)
		f.addFinding("ast.python.exec-code", "unsafe.execution", "high", confidenceFor(!fl.empty(), 0.75), n, fl, canonical)
	case "os.system":
		fl := f.evalFlow(args, fi)
		f.addFinding("ast.python.os-system", "unsafe.execution", "high", confidenceFor(!fl.empty(), 0.8), n, fl, "os.system")
	default:
		if !pythonShellSubprocess[canonical] || !hasShellTrue(f.source, args) {
			return
		}
		fl := f.evalFlow(firstPositional(args), fi)
		f.addFinding("ast.python.subprocess-shell", "unsafe.execution", severityFor(!fl.empty(), "medium"), confidenceFor(!fl.empty(), 0.65), n, fl, "subprocess(shell=True)")
	}
}

// pythonShellSubprocess 是需要检查 shell=True 的 subprocess 调用。
var pythonShellSubprocess = map[string]bool{
	"subprocess.run":          true,
	"subprocess.call":         true,
	"subprocess.check_call":   true,
	"subprocess.check_output": true,
	"subprocess.Popen":        true,
}

// hasShellTrue 判断 argument_list 中是否有 shell=True。
func hasShellTrue(source []byte, args *ts.Node) bool {
	if args == nil {
		return false
	}
	for i := uint(0); i < args.NamedChildCount(); i++ {
		child := args.NamedChild(i)
		if child.Kind() != "keyword_argument" {
			continue
		}
		if nodeText(source, child.ChildByFieldName("name")) != "shell" {
			continue
		}
		value := strings.TrimSpace(nodeText(source, child.ChildByFieldName("value")))
		return value == "True" || value == "1"
	}
	return false
}

func pythonSourceAttribute(text string) (string, bool) {
	switch text {
	case "os.environ":
		return "env", true
	case "sys.argv":
		return "argv", true
	}
	return "", false
}

func pythonSourceCall(fn string) (string, bool) {
	switch fn {
	case "input":
		return "input", true
	case "os.getenv", "os.environ.get":
		return "env", true
	case "os.read", "open":
		return "read", true
	}
	if strings.HasSuffix(fn, ".read") || strings.HasSuffix(fn, ".readlines") {
		return "read", true
	}
	for _, prefix := range []string{"requests.", "urllib.", "urllib2.", "httpx.", "aiohttp."} {
		if strings.HasPrefix(fn, prefix) {
			return "network", true
		}
	}
	return "", false
}
