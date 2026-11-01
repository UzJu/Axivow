// Package reference 解析 Skill 归档内 Markdown 文档的 frontmatter 与相对引用，
// 构建跨文件引用图，并基于引用关系和描述声明做静态关联分析。
//
// 本包只解析归档内文本：不执行 Skill 内容、不联网、不读取归档外文件。所有
// 结果都是“需要人工复核的线索”，不是执行验证或安全结论。
package reference

import (
	"fmt"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Frontmatter 是 Markdown frontmatter 中与一致性分析相关的字段。
type Frontmatter struct {
	Present          bool
	Name             string
	Description      string
	AllowedTools     []string
	AllowedToolsSet  bool // allowed-tools 键出现（即使为空）时为 true
	NameLine         int  // 键所在行，1 起始；0 表示不存在
	DescriptionLine  int
	AllowedToolsLine int
}

// rawFrontmatter 用泛型值接收 YAML，容忍 Skill 作者使用的不同书写形式。
type rawFrontmatter struct {
	Name         any `yaml:"name"`
	Description  any `yaml:"description"`
	AllowedTools any `yaml:"allowed-tools"`
	Tools        any `yaml:"allowed_tools"`
}

// parseFrontmatter 解析文档开头由 --- 包围的 YAML。返回正文起始行号（1 起始）；
// frontmatter 缺失或无效时正文从第 1 行开始，不做猜测。
func parseFrontmatter(content string) (Frontmatter, int) {
	lines := strings.Split(content, "\n")
	if len(lines) == 0 || strings.TrimSpace(lines[0]) != "---" {
		return Frontmatter{}, 1
	}
	closeIdx := -1
	for i := 1; i < len(lines); i++ {
		trimmed := strings.TrimSpace(lines[i])
		if trimmed == "---" || trimmed == "..." {
			closeIdx = i
			break
		}
	}
	if closeIdx < 0 {
		return Frontmatter{}, 1
	}

	fm := Frontmatter{Present: true}
	var raw rawFrontmatter
	if err := yaml.Unmarshal([]byte(strings.Join(lines[1:closeIdx], "\n")), &raw); err == nil {
		fm.Name = scalarString(raw.Name)
		fm.Description = scalarString(raw.Description)
		tools := raw.AllowedTools
		if tools == nil {
			tools = raw.Tools
		}
		if tools != nil {
			fm.AllowedToolsSet = true
			fm.AllowedTools = stringList(tools)
		}
	}

	for i := 1; i < closeIdx; i++ {
		switch frontmatterKey(lines[i]) {
		case "name":
			if fm.NameLine == 0 {
				fm.NameLine = i + 1
			}
		case "description":
			if fm.DescriptionLine == 0 {
				fm.DescriptionLine = i + 1
			}
		case "allowed-tools", "allowed_tools":
			if fm.AllowedToolsLine == 0 {
				fm.AllowedToolsLine = i + 1
			}
		}
	}
	if fm.DescriptionLine == 0 && fm.Description != "" {
		fm.DescriptionLine = fm.NameLine
	}
	return fm, closeIdx + 2
}

// frontmatterKey 返回顶层键名；嵌套或非键行返回空串。
func frontmatterKey(line string) string {
	if line == "" || line[0] == ' ' || line[0] == '\t' {
		return ""
	}
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || strings.HasPrefix(trimmed, "#") {
		return ""
	}
	idx := strings.IndexByte(trimmed, ':')
	if idx <= 0 {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(trimmed[:idx]))
}

func scalarString(v any) string {
	switch value := v.(type) {
	case string:
		return strings.TrimSpace(value)
	case nil:
		return ""
	default:
		return strings.TrimSpace(fmt.Sprint(value))
	}
}

// stringList 支持 "Read, Write"、YAML 列表与单个字符串三种写法。
func stringList(v any) []string {
	var raw []string
	switch value := v.(type) {
	case string:
		raw = strings.Split(value, ",")
	case []any:
		for _, item := range value {
			raw = append(raw, scalarString(item))
		}
	case []string:
		raw = value
	default:
		raw = []string{scalarString(v)}
	}
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		item = strings.TrimSpace(strings.Trim(strings.TrimSpace(item), `"'`))
		if item != "" {
			out = append(out, item)
		}
	}
	return out
}
