package astscan

import (
	"strings"

	ts "github.com/tree-sitter/go-tree-sitter"
)

// funcInfo 记录一个函数的参数来源与返回值来源摘要，供同文件/跨文件传播使用。
type funcInfo struct {
	name       string
	node       ts.Node
	line       int
	params     []string
	resolvable bool
	paramSrc   []flow
	ret        flow
	env        map[string]flow
}

// isFunctionKind 判断节点是否是函数定义（用于作用域切换与跳过函数体）。
func isFunctionKind(kind string) bool {
	switch kind {
	case "function_definition", "function_declaration", "function_expression",
		"arrow_function", "generator_function_declaration", "method_definition":
		return true
	}
	return false
}

// isResolvableFuncKind 判断函数能否按名字解析为本地调用目标。
func isResolvableFuncKind(kind string) bool {
	return isFunctionKind(kind) && kind != "method_definition"
}

// prepare 构建函数表、绑定别名并应用跨文件种子。
func (f *fileAnalysis) prepare() {
	f.buildFunctions()
	f.bindFunctionNames()
	f.collectBindings()
	f.applySeeds()
}

func (f *fileAnalysis) buildFunctions() {
	for i := range f.funcNodes {
		node := &f.funcNodes[i]
		params := f.functionParams(node)
		info := &funcInfo{
			name:       f.functionName(node),
			node:       *node,
			line:       f.lineOf(node),
			params:     params,
			resolvable: isResolvableFuncKind(node.Kind()),
			paramSrc:   make([]flow, len(params)),
			env:        map[string]flow{},
		}
		f.funcOrder = append(f.funcOrder, info)
		f.funcsByID[node.Id()] = info
		if info.name != "" && info.resolvable {
			if _, exists := f.functions[info.name]; !exists {
				f.functions[info.name] = info
			}
		}
	}
}

// bindFunctionNames 把匿名函数（箭头函数、函数表达式）绑定到声明变量名，
// 使 `const run = (cmd) => exec(cmd)` 可以被 `run(...)` 调用解析。
func (f *fileAnalysis) bindFunctionNames() {
	for i := range f.decls {
		f.bindFunctionName(f.decls[i].ChildByFieldName("name"), f.decls[i].ChildByFieldName("value"))
	}
	for i := range f.assigns {
		f.bindFunctionName(f.assigns[i].ChildByFieldName("left"), f.assigns[i].ChildByFieldName("right"))
	}
}

func (f *fileAnalysis) bindFunctionName(name, value *ts.Node) {
	if name == nil || value == nil {
		return
	}
	info := f.funcsByID[value.Id()]
	if info == nil {
		return
	}
	local := ""
	switch name.Kind() {
	case "identifier":
		local = nodeText(f.source, name)
	case "member_expression":
		local = nodeText(f.source, name.ChildByFieldName("property"))
	case "attribute":
		local = nodeText(f.source, name.ChildByFieldName("attribute"))
	}
	if local == "" {
		return
	}
	if info.name == "" {
		info.name = local
	}
	info.resolvable = info.node.Kind() != "method_definition"
	if _, exists := f.functions[local]; !exists {
		f.functions[local] = info
	}
}

// applySeeds 把跨文件调用传入的参数来源写入函数摘要。
func (f *fileAnalysis) applySeeds() {
	if f.extras == nil || len(f.extras.seeds) == 0 {
		return
	}
	for name, seeds := range f.extras.seeds {
		info := f.functions[name]
		if info == nil {
			continue
		}
		for i := 0; i < len(seeds) && i < len(info.paramSrc); i++ {
			if seeds[i].empty() || !info.paramSrc[i].empty() {
				continue
			}
			info.paramSrc[i] = seeds[i]
		}
	}
}

func (f *fileAnalysis) functionName(n *ts.Node) string {
	name := n.ChildByFieldName("name")
	if name == nil {
		return ""
	}
	return nodeText(f.source, name)
}

// functionParams 提取形参名；解构形参保留位置但不参与按名传播。
func (f *fileAnalysis) functionParams(n *ts.Node) []string {
	params := n.ChildByFieldName("parameters")
	var out []string
	if params == nil {
		if single := n.ChildByFieldName("parameter"); single != nil {
			return []string{f.paramName(single)}
		}
		return nil
	}
	for i := uint(0); i < params.NamedChildCount(); i++ {
		out = append(out, f.paramName(params.NamedChild(i)))
	}
	return out
}

func (f *fileAnalysis) paramName(n *ts.Node) string {
	if n == nil {
		return ""
	}
	switch n.Kind() {
	case "identifier":
		return nodeText(f.source, n)
	case "default_parameter", "typed_default_parameter", "required_parameter", "optional_parameter":
		if name := n.ChildByFieldName("name"); name != nil {
			return f.paramName(name)
		}
		// TS 带类型标注的形参把标识符放在 pattern 字段。
		if pattern := n.ChildByFieldName("pattern"); pattern != nil {
			return f.paramName(pattern)
		}
	case "typed_parameter":
		for i := uint(0); i < n.NamedChildCount(); i++ {
			if child := n.NamedChild(i); child.Kind() == "identifier" {
				return nodeText(f.source, child)
			}
		}
	case "assignment_pattern":
		return f.paramName(n.ChildByFieldName("left"))
	case "rest_pattern", "splat_pattern", "list_splat_pattern", "dictionary_splat_pattern":
		if n.NamedChildCount() > 0 {
			return f.paramName(n.NamedChild(0))
		}
	}
	return ""
}

// positionalArgs 返回位置参数；遇到关键字参数/展开参数即停止，避免位置错配。
func positionalArgs(args *ts.Node) []*ts.Node {
	if args == nil {
		return nil
	}
	var out []*ts.Node
	for i := uint(0); i < args.NamedChildCount(); i++ {
		child := args.NamedChild(i)
		switch child.Kind() {
		case "keyword_argument", "spread_element", "list_splat", "dictionary_splat", "comment":
			return out
		}
		out = append(out, child)
	}
	return out
}

// firstPositional 返回参数列表中的第一个位置参数。
func firstPositional(args *ts.Node) *ts.Node {
	pos := positionalArgs(args)
	if len(pos) == 0 {
		return nil
	}
	return pos[0]
}

// splitFirst 按第一个点拆分标识符。
func splitFirst(text string) (string, string) {
	if idx := strings.IndexByte(text, '.'); idx >= 0 {
		return text[:idx], text[idx+1:]
	}
	return text, ""
}
