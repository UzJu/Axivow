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

// shellSegments 按 ; | & ( ) 与换行切分 token 流，返回每个简单命令的词。
func shellSegments(tokens []string) [][]string {
	var segments [][]string
	current := []string{}
	flush := func() {
		if len(current) > 0 {
			segments = append(segments, current)
			current = nil
		}
	}
	for _, token := range tokens {
		switch token {
		case ";", "|", "&", "(", ")":
			flush()
		default:
			current = append(current, token)
		}
	}
	flush()
	return segments
}

// commandStart 返回片段中实际命令词的下标，跳过环境变量赋值、sudo 与常见
// 包装命令。找不到时返回 -1。
func commandStart(segment []string) int {
	index := 0
	for index < len(segment) {
		token := segment[index]
		if isEnvAssignment(token) {
			index++
			continue
		}
		switch token {
		case "sudo", "env", "command", "nohup", "time", "exec":
			index++
			// 跳过 sudo/env 的短选项与其参数（如 sudo -u root）。
			for index < len(segment) && strings.HasPrefix(segment[index], "-") {
				index++
				if index < len(segment) && !strings.HasPrefix(segment[index], "-") {
					index++
				}
			}
			continue
		default:
			return index
		}
	}
	return -1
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
