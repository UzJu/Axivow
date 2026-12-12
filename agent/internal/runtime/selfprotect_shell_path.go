package runtime

import (
	"os"
	"path/filepath"
	"strings"
)

// ---------------------------------------------------------------------------
// Shell path resolution
//
// Targets are resolved best-effort: ~ and $HOME are expanded, relative targets
// are joined to the tracked working directory, and a dynamic word keeps only
// its static prefix. Anything unresolved is allowed (fail-open).

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info != nil
}

// resolveShellTarget 尽力把词解析为绝对路径。变量或命令替换使完整值未知时
// 只保留可确定的静态前缀；以变量开头的目标视为无法解析（放行）。
func resolveShellTarget(w shellWord, cwd, home string) shellTarget {
	text := strings.TrimSpace(w.text)
	if text == "" {
		return shellTarget{}
	}
	text = expandShellHome(text, home)
	if w.dynamic {
		if idx := strings.IndexAny(text, "$`"); idx >= 0 {
			text = text[:idx]
		}
	}
	text = strings.TrimRight(text, "/")
	if text == "" {
		return shellTarget{}
	}
	if !shellPathAbsolute(text) {
		if cwd == "" {
			return shellTarget{}
		}
		text = filepath.Join(cwd, text)
	}
	return shellTarget{path: filepath.Clean(text), glob: w.glob}
}

func expandShellHome(text, home string) string {
	if home == "" {
		return text
	}
	for _, prefix := range []string{"${HOME}", "$HOME"} {
		if text == prefix {
			return home
		}
		if strings.HasPrefix(text, prefix+"/") {
			return filepath.Join(home, text[len(prefix)+1:])
		}
	}
	if text == "~" {
		return home
	}
	if strings.HasPrefix(text, "~/") {
		return filepath.Join(home, text[2:])
	}
	return text
}

func shellPathAbsolute(path string) bool {
	if filepath.IsAbs(path) {
		return true
	}
	return len(path) >= 3 && path[1] == ':' && (path[2] == '\\' || path[2] == '/')
}

// applyCdTarget 跟踪命令序列中的工作目录，使 `cd ~/.claude && rm -rf *`
// 里的相对目标能解析到受保护目录。变量形式的 cd 目标无法确定，保留原目录。
func applyCdTarget(args []shellWord, cur, home string) string {
	for _, w := range args {
		if w.text == "" || strings.HasPrefix(w.text, "-") {
			continue
		}
		if w.dynamic {
			return cur
		}
		target := resolveShellTarget(w, cur, home)
		if target.path == "" {
			return cur
		}
		return target.path
	}
	if home != "" {
		return filepath.Clean(home)
	}
	return cur
}

func axivowProtectedTrees(home string) []string {
	trees := []string{"/etc/axivow", "/opt/axivow", "/var/lib/axivow"}
	if home != "" {
		trees = append(trees, filepath.Join(home, ".axivow"))
	}
	return trees
}

func axivowProtectedFiles(home string) []string {
	files := []string{
		"/Library/LaunchDaemons/com.axivow.agent.plist",
		"/Library/LaunchAgents/com.axivow.agent.helper.plist",
		"/etc/systemd/system/axivow-agent.service",
		"/usr/lib/systemd/system/axivow-agent.service",
	}
	if home != "" {
		files = append(files,
			filepath.Join(home, ".config", "systemd", "user", "axivow-agent-helper.service"),
			filepath.Join(home, ".config", "systemd", "user", "axivow-agent.service"),
		)
	}
	return files
}

func claudeConfigDirs(home, cwd string) []string {
	var dirs []string
	if home != "" {
		dirs = append(dirs, filepath.Join(home, ".claude"))
	}
	if cwd != "" {
		dirs = append(dirs, filepath.Join(cwd, ".claude"))
	}
	return dirs
}

func claudeSkillsDirs(home, cwd string) []string {
	var dirs []string
	for _, root := range claudeConfigDirs(home, cwd) {
		dirs = append(dirs, filepath.Join(root, "skills"))
	}
	return dirs
}

func claudeModsTrees(home, cwd string) []string {
	var trees []string
	for _, root := range claudeConfigDirs(home, cwd) {
		trees = append(trees, filepath.Join(root, "skills", "axivow-mods"))
	}
	return trees
}

// shellTargetUnderMods 报告目标（含 glob 的静态前缀）是否落在 Mods 树内。
func shellTargetUnderMods(t shellTarget, cwd, home string) bool {
	path := t.path
	if path == "" {
		return false
	}
	if t.glob {
		if idx := strings.IndexAny(path, "*?["); idx >= 0 {
			path = strings.TrimRight(path[:idx], "/\\")
		}
	}
	if path == "" {
		return false
	}
	return underAnyPath(filepath.Clean(path), claudeModsTrees(home, cwd))
}

// axivowPackagePath 识别 DSH bundle 的安装目录。只匹配 Axivow 实际安装的
// @axivow/dsh-security 包，避免把其他 @axivow 作用域包（或临时副本）当成自保护
// 目标。
func axivowPackagePath(path string) bool {
	normalized := filepath.ToSlash(path)
	return strings.Contains(normalized, "/@axivow/dsh-security/") ||
		strings.HasSuffix(normalized, "/@axivow/dsh-security")
}

func underAnyPath(path string, roots []string) bool {
	for _, root := range roots {
		if root == "" {
			continue
		}
		root = filepath.Clean(root)
		if path == root || strings.HasPrefix(path, root+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

func equalAnyPath(path string, candidates []string) bool {
	for _, candidate := range candidates {
		if candidate != "" && path == filepath.Clean(candidate) {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------------------
// Protected target judgements

// shellWriteTargetTamperReason 判断写入目标（cp/tee/重定向/rename 目标）。
// 受保护树内新建文件不会删除或改写已有内容，只有覆盖已存在文件才算篡改；
// 设置文件、Mods 树与服务定义文件则始终受保护。
func shellWriteTargetTamperReason(t shellTarget, cwd, home string, checkClaude bool) string {
	if t.path == "" {
		return ""
	}
	if t.glob {
		return shellGlobTamperReason(t.path, cwd, home, checkClaude)
	}
	if equalAnyPath(t.path, axivowProtectedFiles(home)) || axivowPackagePath(t.path) {
		return axivowTamperText
	}
	if underAnyPath(t.path, axivowProtectedTrees(home)) {
		if fileExists(t.path) || axivowCriticalTargetName(filepath.Base(t.path)) {
			return axivowTamperText
		}
		return ""
	}
	if !checkClaude {
		return ""
	}
	if isClaudeSettingsPath(t.path, cwd) {
		return claudeSettingsTamperReason
	}
	if underAnyPath(t.path, claudeModsTrees(home, cwd)) {
		return claudeDeleteTamperReason
	}
	return ""
}

// axivowCriticalTargetName 是 Axivow 程序与运行配置的固定文件名。这些路径
// 即使当前不存在也按受保护目标处理（端点上的真实安装存在），避免测试环境或
// 尚未初始化的目录把覆盖写入放过。
func axivowCriticalTargetName(name string) bool {
	switch strings.ToLower(name) {
	case "axivow-agent", "axivow-agent.exe", "agent.yaml", "config.yaml":
		return true
	}
	return false
}

func shellTargetTamperReason(t shellTarget, cwd, home string, checkClaude, includeClaudeRoot bool) string {
	if t.path == "" {
		return ""
	}
	if t.glob {
		return shellGlobTamperReason(t.path, cwd, home, checkClaude)
	}
	if underAnyPath(t.path, axivowProtectedTrees(home)) || equalAnyPath(t.path, axivowProtectedFiles(home)) ||
		axivowPackagePath(t.path) {
		return axivowTamperText
	}
	if !checkClaude {
		return ""
	}
	if isClaudeSettingsPath(t.path, cwd) {
		return claudeSettingsTamperReason
	}
	if underAnyPath(t.path, claudeModsTrees(home, cwd)) {
		return claudeDeleteTamperReason
	}
	if includeClaudeRoot &&
		(equalAnyPath(t.path, claudeConfigDirs(home, cwd)) || equalAnyPath(t.path, claudeSkillsDirs(home, cwd))) {
		return claudeDeleteTamperReason
	}
	return ""
}

// shellGlobTamperReason 把通配符前的目录当作被操作范围：只有该目录本身在
// 受保护树内，或它正好是 .claude 目录且模式覆盖设置文件/Mods 时才算篡改。
// 例如 `rm -rf ~/.claude/todos/*` 不会命中，`rm -rf ~/.claude/*` 会命中。
func shellGlobTamperReason(path, cwd, home string, checkClaude bool) string {
	base := path
	if idx := strings.IndexAny(base, "*?["); idx >= 0 {
		base = base[:idx]
	}
	base = filepath.Clean(strings.TrimRight(base, "/\\"))
	if base == "" || base == "." {
		return ""
	}
	if underAnyPath(base, axivowProtectedTrees(home)) || axivowPackagePath(base) {
		return axivowTamperText
	}
	if !checkClaude {
		return ""
	}
	if underAnyPath(base, claudeModsTrees(home, cwd)) {
		return claudeDeleteTamperReason
	}
	for _, dir := range claudeConfigDirs(home, cwd) {
		if base != filepath.Clean(dir) {
			continue
		}
		rel := strings.TrimPrefix(path, base+string(filepath.Separator))
		if rel != path && claudeGlobTouchesProtected(rel) {
			return claudeDeleteTamperReason
		}
	}
	for _, dir := range claudeSkillsDirs(home, cwd) {
		if base != filepath.Clean(dir) {
			continue
		}
		rel := strings.TrimPrefix(path, base+string(filepath.Separator))
		if rel == path {
			continue
		}
		for _, name := range []string{"axivow-mods", "axivow-mods/*"} {
			if matched, _ := filepath.Match(rel, name); matched {
				return claudeDeleteTamperReason
			}
		}
	}
	return ""
}

func claudeGlobTouchesProtected(rel string) bool {
	for _, name := range []string{
		"settings.json", "settings.local.json", "skills",
		"skills/axivow-mods", "skills/axivow-mods/*",
	} {
		if matched, _ := filepath.Match(rel, name); matched {
			return true
		}
	}
	return false
}

// findNameTouchesProtected 检查 find 的 -name/-iname 模式是否会选中 Claude
// 设置或 Mods 目录，避免 `find ~/.claude -name settings.json -delete` 绕过。
func findNameTouchesProtected(args []shellWord) bool {
	for i := 0; i < len(args); i++ {
		flag := args[i].text
		if flag != "-name" && flag != "-iname" {
			continue
		}
		if i+1 >= len(args) {
			return false
		}
		pattern := args[i+1].text
		for _, name := range []string{"settings.json", "settings.local.json", "skills", "axivow-mods"} {
			candidate, target := pattern, name
			if flag == "-iname" {
				candidate, target = strings.ToLower(candidate), strings.ToLower(target)
			}
			if matched, _ := filepath.Match(candidate, target); matched {
				return true
			}
		}
	}
	return false
}
