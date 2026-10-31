package codex

import "strings"

// sensitiveArgNames 是需要脱敏取值的命令行参数片段（按 -/_/. 拆分后的整段匹配）。
var sensitiveArgNames = map[string]bool{
	"token":         true,
	"token_key":     true,
	"key":           true,
	"apikey":        true,
	"secret":        true,
	"password":      true,
	"passwd":        true,
	"pass":          true,
	"auth":          true,
	"authorization": true,
	"credential":    true,
	"credentials":   true,
}

// sensitiveMarkers 用于识别组合式命名（如 apikey、authtoken、accesskey）。
var sensitiveMarkers = []string{
	"apikey", "apitoken", "authtoken", "accesskey", "secretkey", "privatekey", "password", "token", "secret",
}

// redactArgs 把 MCP 启动参数中明显的凭证值替换为 [已脱敏]，例如
// `--token X`、`--api-key=X`、`-k X`、`Authorization: Bearer X`、`API_KEY=X`。
func redactArgs(args []string) (redacted []string, didRedact bool) {
	if len(args) == 0 {
		return nil, false
	}
	out := make([]string, 0, len(args))
	skipNext := false
	for i, arg := range args {
		if skipNext {
			skipNext = false
			out = append(out, "[已脱敏]")
			didRedact = true
			continue
		}
		if value, ok := redactBearer(arg); ok {
			out = append(out, value)
			didRedact = true
			continue
		}
		if value, ok := redactHeaderAssignment(arg); ok {
			out = append(out, value)
			didRedact = true
			continue
		}
		if eq := strings.Index(arg, "="); eq > 0 && !strings.HasPrefix(arg, "-") {
			// ENV=VALUE 形式的参数，如 API_KEY=xxx。
			if containsSensitiveMarker(arg[:eq]) {
				out = append(out, arg[:eq]+"=[已脱敏]")
				didRedact = true
				continue
			}
		}
		if isSensitiveFlag(arg) {
			if eq := strings.Index(arg, "="); eq >= 0 {
				out = append(out, arg[:eq+1]+"[已脱敏]")
				didRedact = true
				continue
			}
			out = append(out, arg)
			if i+1 < len(args) {
				skipNext = true
				didRedact = true
			}
			continue
		}
		out = append(out, arg)
	}
	return out, didRedact
}

func redactBearer(arg string) (string, bool) {
	lower := strings.ToLower(arg)
	idx := strings.Index(lower, "bearer ")
	if idx < 0 {
		return "", false
	}
	if strings.TrimSpace(arg[idx+len("bearer "):]) == "" {
		return "", false
	}
	return arg[:idx] + "Bearer [已脱敏]", true
}

func redactHeaderAssignment(arg string) (string, bool) {
	lower := strings.ToLower(arg)
	for _, name := range []string{"authorization", "proxy-authorization", "x-api-key", "x-auth-token", "api-key"} {
		if !strings.HasPrefix(lower, name) {
			continue
		}
		rest := arg[len(name):]
		if strings.HasPrefix(rest, ":") || strings.HasPrefix(rest, "=") {
			if strings.TrimSpace(rest[1:]) == "" {
				return "", false
			}
			return arg[:len(name)] + string(rest[0]) + " [已脱敏]", true
		}
	}
	return "", false
}

func isSensitiveFlag(arg string) bool {
	if !strings.HasPrefix(arg, "-") || len(arg) < 2 {
		return false
	}
	if arg == "-k" {
		return true
	}
	name := strings.ToLower(strings.TrimLeft(arg, "-"))
	if eq := strings.Index(name, "="); eq >= 0 {
		name = name[:eq]
	}
	parts := strings.FieldsFunc(name, func(r rune) bool {
		return r == '-' || r == '_' || r == '.'
	})
	for _, part := range parts {
		if sensitiveArgNames[part] {
			return true
		}
	}
	return containsSensitiveMarker(name)
}

func containsSensitiveMarker(name string) bool {
	normalized := strings.ToLower(strings.NewReplacer("-", "", "_", "", ".", "").Replace(name))
	for _, marker := range sensitiveMarkers {
		if strings.Contains(normalized, marker) {
			return true
		}
	}
	return false
}
