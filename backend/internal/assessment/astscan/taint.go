package astscan

import (
	"strings"

	ts "github.com/tree-sitter/go-tree-sitter"
)

// flow 表示表达式的污染来源。param 为 0 表示普通来源（kind 非空）；
// 否则表示当前函数的第 param-1 个参数，尚未解析。
type flow struct {
	kind  string // input/env/argv/network/read
	param int    // 0 表示无；否则参数下标 + 1
	file  string
	line  int
	// path 记录从来源到当前位置的有界中间步骤，用于生成 finding 数据流图。
	path []traceStep
	// trimmed 表示路径超过上限被截断，trace 需标记 truncated。
	trimmed bool
}

func (fl flow) empty() bool { return fl.kind == "" && fl.param == 0 }

// evalFlow 评估表达式是否依赖外部输入，返回传播来源。函数体不跨越分析：
// 调用本地函数时通过其参数/返回值摘要传播。
func (f *fileAnalysis) evalFlow(n *ts.Node, fi *funcInfo) flow {
	if n == nil {
		return flow{}
	}
	switch n.Kind() {
	case "function_definition", "function_declaration", "function_expression",
		"arrow_function", "generator_function_declaration", "method_definition",
		"lambda", "class_definition":
		return flow{}
	case "identifier":
		name := nodeText(f.source, n)
		if fl := f.lookupVar(fi, name); !fl.empty() {
			return fl
		}
		// from os import environ 这类导入绑定会被解析为来源成员。
		if kind, ok := f.sourceMember(f.resolveCallee(name)); ok {
			return flow{kind: kind, file: f.file, line: f.lineOf(n)}
		}
		return flow{}
	case "attribute", "member_expression":
		text := nodeText(f.source, n)
		if fl := f.lookupVar(fi, text); !fl.empty() {
			return fl
		}
		if kind, ok := f.sourceMember(text); ok {
			return flow{kind: kind, file: f.file, line: f.lineOf(n)}
		}
		if base := objectBaseText(f.source, n); base != "" {
			if fl := f.lookupVar(fi, base); !fl.empty() {
				return fl
			}
		}
		return f.evalChildren(n, fi)
	case "subscript", "subscript_expression":
		text := nodeText(f.source, n)
		if fl := f.lookupVar(fi, text); !fl.empty() {
			return fl
		}
		if base := objectBaseText(f.source, n); base != "" {
			if fl := f.lookupVar(fi, base); !fl.empty() {
				return fl
			}
		}
		return f.evalChildren(n, fi)
	case "call", "call_expression", "new_expression":
		callee := f.calleeText(n)
		canonical := f.resolveCallee(callee)
		if kind, ok := f.sourceCall(canonical); ok {
			return flow{kind: kind, file: f.file, line: f.lineOf(n)}
		}
		if info := f.localFunc(callee); info != nil {
			if fl := f.returnFlow(info, n, fi); !fl.empty() {
				return f.callStep(n, callee, "return", fl)
			}
		}
		if fl := f.externalReturnFlow(callee, n, fi); !fl.empty() {
			return f.callStep(n, callee, "import", fl)
		}
		return f.evalChildren(n, fi)
	case "assignment", "assignment_expression", "augmented_assignment", "augmented_assignment_expression":
		if right := n.ChildByFieldName("right"); right != nil {
			return f.evalFlow(right, fi)
		}
		return flow{}
	default:
		return f.evalChildren(n, fi)
	}
}

// evalChildren 返回任意子表达式中第一个非空来源。
func (f *fileAnalysis) evalChildren(n *ts.Node, fi *funcInfo) flow {
	for i := uint(0); i < n.NamedChildCount(); i++ {
		if fl := f.evalFlow(n.NamedChild(i), fi); !fl.empty() {
			return fl
		}
	}
	return flow{}
}

// lookupVar 按「当前函数作用域 → 模块级」查找变量来源，并解析参数占位。
func (f *fileAnalysis) lookupVar(fi *funcInfo, name string) flow {
	if name == "" {
		return flow{}
	}
	if fi != nil {
		if fl, ok := fi.env[name]; ok {
			return f.resolveParam(fl, fi)
		}
	}
	if fl, ok := f.moduleEnv[name]; ok {
		return fl
	}
	return flow{}
}

func (f *fileAnalysis) resolveParam(fl flow, fi *funcInfo) flow {
	if fl.param == 0 {
		return fl
	}
	if fi == nil {
		return flow{}
	}
	idx := fl.param - 1
	if idx < len(fi.paramSrc) {
		return fi.paramSrc[idx]
	}
	return flow{}
}

// handleReturn 收集函数返回值来源。
func (f *fileAnalysis) handleReturn(n *ts.Node, fi *funcInfo) {
	if fi == nil || n.NamedChildCount() == 0 {
		return
	}
	fl := f.evalFlow(n.NamedChild(0), fi)
	if fl.empty() {
		return
	}
	if fi.ret.empty() || (fi.ret.kind == "" && fl.kind != "") {
		fi.ret = fl
	}
}

// propagateLocalCall 把调用实参的来源传播到本地被调函数的参数摘要。
func (f *fileAnalysis) propagateLocalCall(call *ts.Node, fi *funcInfo) {
	info := f.localFunc(f.calleeText(call))
	if info == nil {
		return
	}
	args := positionalArgs(call.ChildByFieldName("arguments"))
	for i := 0; i < len(args) && i < len(info.paramSrc); i++ {
		if !info.paramSrc[i].empty() {
			continue
		}
		if fl := f.evalFlow(args[i], fi); !fl.empty() {
			info.paramSrc[i] = fl
		}
	}
}

// returnFlow 解析本地函数调用的返回值来源；参数返回值用实参来源替换。
func (f *fileAnalysis) returnFlow(info *funcInfo, call *ts.Node, callerFi *funcInfo) flow {
	ret := info.ret
	if ret.empty() {
		return flow{}
	}
	if ret.kind != "" {
		return ret
	}
	idx := ret.param - 1
	args := positionalArgs(call.ChildByFieldName("arguments"))
	if idx >= 0 && idx < len(args) {
		return f.evalFlow(args[idx], callerFi)
	}
	return flow{}
}

// assignTargets 按赋值目标形态写入来源：标识符、对象字段、下标以及解构。
// 每个写入目标都会在来源路径上追加一个 assignment 节点。
func (f *fileAnalysis) assignTargets(target *ts.Node, value flow, preserve bool, fi *funcInfo) {
	if target == nil {
		return
	}
	switch target.Kind() {
	case "identifier", "shorthand_property_identifier_pattern", "shorthand_property_identifier":
		f.setVar(fi, nodeText(f.source, target), f.assignStep(target, value), preserve)
	case "attribute", "member_expression", "subscript", "subscript_expression":
		f.setVar(fi, nodeText(f.source, target), f.assignStep(target, value), preserve)
	case "parenthesized_expression":
		if target.NamedChildCount() > 0 {
			f.assignTargets(target.NamedChild(0), value, preserve, fi)
		}
	case "object_pattern", "object":
		for i := uint(0); i < target.NamedChildCount(); i++ {
			child := target.NamedChild(i)
			switch child.Kind() {
			case "shorthand_property_identifier_pattern", "shorthand_property_identifier":
				f.setVar(fi, nodeText(f.source, child), f.assignStep(child, value), preserve)
			case "pair_pattern":
				f.assignTargets(child.ChildByFieldName("value"), value, preserve, fi)
			case "object_assignment_pattern":
				f.assignTargets(child.ChildByFieldName("left"), value, preserve, fi)
			case "rest_pattern", "splat_pattern", "list_splat_pattern", "dictionary_splat_pattern":
				if child.NamedChildCount() > 0 {
					f.assignTargets(child.NamedChild(0), value, preserve, fi)
				}
			}
		}
	case "array_pattern", "tuple_pattern", "list_pattern", "pattern_list",
		"tuple", "list", "expression_list":
		for i := uint(0); i < target.NamedChildCount(); i++ {
			child := target.NamedChild(i)
			if child.Kind() == "comment" {
				continue
			}
			f.assignTargets(child, value, preserve, fi)
		}
	case "splat_pattern", "list_splat_pattern", "dictionary_splat_pattern":
		if target.NamedChildCount() > 0 {
			f.assignTargets(target.NamedChild(0), value, preserve, fi)
		}
	case "assignment_pattern":
		f.assignTargets(target.ChildByFieldName("left"), value, preserve, fi)
	}
}

func (f *fileAnalysis) setVar(fi *funcInfo, name string, value flow, preserve bool) {
	if name == "" {
		return
	}
	env := f.moduleEnv
	if fi != nil {
		env = fi.env
	}
	if !value.empty() {
		env[name] = value
		return
	}
	if !preserve {
		delete(env, name)
	}
}

func (f *fileAnalysis) lineOf(n *ts.Node) int {
	if n == nil {
		return 0
	}
	return int(n.StartPosition().Row) + 1
}

// assignStep 在来源路径上追加赋值目标节点。
func (f *fileAnalysis) assignStep(target *ts.Node, value flow) flow {
	if value.empty() || target == nil {
		return value
	}
	line, column, _ := location(f.source, target)
	return value.withStep(traceStep{
		kind: "assignment", file: f.file, line: line, column: column,
		label: nodeText(f.source, target),
	})
}

// callStep 在函数调用/跨文件返回路径上追加 return 或 import 节点。
func (f *fileAnalysis) callStep(call *ts.Node, callee, kind string, value flow) flow {
	if value.empty() {
		return value
	}
	line, column, _ := location(f.source, call)
	return value.withStep(traceStep{
		kind: kind, file: f.file, line: line, column: column, label: callee,
	})
}

// objectBaseText 返回成员/下标访问的基对象文本，用于对象字段粗粒度传播。
func objectBaseText(source []byte, n *ts.Node) string {
	if n == nil {
		return ""
	}
	base := n.ChildByFieldName("object")
	if base == nil {
		base = n.ChildByFieldName("value")
	}
	if base == nil {
		return ""
	}
	switch base.Kind() {
	case "call", "call_expression", "new_expression":
		return ""
	}
	return nodeText(source, base)
}

func (f *fileAnalysis) calleeText(call *ts.Node) string {
	if call == nil {
		return ""
	}
	fn := call.ChildByFieldName("function")
	if fn == nil {
		fn = call.ChildByFieldName("constructor")
	}
	return nodeText(f.source, fn)
}

// localFunc 解析对本地函数的直接调用；不解析方法调用，避免同名误配。
func (f *fileAnalysis) localFunc(callee string) *funcInfo {
	if callee == "" || strings.Contains(callee, ".") {
		return nil
	}
	info := f.functions[callee]
	if info == nil || !info.resolvable {
		return nil
	}
	return info
}

// externalReturnFlow 通过跨文件导入摘要解析返回值来源。
func (f *fileAnalysis) externalReturnFlow(callee string, call *ts.Node, callerFi *funcInfo) flow {
	key, ok := f.externalKey(callee)
	if !ok {
		return flow{}
	}
	ef, ok := f.extFuncs[key]
	if !ok || ef.ret.empty() {
		return flow{}
	}
	if ef.ret.kind != "" {
		return ef.ret
	}
	idx := ef.ret.param - 1
	args := positionalArgs(call.ChildByFieldName("arguments"))
	if idx >= 0 && idx < len(args) {
		return f.evalFlow(args[idx], callerFi)
	}
	return flow{}
}

func (f *fileAnalysis) externalKey(callee string) (string, bool) {
	if callee == "" {
		return "", false
	}
	if strings.Contains(callee, ".") {
		first, rest := splitFirst(callee)
		if _, ok := f.namespaceByLocal[first]; ok {
			return first + "." + rest, true
		}
		return "", false
	}
	if len(f.bindingsByLocal[callee]) > 0 {
		return callee, true
	}
	return "", false
}

// handleSink 对调用节点做 source→sink 判定并按语言分派。
func (f *fileAnalysis) handleSink(n *ts.Node, fi *funcInfo) {
	if f.spec.language == Python {
		f.handlePythonSink(n, fi)
		return
	}
	f.handleJSSink(n, fi)
}
