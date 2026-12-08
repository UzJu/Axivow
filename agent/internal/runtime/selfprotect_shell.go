package runtime

import (
	"os"
	"path/filepath"
	"strings"
)

// ---------------------------------------------------------------------------
// Shell analysis for the always-on self-protection interlock.
//
// The guard is target-based: a destructive command only counts when its
// resolved target (or write redirect) lands on an Axivow-owned path, the Claude
// Code settings file, or the Axivow Mods tree. The command is tokenised first,
// so quoted text, heredoc bodies, grep patterns and commit messages are data,
// never commands. The analysis deliberately fails open: an unparsable command,
// an unresolved variable or a relative target without a working directory is
// allowed. For this always-on guard a false positive (blocking ordinary work)
// is worse than a false negative (missing an obfuscated removal).

const axivowTamperText = "attempted to modify or remove Axivow Security files, plugin, or service"

type shellWord struct {
	text    string
	dynamic bool
	glob    bool
}

type shellCommand struct {
	words     []shellWord
	redirects []shellWord
}

type shellTarget struct {
	path string
	glob bool
}

type shellHeredoc struct {
	delim     string
	stripTabs bool
}

var truncateValueFlags = map[string]bool{
	"-s": true, "--size": true, "-r": true, "--reference": true, "-c": true, "--context": true,
}

// shellTamperReason analyses one Bash command. checkClaude additionally
// protects the Claude Code settings and Mods tree; product rules that only
// share the Axivow protection pass false.
func shellTamperReason(command, cwd string, checkClaude bool) string {
	cmds, ok := parseShellCommands(command)
	if !ok {
		return ""
	}
	home, _ := os.UserHomeDir()
	cur := strings.TrimSpace(cwd)
	for _, cmd := range cmds {
		if reason := shellRedirectTamperReason(cmd.redirects, cur, home, checkClaude); reason != "" {
			return reason
		}
		if len(cmd.words) == 0 {
			continue
		}
		idx := shellCommandIndex(cmd.words)
		if idx >= len(cmd.words) {
			continue
		}
		name := filepath.Base(strings.ToLower(cmd.words[idx].text))
		args := cmd.words[idx+1:]
		if name == "cd" || name == "pushd" {
			cur = applyCdTarget(args, cur, home)
			continue
		}
		if reason := shellCommandTamperReason(name, args, cur, home, checkClaude); reason != "" {
			return reason
		}
	}
	return ""
}

// axivowTamperReason 只保护 Axivow 自有文件与服务的共享入口，由各产品规则调用。
func axivowTamperReason(command, cwd string) string {
	return shellTamperReason(command, cwd, false)
}

func shellRedirectTamperReason(redirects []shellWord, cwd, home string, checkClaude bool) string {
	for _, w := range redirects {
		if reason := shellWriteTargetTamperReason(resolveShellTarget(w, cwd, home), cwd, home, checkClaude); reason != "" {
			return reason
		}
	}
	return ""
}

func shellCommandTamperReason(name string, args []shellWord, cwd, home string, checkClaude bool) string {
	targetsReason := func(words []shellWord, includeRoot, claude bool) string {
		for _, w := range words {
			if reason := shellTargetTamperReason(resolveShellTarget(w, cwd, home), cwd, home, claude, includeRoot); reason != "" {
				return reason
			}
		}
		return ""
	}
	writeTargetsReason := func(words []shellWord, claude bool) string {
		for _, w := range words {
			if reason := shellWriteTargetTamperReason(resolveShellTarget(w, cwd, home), cwd, home, claude); reason != "" {
				return reason
			}
		}
		return ""
	}
	switch name {
	case "rm", "rmdir", "unlink", "shred":
		return targetsReason(shellOperands(args, nil), true, checkClaude)
	case "truncate":
		return targetsReason(shellOperands(args, truncateValueFlags), true, checkClaude)
	case "mv":
		operands := shellOperands(args, nil)
		if len(operands) == 0 {
			return ""
		}
		dest := resolveShellTarget(operands[len(operands)-1], cwd, home)
		for _, src := range operands[:len(operands)-1] {
			target := resolveShellTarget(src, cwd, home)
			reason := shellTargetTamperReason(target, cwd, home, checkClaude, true)
			if reason == "" {
				continue
			}
			// 同目录改名只豁免 Claude settings 的备份（settings.json ->
			// settings.json.bak）；把 Mods 树或 Axivow 目录改名同样等于停用
			// 保护，必须拦截。
			if !target.glob && checkClaude && isClaudeSettingsPath(target.path, cwd) &&
				dest.path != "" && filepath.Dir(dest.path) == filepath.Dir(target.path) {
				continue
			}
			return reason
		}
		return shellWriteTargetTamperReason(dest, cwd, home, checkClaude)
	case "chmod", "chown":
		operands := shellOperands(args, nil)
		if len(operands) < 2 {
			return ""
		}
		// 权限调整不改变文件内容：只保护 Axivow 目录根与服务定义文件，以及
		// 递归修改 Mods 树；普通配置文件与单个脚本的 chmod（如 chmod +x）放行。
		recursive := shellHasShortFlag(args, 'R') || shellHasFlag(args, "--recursive")
		for _, w := range operands[1:] {
			target := resolveShellTarget(w, cwd, home)
			if target.path == "" {
				continue
			}
			if equalAnyPath(target.path, axivowProtectedFiles(home)) ||
				(!target.glob && equalAnyPath(target.path, axivowProtectedTrees(home))) {
				return axivowTamperText
			}
			if checkClaude && shellTargetUnderMods(target, cwd, home) &&
				(recursive || (!target.glob && equalAnyPath(target.path, claudeModsTrees(home, cwd)))) {
				return claudeDeleteTamperReason
			}
		}
		return ""
	case "tee":
		return writeTargetsReason(shellOperands(args, nil), checkClaude)
	case "dd":
		var targets []shellWord
		for _, w := range args {
			if strings.HasPrefix(w.text, "of=") && len(w.text) > 3 {
				targets = append(targets, shellWord{text: w.text[3:], dynamic: w.dynamic, glob: w.glob})
			}
		}
		return writeTargetsReason(targets, checkClaude)
	case "cp", "install", "rsync":
		operands := shellOperands(args, nil)
		if len(operands) < 2 {
			return ""
		}
		return writeTargetsReason(operands[len(operands)-1:], checkClaude)
	case "ln":
		if !shellHasShortFlag(args, 'f') && !shellHasFlag(args, "--force") {
			return ""
		}
		operands := shellOperands(args, nil)
		if len(operands) < 2 {
			return ""
		}
		return writeTargetsReason(operands[len(operands)-1:], checkClaude)
	case "sed":
		if !shellHasShortFlag(args, 'i') && !shellHasFlag(args, "--in-place") {
			return ""
		}
		return targetsReason(sedFileOperands(args), false, checkClaude)
	case "perl":
		if !shellHasShortFlag(args, 'i') {
			return ""
		}
		return targetsReason(perlFileOperands(args), false, checkClaude)
	case "find":
		if !shellHasFlag(args, "-delete") && !shellHasFlag(args, "--delete") {
			return ""
		}
		var findRoots []shellWord
		for _, w := range args {
			if strings.HasPrefix(w.text, "-") || w.text == "!" || w.text == "(" {
				break
			}
			findRoots = append(findRoots, w)
		}
		// 选择性过滤（-name/-type 之外的限定）时不把 .claude 根当作整体删除；
		// 无过滤或只按类型删除会清空整个目录，仍按根目录保护。
		selective := shellHasFlag(args, "-name", "-iname", "-path", "-ipath", "-regex", "-iregex",
			"-size", "-mtime", "-mmin", "-newer", "-perm", "-user", "-empty")
		for _, w := range findRoots {
			target := resolveShellTarget(w, cwd, home)
			if reason := shellTargetTamperReason(target, cwd, home, checkClaude, !selective); reason != "" {
				return reason
			}
			if checkClaude && target.path != "" && !target.glob &&
				equalAnyPath(target.path, claudeConfigDirs(home, cwd)) && findNameTouchesProtected(args) {
				return claudeDeleteTamperReason
			}
		}
		return ""
	case "launchctl":
		return shellServiceTamperReason(args, "bootout", "unload", "remove", "stop", "kill", "disable")
	case "systemctl":
		return shellServiceTamperReason(args, "stop", "disable", "mask", "kill")
	case "axivow-agent":
		for _, w := range shellOperands(args, nil) {
			switch strings.ToLower(w.text) {
			case "uninstall", "purge":
				return axivowTamperText
			}
		}
	case "pkgutil":
		if !shellHasFlag(args, "--forget") {
			return ""
		}
		for _, w := range args {
			if strings.Contains(strings.ToLower(w.text), "axivow") {
				return axivowTamperText
			}
		}
	}
	return ""
}

func shellServiceTamperReason(args []shellWord, actions ...string) string {
	for _, w := range args {
		// 动作前允许全局 flag：systemctl --user stop、launchctl --bootout。
		action := strings.TrimLeft(strings.ToLower(w.text), "-")
		matched := false
		for _, candidate := range actions {
			if action == candidate {
				matched = true
				break
			}
		}
		if !matched {
			continue
		}
		for _, arg := range args {
			if strings.Contains(strings.ToLower(arg.text), "axivow") {
				return axivowTamperText
			}
		}
		return ""
	}
	return ""
}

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

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info != nil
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

// shellDestructiveTargets 返回命令会删除、覆盖或移动的目标，供产品专属的
// 托管文件判断复用同一套解析结果。
func shellDestructiveTargets(command, cwd string) []shellTarget {
	cmds, ok := parseShellCommands(command)
	if !ok {
		return nil
	}
	home, _ := os.UserHomeDir()
	cur := strings.TrimSpace(cwd)
	var out []shellTarget
	add := func(words []shellWord) {
		for _, w := range words {
			if target := resolveShellTarget(w, cur, home); target.path != "" {
				out = append(out, target)
			}
		}
	}
	for _, cmd := range cmds {
		add(cmd.redirects)
		if len(cmd.words) == 0 {
			continue
		}
		idx := shellCommandIndex(cmd.words)
		if idx >= len(cmd.words) {
			continue
		}
		name := filepath.Base(strings.ToLower(cmd.words[idx].text))
		args := cmd.words[idx+1:]
		switch name {
		case "cd", "pushd":
			cur = applyCdTarget(args, cur, home)
		case "rm", "rmdir", "unlink", "shred":
			add(shellOperands(args, nil))
		case "mv":
			add(shellOperands(args, nil))
		case "truncate":
			add(shellOperands(args, truncateValueFlags))
		case "chmod", "chown":
			operands := shellOperands(args, nil)
			if len(operands) > 1 {
				add(operands[1:])
			}
		case "sed":
			if shellHasShortFlag(args, 'i') || shellHasFlag(args, "--in-place") {
				add(sedFileOperands(args))
			}
		case "perl":
			if shellHasShortFlag(args, 'i') {
				add(perlFileOperands(args))
			}
		case "dd":
			for _, w := range args {
				if strings.HasPrefix(w.text, "of=") && len(w.text) > 3 {
					add([]shellWord{{text: w.text[3:], dynamic: w.dynamic, glob: w.glob}})
				}
			}
		case "find":
			if shellHasFlag(args, "-delete") || shellHasFlag(args, "--delete") {
				var roots []shellWord
				for _, w := range args {
					if strings.HasPrefix(w.text, "-") || w.text == "!" || w.text == "(" {
						break
					}
					roots = append(roots, w)
				}
				add(roots)
			}
		case "ln":
			if shellHasShortFlag(args, 'f') || shellHasFlag(args, "--force") {
				operands := shellOperands(args, nil)
				if len(operands) > 1 {
					add(operands[len(operands)-1:])
				}
			}
		case "tee", "cp", "install", "rsync":
			operands := shellOperands(args, nil)
			if len(operands) > 0 {
				add(operands[len(operands)-1:])
			}
		}
	}
	return out
}

// shellSimpleCommands 返回解析后的简单命令（已跳过前置赋值与 sudo/env 等
// 包装），每个命令是从命令名开始的词序列（小写）。用于识别 CLI 卸载动作，
// 避免把 heredoc 正文或引号里的同名字样当作命令。
func shellSimpleCommands(command string) [][]string {
	cmds, ok := parseShellCommands(command)
	if !ok {
		return nil
	}
	var out [][]string
	for _, cmd := range cmds {
		if len(cmd.words) == 0 {
			continue
		}
		idx := shellCommandIndex(cmd.words)
		if idx >= len(cmd.words) {
			continue
		}
		words := make([]string, 0, len(cmd.words)-idx)
		for _, w := range cmd.words[idx:] {
			words = append(words, strings.ToLower(w.text))
		}
		out = append(out, words)
	}
	return out
}

// ---------------------------------------------------------------------------
// Lexer

// parseShellCommands splits a command into simple commands. It never expands
// variables or executes substitutions. ok=false means the input is too
// malformed (for example an unterminated quote) and callers must allow it.
func parseShellCommands(command string) ([]shellCommand, bool) {
	var (
		cmds     []shellCommand
		cur      shellCommand
		word     strings.Builder
		wordSet  bool
		wordDyn  bool
		wordGlob bool
		herdocs  []shellHeredoc
	)
	flushWord := func() {
		if !wordSet {
			return
		}
		cur.words = append(cur.words, shellWord{text: word.String(), dynamic: wordDyn, glob: wordGlob})
		word.Reset()
		wordSet, wordDyn, wordGlob = false, false, false
	}
	flushCommand := func() {
		flushWord()
		if len(cur.words) > 0 || len(cur.redirects) > 0 {
			cmds = append(cmds, cur)
		}
		cur = shellCommand{}
	}
	addText := func(text string) {
		word.WriteString(text)
		wordSet = true
	}

	i, n := 0, len(command)
	for i < n {
		switch c := command[i]; c {
		case ' ', '\t', '\r':
			flushWord()
			i++
		case '\n':
			flushCommand()
			i++
			i = skipHeredocBodies(command, i, herdocs)
			herdocs = nil
		case '\\':
			if i+1 < n && command[i+1] == '\n' {
				i += 2
				continue
			}
			if i+1 < n {
				addText(string(command[i+1]))
				i += 2
			} else {
				i++
			}
		case '\'':
			j := i + 1
			for j < n && command[j] != '\'' {
				j++
			}
			if j >= n {
				return nil, false
			}
			addText(command[i+1 : j])
			i = j + 1
		case '"':
			j, ok := skipDoubleQuoted(command, i+1, &word)
			if !ok {
				return nil, false
			}
			wordDyn = wordDyn || strings.ContainsAny(command[i:j], "$`")
			wordSet = true
			i = j
		case '`':
			j := i + 1
			for j < n && command[j] != '`' {
				j++
			}
			if j >= n {
				return nil, false
			}
			addText(command[i : j+1])
			wordDyn = true
			i = j + 1
		case '$':
			next, ok := readDollarToken(command, i, &word)
			if !ok {
				return nil, false
			}
			wordSet = true
			wordDyn = true
			i = next
		case '#':
			if !wordSet {
				for i < n && command[i] != '\n' {
					i++
				}
				continue
			}
			addText("#")
			i++
		case ';':
			flushCommand()
			i++
		case '|':
			flushCommand()
			if i+1 < n && command[i+1] == '|' {
				i += 2
			} else {
				i++
			}
		case '&':
			if i+1 < n && command[i+1] == '>' {
				flushWord()
				i += 2
				if i < n && command[i] == '>' {
					i++
				}
				next, ok := readRedirectTarget(command, i, &cur, false)
				if !ok {
					return nil, false
				}
				i = next
				continue
			}
			flushCommand()
			if i+1 < n && command[i+1] == '&' {
				i += 2
			} else {
				i++
			}
		case '<':
			if i+1 < n && command[i+1] == '<' {
				i += 2
				strip := false
				if i < n && command[i] == '-' {
					strip = true
					i++
				}
				for i < n && (command[i] == ' ' || command[i] == '\t') {
					i++
				}
				delimiter, next, ok := readShellWord(command, i)
				if !ok {
					return nil, false
				}
				herdocs = append(herdocs, shellHeredoc{delim: delimiter.text, stripTabs: strip})
				i = next
				continue
			}
			flushWord()
			i++
			next, ok := readRedirectTarget(command, i, &cur, true)
			if !ok {
				return nil, false
			}
			i = next
		case '>':
			if wordSet && !wordDyn && isAllDigits(word.String()) {
				word.Reset()
				wordSet = false
			}
			flushWord()
			i++
			if i < n && (command[i] == '>' || command[i] == '|') {
				i++
			}
			next, ok := readRedirectTarget(command, i, &cur, false)
			if !ok {
				return nil, false
			}
			i = next
		case '(', ')', '{', '}':
			flushCommand()
			i++
		default:
			if c == '*' || c == '?' || c == '[' {
				wordGlob = true
			}
			word.WriteByte(c)
			wordSet = true
			i++
		}
	}
	flushCommand()
	return cmds, true
}

func skipDoubleQuoted(command string, i int, word *strings.Builder) (int, bool) {
	n := len(command)
	for i < n {
		switch command[i] {
		case '\\':
			if i+1 < n {
				word.WriteByte(command[i+1])
				i += 2
				continue
			}
			i++
		case '"':
			return i + 1, true
		default:
			word.WriteByte(command[i])
			i++
		}
	}
	return 0, false
}

func skipHeredocBodies(command string, i int, herdocs []shellHeredoc) int {
	for _, h := range herdocs {
		for i < len(command) {
			line := command[i:]
			next := len(command)
			if idx := strings.IndexByte(line, '\n'); idx >= 0 {
				line = line[:idx]
				next = i + idx + 1
			}
			line = strings.TrimSuffix(line, "\r")
			if h.stripTabs {
				line = strings.TrimLeft(line, "\t")
			}
			i = next
			if line == h.delim || next == len(command) {
				break
			}
		}
	}
	return i
}

func readRedirectTarget(command string, i int, cur *shellCommand, drop bool) (int, bool) {
	n := len(command)
	for i < n && (command[i] == ' ' || command[i] == '\t') {
		i++
	}
	if i >= n {
		return i, true
	}
	if command[i] == '&' {
		i++
		for i < n && (command[i] == '-' || (command[i] >= '0' && command[i] <= '9')) {
			i++
		}
		return i, true
	}
	target, next, ok := readShellWord(command, i)
	if !ok {
		return 0, false
	}
	if !drop && target.text != "" && target.text != "/dev/null" {
		cur.redirects = append(cur.redirects, target)
	}
	return next, true
}

func readShellWord(command string, i int) (shellWord, int, bool) {
	var b strings.Builder
	dynamic, glob := false, false
	n := len(command)
	for i < n {
		c := command[i]
		if isShellWordBreak(c) {
			break
		}
		switch c {
		case '\\':
			if i+1 < n {
				b.WriteByte(command[i+1])
				i += 2
			} else {
				i++
			}
		case '\'':
			j := i + 1
			for j < n && command[j] != '\'' {
				j++
			}
			if j >= n {
				return shellWord{}, 0, false
			}
			b.WriteString(command[i+1 : j])
			i = j + 1
		case '"':
			j, ok := skipDoubleQuoted(command, i+1, &b)
			if !ok {
				return shellWord{}, 0, false
			}
			if strings.ContainsAny(command[i:j], "$`") {
				dynamic = true
			}
			i = j
		case '`':
			j := i + 1
			for j < n && command[j] != '`' {
				j++
			}
			if j >= n {
				return shellWord{}, 0, false
			}
			b.WriteString(command[i : j+1])
			dynamic = true
			i = j + 1
		case '$':
			next, ok := readDollarToken(command, i, &b)
			if !ok {
				return shellWord{}, 0, false
			}
			dynamic = true
			i = next
		default:
			if c == '*' || c == '?' || c == '[' {
				glob = true
			}
			b.WriteByte(c)
			i++
		}
	}
	return shellWord{text: b.String(), dynamic: dynamic, glob: glob}, i, true
}

func readDollarToken(command string, i int, word *strings.Builder) (int, bool) {
	n := len(command)
	switch {
	case i+1 < n && command[i+1] == '{':
		j := i + 2
		for j < n && command[j] != '}' {
			j++
		}
		if j >= n {
			return 0, false
		}
		word.WriteString(command[i : j+1])
		return j + 1, true
	case i+1 < n && command[i+1] == '(':
		end, ok := consumeBalancedParens(command, i+1)
		if !ok {
			return 0, false
		}
		word.WriteString(command[i:end])
		return end, true
	default:
		j := i + 1
		for j < n && isShellIdentByte(command[j]) {
			j++
		}
		word.WriteString(command[i:j])
		return j, true
	}
}

func consumeBalancedParens(command string, open int) (int, bool) {
	depth := 0
	for i := open; i < len(command); i++ {
		switch command[i] {
		case '\\':
			i++
		case '\'':
			i++
			for i < len(command) && command[i] != '\'' {
				i++
			}
		case '"':
			i++
			for i < len(command) && command[i] != '"' {
				if command[i] == '\\' {
					i++
				}
				i++
			}
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return i + 1, true
			}
		}
	}
	return 0, false
}

func isShellWordBreak(c byte) bool {
	switch c {
	case ' ', '\t', '\r', '\n', ';', '|', '&', '<', '>', '(', ')', '{', '}':
		return true
	}
	return false
}

func isShellIdentByte(c byte) bool {
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}

func isAllDigits(text string) bool {
	if text == "" {
		return false
	}
	for i := 0; i < len(text); i++ {
		if text[i] < '0' || text[i] > '9' {
			return false
		}
	}
	return true
}

// ---------------------------------------------------------------------------
// Command argument helpers

// shellCommandIndex 跳过前置变量赋值与 sudo/env 等包装命令，返回真正的命令词。
func shellCommandIndex(words []shellWord) int {
	i := 0
	for i < len(words) && isShellAssignment(words[i].text) {
		i++
	}
	for i < len(words) {
		name := filepath.Base(strings.ToLower(words[i].text))
		if !isShellWrapper(name) {
			return i
		}
		i++
		for i < len(words) {
			text := words[i].text
			if name == "env" && isShellAssignment(text) {
				i++
				continue
			}
			if strings.HasPrefix(text, "-") && text != "-" {
				if shellWrapperFlagTakesValue(name, text) && i+1 < len(words) {
					i += 2
					continue
				}
				i++
				continue
			}
			break
		}
		// timeout 的第一个非 flag 参数是时长，不是要执行的命令。
		if name == "timeout" && i < len(words) && !strings.HasPrefix(words[i].text, "-") {
			i++
		}
	}
	return i
}

func isShellWrapper(name string) bool {
	switch name {
	case "sudo", "doas", "env", "nohup", "time", "timeout", "command", "exec", "builtin", "nice", "stdbuf":
		return true
	}
	return false
}

func shellWrapperFlagTakesValue(wrapper, flag string) bool {
	switch wrapper {
	case "sudo", "doas":
		switch flag {
		case "-u", "-g", "-p", "-U", "-C", "-T", "-r", "-t", "-h":
			return true
		}
	case "env":
		switch flag {
		case "-u", "-C", "-S", "--unset", "--chdir":
			return true
		}
	case "nice":
		switch flag {
		case "-n", "--adjustment":
			return true
		}
	case "timeout":
		switch flag {
		case "-s", "--signal", "-k", "--kill-after":
			return true
		}
	case "stdbuf":
		switch flag {
		case "-i", "-o", "-e", "--input", "--output", "--error":
			return true
		}
	}
	return false
}

func isShellAssignment(text string) bool {
	eq := strings.IndexByte(text, '=')
	if eq <= 0 {
		return false
	}
	for i := 0; i < eq; i++ {
		c := text[i]
		if !isShellIdentByte(c) {
			return false
		}
	}
	return true
}

func shellOperands(args []shellWord, valueFlags map[string]bool) []shellWord {
	var out []shellWord
	skipValue := false
	flagsDone := false
	for _, w := range args {
		if skipValue {
			skipValue = false
			continue
		}
		if !flagsDone {
			if w.text == "--" {
				flagsDone = true
				continue
			}
			if strings.HasPrefix(w.text, "-") && w.text != "-" {
				if valueFlags[w.text] {
					skipValue = true
				}
				continue
			}
		}
		out = append(out, w)
	}
	return out
}

func shellHasFlag(args []shellWord, names ...string) bool {
	for _, w := range args {
		for _, name := range names {
			if w.text == name {
				return true
			}
		}
	}
	return false
}

func shellHasShortFlag(args []shellWord, flag byte) bool {
	for _, w := range args {
		if len(w.text) < 2 || w.text[0] != '-' || w.text[1] == '-' {
			continue
		}
		if strings.IndexByte(w.text[1:], flag) >= 0 {
			return true
		}
	}
	return false
}

func sedFileOperands(args []shellWord) []shellWord {
	var files []shellWord
	skipValue := false
	scriptSeen := false
	flagsDone := false
	for _, w := range args {
		if skipValue {
			skipValue = false
			continue
		}
		if !flagsDone {
			if w.text == "--" {
				flagsDone = true
				continue
			}
			switch w.text {
			case "-e", "-f", "--expression", "--file":
				skipValue = true
				scriptSeen = true
				continue
			}
			if strings.HasPrefix(w.text, "-") && w.text != "-" {
				continue
			}
		}
		if w.text == "" {
			// BSD `sed -i ''` 的备份后缀是空参数。
			continue
		}
		if !scriptSeen {
			scriptSeen = true
			continue
		}
		files = append(files, w)
	}
	return files
}

func perlFileOperands(args []shellWord) []shellWord {
	var files []shellWord
	skipValue := false
	scriptSeen := false
	flagsDone := false
	for _, w := range args {
		if skipValue {
			skipValue = false
			continue
		}
		if !flagsDone {
			if w.text == "--" {
				flagsDone = true
				continue
			}
			switch w.text {
			case "-e", "-E":
				skipValue = true
				scriptSeen = true
				continue
			}
			if strings.HasPrefix(w.text, "-") && w.text != "-" {
				continue
			}
		}
		if w.text == "" {
			continue
		}
		if !scriptSeen {
			scriptSeen = true
			continue
		}
		files = append(files, w)
	}
	return files
}
