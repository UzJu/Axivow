package reference

import (
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// ReferenceKind 标识引用的发现方式。
type ReferenceKind string

const (
	KindMarkdownLink   ReferenceKind = "markdown-link"
	KindLinkDefinition ReferenceKind = "link-definition"
	KindLinkReference  ReferenceKind = "link-reference" // [text][id]、[id][]、[id] 的使用处
	KindInlineCode     ReferenceKind = "inline-code"
	KindCodeBlock      ReferenceKind = "code-block"
)

// ReferenceStatus 是引用路径的解析状态。未解析的引用只作为覆盖缺口上报，
// 不做目标猜测。
type ReferenceStatus string

const (
	StatusResolved   ReferenceStatus = "resolved"
	StatusUnresolved ReferenceStatus = "unresolved"
	StatusUnsafe     ReferenceStatus = "unsafe"
)

// Reference 是文档中对归档内文件的一次引用。
type Reference struct {
	Source      string
	Line        int // 1 起始
	Column      int // 1 起始的 rune 列
	Raw         string
	Target      string // 规范化后的归档路径；未解析/被拒绝时为空
	Status      ReferenceStatus
	Kind        ReferenceKind
	Instruction bool   // 所在行要求运行/安装/执行/部署，或处于命令位置
	Verb        string // 触发指令判定的动词；命令位置时为空
	Reason      string // 未解析或被拒绝的原因
}

// Document 是一个已解析的 Markdown 文档。
type Document struct {
	Path        string
	Frontmatter Frontmatter
	References  []Reference
}

// Graph 是归档内的引用图。Edges 只包含成功解析的 source→target 边。
type Graph struct {
	Documents  []Document
	References []Reference
	Edges      map[string][]string
}

// Build 解析 paths 中所有 Markdown 文档并解析引用。files 是归档内全部文件，
// 引用只在其中解析；不存在或不合法的目标不会按相似路径猜测。
func Build(paths []string, files map[string][]byte) Graph {
	sorted := append([]string(nil), paths...)
	sort.Strings(sorted)
	graph := Graph{Edges: map[string][]string{}}
	for _, name := range sorted {
		if !isMarkdown(name) {
			continue
		}
		doc := parseDocument(name, string(files[name]))
		resolved := doc.References[:0]
		for i := range doc.References {
			resolveReference(&doc.References[i], files)
			if doc.References[i].Status == "" {
				continue // 外部 URL、锚点等不是归档引用
			}
			resolved = append(resolved, doc.References[i])
		}
		doc.References = resolved
		graph.References = append(graph.References, doc.References...)
		graph.Documents = append(graph.Documents, doc)
	}
	for _, ref := range graph.References {
		if ref.Status != StatusResolved {
			continue
		}
		edges := graph.Edges[ref.Source]
		if !containsString(edges, ref.Target) {
			graph.Edges[ref.Source] = append(edges, ref.Target)
		}
	}
	for source := range graph.Edges {
		sort.Strings(graph.Edges[source])
	}
	return graph
}

// ParseDocument 解析单个 Markdown 文档的 frontmatter 与引用候选；引用目标
// 尚未解析，便于测试解析器本身。
func ParseDocument(name, content string) Document {
	return parseDocument(name, content)
}

func isMarkdown(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".md", ".markdown", ".mdx":
		return true
	}
	return false
}

func parseDocument(name, content string) Document {
	fm, bodyStart := parseFrontmatter(content)
	doc := Document{Path: name, Frontmatter: fm}
	lines := strings.Split(content, "\n")

	// 第一遍标记代码围栏行，链接定义只在非围栏行生效。
	fenced := make([]bool, len(lines))
	inFence := false
	var fenceChar byte
	fenceLen := 0
	for idx := bodyStart - 1; idx < len(lines); idx++ {
		line := strings.TrimSuffix(lines[idx], "\r")
		if char, length, ok := fenceMarker(line); ok {
			if !inFence {
				inFence, fenceChar, fenceLen = true, char, length
				fenced[idx] = true
				continue
			}
			if char == fenceChar && length >= fenceLen {
				inFence = false
				fenced[idx] = true
				continue
			}
		}
		fenced[idx] = inFence
	}

	// 第二遍先收集本文件的链接定义，使用处才能在下方解析到目标。
	defs := collectLinkDefinitions(lines, fenced, bodyStart)
	for idx := bodyStart - 1; idx < len(lines); idx++ {
		line := strings.TrimSuffix(lines[idx], "\r")
		lineNo := idx + 1
		if fenced[idx] {
			doc.References = append(doc.References, codeBlockReferences(name, lineNo, line)...)
			continue
		}
		doc.References = append(doc.References, markdownReferences(name, lineNo, line, defs)...)
	}
	return doc
}

type linkDefinition struct {
	path string
}

// collectLinkDefinitions 收集 `[id]: path` 形式的链接定义（首条优先，CommonMark
// 标签大小写与空白不敏感）。定义本身不执行任何解析。
func collectLinkDefinitions(lines []string, fenced []bool, bodyStart int) map[string]linkDefinition {
	defs := map[string]linkDefinition{}
	for idx := bodyStart - 1; idx < len(lines); idx++ {
		if fenced[idx] {
			continue
		}
		line := strings.TrimSuffix(lines[idx], "\r")
		match := linkDefinitionPattern.FindStringSubmatchIndex(line)
		if match == nil {
			continue
		}
		id := normalizeLinkLabel(line[match[2]:match[3]])
		if id == "" {
			continue
		}
		if _, exists := defs[id]; exists {
			continue
		}
		raw := strings.Trim(line[match[4]:match[5]], "<>")
		defs[id] = linkDefinition{path: raw}
	}
	return defs
}

func normalizeLinkLabel(label string) string {
	return strings.ToLower(strings.Join(strings.Fields(label), " "))
}

// fenceMarker 识别 Markdown 代码围栏（不超过 3 个前导空格）。
func fenceMarker(line string) (char byte, length int, ok bool) {
	trimmed := strings.TrimLeft(line, " ")
	if len(line)-len(trimmed) > 3 || len(trimmed) < 3 {
		return 0, 0, false
	}
	char = trimmed[0]
	if char != '`' && char != '~' {
		return 0, 0, false
	}
	count := 0
	for count < len(trimmed) && trimmed[count] == char {
		count++
	}
	if count < 3 {
		return 0, 0, false
	}
	return char, count, true
}

var (
	markdownLinkPattern      = regexp.MustCompile(`!?\[[^\]\n]*\]\(\s*([^)\s]+)(?:\s+["'][^"']*["'])?\s*\)`)
	markdownReferencePattern = regexp.MustCompile(`\[[^\]\n]*\](?:\[[^\]\n]*\])?`)
	linkDefinitionPattern    = regexp.MustCompile(`^\s{0,3}\[([^\]\n]+)\]:\s*(<[^>\n]*>|\S+)`)
	codeTokenPattern         = regexp.MustCompile(`[A-Za-z0-9_.@%+/~$-]+`)
	instructionVerbPattern   = regexp.MustCompile(`(?i)\b(run|execute|install|deploy|launch|start|invoke|source)\b|运行|执行|安装|部署|启动|调用`)
	interpreterPrefix        = regexp.MustCompile(`(?i)(^|[\s;&|(])(sudo\s+)?(bash|sh|zsh|source|python3?|node|deno|bun|npm|pnpm|yarn|pwsh|powershell|cmd)(\s+-{1,2}[A-Za-z0-9-]+\s*)*\s*$`)
	knownFileExtension       = map[string]bool{
		"md": true, "markdown": true, "mdx": true, "txt": true, "sh": true, "bash": true,
		"zsh": true, "py": true, "js": true, "mjs": true, "cjs": true, "ts": true,
		"tsx": true, "json": true, "yaml": true, "yml": true, "toml": true, "rb": true,
		"pl": true, "ps1": true, "bat": true, "cmd": true, "go": true, "rs": true,
		"java": true, "kt": true, "php": true, "html": true, "css": true, "scss": true,
		"sql": true, "csv": true, "lock": true, "mod": true, "sum": true, "ini": true,
		"cfg": true, "conf": true, "env": true, "xml": true,
	}
	commonScriptDirs = map[string]bool{
		"scripts": true, "script": true, "bin": true, "tools": true, "hooks": true,
		"lib": true, "src": true, "cmd": true, "internal": true, "dist": true,
	}
)

// markdownReferences 解析普通 Markdown 行：行内代码、行内链接、链接定义及其
// 引用式使用处（[text][id]、[id][]、[id]）。使用处按本文档的链接定义解析目标，
// 定义缺失时不猜测。
func markdownReferences(name string, lineNo int, line string, defs map[string]linkDefinition) []Reference {
	var refs []Reference
	spans := inlineCodeSpans(line)
	// 指令动词只在排除链接标签/路径/行内代码后的上下文里判断，避免把标签或
	// 路径中的单词（如 [run.sh]）误判为“运行”指令。
	verbContext := maskMarkdownSyntax(line, spans)
	for _, span := range spans {
		token := strings.TrimSpace(span.text)
		if !looksLikePathToken(token) {
			continue
		}
		refs = append(refs, makeReference(name, lineNo, line, verbContext, span.start, token, KindInlineCode))
	}
	for _, match := range markdownLinkPattern.FindAllStringSubmatchIndex(line, -1) {
		if inCodeSpan(spans, match[0]) {
			continue
		}
		start, end := match[2], match[3]
		refs = append(refs, makeReference(name, lineNo, line, verbContext, start, line[start:end], KindMarkdownLink))
	}
	definitionEnd := -1
	if match := linkDefinitionPattern.FindStringSubmatchIndex(line); match != nil {
		start, end := match[4], match[5]
		token := strings.Trim(line[start:end], "<>")
		refs = append(refs, makeReference(name, lineNo, line, verbContext, start, token, KindLinkDefinition))
		definitionEnd = match[3]
	}
	for _, usage := range referenceLinkUsages(line) {
		// 定义行自身的 [id] 由上面的定义引用表示，不重复计入使用处。
		if definitionEnd >= 0 && usage.start < definitionEnd {
			continue
		}
		if inCodeSpan(spans, usage.start) {
			continue
		}
		def, ok := defs[normalizeLinkLabel(usage.id)]
		if !ok || def.path == "" {
			continue
		}
		refs = append(refs, makeReference(name, lineNo, line, verbContext, usage.start, def.path, KindLinkReference))
	}
	return dedupeReferences(refs)
}

// maskMarkdownSyntax 用空格替换 URL、行内代码内容与方括号链接标签，保留原文
// 字节偏移；仅用于指令动词判定，位置仍取自原文。
func maskMarkdownSyntax(line string, spans []codeSpan) string {
	var ranges [][2]int
	for _, span := range spans {
		ranges = append(ranges, [2]int{span.start, span.start + len(span.text)})
	}
	for _, match := range markdownLinkPattern.FindAllStringIndex(line, -1) {
		ranges = append(ranges, [2]int{match[0], match[1]})
	}
	for _, match := range markdownReferencePattern.FindAllStringIndex(line, -1) {
		ranges = append(ranges, [2]int{match[0], match[1]})
	}
	buf := []byte(line)
	for _, r := range ranges {
		for i := r[0]; i < r[1] && i < len(buf); i++ {
			buf[i] = ' '
		}
	}
	return string(buf)
}

type linkUsage struct {
	start int // '[' 的字节偏移
	id    string
}

// referenceLinkUsages 提取引用式链接的使用处。行内链接 [text](path) 交给
// markdownLinkPattern；未定义的标签不产生引用候选，避免把普通方括号文本当作路径。
func referenceLinkUsages(line string) []linkUsage {
	var usages []linkUsage
	for i := 0; i < len(line); {
		if line[i] != '[' {
			i++
			continue
		}
		if i > 0 && line[i-1] == '\\' {
			i++
			continue
		}
		closeIdx := strings.IndexByte(line[i+1:], ']')
		if closeIdx < 0 {
			break
		}
		closeIdx += i + 1
		text := line[i+1 : closeIdx]
		after := closeIdx + 1
		switch {
		case after < len(line) && line[after] == '(':
			// 行内链接，跳过其方括号部分。
			i = after
		case after < len(line) && line[after] == '[':
			close2 := strings.IndexByte(line[after+1:], ']')
			if close2 < 0 {
				i = after
				continue
			}
			close2 += after + 1
			id := line[after+1 : close2]
			if strings.TrimSpace(id) == "" {
				id = text
			}
			usages = append(usages, linkUsage{start: i, id: id})
			i = close2 + 1
		default:
			if strings.TrimSpace(text) != "" && !strings.HasPrefix(text, "^") {
				usages = append(usages, linkUsage{start: i, id: text})
			}
			i = closeIdx + 1
		}
	}
	return usages
}

func inCodeSpan(spans []codeSpan, offset int) bool {
	for _, span := range spans {
		if offset >= span.start && offset < span.start+len(span.text) {
			return true
		}
	}
	return false
}

// codeBlockReferences 在代码块中查找明确写出的相对路径（命令位置或带目录/扩展名）。
func codeBlockReferences(name string, lineNo int, line string) []Reference {
	var refs []Reference
	for _, loc := range codeTokenPattern.FindAllStringIndex(line, -1) {
		start, end := loc[0], loc[1]
		// URL 内的路径片段（如 https://example.com/install.sh 被按 : 切分后的
		// //example.com/install.sh）不是归档引用。
		if urlFragmentAt(line, start) {
			continue
		}
		token := strings.TrimRight(line[start:end], ".,;:!?)]}")
		if !looksLikePathToken(token) {
			continue
		}
		refs = append(refs, makeReference(name, lineNo, line, line, start, token, KindCodeBlock))
	}
	return dedupeReferences(refs)
}

// urlFragmentAt 判断 token 是否处于 URL 内部：以 // 开头（协议相对或 URL 被
// scheme 冒号切分后的剩余部分），或紧跟在 scheme 冒号之后。
func urlFragmentAt(line string, start int) bool {
	if strings.HasPrefix(line[start:], "//") {
		return true
	}
	return start > 0 && line[start-1] == ':'
}

type codeSpan struct {
	start int // 字节偏移
	text  string
}

// inlineCodeSpans 提取反引号行内代码，支持连续多个反引号作为定界符。
func inlineCodeSpans(line string) []codeSpan {
	var spans []codeSpan
	for i := 0; i < len(line); {
		if line[i] != '`' {
			i++
			continue
		}
		n := 0
		for i+n < len(line) && line[i+n] == '`' {
			n++
		}
		contentStart := i + n
		found := false
		for j := contentStart; j < len(line); {
			if line[j] != '`' {
				j++
				continue
			}
			m := 0
			for j+m < len(line) && line[j+m] == '`' {
				m++
			}
			if m == n {
				spans = append(spans, codeSpan{start: contentStart, text: line[contentStart:j]})
				i = j + m
				found = true
				break
			}
			j += m
		}
		if !found {
			break
		}
	}
	return spans
}

// looksLikePathToken 判断 token 是否值得作为归档路径候选，过滤 URL、锚点、
// 命令参数与普通散文片段。
func looksLikePathToken(token string) bool {
	if token == "" || len(token) > 200 {
		return false
	}
	if strings.ContainsAny(token, " \t\"'`<>|;&=,()[]{}*?") {
		return false
	}
	if strings.HasPrefix(token, "-") || strings.HasPrefix(token, "~") || strings.HasPrefix(token, "$") {
		return false
	}
	if strings.Contains(token, "://") {
		return false
	}
	if strings.Contains(token, "/") {
		segments := strings.Split(strings.TrimPrefix(token, "./"), "/")
		if len(segments) < 2 {
			return strings.HasPrefix(token, "./") && hasKnownExtension(token)
		}
		last := segments[len(segments)-1]
		return hasKnownExtension(last) || commonScriptDirs[segments[0]] || strings.HasPrefix(token, "./")
	}
	return hasKnownExtension(token)
}

func hasKnownExtension(token string) bool {
	ext := strings.ToLower(strings.TrimPrefix(path.Ext(token), "."))
	return ext != "" && knownFileExtension[ext]
}

// makeReference 构造带行列与指令判定的引用候选。start 为行内字节偏移；
// verbContext 是已屏蔽链接标签/行内代码的同一行，用于判断指令动词。
func makeReference(name string, lineNo int, line, verbContext string, start int, raw string, kind ReferenceKind) Reference {
	raw = strings.TrimSpace(raw)
	if start < 0 || start > len(line) {
		start = strings.Index(line, raw)
	}
	if start < 0 {
		start = 0
	}
	column := utf8.RuneCountInString(line[:start]) + 1
	ref := Reference{Source: name, Line: lineNo, Column: column, Raw: raw, Kind: kind}
	// 链接定义只是路径声明，不是执行指令；指令语境由使用处所在行判断。
	if kind != KindLinkDefinition {
		if verb := instructionVerb(line, verbContext, start, raw); verb != "" {
			ref.Instruction = true
			ref.Verb = verb
		}
	}
	return ref
}

// instructionVerb 判断该引用是否处于“运行/安装/执行/部署”等指令语境：
// 屏蔽链接语法后的行内出现指令动词，或 token 位于解释器/命令位置（如
// bash script.sh、./run）。
func instructionVerb(line, verbContext string, start int, token string) string {
	// URL 中的路径片段（如 /install.sh）不代表指令动词。
	if match := instructionVerbPattern.FindString(urlPattern.ReplaceAllString(verbContext, " ")); match != "" {
		return match
	}
	if strings.HasPrefix(token, "./") {
		return "./"
	}
	prefix := line
	if start > 0 && start <= len(line) {
		prefix = line[:start]
	}
	if interpreterPrefix.MatchString(strings.TrimRight(prefix, " \t")) {
		return "command"
	}
	return ""
}

func dedupeReferences(refs []Reference) []Reference {
	seen := map[string]bool{}
	out := refs[:0]
	for _, ref := range refs {
		key := string(ref.Kind) + "|" + ref.Raw + "|" + strconv.Itoa(ref.Column)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, ref)
	}
	return out
}

// resolveReference 在归档 files 内解析引用，规范化相对路径并拒绝越界路径。
func resolveReference(ref *Reference, files map[string][]byte) {
	target, status, reason := NormalizePath(ref.Source, ref.Raw)
	if status == "" {
		// 外部 URL、锚点、环境变量路径等不是归档引用，直接忽略。
		ref.Status = ""
		return
	}
	ref.Target, ref.Status, ref.Reason = target, status, reason
	if status == StatusResolved {
		if _, ok := files[target]; !ok {
			ref.Target = ""
			ref.Status = StatusUnresolved
			ref.Reason = "归档内不存在该路径"
		}
	}
}

// NormalizePath 把 from 中的相对引用规范化为归档内路径。返回空 status 表示
// 该值不是归档内引用（URL、锚点、home 路径、通配符等），调用方应忽略；
// StatusUnsafe 表示越界或绝对路径，必须拒绝。
func NormalizePath(from, raw string) (target string, status ReferenceStatus, reason string) {
	value := strings.TrimSpace(raw)
	value = strings.Trim(value, "\"'`<>")
	if i := strings.IndexByte(value, '#'); i >= 0 {
		value = value[:i]
	}
	if i := strings.IndexByte(value, '?'); i >= 0 {
		value = value[:i]
	}
	if value == "" {
		return "", "", "仅锚点"
	}
	lowered := strings.ToLower(value)
	if strings.Contains(lowered, "://") || strings.HasPrefix(lowered, "mailto:") ||
		strings.HasPrefix(lowered, "data:") || strings.HasPrefix(lowered, "javascript:") ||
		strings.HasPrefix(value, "//") {
		return "", "", "外部 URL"
	}
	if strings.HasPrefix(value, "~") || strings.HasPrefix(value, "$") {
		return "", "", "归档外路径"
	}
	if strings.ContainsAny(value, "*?[]{}") {
		return "", "", "通配符"
	}
	if strings.Contains(value, "\\") || strings.Contains(value, ":") {
		return "", StatusUnsafe, "包含反斜杠或盘符前缀"
	}
	if strings.HasPrefix(value, "/") || path.IsAbs(value) {
		return "", StatusUnsafe, "拒绝绝对路径"
	}
	for _, segment := range strings.Split(value, "/") {
		if segment == ".." {
			return "", StatusUnsafe, "拒绝路径穿越"
		}
	}
	cleaned := path.Clean(path.Join(path.Dir(from), value))
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") || path.IsAbs(cleaned) {
		return "", StatusUnsafe, "路径超出归档范围"
	}
	return cleaned, StatusResolved, ""
}

func containsString(list []string, value string) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}
	return false
}
