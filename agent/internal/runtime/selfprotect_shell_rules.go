package runtime

import (
	"os"
	"path/filepath"
	"strings"
)

const axivowTamperText = "attempted to modify or remove Axivow Security files, plugin, or service"

var truncateValueFlags = map[string]bool{
	"-s": true, "--size": true, "-r": true, "--reference": true, "-c": true, "--context": true,
}

// Nested command analysis limits. Wrappers such as `bash -c`, `eval`, `xargs`
// and `find -exec` are recursively analysed so an obfuscated removal cannot
// hide behind one layer. Depth and total input are bounded; an exhausted budget
// or unparsable script fails open, consistent with the rest of this guard.
const (
	maxShellNestedDepth   = 4
	maxShellAnalysisBytes = 1 << 20
)

type shellAnalyzer struct {
	home        string
	checkClaude bool
	budget      int
}

// shellTamperReason analyses one Bash command. checkClaude additionally
// protects the Claude Code settings and Mods tree; product rules that only
// share the Axivow protection pass false.
func shellTamperReason(command, cwd string, checkClaude bool) string {
	if strings.TrimSpace(command) == "" {
		return ""
	}
	home, _ := os.UserHomeDir()
	a := &shellAnalyzer{home: home, checkClaude: checkClaude, budget: maxShellAnalysisBytes}
	return a.analyze(command, cwd, 0)
}

// axivowTamperReason 只保护 Axivow 自有文件与服务的共享入口，由各产品规则调用。
func axivowTamperReason(command, cwd string) string {
	return shellTamperReason(command, cwd, false)
}

func (a *shellAnalyzer) analyze(command, cwd string, depth int) string {
	command = strings.TrimSpace(command)
	if command == "" || depth > maxShellNestedDepth || a.budget <= 0 {
		return ""
	}
	a.budget -= len(command)
	cmds, ok := parseShellCommands(command)
	if !ok {
		return ""
	}
	return a.analyzeCommands(cmds, cwd, depth)
}

func (a *shellAnalyzer) analyzeCommands(cmds []shellCommand, cwd string, depth int) string {
	cur := strings.TrimSpace(cwd)
	for _, cmd := range cmds {
		if reason := shellRedirectTamperReason(cmd.redirects, cur, a.home, a.checkClaude); reason != "" {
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
			cur = applyCdTarget(args, cur, a.home)
			continue
		}
		if reason := a.analyzeNested(name, args, cur, depth); reason != "" {
			return reason
		}
		if reason := shellCommandTamperReason(name, args, cur, a.home, a.checkClaude); reason != "" {
			return reason
		}
	}
	return ""
}

// analyzeWords analyses an already tokenised command without re-lexing, which
// preserves quoting for arguments handed to xargs and find -exec.
func (a *shellAnalyzer) analyzeWords(words []shellWord, cwd string, depth int) string {
	if len(words) == 0 || depth > maxShellNestedDepth || a.budget <= 0 {
		return ""
	}
	a.budget -= shellWordsBytes(words)
	return a.analyzeCommands([]shellCommand{{words: words}}, cwd, depth)
}

// analyzeNested recurses into one layer of command wrappers. Only wrappers with
// a well-defined script or command argument are followed; anything else keeps
// the outer analysis and fails open.
func (a *shellAnalyzer) analyzeNested(name string, args []shellWord, cwd string, depth int) string {
	switch name {
	case "sh", "bash", "zsh", "dash":
		if script, ok := shellCommandScriptArg(args); ok {
			return a.analyze(script, cwd, depth+1)
		}
	case "eval":
		if script := shellWordsJoin(args); strings.TrimSpace(script) != "" {
			return a.analyze(script, cwd, depth+1)
		}
	case "xargs":
		if nested := shellXargsCommand(args); len(nested) > 0 {
			return a.analyzeWords(nested, cwd, depth+1)
		}
	case "find":
		return a.analyzeFindExec(args, cwd, depth)
	}
	return ""
}

// shellCommandScriptArg 返回 sh/bash/zsh/dash 的 -c 脚本。组合短选项（-lc、
// -ec）同样携带 c，必须识别，否则加一个无关 flag 就能绕过。
func shellCommandScriptArg(args []shellWord) (string, bool) {
	for i, w := range args {
		text := w.text
		if !strings.HasPrefix(text, "-") || strings.HasPrefix(text, "--") || text == "-" {
			continue
		}
		// `bash -c'cmd'` / `bash -lc'cmd'` 把脚本拼在同一 token 里；先处理
		// 这种紧邻形态，再回退到下一个参数。
		if c := strings.IndexByte(text[1:], 'c'); c >= 0 {
			if c+2 < len(text) {
				return text[c+2:], true
			}
			if i+1 < len(args) {
				return args[i+1].text, true
			}
		}
	}
	return "", false
}

func shellWordsJoin(words []shellWord) string {
	parts := make([]string, len(words))
	for i, w := range words {
		parts[i] = w.text
	}
	return strings.Join(parts, " ")
}

func shellWordsBytes(words []shellWord) int {
	total := 0
	for _, w := range words {
		total += len(w.text)
	}
	return total
}

// shellXargsCommand skips xargs' own options and returns the command it runs.
func shellXargsCommand(args []shellWord) []shellWord {
	i := 0
	for i < len(args) {
		text := args[i].text
		if text == "--" {
			i++
			break
		}
		if text == "-" || !strings.HasPrefix(text, "-") {
			break
		}
		if xargsFlagTakesValue(text) {
			i += 2
			continue
		}
		i++
	}
	if i >= len(args) {
		return nil
	}
	return args[i:]
}

func xargsFlagTakesValue(flag string) bool {
	switch flag {
	case "-n", "--max-args", "-I", "--replace", "-L", "--max-lines",
		"-P", "--max-procs", "-s", "--max-chars", "-E", "--eof",
		"-a", "--arg-file", "-d", "--delimiter":
		return true
	}
	return false
}

// analyzeFindExec analyses the command of `find ... -exec <cmd> ... ;` /
// `-exec ... +`. `{}` is replaced with each static find root so
// `find ~/.axivow -exec rm -rf {} \;` resolves to the protected path.
func (a *shellAnalyzer) analyzeFindExec(args []shellWord, cwd string, depth int) string {
	var roots []shellWord
	for _, w := range args {
		if strings.HasPrefix(w.text, "-") || w.text == "!" || w.text == "(" || w.text == ")" {
			break
		}
		roots = append(roots, w)
	}
	rootPaths := make([]string, 0, len(roots))
	for _, w := range roots {
		if target := resolveShellTarget(w, cwd, a.home); target.path != "" && !target.glob {
			rootPaths = append(rootPaths, target.path)
		}
	}
	for i := 0; i < len(args); i++ {
		switch args[i].text {
		case "-exec", "-execdir", "-ok", "-okdir":
		default:
			continue
		}
		var nested []shellWord
		j := i + 1
		for j < len(args) && args[j].text != ";" && args[j].text != "+" {
			nested = append(nested, args[j])
			j++
		}
		if len(nested) > 0 {
			if len(rootPaths) == 0 {
				if reason := a.analyzeWords(nested, cwd, depth+1); reason != "" {
					return reason
				}
			} else {
				for _, root := range rootPaths {
					if reason := a.analyzeWords(replaceFindPlaceholders(nested, root), cwd, depth+1); reason != "" {
						return reason
					}
				}
			}
		}
		i = j
	}
	return ""
}

func replaceFindPlaceholders(words []shellWord, root string) []shellWord {
	out := make([]shellWord, len(words))
	for i, w := range words {
		if strings.Contains(w.text, "{}") {
			w.text = strings.ReplaceAll(w.text, "{}", root)
		}
		out[i] = w
	}
	return out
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
