package astscan

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path"
	"strings"
	"unicode/utf8"

	ts "github.com/tree-sitter/go-tree-sitter"
)

// 按需 AST 子图的上限。节点、深度与标签都保持有界，接口只返回结构信息，
// 不返回完整源码。
const (
	// MaxViewNodes 是单个 AST 子图的节点上限。
	MaxViewNodes = 300
	// MaxViewDepth 是 focus 节点向外扩展的最大深度。
	MaxViewDepth = 8
	// MaxViewLabelRunes 是节点标签的最大字符数（rune）。
	MaxViewLabelRunes = 200

	defaultViewDepth = 3
	// maxViewTraversal 限制 BFS 遍历的节点数量，防止超大文件占用过多 CPU。
	maxViewTraversal = 20000
	// maxViewSnippetBytes 限制标签取样字节数，避免 minified 文件上的大段扫描。
	maxViewSnippetBytes = 4096
	// maxViewColumnBytes 超过该行内偏移时不再计算精确 rune 列，返回 0 表示未知。
	maxViewColumnBytes = 64 << 10
	// maxViewFocusSearch 限制默认 focus 的深度优先搜索节点数。
	maxViewFocusSearch = 4096
	// MaxViewEdges 是单个 AST 子图的边上限。
	MaxViewEdges = 900
)

var (
	// ErrViewUnsupported 表示文件扩展名不在 Python/JavaScript/TypeScript/TSX 范围内。
	ErrViewUnsupported = errors.New("astscan: unsupported language for AST view")
	// ErrViewParse 表示文件无法完成语法解析，不能展示可靠的结构图。
	ErrViewParse = errors.New("astscan: AST view parse failed")
)

// ViewOptions 配置 AST 子图裁剪。
type ViewOptions struct {
	// FocusLine 是优先展示的源码行（1 起始）；<=0 时从文件首个结构节点开始。
	FocusLine int
	// Depth 是 focus 节点向外扩展的最大深度；<=0 使用默认值，超过上限时收敛到 MaxViewDepth。
	Depth int
}

// ViewNode 是 AST 子图节点，只含类型、位置与脱敏后的标签。
type ViewNode struct {
	ID     string `json:"id"`
	Kind   string `json:"kind"` // function/call/assignment/import/argument/expression
	Label  string `json:"label"`
	Line   int    `json:"line"`
	Column int    `json:"column"`
}

// ViewEdge 表示 AST 子图中的结构或语义边。
type ViewEdge struct {
	Source string `json:"source"`
	Target string `json:"target"`
	Kind   string `json:"kind"` // child/call/import
}

// Subgraph 是绑定单个文件的有界 AST 子图。
type Subgraph struct {
	Language    string     `json:"language"`
	Truncated   bool       `json:"truncated"`
	FocusNodeID string     `json:"focus_node_id"`
	Nodes       []ViewNode `json:"nodes"`
	Edges       []ViewEdge `json:"edges"`
}

// ExportView 解析归档内单个文件并返回围绕 focus_line 的有界 AST 子图。
// 只解析文本，不执行 Skill 内容；解析失败、不支持语言与超时分别返回明确错误。
func (a *Analyzer) ExportView(ctx context.Context, file string, content []byte, opts ViewOptions) (Subgraph, error) {
	lang, ok := viewLanguage(file)
	if !ok {
		return Subgraph{}, ErrViewUnsupported
	}
	view := Subgraph{Language: string(lang), Nodes: []ViewNode{}, Edges: []ViewEdge{}}
	if len(bytes.TrimSpace(content)) == 0 {
		return view, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	depth := opts.Depth
	if depth <= 0 {
		depth = defaultViewDepth
	}
	if depth > MaxViewDepth {
		depth = MaxViewDepth
	}

	parser, err := a.pool.acquire(ctx)
	if err != nil {
		return Subgraph{}, err
	}
	defer a.pool.release(parser)

	spec := a.specs[lang]
	if spec == nil {
		return Subgraph{}, ErrViewUnsupported
	}
	if err := parser.SetLanguage(spec.tsLanguage); err != nil {
		return Subgraph{}, ErrViewParse
	}
	tree := parser.ParseWithOptions(func(offset int, _ ts.Point) []byte {
		if offset < len(content) {
			return content[offset:]
		}
		return nil
	}, nil, &ts.ParseOptions{
		ProgressCallback: func(ts.ParseState) bool { return ctx.Err() != nil },
	})
	if tree == nil {
		if err := ctx.Err(); err != nil {
			return Subgraph{}, err
		}
		return Subgraph{}, ErrViewParse
	}
	defer tree.Close()
	if err := ctx.Err(); err != nil {
		return Subgraph{}, err
	}
	root := tree.RootNode()
	if root == nil || firstErrorNode(root) != nil {
		return Subgraph{}, ErrViewParse
	}

	builder := &viewBuilder{source: content, rootID: root.Id(), depth: depth}
	anchor := viewFocus(root, content, opts.FocusLine)
	if anchor != nil {
		if id, ok := builder.emit(anchor, ""); ok {
			builder.focusID = id
		}
	}
	if err := builder.walk(ctx, anchor); err != nil {
		return Subgraph{}, err
	}
	view.Truncated = builder.truncated
	view.FocusNodeID = builder.focusID
	view.Nodes = builder.nodes
	view.Edges = builder.edges
	return view, nil
}

// viewLanguage 只按扩展名决定是否支持；其他语言由调用方返回 422。
func viewLanguage(file string) (Language, bool) {
	ext := strings.ToLower(strings.TrimPrefix(path.Ext(file), "."))
	lang, ok := supportedExtensions[ext]
	return lang, ok
}

type viewEntry struct {
	node *ts.Node
	id   string
}

// viewBuilder 收集并裁剪子图节点与边。
type viewBuilder struct {
	source    []byte
	rootID    uintptr
	depth     int
	focusID   string
	nodes     []ViewNode
	edges     []ViewEdge
	order     []viewEntry
	ids       map[uintptr]string
	edgeSeen  map[string]bool
	nextID    int
	truncated bool
}

// emit 添加节点；同一 AST 节点只输出一次。节点上限用尽时标记 truncated。
func (b *viewBuilder) emit(n *ts.Node, kind string) (string, bool) {
	if n == nil {
		return "", false
	}
	if id, ok := b.ids[n.Id()]; ok {
		return id, true
	}
	if len(b.nodes) >= MaxViewNodes {
		b.truncated = true
		return "", false
	}
	if kind == "" {
		kind = viewKind(n)
	}
	if kind == "" {
		kind = "expression"
	}
	line, column := viewLocation(b.source, n)
	b.nextID++
	id := fmt.Sprintf("n%d", b.nextID)
	if b.ids == nil {
		b.ids = map[uintptr]string{}
	}
	b.ids[n.Id()] = id
	b.nodes = append(b.nodes, ViewNode{
		ID: id, Kind: kind, Label: viewLabel(b.source, n, kind), Line: line, Column: column,
	})
	b.order = append(b.order, viewEntry{node: n, id: id})
	return id, true
}

// addEdge 按 source→target 去重，避免同一对节点出现多条重叠边。
func (b *viewBuilder) addEdge(source, target, kind string) bool {
	if source == "" || target == "" || source == target {
		return false
	}
	key := source + "|" + target
	if b.edgeSeen[key] {
		return false
	}
	if len(b.edges) >= MaxViewEdges {
		b.truncated = true
		return false
	}
	if b.edgeSeen == nil {
		b.edgeSeen = map[string]bool{}
	}
	b.edgeSeen[key] = true
	b.edges = append(b.edges, ViewEdge{Source: source, Target: target, Kind: kind})
	return true
}

// walk 从 focus 节点做 BFS，父节点与子节点都计入深度，保证围绕 focus 展开。
func (b *viewBuilder) walk(ctx context.Context, anchor *ts.Node) error {
	if anchor == nil {
		return nil
	}
	type item struct {
		node *ts.Node
		dist int
	}
	queue := []item{{node: anchor}}
	seen := map[uintptr]bool{anchor.Id(): true}
	visited := 0
	for head := 0; head < len(queue); head++ {
		if len(b.nodes) >= MaxViewNodes {
			b.truncated = true
			break
		}
		cur := queue[head]
		visited++
		if visited > maxViewTraversal {
			b.truncated = true
			break
		}
		if visited&255 == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		if kind := viewKind(cur.node); kind != "" {
			if _, ok := b.emit(cur.node, kind); !ok {
				break
			}
			switch kind {
			case "call":
				b.addCallEdge(cur.node)
			case "import":
				b.addImportEdge(cur.node)
			}
		}
		if cur.dist >= b.depth {
			continue
		}
		// 根节点只作为展开容器，不输出；重命名变量等兄弟节点按 BFS 顺序补入。
		if parent := cur.node.Parent(); parent != nil && !seen[parent.Id()] {
			seen[parent.Id()] = true
			queue = append(queue, item{node: parent, dist: cur.dist + 1})
		}
		for i := uint(0); i < cur.node.NamedChildCount(); i++ {
			child := cur.node.NamedChild(i)
			if child == nil || seen[child.Id()] {
				continue
			}
			seen[child.Id()] = true
			queue = append(queue, item{node: child, dist: cur.dist + 1})
		}
	}
	b.addChildEdges()
	return ctx.Err()
}

// addCallEdge 把调用节点连到其被调表达式；被调表达式作为 expression 节点补入。
func (b *viewBuilder) addCallEdge(n *ts.Node) {
	callee := n.ChildByFieldName("function")
	if callee == nil {
		callee = n.ChildByFieldName("constructor")
	}
	source, ok := b.ids[n.Id()]
	if !ok || callee == nil {
		return
	}
	if target, ok := b.emit(callee, ""); ok {
		b.addEdge(source, target, "call")
	}
}

// addImportEdge 把 import 节点连到其模块来源表达式。
func (b *viewBuilder) addImportEdge(n *ts.Node) {
	source, ok := b.ids[n.Id()]
	if !ok {
		return
	}
	module := importSourceNode(n)
	if module == nil {
		return
	}
	if target, ok := b.emit(module, ""); ok {
		b.addEdge(source, target, "import")
	}
}

// addChildEdges 为每个已输出节点连接最近的已输出祖先。
func (b *viewBuilder) addChildEdges() {
	for _, entry := range b.order {
		parent := entry.node.Parent()
		for parent != nil && parent.Id() != b.rootID {
			if parentID, ok := b.ids[parent.Id()]; ok {
				b.addEdge(parentID, entry.id, "child")
				break
			}
			parent = parent.Parent()
		}
	}
}

// importSourceNode 返回 import 语句中可展示的模块节点。
func importSourceNode(n *ts.Node) *ts.Node {
	if source := n.ChildByFieldName("source"); source != nil {
		return source
	}
	if module := n.ChildByFieldName("module_name"); module != nil {
		return module
	}
	if n.NamedChildCount() == 0 {
		return nil
	}
	first := n.NamedChild(0)
	if first.Kind() == "aliased_import" {
		if name := first.ChildByFieldName("name"); name != nil {
			return name
		}
	}
	return first
}

// viewKind 把 tree-sitter 节点映射为契约允许的六种节点类型。
func viewKind(n *ts.Node) string {
	if n == nil {
		return ""
	}
	switch n.Kind() {
	case "function_definition", "function_declaration", "function_expression",
		"arrow_function", "method_definition", "generator_function", "generator_function_declaration":
		return "function"
	case "call", "call_expression", "new_expression":
		return "call"
	case "assignment", "augmented_assignment", "assignment_expression",
		"augmented_assignment_expression", "variable_declarator":
		return "assignment"
	case "import_statement", "import_from_statement", "future_import_statement", "import_declaration":
		return "import"
	case "expression_statement", "return_statement", "if_statement", "for_statement",
		"while_statement", "with_statement", "try_statement", "switch_statement",
		"for_in_statement", "for_of_statement", "do_statement", "elif_clause",
		"else_clause", "except_clause", "finally_clause":
		return "expression"
	}
	if parent := n.Parent(); parent != nil && (parent.Kind() == "argument_list" || parent.Kind() == "arguments") {
		return "argument"
	}
	return ""
}

// viewFocus 找到 focus_line 所在的最近结构节点；行号无效时回退到首个结构节点。
func viewFocus(root *ts.Node, content []byte, focusLine int) *ts.Node {
	if focusLine > 0 {
		if start, ok := viewLineStart(content, focusLine); ok {
			start = viewFirstContentByte(content, start)
			if deepest := root.NamedDescendantForByteRange(start, start+1); deepest != nil && deepest.Id() != root.Id() {
				for cur := deepest; cur != nil && cur.Id() != root.Id(); cur = cur.Parent() {
					if viewKind(cur) != "" {
						return cur
					}
				}
				return deepest
			}
		}
	}
	if found := firstViewNode(root); found != nil {
		return found
	}
	if root.NamedChildCount() > 0 {
		return root.NamedChild(0)
	}
	return nil
}

// firstViewNode 深度优先寻找首个结构节点，限制搜索规模。
func firstViewNode(root *ts.Node) *ts.Node {
	stack := make([]*ts.Node, 0, 8)
	for i := int(root.NamedChildCount()) - 1; i >= 0; i-- {
		stack = append(stack, root.NamedChild(uint(i)))
	}
	visited := 0
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if n == nil {
			continue
		}
		visited++
		if visited > maxViewFocusSearch {
			return nil
		}
		if viewKind(n) != "" {
			return n
		}
		for i := int(n.NamedChildCount()) - 1; i >= 0; i-- {
			stack = append(stack, n.NamedChild(uint(i)))
		}
	}
	return nil
}

// viewLineStart 返回指定 1 起始行在 content 中的字节起点。
func viewLineStart(content []byte, line int) (uint, bool) {
	if line < 1 {
		return 0, false
	}
	if line == 1 {
		return 0, len(content) > 0
	}
	current := 1
	for i, b := range content {
		if b != '\n' {
			continue
		}
		current++
		if current == line {
			start := i + 1
			return uint(start), start < len(content)
		}
	}
	return 0, false
}

// viewFirstContentByte 跳过硬编码缩进，返回行内首个非空白字节位置。
func viewFirstContentByte(content []byte, start uint) uint {
	end := int(start) + maxViewColumnBytes
	if end > len(content) {
		end = len(content)
	}
	for i := int(start); i < end; i++ {
		switch content[i] {
		case ' ', '\t', '\r':
			continue
		}
		return uint(i)
	}
	return start
}

// viewLocation 返回 1 起始行与 rune 列；超长行返回列 0 表示未知。
func viewLocation(source []byte, n *ts.Node) (line, column int) {
	sp := n.StartPosition()
	line = int(sp.Row) + 1
	if int(sp.Column) > maxViewColumnBytes {
		return line, 0
	}
	start := int(n.StartByte()) - int(sp.Column)
	if start < 0 || start+int(sp.Column) > len(source) {
		return line, 0
	}
	return line, utf8.RuneCount(source[start:start+int(sp.Column)]) + 1
}

// viewLabel 按节点类型取可读标签，并复用 trace 的脱敏与截断规则。
func viewLabel(source []byte, n *ts.Node, kind string) string {
	var text string
	switch kind {
	case "function":
		name := n.ChildByFieldName("name")
		if name == nil && n.Parent() != nil && n.Parent().Kind() == "variable_declarator" {
			name = n.Parent().ChildByFieldName("name")
		}
		text = viewNodeText(source, name)
		if text == "" {
			text = "anonymous"
		}
	case "call":
		callee := n.ChildByFieldName("function")
		if callee == nil {
			callee = n.ChildByFieldName("constructor")
		}
		text = viewNodeText(source, callee)
		if text == "" {
			text = viewSnippet(source, n)
		}
	case "assignment":
		left := n.ChildByFieldName("left")
		if left == nil {
			left = n.ChildByFieldName("name")
		}
		text = viewNodeText(source, left)
		if text == "" {
			text = viewSnippet(source, n)
		}
	default:
		text = viewSnippet(source, n)
	}
	return traceLabel(text)
}

// viewNodeText 返回节点起始片段（有界），不做换行裁剪。
func viewNodeText(source []byte, n *ts.Node) string {
	if n == nil {
		return ""
	}
	start, end := int(n.StartByte()), int(n.EndByte())
	if start < 0 || start >= len(source) || end <= start {
		return ""
	}
	if end > len(source) {
		end = len(source)
	}
	if end-start > maxViewSnippetBytes {
		end = start + maxViewSnippetBytes
	}
	return strings.TrimSpace(string(source[start:end]))
}

// viewSnippet 返回节点首行片段（有界）。
func viewSnippet(source []byte, n *ts.Node) string {
	text := viewNodeText(source, n)
	if idx := strings.IndexByte(text, '\n'); idx >= 0 {
		text = text[:idx]
	}
	return strings.TrimSpace(text)
}
