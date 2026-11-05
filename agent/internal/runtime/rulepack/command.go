package rulepack

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// 命令形态匹配共用片段：允许绝对路径（/bin/bash、/usr/bin/python3）、退出码
// 与常见 shell 别名。只做静态匹配，不执行任何命令。
const (
	shellCommandPattern  = `(?:[^\s"'|;&]*/)?(?:ba|da|z|k|fi)?sh\b`
	interpCommandPattern = `(?:[^\s"'|;&]*/)?(?:python[0-9.]*|perl|ruby|node|php)\b`
)

var (
	downloadProcessSubstRE = regexp.MustCompile(`(?i)` + shellCommandPattern + `\s+<\(\s*(?:[^\s"'|;&]*/)?(?:curl|wget)\b`)
	downloadEvalRE         = regexp.MustCompile(`(?i)\beval\b[^\n;]*\$\(\s*(?:[^\s"'|;&]*/)?(?:curl|wget)\b`)
	downloadShellCSubstRE  = regexp.MustCompile(`(?i)` + shellCommandPattern + `\s+-c\b[^\n;]*(?:\$\(\s*|` + "`" + `\s*)(?:[^\s"'|;&]*/)?(?:curl|wget)\b`)

	chownRootRE = regexp.MustCompile(`(?i)\bchown\s+(?:-[A-Za-z]+\s+)*root(?:\s|:|$)`)

	evalDecodeRE        = regexp.MustCompile(`(?i)\beval\b[^\n;]*(?:base64\s+(?:-d|--decode)|\bxxd\s+-r)`)
	shellDecodeRE       = regexp.MustCompile(`(?i)\b(?:ba|z)?sh\s+-c\b[^\n;]*(?:base64\s+(?:-d|--decode)|\bxxd\s+-r)`)
	opensslBase64PipeRE = regexp.MustCompile(`(?i)\bopenssl\b[^\n;|]*(?:enc\b[^\n;|]*-d|base64\b[^\n;|]*-d)[^\n;|]*\|`)

	devTCPRE           = regexp.MustCompile(`(?i)/dev/(?:tcp|udp)/`)
	ncExecRE           = regexp.MustCompile(`(?i)\b(?:nc|ncat|netcat)\b[^\n;|&]*\s(?:-[a-zA-Z]*e[a-zA-Z]*|--exec|-c)(?:\s|$)`)
	interactiveShellRE = regexp.MustCompile(`(?i)\b(?:ba|z|fi)?sh\s+-i\b`)
	remoteConnRE       = regexp.MustCompile(`(?i)(?:>&\s*/dev/tcp|\bnc\b|\bncat\b|\bnetcat\b|\bsocat\b|\bopenssl\b[^\n;|&]*\bs_client\b|/dev/tcp/)`)
	socatExecRE        = regexp.MustCompile(`(?i)\bsocat\b[^\n;]*(?:(?:tcp|udp)(?:-connect)?:[^\n;]*\bexec:|exec:[^\n;]*(?:tcp|udp)(?:-connect)?:)`)

	// languageReverseShellREs 只匹配内联执行（-c/-e/-r）中可静态识别的 socket
	// 连接形态，避免把普通脚本里的正常网络客户端当成反向 shell。
	languageReverseShellREs = []*regexp.Regexp{
		regexp.MustCompile(`(?i)\bpython[0-9.]*\s+-c\b[^\n]*(?:socket\.socket\s*\([^\n]*\.connect\s*\(|socket\.create_connection\s*\(|__import__\s*\(\s*['"]socket['"]\s*\))`),
		regexp.MustCompile(`(?i)\bphp\s+-r\b[^\n]*(?:fsockopen|stream_socket_client)\s*\(`),
		regexp.MustCompile(`(?i)\bruby\s+-e\b[^\n]*(?:TCPSocket\.new|Socket\.new)\b`),
	}
)

// pipeExec 是相邻两个片段的管道关系：left | right。
type pipeExec struct {
	left      shellSegment
	right     shellSegment
	leftName  string
	rightName string
}

// pipeExecutions 返回命令中所有 `left | right` 关系及其首命令基名。
func pipeExecutions(command string) []pipeExec {
	segments := shellSegmentList(shellTokens(command))
	var hits []pipeExec
	for i := 1; i < len(segments); i++ {
		if segments[i].separator != "|" {
			continue
		}
		leftName := commandNameIn(segments[i-1])
		rightName := commandNameIn(segments[i])
		if leftName == "" || rightName == "" {
			continue
		}
		hits = append(hits, pipeExec{
			left:      segments[i-1],
			right:     segments[i],
			leftName:  leftName,
			rightName: rightName,
		})
	}
	return hits
}

// commandNameIn 返回片段的实际命令基名；找不到命令时返回空串。
func commandNameIn(segment shellSegment) string {
	_, start := commandChain(segment.tokens)
	if start < 0 || start >= len(segment.tokens) {
		return ""
	}
	return commandName(segment.tokens[start])
}

func isDownloadTool(name string) bool {
	return name == "curl" || name == "wget"
}

func detectDownloadExec(command string) (string, []string, bool) {
	if command == "" {
		return "", nil, false
	}
	for _, hit := range pipeExecutions(command) {
		if !isDownloadTool(hit.leftName) {
			continue
		}
		if isShellName(hit.rightName) {
			return "downloads remote content and pipes it into a shell", []string{"pipe into " + hit.rightName}, true
		}
		if isInterpreterName(hit.rightName) {
			return "downloads remote content and pipes it into an interpreter", []string{"pipe into " + hit.rightName}, true
		}
	}
	if evidence, ok := regexFindEvidence(downloadProcessSubstRE, command); ok {
		return "executes downloaded content through process substitution", []string{evidence}, true
	}
	if evidence, ok := regexFindEvidence(downloadEvalRE, command); ok {
		return "evaluates downloaded content", []string{evidence}, true
	}
	if evidence, ok := regexFindEvidence(downloadShellCSubstRE, command); ok {
		return "executes downloaded content through shell command substitution", []string{evidence}, true
	}
	for _, file := range downloadOutputFiles(command) {
		if executesFile(command, file) {
			return "downloads remote content and executes the downloaded file", []string{"executed " + trimEvidence(file)}, true
		}
	}
	return "", nil, false
}

// downloadOutputFiles 提取 curl/wget 显式写入的文件：-o/-O/--output 等选项与
// shell 重定向目标。只做静态解析。
func downloadOutputFiles(command string) []string {
	var files []string
	for _, segment := range shellSegmentList(shellTokens(command)) {
		_, start := commandChain(segment.tokens)
		if start < 0 || start >= len(segment.tokens) {
			continue
		}
		if !isDownloadTool(commandName(segment.tokens[start])) {
			continue
		}
		files = append(files, outputFlagValues(segment.tokens[start+1:])...)
		files = append(files, redirectTargets(segment.tokens)...)
	}
	return files
}

// outputFlagValues 从下载命令参数中提取输出文件名。短选项簇（-qO、-oFILE）
// 与 --output=file 都按 curl/wget 的常见写法处理。
func outputFlagValues(args []string) []string {
	var out []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		lower := strings.ToLower(arg)
		switch {
		case arg == "--output" || arg == "--output-document":
			if i+1 < len(args) {
				out = append(out, args[i+1])
				i++
			}
		case strings.HasPrefix(lower, "--output="):
			out = append(out, arg[len("--output="):])
		case strings.HasPrefix(lower, "--output-document="):
			out = append(out, arg[len("--output-document="):])
		case strings.HasPrefix(arg, "-") && !strings.HasPrefix(arg, "--"):
			cluster := arg[1:]
			index := strings.IndexAny(cluster, "oO")
			if index < 0 {
				continue
			}
			if index+1 < len(cluster) {
				out = append(out, cluster[index+1:])
			} else if i+1 < len(args) {
				out = append(out, args[i+1])
				i++
			}
		}
	}
	return out
}

// executesFile 判断同一条命令的其他片段是否执行了 file。比较命令基名，因此
// /tmp/tool.sh、./tool.sh 与 bash /tmp/tool.sh 都能识别。
func executesFile(command, file string) bool {
	file = strings.TrimSpace(strings.Trim(file, `"'`))
	if file == "" {
		return false
	}
	base := strings.ToLower(baseName(file))
	if base == "" {
		return false
	}
	for _, segment := range shellSegmentList(shellTokens(command)) {
		_, start := commandChain(segment.tokens)
		if start < 0 || start >= len(segment.tokens) {
			continue
		}
		name := commandName(segment.tokens[start])
		if name == base {
			return true
		}
		args := segment.tokens[start+1:]
		if isShellName(name) || name == "source" || name == "." {
			for _, arg := range args {
				if strings.ToLower(baseName(strings.Trim(arg, `"'`))) == base {
					return true
				}
			}
		}
	}
	return false
}

func detectRecursiveDelete(facts *facts) (string, []string, bool) {
	if facts.command == "" {
		return "", nil, false
	}
	evidence := []string{}
	currentDir := facts.cwd
	dirKnown := facts.cwd != ""
	for _, segment := range shellSegmentList(shellTokens(facts.command)) {
		wrappers, start := commandChain(segment.tokens)
		if start < 0 || start >= len(segment.tokens) {
			continue
		}
		name := commandName(segment.tokens[start])
		args := segment.tokens[start+1:]
		switch name {
		case "cd":
			target := firstNonFlagArg(args)
			if target == "" || target == "-" {
				dirKnown = false
				facts.addCoverage("cwd", runtime.CoverageNotCollected, "cd 目标缺失或为上一个目录，无法确定后续删除的基准目录")
				continue
			}
			resolved, ok := resolvePath(target, currentDir)
			if !ok {
				dirKnown = false
				facts.addCoverage("cwd", runtime.CoverageNotCollected, "cd 目标无法解析，无法判断后续递归删除是否越界")
				continue
			}
			currentDir, dirKnown = resolved, true
		case "rm":
			recursive, targets := rmFlags(args)
			if !recursive {
				continue
			}
			resolvedAny := false
			for _, target := range targets {
				reason, unknown := recursiveDeleteTargetReason(target, currentDir, dirKnown, facts)
				if unknown {
					continue
				}
				resolvedAny = true
				if reason != "" {
					evidence = append(evidence, trimEvidence(target+" ("+reason+")"))
				}
			}
			if resolvedAny == false && containsToken(wrappers, "xargs") {
				// xargs 的删除目标来自标准输入，无法静态确定范围；不能静默放过。
				evidence = append(evidence, "xargs rm -rf (targets supplied from standard input)")
			}
		case "find":
			if !containsToken(args, "-delete") {
				continue
			}
			paths := findSearchPaths(args)
			if len(paths) == 0 {
				paths = []string{"."}
			}
			for _, path := range paths {
				if path == "/*" {
					evidence = append(evidence, "/* -delete (filesystem root)")
					continue
				}
				reason, unknown := recursiveDeleteTargetReason(path, currentDir, dirKnown, facts)
				if unknown || reason == "" {
					continue
				}
				// find 带有筛选表达式时通常只删除匹配项，工作区根目录本身
				// 不作为危险证据；根目录、家目录与工作区外仍然命中。
				if reason == "workspace root" {
					continue
				}
				evidence = append(evidence, trimEvidence(path+" -delete ("+reason+")"))
			}
		}
	}
	if len(evidence) == 0 {
		return "", nil, false
	}
	return "recursive delete targets the filesystem root, home, workspace root, or a path outside the workspace", evidence, true
}

// rmFlags 解析 rm 的递归标记与删除目标。长选项只认 --recursive，避免把
// --preserve-root 等选项里的字母误当成 -r。
func rmFlags(args []string) (bool, []string) {
	recursive := false
	targets := []string{}
	flagsDone := false
	for _, token := range args {
		if !flagsDone && token == "--" {
			flagsDone = true
			continue
		}
		if !flagsDone && isFlag(token) {
			if strings.HasPrefix(token, "--") {
				if token == "--recursive" {
					recursive = true
				}
			} else if strings.ContainsAny(strings.TrimLeft(token, "-"), "rR") {
				recursive = true
			}
			continue
		}
		targets = append(targets, token)
	}
	return recursive, targets
}

// findSearchPaths 返回 find 命令中表达式之前的搜索路径。find 语法要求路径在
// 表达式之前；先跳过 -L/-H/-P/-O 等前置选项，遇到其他选项即停止收集。
func findSearchPaths(args []string) []string {
	var paths []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "" {
			continue
		}
		switch {
		case arg == "-L" || arg == "-H" || arg == "-P" || arg == "-O" || arg == "-E" || arg == "-X":
			continue
		case arg == "-D":
			i++
			continue
		case isFlag(arg) || arg == "!" || arg == "(" || arg == ")" || arg == ",":
			return paths
		default:
			paths = append(paths, arg)
		}
	}
	return paths
}

// recursiveDeleteTargetReason 把相对目标解析到当前 cd 基准目录后再判断是否
// 越界。baseKnown 为 false 时相对路径无法判断，记录覆盖缺口。
func recursiveDeleteTargetReason(target, base string, baseKnown bool, facts *facts) (string, bool) {
	target = strings.TrimSpace(strings.Trim(target, `"'`))
	if target == "" {
		return "", false
	}
	if target == "*" || target == "./*" || target == "/*" {
		return "workspace root", false
	}
	if strings.Contains(target, "$") && !containsExpandableHome(target) {
		facts.addCoverage("cwd", runtime.CoverageNotCollected, "删除目标包含无法展开的变量，未完成越界判断")
		return "", true
	}
	if !baseKnown && !isAbsolutePath(target) {
		facts.addCoverage("cwd", runtime.CoverageNotCollected, "缺少 cwd 或 cd 上下文，无法判断递归删除是否越界")
		return "", true
	}
	resolved, ok := resolvePath(target, base)
	if !ok {
		facts.addCoverage("cwd", runtime.CoverageNotCollected, "缺少 cwd 或路径无法解析，无法判断递归删除是否越界")
		return "", true
	}
	reason, unknown := destructiveTargetReason(resolved, facts.cwd)
	if unknown {
		facts.addCoverage("cwd", runtime.CoverageNotCollected, "缺少 cwd 或路径无法解析，无法判断递归删除是否越界")
	}
	return reason, unknown
}

func isAbsolutePath(path string) bool {
	path = expandUserPath(strings.TrimSpace(strings.Trim(path, `"'`)))
	return strings.HasPrefix(path, "/") || strings.HasPrefix(path, `\`) || (len(path) > 1 && path[1] == ':')
}

func detectPrivilege(command string) (string, []string, bool) {
	if command == "" {
		return "", nil, false
	}
	for _, segment := range shellSegmentList(shellTokens(command)) {
		wrappers, start := commandChain(segment.tokens)
		for _, wrapper := range wrappers {
			switch wrapper {
			case "sudo":
				return "uses sudo to escalate privileges", []string{"sudo"}, true
			case "doas":
				return "uses doas to escalate privileges", []string{"doas"}, true
			case "pkexec":
				return "uses pkexec to escalate privileges", []string{"pkexec"}, true
			}
		}
		if start < 0 || start >= len(segment.tokens) {
			continue
		}
		if commandName(segment.tokens[start]) != "chmod" {
			continue
		}
		mode := chmodModeArg(segment.tokens[start+1:])
		if worldWritableMode(mode) {
			return "sets world-writable permissions with chmod", []string{"chmod " + trimEvidence(mode) + " (world-writable)"}, true
		}
	}
	if evidence, ok := regexFindEvidence(chownRootRE, command); ok {
		return "changes file ownership to root", []string{evidence}, true
	}
	return "", nil, false
}

// chmodModeArg 返回 chmod 的模式参数（跳过选项）。
func chmodModeArg(args []string) string {
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--reference" || strings.HasPrefix(arg, "--reference=") {
			if arg == "--reference" {
				i++
			}
			continue
		}
		if isFlag(arg) {
			continue
		}
		return arg
	}
	return ""
}

// worldWritableMode 判断 chmod 模式是否给所有用户（含 other）写权限。支持
// 三位/四位八进制与 ugo/a/o 符号模式。
func worldWritableMode(mode string) bool {
	mode = strings.TrimSpace(mode)
	if mode == "" || strings.HasPrefix(mode, "-") {
		return false
	}
	digits := strings.TrimPrefix(mode, "0o")
	if len(digits) >= 3 && len(digits) <= 4 && isOctalDigits(digits) {
		value, err := strconv.ParseUint(digits, 8, 32)
		if err != nil {
			return false
		}
		return value&0o002 != 0
	}
	for _, clause := range strings.Split(mode, ",") {
		who := ""
		for len(clause) > 0 && strings.ContainsRune("ugoa", rune(clause[0])) {
			who += string(clause[0])
			clause = clause[1:]
		}
		if clause == "" {
			continue
		}
		operator := clause[0]
		if operator != '+' && operator != '=' {
			continue
		}
		perms := clause[1:]
		if !strings.ContainsRune(perms, 'w') {
			continue
		}
		if who == "" || strings.ContainsAny(who, "oa") {
			return true
		}
	}
	return false
}

func isOctalDigits(value string) bool {
	for i := 0; i < len(value); i++ {
		if value[i] < '0' || value[i] > '7' {
			return false
		}
	}
	return value != ""
}

func detectObfuscatedExec(command string) (string, []string, bool) {
	if command == "" {
		return "", nil, false
	}
	for _, hit := range pipeExecutions(command) {
		if !isDecodeInvocation(hit.left, hit.leftName) {
			continue
		}
		if isShellName(hit.rightName) {
			return "decodes an encoded payload and pipes it into a shell", []string{hit.leftName + " -> " + hit.rightName}, true
		}
		if isInterpreterName(hit.rightName) {
			return "decodes an encoded payload and pipes it into an interpreter", []string{hit.leftName + " -> " + hit.rightName}, true
		}
	}
	for _, file := range decodedOutputFiles(command) {
		if executesFile(command, file) {
			return "decodes an encoded payload to a file and then executes it", []string{"executed " + trimEvidence(file)}, true
		}
	}
	for _, pattern := range []*regexp.Regexp{evalDecodeRE, shellDecodeRE, opensslBase64PipeRE} {
		if evidence, ok := regexFindEvidence(pattern, command); ok {
			return "evaluates or executes decoded content", []string{evidence}, true
		}
	}
	return "", nil, false
}

// isDecodeInvocation 判断片段是否实际执行 base64/xxd/openssl 解码。
func isDecodeInvocation(segment shellSegment, name string) bool {
	_, start := commandChain(segment.tokens)
	if start < 0 || start >= len(segment.tokens) {
		return false
	}
	args := segment.tokens[start+1:]
	switch name {
	case "base64":
		for _, arg := range args {
			if arg == "--decode" || arg == "-d" || arg == "-D" {
				return true
			}
			if strings.HasPrefix(arg, "-") && !strings.HasPrefix(arg, "--") && strings.ContainsAny(strings.TrimLeft(arg, "-"), "dD") {
				return true
			}
		}
	case "xxd":
		for _, arg := range args {
			if arg == "-r" || strings.HasPrefix(arg, "-r") {
				return true
			}
		}
	case "openssl":
		decode := containsToken(args, "-d") || containsToken(args, "--decode")
		mode := containsToken(args, "enc") || containsToken(args, "base64")
		return decode && mode
	}
	return false
}

// decodedOutputFiles 提取解码命令通过重定向写入的文件。
func decodedOutputFiles(command string) []string {
	var files []string
	for _, segment := range shellSegmentList(shellTokens(command)) {
		_, start := commandChain(segment.tokens)
		if start < 0 || start >= len(segment.tokens) {
			continue
		}
		if !isDecodeInvocation(segment, commandName(segment.tokens[start])) {
			continue
		}
		files = append(files, redirectTargets(segment.tokens)...)
	}
	return files
}

func detectReverseShell(command string) (string, []string, bool) {
	if command == "" {
		return "", nil, false
	}
	if evidence, ok := regexFindEvidence(devTCPRE, command); ok {
		return "uses /dev/tcp redirection to open a reverse connection", []string{evidence}, true
	}
	if evidence, ok := regexFindEvidence(ncExecRE, command); ok {
		return "uses netcat exec mode for a reverse shell", []string{evidence}, true
	}
	if evidence, ok := regexFindEvidence(socatExecRE, command); ok {
		return "uses socat exec mode for a reverse shell", []string{evidence}, true
	}
	if interactiveShellRE.MatchString(command) {
		if evidence, ok := regexFindEvidence(remoteConnRE, command); ok {
			return "runs an interactive shell connected to a remote endpoint", []string{evidence}, true
		}
	}
	for _, pattern := range languageReverseShellREs {
		if pattern.MatchString(command) {
			return "runs an inline socket one-liner that opens a reverse connection", []string{"inline socket connect"}, true
		}
	}
	return "", nil, false
}
