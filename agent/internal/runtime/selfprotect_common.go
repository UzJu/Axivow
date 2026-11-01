package runtime

import (
	"os"
	"path/filepath"
	"strings"
)

// ---------------------------------------------------------------------------
// 通用事件路径辅助

// eventWorkspaceRoots 返回 cwd 与 workspace_roots 去重后的绝对路径候选。adapter
// 的 normalize 可能把 workspace_roots 写成 []string 或 []any。
func eventWorkspaceRoots(fields map[string]any) []string {
	var roots []string
	seen := map[string]bool{}
	add := func(value string) {
		value = strings.TrimSpace(value)
		if value == "" {
			return
		}
		cleaned := filepath.Clean(cleanUserPath(value))
		if cleaned == "" || seen[cleaned] {
			return
		}
		seen[cleaned] = true
		roots = append(roots, cleaned)
	}
	add(stringField(fields, "cwd"))
	switch values := fields["workspace_roots"].(type) {
	case []string:
		for _, value := range values {
			add(value)
		}
	case []any:
		for _, value := range values {
			if text, ok := value.(string); ok {
				add(text)
			}
		}
	}
	return roots
}

func firstRoot(roots []string) string {
	if len(roots) == 0 {
		return ""
	}
	return roots[0]
}

// fileContainsMarker 报告文件是否含指定所有权标记。文件不存在或不可读时返回
// false，调用方据此不做无法确认的判断。
func fileContainsMarker(path, marker string) bool {
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	return strings.Contains(string(data), marker)
}

// managedFileWouldLose 报告把 managed 路径改写成 content 是否会丢掉所有权标记。
// 现有文件不含标记时返回 false，不干涉用户条目。
func managedFileWouldLose(path, content, marker string) bool {
	if !fileContainsMarker(path, marker) {
		return false
	}
	return !strings.Contains(strings.ToLower(content), strings.ToLower(marker))
}

// managedFileEditTouches 报告编辑文本是否触碰 managed 文件中已有的所有权标记。
func managedFileEditTouches(path, oldText, newText, marker string) bool {
	if !fileContainsMarker(path, marker) {
		return false
	}
	needle := strings.ToLower(marker)
	return strings.Contains(strings.ToLower(oldText), needle) ||
		strings.Contains(strings.ToLower(newText), needle)
}

// shellWritesManagedPath 报告破坏性命令是否指向含所有权标记的托管文件。
func shellWritesManagedPath(command string, roots []string, paths []string, marker string) bool {
	original := strings.TrimSpace(command)
	lower := strings.ToLower(original)
	if lower == "" || (!codexDestructiveRE.MatchString(lower) && !codexRedirectRE.MatchString(lower)) {
		return false
	}
	for _, token := range shellPathTokens(original) {
		path := resolveEventPath(token, roots)
		if path == "" {
			continue
		}
		for _, candidate := range paths {
			if path == filepath.Clean(candidate) && fileContainsMarker(candidate, marker) {
				return true
			}
		}
	}
	return false
}

// shellDeletesManagedDir 报告破坏性命令是否删除包含托管文件的配置目录。
func shellDeletesManagedDir(command string, roots []string, dir string, paths []string, marker string) bool {
	lower := strings.ToLower(strings.TrimSpace(command))
	if lower == "" || !codexDestructiveRE.MatchString(lower) {
		return false
	}
	for _, token := range shellPathTokens(command) {
		if filepath.Clean(resolveEventPath(token, roots)) != filepath.Clean(dir) {
			continue
		}
		for _, candidate := range paths {
			if fileContainsMarker(candidate, marker) {
				return true
			}
		}
	}
	return false
}

// managedConfigWriteReason 统一 Write 工具的配置保护判断。
func managedConfigWriteReason(path, content, marker, reason string) string {
	if path == "" {
		return ""
	}
	if managedFileWouldLose(path, content, marker) {
		return reason
	}
	return ""
}

// managedConfigEditReason 统一 Edit 工具的配置保护判断。
func managedConfigEditReason(path, oldText, newText, marker, reason string) string {
	if path == "" {
		return ""
	}
	if managedFileEditTouches(path, oldText, newText, marker) {
		return reason
	}
	return ""
}

// resolveEventPath 展开 ~ 并把相对路径解析到第一个工作区根。无法解析时返回
// 清理后的原值，由调用方的精确路径比较决定是否命中。
func resolveEventPath(path string, roots []string) string {
	path = strings.TrimSpace(path)
	if path == "" {
		return ""
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		for _, prefix := range []string{"${HOME}", "$HOME"} {
			if path == prefix {
				path = home
				break
			}
			if strings.HasPrefix(path, prefix+"/") || strings.HasPrefix(path, prefix+`\`) {
				path = filepath.Join(home, path[len(prefix)+1:])
				break
			}
		}
	}
	if path != "~" && !strings.HasPrefix(path, "~/") && !filepath.IsAbs(path) && len(roots) > 0 {
		path = filepath.Join(roots[0], path)
	}
	return cleanUserPath(path)
}

// shellPathTokens 提取一条命令中看起来像路径的片段：去引号、去重定向符、去
// 尾部的 /* 或 /**。只用于路径归属判断，不执行命令。
func shellPathTokens(command string) []string {
	var tokens []string
	seen := map[string]bool{}
	add := func(raw string) {
		raw = strings.TrimSpace(raw)
		raw = strings.Trim(raw, `"'`)
		raw = strings.TrimLeft(raw, "<>")
		raw = strings.TrimRight(raw, ";|&,")
		for _, suffix := range []string{"/**", "/*", `\**`, `\*`} {
			raw = strings.TrimSuffix(raw, suffix)
		}
		raw = strings.TrimRight(raw, `/\`)
		if raw == "" || seen[raw] {
			return
		}
		seen[raw] = true
		tokens = append(tokens, raw)
	}
	for _, token := range strings.Fields(command) {
		add(token)
	}
	for _, match := range codexRedirectRE.FindAllStringSubmatch(command, -1) {
		if len(match) >= 2 {
			add(match[1])
		}
	}
	return tokens
}
