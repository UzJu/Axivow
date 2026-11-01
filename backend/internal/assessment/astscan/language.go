package astscan

import (
	"bytes"
	"path"
	"strings"
	"unicode/utf8"
	"unsafe"

	ts "github.com/tree-sitter/go-tree-sitter"
	tree_sitter_javascript "github.com/tree-sitter/tree-sitter-javascript/bindings/go"
	tree_sitter_python "github.com/tree-sitter/tree-sitter-python/bindings/go"
	tree_sitter_typescript "github.com/tree-sitter/tree-sitter-typescript/bindings/go"
)

// Language 是 AST 分析支持的语言标识。P1 只覆盖以下四种语法。
type Language string

const (
	Python     Language = "python"
	JavaScript Language = "javascript"
	TypeScript Language = "typescript"
	TSX        Language = "tsx"
)

// supportedExtensions 是 P1 支持的语言与扩展名映射。
var supportedExtensions = map[string]Language{
	"py":  Python,
	"js":  JavaScript,
	"mjs": JavaScript,
	"cjs": JavaScript,
	"ts":  TypeScript,
	"tsx": TSX,
}

// otherCodeExtensions 是识别为源码但 P1 不覆盖的语言。它们必须产生覆盖缺口，
// 不能被静默跳过。
var otherCodeExtensions = map[string]string{
	"go": "Go", "rs": "Rust", "rb": "Ruby", "php": "PHP", "java": "Java",
	"kt": "Kotlin", "kts": "Kotlin", "swift": "Swift", "c": "C", "h": "C",
	"cc": "C++", "cpp": "C++", "cxx": "C++", "hpp": "C++", "cs": "C#",
	"scala": "Scala", "lua": "Lua", "pl": "Perl", "pm": "Perl", "r": "R",
	"dart": "Dart", "vue": "Vue", "svelte": "Svelte", "html": "HTML", "htm": "HTML",
	"sql": "SQL", "sh": "Shell", "bash": "Shell", "zsh": "Shell", "fish": "Shell",
	"ps1": "PowerShell", "ex": "Elixir", "exs": "Elixir", "erl": "Erlang",
	"hs": "Haskell", "clj": "Clojure", "ipynb": "Jupyter Notebook",
}

// nonCodeExtensions 是文档、配置与数据文件；这些文件由规则引擎、secrets 等
// 检测器覆盖，不算 AST 覆盖缺口。
var nonCodeExtensions = map[string]bool{
	"md": true, "mdx": true, "markdown": true, "txt": true, "text": true,
	"json": true, "jsonc": true, "json5": true, "yaml": true, "yml": true,
	"toml": true, "xml": true, "csv": true, "tsv": true, "ini": true,
	"cfg": true, "conf": true, "config": true, "properties": true, "env": true,
	"lock": true, "sum": true, "log": true, "license": true, "notice": true,
	"gitignore": true, "dockerignore": true, "editorconfig": true, "svg": true,
}

// otherCodeBasenames 是无扩展名但明确属于其他语言的入口文件。
var otherCodeBasenames = map[string]string{
	"Makefile": "Make", "Dockerfile": "Dockerfile", "Jenkinsfile": "Groovy",
}

// detect 按扩展名和 shebang 识别语言。返回 StatusUnsupported 表示识别为源码
// 但 P1 不覆盖；StatusNotApplicable 表示不是源码文件。
func detect(file string, content []byte) (Language, Status, string) {
	if len(bytes.TrimSpace(content)) == 0 {
		return "", StatusNotApplicable, "文件为空"
	}
	ext := strings.ToLower(strings.TrimPrefix(path.Ext(file), "."))
	if lang, ok := supportedExtensions[ext]; ok {
		return lang, StatusAnalyzed, ""
	}
	if name, ok := otherCodeBasenames[path.Base(file)]; ok {
		return "", StatusUnsupported, "语法分析未覆盖 " + name
	}
	if name, ok := otherCodeExtensions[ext]; ok {
		return "", StatusUnsupported, "语法分析未覆盖 " + name
	}
	if !nonCodeExtensions[ext] {
		if lang, ok := shebangLanguage(content); ok {
			return lang, StatusAnalyzed, ""
		}
	}
	if ext == "" {
		// 无扩展名且无 shebang：无法判断是否为源码，不产生缺口避免误报。
		return "", StatusNotApplicable, "无扩展名且无 shebang，未识别为源码"
	}
	if nonCodeExtensions[ext] {
		return "", StatusNotApplicable, "非源码文件，由其他检测器覆盖"
	}
	return "", StatusUnsupported, "未知文件类型（." + ext + "），未做语法分析"
}

// shebangLanguage 根据首行 shebang 识别解释器。
func shebangLanguage(content []byte) (Language, bool) {
	line := string(content)
	if idx := strings.IndexByte(line, '\n'); idx >= 0 {
		line = line[:idx]
	}
	line = strings.ToLower(strings.TrimSpace(line))
	if !strings.HasPrefix(line, "#!") {
		return "", false
	}
	switch {
	case strings.Contains(line, "python"):
		return Python, true
	case strings.Contains(line, "ts-node"):
		return TypeScript, true
	case strings.Contains(line, "node"), strings.Contains(line, "deno"), strings.Contains(line, "bun"):
		return JavaScript, true
	}
	return "", false
}

// buildLanguageSpecs 编译各语言的 grammar 与查询。内嵌查询无效属于构建缺陷，
// 直接 panic（与 assessment/rules 的内嵌规则一致）。
func buildLanguageSpecs() map[Language]*languageSpec {
	return map[Language]*languageSpec{
		Python:     newLanguageSpec(Python, tree_sitter_python.Language(), GrammarPythonVersion, "python.scm"),
		JavaScript: newLanguageSpec(JavaScript, tree_sitter_javascript.Language(), GrammarJavaScriptVersion, "javascript.scm"),
		TypeScript: newLanguageSpec(TypeScript, tree_sitter_typescript.LanguageTypescript(), GrammarTypeScriptVersion, "typescript.scm"),
		TSX:        newLanguageSpec(TSX, tree_sitter_typescript.LanguageTSX(), GrammarTypeScriptVersion, "typescript.scm"),
	}
}

func newLanguageSpec(lang Language, ptr unsafe.Pointer, grammarVersion, queryFile string) *languageSpec {
	language := ts.NewLanguage(ptr)
	if language == nil {
		panic("astscan: 加载 " + string(lang) + " grammar 失败")
	}
	source := mustQuery(queryFile)
	query, qerr := ts.NewQuery(language, source)
	if qerr != nil {
		panic("astscan: 编译 " + queryFile + " 失败: " + qerr.Error())
	}
	return &languageSpec{
		language:       lang,
		tsLanguage:     language,
		grammarVersion: grammarVersion,
		query:          query,
		captures:       query.CaptureNames(),
	}
}

// captureName 返回捕获索引对应的名称。
func (s *languageSpec) captureName(index uint32) string {
	if int(index) < len(s.captures) {
		return s.captures[index]
	}
	return ""
}

// location 把 tree-sitter 节点的字节位置转换为 1 起始的行号与 rune 列。
// 跨行节点的结束列记为 0，表示无法精确定位。
func location(source []byte, n *ts.Node) (line, start, end int) {
	sp := n.StartPosition()
	ep := n.EndPosition()
	line = int(sp.Row) + 1
	lineStart := int(n.StartByte()) - int(sp.Column)
	if lineStart < 0 {
		lineStart = 0
	}
	lineBytes := source[lineStart:]
	if idx := bytes.IndexByte(lineBytes, '\n'); idx >= 0 {
		lineBytes = lineBytes[:idx]
	}
	startCol := int(sp.Column)
	if startCol > len(lineBytes) {
		startCol = len(lineBytes)
	}
	start = utf8.RuneCount(lineBytes[:startCol]) + 1
	if ep.Row == sp.Row {
		endCol := int(ep.Column)
		if endCol > len(lineBytes) {
			endCol = len(lineBytes)
		}
		end = utf8.RuneCount(lineBytes[:endCol])
		if end < start {
			end = start
		}
	}
	return line, start, end
}
