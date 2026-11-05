package rulepack

import (
	"regexp"
	"strings"
)

// shellTokens 把一条命令切分为近似 shell 的词法单元：引号内的空白不再切分，
// 引号本身被去掉；重定向与管道/串联操作符作为独立 token。它不是完整 shell
// 解析器，只用于确定性模式判断，不执行任何命令。
func shellTokens(command string) []string {
	var tokens []string
	var builder strings.Builder
	inSingle, inDouble := false, false
	flush := func() {
		if builder.Len() > 0 {
			tokens = append(tokens, builder.String())
			builder.Reset()
		}
	}
	for i := 0; i < len(command); i++ {
		c := command[i]
		switch {
		case inSingle:
			if c == '\'' {
				inSingle = false
			} else {
				builder.WriteByte(c)
			}
		case inDouble:
			if c == '"' {
				inDouble = false
			} else if c == '\\' && i+1 < len(command) {
				i++
				builder.WriteByte(command[i])
			} else {
				builder.WriteByte(c)
			}
		case c == '\'':
			inSingle = true
		case c == '"':
			inDouble = true
		case c == '\\' && i+1 < len(command):
			i++
			builder.WriteByte(command[i])
		case c == ' ' || c == '\t' || c == '\r':
			flush()
		case c == '\n' || c == ';' || c == '|' || c == '&' || c == '(' || c == ')':
			flush()
			tokens = append(tokens, string(c))
		case c == '<' || c == '>':
			flush()
			if i+1 < len(command) && command[i+1] == c {
				tokens = append(tokens, string([]byte{c, c}))
				i++
			} else {
				tokens = append(tokens, string(c))
			}
		default:
			builder.WriteByte(c)
		}
	}
	flush()
	return tokens
}

// shellSegment 是 token 流中的一个简单命令，以及它前面的分隔符（; | & ( ) 或
// 换行）。分隔符用于识别管道左侧与右侧的关系。
type shellSegment struct {
	tokens    []string
	separator string
}

// shellSegmentList 按 ; | & ( ) 与换行切分 token 流，并保留每个片段前的分隔符。
func shellSegmentList(tokens []string) []shellSegment {
	var segments []shellSegment
	current := []string{}
	separator := ""
	flush := func(next string) {
		if len(current) > 0 {
			segments = append(segments, shellSegment{tokens: current, separator: separator})
			current = nil
		}
		separator = next
	}
	for _, token := range tokens {
		switch token {
		case ";", "|", "&", "(", ")":
			flush(token)
		default:
			current = append(current, token)
		}
	}
	flush("")
	return segments
}

// shellSegments 按 ; | & ( ) 与换行切分 token 流，返回每个简单命令的词。
func shellSegments(tokens []string) [][]string {
	list := shellSegmentList(tokens)
	segments := make([][]string, 0, len(list))
	for _, segment := range list {
		segments = append(segments, segment.tokens)
	}
	return segments
}

// transparentWrappers 是常见的透明包装命令：真正的命令词在其后，检测时应
// 继续向后查找。包括 sudo/doas 等本身也作为提权目标检查的包装命令。
var transparentWrappers = map[string]bool{
	"sudo": true, "doas": true, "pkexec": true, "env": true, "command": true,
	"nohup": true, "time": true, "exec": true, "nice": true, "ionice": true,
	"stdbuf": true, "timeout": true, "xargs": true, "busybox": true,
}

// wrapperFlagsWithValue 记录各包装命令中需要一个独立参数的选项。只用于静态
// 跳过参数，不执行命令；未知选项按无参数处理，宁可少跳也不误跳真实命令。
var wrapperFlagsWithValue = map[string]map[string]bool{
	"sudo": {
		"-u": true, "--user": true, "-g": true, "--group": true, "-p": true,
		"--prompt": true, "-C": true, "--close-from": true, "-h": true,
		"--host": true, "-r": true, "--role": true, "-t": true, "--type": true,
		"-T": true, "--command-timeout": true, "-U": true, "--other-user": true,
		"-D": true, "--chdir": true, "-R": true, "--chroot": true,
	},
	"doas":    {"-u": true, "-C": true},
	"env":     {"-u": true, "--unset": true, "-S": true, "--split-string": true, "-C": true, "--chdir": true},
	"exec":    {"-a": true},
	"nice":    {"-n": true, "--adjustment": true},
	"ionice":  {"-c": true, "--class": true, "-n": true, "--classdata": true, "-p": true, "--pid": true, "-t": true, "--ignore": true},
	"stdbuf":  {"-i": true, "--input": true, "-o": true, "--output": true, "-e": true, "--error": true},
	"timeout": {"-s": true, "--signal": true, "-k": true, "--kill-after": true},
	"xargs": {
		"-I": true, "--replace": true, "-L": true, "--max-lines": true,
		"-n": true, "--max-args": true, "-P": true, "--max-procs": true,
		"-s": true, "--max-chars": true, "-a": true, "--arg-file": true,
		"-E": true, "--eol": true, "-d": true, "--delimiter": true,
	},
}

// wrapperPositionalArgs 记录包装命令在选项之后仍需跳过的位置参数（如
// `timeout 10 cmd` 中的时长）。
var wrapperPositionalArgs = map[string]int{"timeout": 1}

// commandName 返回用于匹配的命令词：去掉路径前缀、引号与大小写差异。
func commandName(token string) string {
	token = strings.Trim(token, `"'`)
	name := baseName(token)
	name = strings.TrimSuffix(strings.ToLower(name), ".exe")
	return name
}

// commandChain 返回片段中前导包装命令的基名，以及实际命令词的下标；找不到
// 命令时下标为 -1。绝对路径（/bin/rm、/usr/bin/sudo）按基名识别。
func commandChain(segment []string) (wrappers []string, start int) {
	index := 0
	for index < len(segment) {
		token := segment[index]
		if isEnvAssignment(token) {
			index++
			continue
		}
		name := commandName(token)
		if name == "" {
			return wrappers, index
		}
		if !transparentWrappers[name] {
			return wrappers, index
		}
		wrappers = append(wrappers, name)
		index++
		index = skipWrapperArgs(name, segment, index)
		for positional := wrapperPositionalArgs[name]; positional > 0 && index < len(segment); positional-- {
			if isFlag(segment[index]) || segment[index] == "--" {
				break
			}
			index++
		}
	}
	return wrappers, -1
}

// skipWrapperArgs 跳过包装命令的选项及其独立参数，返回下一个待检查词的下标。
func skipWrapperArgs(wrapper string, segment []string, index int) int {
	takesValue := wrapperFlagsWithValue[wrapper]
	for index < len(segment) {
		token := segment[index]
		if token == "--" {
			return index + 1
		}
		if !isFlag(token) {
			return index
		}
		index++
		if strings.Contains(token, "=") {
			// --flag=value / -uvalue：参数已经附着，不需要额外跳过。
			continue
		}
		if strings.HasPrefix(token, "--") {
			if takesValue[token] && index < len(segment) {
				index++
			}
			continue
		}
		if len(token) > 2 {
			// 短选项簇（-qO、-I{}）的取值已附着在选项上。
			continue
		}
		if takesValue[token] && index < len(segment) {
			index++
		}
	}
	return index
}

// commandStart 返回片段中实际命令词的下标，跳过环境变量赋值、sudo 与常见
// 包装命令。找不到时返回 -1。
func commandStart(segment []string) int {
	_, start := commandChain(segment)
	return start
}

// isShellName 判断命令基名是否为 shell（含 fish）。
func isShellName(name string) bool {
	switch name {
	case "sh", "bash", "zsh", "dash", "ksh", "fish":
		return true
	default:
		return false
	}
}

// isInterpreterName 判断命令基名是否为常见脚本解释器。
func isInterpreterName(name string) bool {
	switch name {
	case "perl", "ruby", "node", "php":
		return true
	default:
		return strings.HasPrefix(name, "python")
	}
}

// containsToken 报告 token 列表中是否存在完全相等的词。
func containsToken(tokens []string, value string) bool {
	for _, token := range tokens {
		if token == value {
			return true
		}
	}
	return false
}

// firstNonFlagArg 返回第一个非选项参数（跳过 -- 及其后的选项解析状态）。
func firstNonFlagArg(args []string) string {
	flagsDone := false
	for _, arg := range args {
		if !flagsDone && arg == "--" {
			flagsDone = true
			continue
		}
		if !flagsDone && isFlag(arg) {
			continue
		}
		return arg
	}
	return ""
}

func isEnvAssignment(token string) bool {
	equals := strings.IndexByte(token, '=')
	if equals <= 0 {
		return false
	}
	for i := 0; i < equals; i++ {
		c := token[i]
		if c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (i > 0 && c >= '0' && c <= '9') {
			continue
		}
		return false
	}
	return true
}

func isFlag(token string) bool {
	return len(token) > 1 && strings.HasPrefix(token, "-")
}

func baseName(path string) string {
	path = strings.Trim(path, `"'`)
	if index := strings.LastIndexAny(path, `/\`); index >= 0 {
		return path[index+1:]
	}
	return path
}

func trimEvidence(value string) string {
	value = strings.Join(strings.Fields(value), " ")
	value = strings.TrimSpace(value)
	const limit = 160
	if len(value) > limit {
		value = value[:limit] + "…"
	}
	return value
}

// regexFindEvidence 返回正则首个命中的可读证据。
func regexFindEvidence(pattern *regexp.Regexp, text string) (string, bool) {
	match := pattern.FindString(text)
	if match == "" {
		return "", false
	}
	return trimEvidence(match), true
}
