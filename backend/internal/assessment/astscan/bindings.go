package astscan

import (
	"strings"

	ts "github.com/tree-sitter/go-tree-sitter"
)

// importBinding 描述一条跨文件导入绑定：本地名 → 模块（相对归档路径）→ 成员。
type importBinding struct {
	local     string // 本地调用名；命名空间调用时为「命名空间.成员」
	module    string // 原始模块说明符（require/import 的字符串）
	member    string // 导入的成员名；命名空间导入为空
	namespace bool
	line      int
}

// importCall 记录一次可解析到归档内模块的调用及其实参来源。
type importCall struct {
	binding  importBinding
	line     int
	argFlows []flow
}

// externalFunc 是跨文件传播使用的函数摘要。
type externalFunc struct {
	ret flow
}

// funcSummary 是单个函数的传播摘要。
type funcSummary struct {
	Params []flow
	Ret    flow
}

// fileSummary 是跨文件分析所需的文件级摘要。
type fileSummary struct {
	Functions map[string]funcSummary
	Bindings  []importBinding
	Calls     []importCall
}

// summary 在语法树仍有效时导出文件摘要。
func (f *fileAnalysis) summary() fileSummary {
	s := fileSummary{
		Functions: make(map[string]funcSummary, len(f.functions)),
		Bindings:  f.importBindings,
		Calls:     f.importCalls,
	}
	for name, info := range f.functions {
		if !info.resolvable {
			continue
		}
		params := make([]flow, len(info.paramSrc))
		copy(params, info.paramSrc)
		s.Functions[name] = funcSummary{Params: params, Ret: info.ret}
	}
	return s
}

// collectBindings 处理 import/require 并解析别名链（const a = cp; const b = a.exec）。
func (f *fileAnalysis) collectBindings() {
	for i := range f.imports {
		f.handleImport(&f.imports[i])
	}
	for round := 0; round < 3; round++ {
		for i := range f.decls {
			if name, value := f.decls[i].ChildByFieldName("name"), f.decls[i].ChildByFieldName("value"); value != nil {
				f.registerValueBinding(name, value)
			}
		}
		for i := range f.assigns {
			left, right := f.assigns[i].ChildByFieldName("left"), f.assigns[i].ChildByFieldName("right")
			if left == nil || right == nil || left.Kind() != "identifier" {
				continue
			}
			f.registerAlias(nodeText(f.source, left), right)
		}
	}
}

func (f *fileAnalysis) handleImport(n *ts.Node) {
	if f.spec.language == Python {
		f.handlePythonImport(n)
		return
	}
	f.handleJSImport(n)
}

func (f *fileAnalysis) addBinding(b importBinding) {
	if b.local == "" || b.module == "" {
		return
	}
	key := b.local + "|" + b.module + "|" + b.member + "|" + boolKey(b.namespace)
	if f.bindingSeen == nil {
		f.bindingSeen = map[string]bool{}
	}
	if f.bindingSeen[key] {
		return
	}
	f.bindingSeen[key] = true
	f.importBindings = append(f.importBindings, b)
	f.bindingsByLocal[b.local] = append(f.bindingsByLocal[b.local], b)
	if b.namespace {
		f.namespaceByLocal[b.local] = b
	}
}

func boolKey(v bool) string {
	if v {
		return "1"
	}
	return "0"
}

// registerValueBinding 处理声明赋值中的别名与 require 绑定。
func (f *fileAnalysis) registerValueBinding(name, value *ts.Node) {
	if name == nil || value == nil {
		return
	}
	if module, member, ok := f.requireReference(value); ok {
		f.registerModuleBinding(name, module, member)
		return
	}
	if name.Kind() != "identifier" {
		return
	}
	f.registerAlias(nodeText(f.source, name), value)
}

// requireReference 识别 require('mod') 或 require('mod').member 形式。
func (f *fileAnalysis) requireReference(value *ts.Node) (module, member string, ok bool) {
	if value == nil {
		return "", "", false
	}
	if value.Kind() == "member_expression" {
		prop := nodeText(f.source, value.ChildByFieldName("property"))
		module, _, ok = f.requireReference(value.ChildByFieldName("object"))
		if !ok {
			return "", "", false
		}
		return module, prop, true
	}
	if value.Kind() != "call_expression" {
		return "", "", false
	}
	if nodeText(f.source, value.ChildByFieldName("function")) != "require" {
		return "", "", false
	}
	args := value.ChildByFieldName("arguments")
	if args == nil || args.NamedChildCount() == 0 {
		return "", "", false
	}
	module = strings.Trim(nodeText(f.source, args.NamedChild(0)), `"'`)
	if module == "" {
		return "", "", false
	}
	return module, "", true
}

// registerModuleBinding 把 require/import 结果登记为模块别名、函数别名或跨文件绑定。
func (f *fileAnalysis) registerModuleBinding(name *ts.Node, module, member string) {
	isChildProcess := module == "child_process" || module == "node:child_process"
	if member != "" {
		if name.Kind() != "identifier" {
			return
		}
		local := nodeText(f.source, name)
		if isChildProcess && isChildProcessFunc(member) {
			f.funcAliases[local] = "child_process." + member
			return
		}
		f.addBinding(importBinding{local: local, module: module, member: member, line: f.lineOf(name)})
		return
	}
	switch name.Kind() {
	case "identifier":
		local := nodeText(f.source, name)
		if isChildProcess {
			f.moduleAliases[local] = "child_process"
			return
		}
		f.addBinding(importBinding{local: local, module: module, namespace: true, line: f.lineOf(name)})
	case "object_pattern":
		for i := uint(0); i < name.NamedChildCount(); i++ {
			child := name.NamedChild(i)
			switch child.Kind() {
			case "shorthand_property_identifier_pattern", "shorthand_property_identifier":
				local := nodeText(f.source, child)
				if isChildProcess && isChildProcessFunc(local) {
					f.funcAliases[local] = "child_process." + local
					continue
				}
				f.addBinding(importBinding{local: local, module: module, member: local, line: f.lineOf(child)})
			case "pair_pattern":
				key := nodeText(f.source, child.ChildByFieldName("key"))
				value := child.ChildByFieldName("value")
				if value == nil || value.Kind() != "identifier" {
					continue
				}
				local := nodeText(f.source, value)
				if isChildProcess && isChildProcessFunc(key) {
					f.funcAliases[local] = "child_process." + key
					continue
				}
				f.addBinding(importBinding{local: local, module: module, member: key, line: f.lineOf(child)})
			}
		}
	}
}

// registerAlias 传播模块别名与函数别名；Python 还解析模块函数别名（system = os.system）。
func (f *fileAnalysis) registerAlias(target string, value *ts.Node) {
	if target == "" || value == nil {
		return
	}
	switch value.Kind() {
	case "identifier":
		rhs := nodeText(f.source, value)
		if m, ok := f.moduleAliases[rhs]; ok {
			f.moduleAliases[target] = m
		}
		if fn, ok := f.funcAliases[rhs]; ok {
			f.funcAliases[target] = fn
		}
	case "attribute", "member_expression":
		base := objectBaseText(f.source, value)
		prop := nodeText(f.source, value.ChildByFieldName("attribute"))
		if prop == "" {
			prop = nodeText(f.source, value.ChildByFieldName("property"))
		}
		if prop == "" {
			return
		}
		if m, ok := f.moduleAliases[base]; ok {
			f.funcAliases[target] = m + "." + prop
		}
		if f.spec.language == Python {
			// `environ = os.environ`、`system = os.system` 等别名统一记录规范名。
			f.funcAliases[target] = f.resolvePythonCallee(nodeText(f.source, value))
			return
		}
		if b, ok := f.namespaceByLocal[base]; ok {
			f.addBinding(importBinding{local: target, module: b.module, member: prop, line: f.lineOf(value)})
		}
	}
}

// recordImportCall 在发射轮记录可解析到导入模块的调用及其实参来源。
func (f *fileAnalysis) recordImportCall(call *ts.Node, fi *funcInfo) {
	binding, ok := f.resolveImportCall(f.calleeText(call))
	if !ok {
		return
	}
	args := positionalArgs(call.ChildByFieldName("arguments"))
	ic := importCall{
		binding:  binding,
		line:     f.lineOf(call),
		argFlows: make([]flow, len(args)),
	}
	for i, arg := range args {
		ic.argFlows[i] = f.evalFlow(arg, fi)
	}
	f.importCalls = append(f.importCalls, ic)
}

// resolveImportCall 把调用解析为跨文件导入绑定。
func (f *fileAnalysis) resolveImportCall(callee string) (importBinding, bool) {
	if callee == "" {
		return importBinding{}, false
	}
	if strings.Contains(callee, ".") {
		first, rest := splitFirst(callee)
		if b, ok := f.namespaceByLocal[first]; ok {
			b.local = callee
			b.member = rest
			b.namespace = true
			return b, true
		}
		return importBinding{}, false
	}
	if bs := f.bindingsByLocal[callee]; len(bs) > 0 {
		return bs[0], true
	}
	return importBinding{}, false
}
