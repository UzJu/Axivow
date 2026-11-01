// Package mdcontext 识别 Markdown 行所处的示例/文档上下文。
//
// 只做文本解析，不执行 Skill 内容。识别范围为：代码围栏（含语言标记）、
// 块引用（`>`）、`docs/`、`README*`、`testdata/` 以及测试/示例路径。
// 用于静态检测在示例或文档上下文中降级文本指令类 finding，避免把教学
// 示例直接当作高危风险。
package mdcontext

import (
	"path"
	"strings"
)

// Kind 是一行内容所属的上下文。空值表示普通正文，不触发降级。
type Kind string

const (
	// KindNormal 表示普通正文或无法判断的上下文。
	KindNormal Kind = ""
	// KindCodeFence 表示 Markdown 代码围栏内的行。
	KindCodeFence Kind = "code_fence"
	// KindBlockquote 表示 Markdown 块引用（以 `>` 开头）内的行。
	KindBlockquote Kind = "blockquote"
	// KindDocsFile 表示文档、README、测试或示例路径中的行。
	KindDocsFile Kind = "docs_file"
)

// docSegments 是视为文档/测试/示例目录的路径片段（小写）。
var docSegments = map[string]bool{
	"docs":          true,
	"doc":           true,
	"documentation": true,
	"testdata":      true,
	"test":          true,
	"tests":         true,
	"__tests__":     true,
	"example":       true,
	"examples":      true,
	"sample":        true,
	"samples":       true,
	"fixture":       true,
	"fixtures":      true,
	"demo":          true,
	"demos":         true,
}

// Classify 返回每行内容所属的上下文，索引 0 对应第 1 行。
// 同一行同时满足多个条件时，按代码围栏、块引用、文档路径的优先级取最具体的一项。
func Classify(file string, content []byte) []Kind {
	lines := strings.Split(strings.ReplaceAll(string(content), "\r\n", "\n"), "\n")
	out := make([]Kind, len(lines))
	docs := IsDocsPath(file)
	markdown := isMarkdown(file)

	var fenceChar byte
	var fenceLen int
	for i, raw := range lines {
		line := strings.TrimSuffix(raw, "\r")
		if fenceChar != 0 {
			out[i] = KindCodeFence
			if closesFence(line, fenceChar, fenceLen) {
				fenceChar, fenceLen = 0, 0
			}
			continue
		}
		if markdown {
			if ch, n, ok := opensFence(line); ok {
				fenceChar, fenceLen = ch, n
				out[i] = KindCodeFence
				continue
			}
			if isBlockquote(line) {
				out[i] = KindBlockquote
				continue
			}
		}
		if docs {
			out[i] = KindDocsFile
		} else {
			out[i] = KindNormal
		}
	}
	return out
}

// Line 返回 1 起始行的上下文；越界或无法判断时返回 KindNormal。
func Line(contexts []Kind, line int) Kind {
	if line < 1 || line > len(contexts) {
		return KindNormal
	}
	return contexts[line-1]
}

// IsDocsPath 判断文件是否位于文档、README、测试或示例路径。
func IsDocsPath(file string) bool {
	clean := strings.ReplaceAll(file, "\\", "/")
	segments := strings.Split(clean, "/")
	for i, segment := range segments {
		name := strings.ToLower(segment)
		if name == "" {
			continue
		}
		if i == len(segments)-1 && strings.HasPrefix(name, "readme") {
			return true
		}
		if docSegments[name] {
			return true
		}
	}
	return false
}

// isMarkdown 判断文件是否按 Markdown 解析围栏与块引用。
func isMarkdown(file string) bool {
	base := strings.ToLower(path.Base(strings.ReplaceAll(file, "\\", "/")))
	if strings.HasPrefix(base, "readme") {
		return true
	}
	switch path.Ext(base) {
	case ".md", ".markdown", ".mdx":
		return true
	}
	return false
}

// opensFence 识别最多 3 个空格缩进后的 ``` 或 ~~~ 开启围栏。
func opensFence(line string) (ch byte, length int, ok bool) {
	trimmed := trimUpTo3Spaces(line)
	if len(trimmed) < 3 {
		return 0, 0, false
	}
	ch = trimmed[0]
	if ch != '`' && ch != '~' {
		return 0, 0, false
	}
	for length < len(trimmed) && trimmed[length] == ch {
		length++
	}
	if length < 3 {
		return 0, 0, false
	}
	// 反引号围栏的信息串不允许再包含反引号。
	if ch == '`' && strings.ContainsRune(trimmed[length:], '`') {
		return 0, 0, false
	}
	return ch, length, true
}

// closesFence 判断一行是否关闭围栏：同字符、长度不小于起始围栏，且其后只有空白。
func closesFence(line string, ch byte, minLength int) bool {
	trimmed := trimUpTo3Spaces(line)
	length := 0
	for length < len(trimmed) && trimmed[length] == ch {
		length++
	}
	if length < minLength {
		return false
	}
	return strings.TrimSpace(trimmed[length:]) == ""
}

// isBlockquote 判断行是否位于块引用中（最多 3 个空格缩进后以 `>` 开头）。
func isBlockquote(line string) bool {
	return strings.HasPrefix(trimUpTo3Spaces(line), ">")
}

// trimUpTo3Spaces 去掉行首最多 3 个空格；不处理 Tab 缩进。
func trimUpTo3Spaces(line string) string {
	i := 0
	for i < 3 && i < len(line) && line[i] == ' ' {
		i++
	}
	return line[i:]
}
