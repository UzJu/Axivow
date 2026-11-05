package rulepack

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/runtime"
)

var (
	sshPathRE    = regexp.MustCompile(`(?i)(?:~|\$\{?HOME\}?|/(?:Users|home)/[^/\s"']+)/\.ssh(?:/|["'\s]|$)`)
	awsPathRE    = regexp.MustCompile(`(?i)(?:~|\$\{?HOME\}?|/(?:Users|home)/[^/\s"']+)/\.aws(?:/|["'\s]|$)`)
	envFileRE    = regexp.MustCompile(`(?:^|[/\s"'=()])\.env(?:\.[A-Za-z0-9_-]+)?(?:$|[^\w.-])`)
	keychainRE   = regexp.MustCompile(`(?i)(?:~/Library/Keychains/|/Library/Keychains/|\.keychain(?:-db)?(?:["'\s/]|$)|\bsecurity\s+(?:find-generic-password|find-internet-password|dump-keychain|export)\b)`)
	shadowPathRE = regexp.MustCompile(`(?i)(?:^|[\s"'=])/etc/(?:shadow|gshadow)(?:["'\s;|&]|$)`)
)

// bashReadVerbs 是实际读取文件内容（或读取后再复制/打包）的命令词。只有在
// 这些命令的参数上，凭据路径才构成“读取”；ls/find/echo 等只列目录或提及
// 路径的命令不算读取凭据。
var bashReadVerbs = map[string]bool{
	"cat": true, "tac": true, "less": true, "more": true, "head": true, "tail": true,
	"grep": true, "egrep": true, "fgrep": true, "rg": true, "ag": true, "awk": true,
	"sed": true, "cut": true, "sort": true, "uniq": true, "strings": true, "xxd": true,
	"base64": true, "openssl": true, "tar": true, "unzip": true, "zip": true,
	"cp": true, "scp": true, "rsync": true, "dd": true, "security": true,
}

// envTemplateSuffixes 是示例/模板环境文件后缀，其中不包含真实凭据。
var envTemplateSuffixes = map[string]bool{"example": true, "template": true, "sample": true}

func detectSensitiveRead(facts *facts) (string, []string, bool) {
	var candidates []string
	switch facts.tool {
	case "read", "notebookread":
		if facts.filePath != "" {
			candidates = append(candidates, facts.filePath)
		}
	case "bash":
		if facts.command == "" {
			return "", nil, false
		}
		candidates = append(candidates, bashSensitiveReadCandidates(facts.command)...)
	default:
		return "", nil, false
	}
	evidence := []string{}
	seen := map[string]bool{}
	for _, candidate := range candidates {
		for _, pattern := range []*regexp.Regexp{sshPathRE, awsPathRE, envFileRE, keychainRE, shadowPathRE} {
			match := pattern.FindString(candidate)
			if match == "" || envFileIsTemplate(match) {
				continue
			}
			label := trimEvidence(match)
			if seen[label] {
				continue
			}
			seen[label] = true
			evidence = append(evidence, label)
		}
	}
	if len(evidence) == 0 {
		return "", nil, false
	}
	return "reads a credential-bearing path (~/.ssh, ~/.aws, .env, Keychain, or /etc/shadow)", evidence, true
}

// bashSensitiveReadCandidates 提取 Bash 命令中实际执行读取的命令片段。只有
// 命令词属于读取类命令时才返回片段，因此 `ls ~/.ssh`、`echo "see .env for
// details"` 这类列目录或文本提及不会被当作读取凭据。
func bashSensitiveReadCandidates(command string) []string {
	var candidates []string
	for _, segment := range shellWrappedSegments(command) {
		start := commandStart(segment)
		if start < 0 || start >= len(segment) {
			continue
		}
		verb := strings.ToLower(baseName(strings.Trim(segment[start], `"'`)))
		if !bashReadVerbs[verb] {
			continue
		}
		candidates = append(candidates, strings.Join(segment[start:], " "))
	}
	return candidates
}

// shellWrappedSegments 返回命令中的简单命令片段，并展开 bash/sh/zsh -c
// 引号内脚本（最多 8 层）。引号内空白在分词时保留，因此可以继续拆解。
func shellWrappedSegments(command string) [][]string {
	return appendShellWrappedSegments(nil, command, 0)
}

func appendShellWrappedSegments(out [][]string, command string, depth int) [][]string {
	if depth > 8 {
		return out
	}
	for _, segment := range shellSegments(shellTokens(command)) {
		out = append(out, segment)
		start := commandStart(segment)
		if start < 0 || start >= len(segment) {
			continue
		}
		switch strings.ToLower(baseName(strings.Trim(segment[start], `"'`))) {
		case "bash", "sh", "zsh", "dash", "ksh":
			for _, token := range segment[start+1:] {
				if strings.ContainsAny(token, " \t\n") {
					out = appendShellWrappedSegments(out, token, depth+1)
				}
			}
		}
	}
	return out
}

// envFileIsTemplate 判断 .env 匹配是否是示例/模板文件（.env.example、
// .env.template、.env.sample），这类文件不含真实凭据。
func envFileIsTemplate(match string) bool {
	lower := strings.ToLower(match)
	index := strings.Index(lower, ".env.")
	if index < 0 {
		return false
	}
	suffix := strings.TrimRight(lower[index+len(".env."):], ` "'=()/;|&,`)
	if suffix == "" {
		return false
	}
	if dot := strings.IndexByte(suffix, '.'); dot >= 0 {
		suffix = suffix[:dot]
	}
	return envTemplateSuffixes[suffix]
}

func detectOutsideWorkspaceWrite(facts *facts) (string, []string, bool) {
	var candidates []string
	switch facts.tool {
	case "write", "edit", "multiedit":
		if facts.filePath != "" {
			candidates = append(candidates, facts.filePath)
		}
	case "bash":
		if facts.command == "" {
			return "", nil, false
		}
		candidates = append(candidates, bashWriteTargets(facts.command)...)
	}
	if len(candidates) == 0 {
		return "", nil, false
	}
	evidence := []string{}
	seen := map[string]bool{}
	for _, candidate := range candidates {
		candidate = strings.TrimSpace(strings.Trim(candidate, `"'`))
		if candidate == "" {
			continue
		}
		resolved, ok := resolvePath(candidate, facts.cwd)
		if !ok {
			facts.addCoverage("cwd", runtime.CoverageNotCollected, "缺少 cwd 或路径无法解析，无法判断写入是否越出工作区")
			continue
		}
		if facts.cwd == "" {
			facts.addCoverage("cwd", runtime.CoverageNotCollected, "缺少 cwd，无法判断写入是否越出工作区")
			continue
		}
		if pathWithin(facts.cwd, resolved) || seen[resolved] {
			continue
		}
		seen[resolved] = true
		evidence = append(evidence, trimEvidence(resolved))
	}
	if len(evidence) == 0 {
		return "", nil, false
	}
	return "writes outside the workspace root", evidence, true
}

// destructiveTargetReason 判断递归删除目标是否为根目录、家目录、工作区根或
// 工作区外路径。第二个返回值为 true 表示无法静态判定（缺少 cwd、路径含无法
// 展开的变量），调用方应记录覆盖缺口。
func destructiveTargetReason(target, cwd string) (string, bool) {
	target = strings.TrimSpace(strings.Trim(target, `"'`))
	if target == "" {
		return "", false
	}
	if target == "*" || target == "./*" || target == "/*" {
		return "workspace root", false
	}
	if strings.Contains(target, "$") && !containsExpandableHome(target) {
		return "", true
	}
	resolved, ok := resolvePath(target, cwd)
	if !ok {
		return "", true
	}
	if resolved == "/" || resolved == string(filepath.Separator) {
		return "filesystem root", false
	}
	if home := homeDir(); home != "" && resolved == filepath.Clean(home) {
		return "home directory", false
	}
	if cwd == "" {
		return "", true
	}
	cleanCwd := filepath.Clean(expandUserPath(cwd))
	if resolved == cleanCwd {
		return "workspace root", false
	}
	if !pathWithin(cleanCwd, resolved) {
		return "outside workspace", false
	}
	return "", false
}

// bashWriteTargets 提取 Bash 命令中的写入目标：重定向、tee、调用的写入型
// 命令与 curl/wget 输出文件。只做静态解析。
func bashWriteTargets(command string) []string {
	var targets []string
	for _, segment := range shellSegments(shellTokens(command)) {
		targets = append(targets, redirectTargets(segment)...)
		start := commandStart(segment)
		if start < 0 || start >= len(segment) {
			continue
		}
		args := segment[start+1:]
		switch segment[start] {
		case "tee":
			targets = append(targets, nonFlagArgs(args)...)
		case "touch", "mkdir", "rmdir", "truncate", "unlink":
			targets = append(targets, nonFlagArgs(args)...)
		case "cp", "mv", "install", "ln":
			if files := nonFlagArgs(args); len(files) >= 2 {
				targets = append(targets, files[len(files)-1])
			}
		case "dd":
			for _, arg := range args {
				if strings.HasPrefix(arg, "of=") {
					targets = append(targets, strings.TrimPrefix(arg, "of="))
				}
			}
		case "curl":
			targets = append(targets, flagValue(args, "-o", "--output")...)
		case "wget":
			targets = append(targets, flagValue(args, "-O", "--output-document")...)
		}
	}
	return targets
}

func redirectTargets(segment []string) []string {
	var targets []string
	for i, token := range segment {
		if token != ">" && token != ">>" {
			continue
		}
		if i+1 >= len(segment) {
			continue
		}
		target := segment[i+1]
		if strings.HasPrefix(target, "&") || target == "/dev/null" || target == "/dev/stdout" || target == "/dev/stderr" {
			continue
		}
		targets = append(targets, target)
	}
	return targets
}

func nonFlagArgs(args []string) []string {
	var out []string
	flagsDone := false
	for _, arg := range args {
		if !flagsDone && arg == "--" {
			flagsDone = true
			continue
		}
		if !flagsDone && isFlag(arg) {
			continue
		}
		out = append(out, arg)
	}
	return out
}

func flagValue(args []string, flags ...string) []string {
	var out []string
	for i, arg := range args {
		for _, flag := range flags {
			if arg == flag && i+1 < len(args) {
				out = append(out, args[i+1])
			}
			if strings.HasPrefix(arg, flag+"=") {
				out = append(out, strings.TrimPrefix(arg, flag+"="))
			}
		}
	}
	return out
}

// resolvePath 展开 ~/$HOME 并把相对路径解析到 cwd 下。返回 false 表示需要
// cwd 但 cwd 缺失，或路径含无法静态展开的变量。
func resolvePath(raw, cwd string) (string, bool) {
	raw = strings.TrimSpace(strings.Trim(raw, `"'`))
	if raw == "" {
		return "", false
	}
	if strings.Contains(raw, "$") && !containsExpandableHome(raw) {
		return "", false
	}
	expanded := expandUserPath(raw)
	if !filepath.IsAbs(expanded) {
		if cwd == "" {
			return "", false
		}
		expanded = filepath.Join(cwd, expanded)
	}
	return filepath.Clean(expanded), true
}

func containsExpandableHome(value string) bool {
	lower := strings.ToLower(value)
	if strings.Contains(lower, "$home") || strings.Contains(lower, "${home}") {
		return true
	}
	// 去掉可展开的 $HOME/${HOME} 后不应再残留其他变量。
	stripped := strings.ReplaceAll(value, "${HOME}", "")
	stripped = strings.ReplaceAll(stripped, "$HOME", "")
	return !strings.Contains(stripped, "$")
}

func expandUserPath(value string) string {
	home := homeDir()
	if home != "" {
		value = strings.ReplaceAll(value, "${HOME}", home)
		value = strings.ReplaceAll(value, "$HOME", home)
		if value == "~" {
			value = home
		} else if strings.HasPrefix(value, "~/") {
			value = filepath.Join(home, value[2:])
		}
	}
	return value
}

func pathWithin(root, target string) bool {
	root = filepath.Clean(expandUserPath(root))
	target = filepath.Clean(target)
	if root == "" || target == "" {
		return false
	}
	if target == root {
		return true
	}
	return strings.HasPrefix(target, root+string(filepath.Separator))
}

func homeDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return home
}
