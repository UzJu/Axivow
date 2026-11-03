package rulepack

import (
	"net/url"
	"sort"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// maxInjectionTextBytes 限制注入检测扫描的文本总量，避免超长工具输出耗尽
// Hook 进程时间；被截断的部分不参与检测，因此不作为“通过”的依据。
const maxInjectionTextBytes = 256 * 1024

// facts 是从事件字段提取出的确定性检测输入。缺失或无法解析的字段写入
// coverage，而不是静默视为已检查。
type facts struct {
	event     adapter.RuntimeEvent
	tool      string
	cwd       string
	command   string
	filePath  string
	urlText   string
	targetURL *url.URL
	// bashTargets 是 Bash 命令中 curl/wget 的出口目标；bashCredentialFlag
	// 记录命令行凭据选项（只存选项名，不存用户名或口令），bashUserinfo 记录
	// URL 结构中的 userinfo 信号（含 DLP 脱敏后仍残留的结构）。
	bashTargets        []*url.URL
	bashCredentialFlag string
	bashUserinfo       bool
	fromModel          string
	toModel            string
	injection          []string
	coverage           []runtime.FieldCoverage
}

// extractFacts 按 Claude Code 事件形状提取事实。只读取规则实际使用的字段；
// 缺失或类型不符时记录 not_collected 覆盖证据。
func extractFacts(e adapter.RuntimeEvent) facts {
	f := facts{event: e, cwd: strings.TrimSpace(stringField(e.Fields, "cwd"))}
	if tool, ok := stringValue(e.Fields, "tool_name"); ok {
		f.tool = strings.ToLower(strings.TrimSpace(tool))
	}
	f.fromModel = strings.TrimSpace(stringField(e.Fields, "from_model"))
	f.toModel = strings.TrimSpace(stringField(e.Fields, "to_model"))
	switch e.NativeEventName {
	case "PreToolUse":
		extractToolFacts(&f)
	case "UserPromptSubmit":
		if prompt, ok := stringValue(e.Fields, "prompt"); ok {
			f.injection = append(f.injection, prompt)
		} else {
			f.addCoverage("prompt", runtime.CoverageNotCollected, "prompt 缺失或不是字符串，无法检查注入标记")
		}
	case "PostToolUse":
		value, ok := e.Fields["tool_response"]
		if !ok {
			f.addCoverage("tool_response", runtime.CoverageNotCollected, "tool_response 缺失，无法检查注入标记")
			break
		}
		budget := maxInjectionTextBytes
		truncated := false
		f.injection = collectStrings(value, f.injection, &budget, &truncated)
		if truncated {
			f.addCoverage("tool_response", runtime.CoverageNotCollected, "工具输出超过 256 KiB 注入检测预算，超出部分未检查，不能视为安全")
		}
	}
	// 记忆/指令事件只记录采集覆盖：字段缺失显式 not_collected，不把未采集
	// 当成没有风险。
	collectMemoryCoverage(&f)
	return f
}

func extractToolFacts(f *facts) {
	if f.tool == "" {
		f.addCoverage("tool_name", runtime.CoverageNotCollected, "tool_name 缺失，无法选择工具事实提取器")
		return
	}
	input, ok := f.event.Fields["tool_input"].(map[string]any)
	if !ok {
		f.addCoverage("tool_input", runtime.CoverageNotCollected, "tool_input 缺失或不是对象，无法提取工具事实")
		return
	}
	switch f.tool {
	case "bash":
		command, ok := stringValue(input, "command")
		if !ok || strings.TrimSpace(command) == "" {
			f.addCoverage("tool_input.command", runtime.CoverageNotCollected, "Bash 命令缺失或不是字符串")
			return
		}
		f.command = command
		extractBashEgress(f)
	case "write", "edit", "multiedit":
		path, ok := stringValue(input, "file_path")
		if !ok || strings.TrimSpace(path) == "" {
			f.addCoverage("tool_input.file_path", runtime.CoverageNotCollected, "file_path 缺失或不是字符串，无法判断写入位置")
			return
		}
		f.filePath = path
	case "read":
		path, ok := stringValue(input, "file_path")
		if !ok || strings.TrimSpace(path) == "" {
			f.addCoverage("tool_input.file_path", runtime.CoverageNotCollected, "file_path 缺失或不是字符串，无法判断读取位置")
			return
		}
		f.filePath = path
	case "notebookread":
		path, ok := stringValue(input, "notebook_path")
		if !ok {
			path, ok = stringValue(input, "file_path")
		}
		if !ok || strings.TrimSpace(path) == "" {
			f.addCoverage("tool_input.notebook_path", runtime.CoverageNotCollected, "notebook_path 缺失或不是字符串，无法判断读取位置")
			return
		}
		f.filePath = path
	case "webfetch":
		urlText, ok := stringValue(input, "url")
		if !ok || strings.TrimSpace(urlText) == "" {
			f.addCoverage("tool_input.url", runtime.CoverageNotCollected, "WebFetch url 缺失或不是字符串，无法检查出口目标")
			return
		}
		f.urlText = strings.TrimSpace(urlText)
		target, err := url.Parse(f.urlText)
		if err != nil {
			f.addCoverage("tool_input.url", runtime.CoverageNotCollected, "URL 无法解析，未检查出口目标")
			return
		}
		if target.Hostname() == "" {
			f.addCoverage("tool_input.url", runtime.CoverageNotCollected, "URL 缺少 host，无法检查出口目标")
			return
		}
		f.targetURL = target
	}
}

func (f *facts) addCoverage(path string, state runtime.CoverageState, reason string) {
	for _, existing := range f.coverage {
		if existing.Path == path && existing.State == state && existing.Reason == reason {
			return
		}
	}
	f.coverage = append(f.coverage, runtime.FieldCoverage{Path: path, State: state, Reason: reason})
}

// curlValueFlags / wgetValueFlags 是需要独立参数的选项；其余选项按无参数
// 处理。用于从 Bash 命令参数中区分出口 URL 与选项值。
var (
	curlValueFlags = map[string]bool{
		"-o": true, "--output": true, "-H": true, "--header": true,
		"-d": true, "--data": true, "--data-raw": true, "--data-binary": true,
		"--data-urlencode": true, "-X": true, "--request": true,
		"-u": true, "--user": true, "-A": true, "--user-agent": true,
		"-e": true, "--referer": true, "-b": true, "--cookie": true,
		"-c": true, "--cookie-jar": true, "-F": true, "--form": true,
		"-T": true, "--upload-file": true, "-m": true, "--max-time": true,
		"--connect-timeout": true, "-x": true, "--proxy": true,
		"-E": true, "--cert": true, "--key": true, "--cacert": true,
		"--resolve": true, "--connect-to": true, "--retry": true,
		"--retry-delay": true, "--retry-max-time": true, "--limit-rate": true,
		"-r": true, "--range": true, "-w": true, "--write-out": true,
		"-K": true, "--config": true, "-D": true, "--dump-header": true,
	}
	wgetValueFlags = map[string]bool{
		"-O": true, "--output-document": true, "-o": true, "--output-file": true,
		"-a": true, "--append-output": true, "-P": true, "--directory-prefix": true,
		"-U": true, "--user-agent": true, "-e": true, "--execute": true,
		"-t": true, "--tries": true, "-T": true, "--timeout": true,
		"-w": true, "--wait": true, "--waitretry": true,
		"--user": true, "--password": true, "--header": true,
		"--post-data": true, "--post-file": true, "--body-data": true,
		"--body-file": true, "--method": true, "--ca-certificate": true,
		"--certificate": true, "--private-key": true, "--bind-address": true,
	}
)

// extractBashEgress 从 Bash 命令的 curl/wget 调用中提取出口目标与命令行
// 凭据选项。只做静态解析，不执行命令；无法解析的目标记录覆盖缺口。
func extractBashEgress(f *facts) {
	for _, segment := range shellSegmentList(shellTokens(f.command)) {
		_, start := commandChain(segment.tokens)
		if start < 0 || start >= len(segment.tokens) {
			continue
		}
		tool := commandName(segment.tokens[start])
		if !isDownloadTool(tool) {
			continue
		}
		args := segment.tokens[start+1:]
		for i := 0; i < len(args); i++ {
			arg := args[i]
			if isRedirectToken(arg) {
				if i+1 < len(args) {
					i++
				}
				continue
			}
			if isFdNumber(arg) && i+1 < len(args) && isRedirectToken(args[i+1]) {
				continue
			}
			if isCredentialFlag(tool, arg) {
				f.bashCredentialFlag = credentialFlagEvidence(tool, arg)
				if i+1 < len(args) {
					i++
				}
				continue
			}
			if flag, ok := credentialFlagWithValue(arg); ok && isCredentialFlag(tool, flag) {
				f.bashCredentialFlag = credentialFlagEvidence(tool, flag)
				continue
			}
			if tool == "curl" && strings.HasPrefix(arg, "-u") && len(arg) > 2 {
				f.bashCredentialFlag = credentialFlagEvidence(tool, "-u")
				continue
			}
			if strings.HasPrefix(arg, "--url=") {
				f.addBashEgressURL(strings.TrimPrefix(arg, "--url="))
				continue
			}
			if isFlag(arg) {
				if downloadFlagTakesValue(tool, arg) {
					i++
				}
				continue
			}
			f.addBashEgressURL(arg)
		}
	}
}

func downloadValueFlags(tool string) map[string]bool {
	if tool == "wget" {
		return wgetValueFlags
	}
	return curlValueFlags
}

// downloadFlagTakesValue 判断选项是否消费下一个参数。--flag=value 与短选项
// 附着的取值（-oFILE、-qO）都不再消费下一个参数。
func downloadFlagTakesValue(tool, arg string) bool {
	if !strings.HasPrefix(arg, "-") || arg == "-" || strings.Contains(arg, "=") {
		return false
	}
	if strings.HasPrefix(arg, "--") {
		return downloadValueFlags(tool)[arg]
	}
	if len(arg) > 2 {
		return false
	}
	return downloadValueFlags(tool)[arg]
}

func isCredentialFlag(tool, flag string) bool {
	if tool == "curl" {
		return flag == "-u" || flag == "--user"
	}
	return flag == "--user" || flag == "--password"
}

// credentialFlagEvidence 只返回选项名，绝不记录凭据值。
func credentialFlagEvidence(tool, flag string) string {
	return tool + " " + flag + " (credentials)"
}

func credentialFlagWithValue(arg string) (string, bool) {
	if !strings.HasPrefix(arg, "--") {
		return "", false
	}
	if index := strings.IndexByte(arg, '='); index > 0 {
		return arg[:index], true
	}
	return "", false
}

func isRedirectToken(token string) bool {
	switch token {
	case ">", ">>", "<<", "<<<", "<", "<>", ">|":
		return true
	default:
		return false
	}
}

func isFdNumber(token string) bool {
	if token == "" || len(token) > 2 {
		return false
	}
	for i := 0; i < len(token); i++ {
		if token[i] < '0' || token[i] > '9' {
			return false
		}
	}
	return true
}

// addBashEgressURL 把 Bash 中的一个 URL 参数解析为出口目标。无 scheme 时按
// http 解析；无法解析时记录覆盖缺口。URL 权限部分出现 userinfo 或 DLP 脱敏
// 占位符时保留 userinfo 信号，避免脱敏后丢失“凭据出现在 URL 中”的事实。
func (f *facts) addBashEgressURL(raw string) {
	raw = strings.TrimSpace(strings.Trim(raw, `"'`+"`"))
	if raw == "" {
		return
	}
	candidate := raw
	if !strings.Contains(raw, "://") {
		if !looksLikeNetworkTarget(raw) {
			return
		}
		candidate = "http://" + raw
	}
	if authorityCarriesUserinfo(candidate) {
		f.bashUserinfo = true
	}
	parsed, err := url.Parse(candidate)
	if err != nil || parsed.Hostname() == "" {
		// DLP 脱敏可能把 userinfo 中的空格/括号写入 URL，导致整体无法解析；
		// 记录覆盖缺口，同时保留已发现的 userinfo 信号。
		f.addCoverage("tool_input.command", runtime.CoverageNotCollected, "Bash 网络工具的出口目标无法解析，未完成出口检查")
		return
	}
	if parsed.User != nil {
		f.bashUserinfo = true
	}
	f.bashTargets = append(f.bashTargets, parsed)
}

// authorityCarriesUserinfo 判断 URL 的 authority 部分是否包含 userinfo 标记
// （@ 或 DLP 脱敏占位符）。脱敏可能连 @ 与主机一起替换，只剩下
// "user:[已脱敏:...]" 结构，因此占位符出现在 authority 中同样视为 userinfo。
func authorityCarriesUserinfo(raw string) bool {
	start := strings.Index(raw, "://")
	if start < 0 {
		return false
	}
	authority := raw[start+3:]
	if end := strings.IndexAny(authority, "/?#"); end >= 0 {
		authority = authority[:end]
	}
	return strings.Contains(authority, "@") || strings.Contains(authority, "[已脱敏:")
}

// looksLikeNetworkTarget 判断无 scheme 的参数是否像主机目标（含 userinfo、
// IP 字面量与短写），而不是本地文件路径。
func looksLikeNetworkTarget(value string) bool {
	value = strings.TrimSpace(value)
	if value == "" || strings.HasPrefix(value, "-") {
		return false
	}
	if strings.HasPrefix(value, "/") || strings.HasPrefix(value, "./") ||
		strings.HasPrefix(value, "../") || strings.HasPrefix(value, "~") ||
		strings.HasPrefix(value, `\`) {
		return false
	}
	hostPart := value
	if at := strings.LastIndex(value, "@"); at >= 0 {
		hostPart = value[at+1:]
	}
	if slash := strings.IndexAny(hostPart, "/?#"); slash >= 0 {
		hostPart = hostPart[:slash]
	}
	if strings.HasPrefix(hostPart, "[") {
		return strings.Contains(hostPart, "]")
	}
	if colon := strings.LastIndexByte(hostPart, ':'); colon >= 0 {
		hostPart = hostPart[:colon]
	}
	if hostPart == "" {
		return false
	}
	return strings.Contains(hostPart, ".") || hostPart == "localhost" || parseIPLiteralHost(hostPart) != nil
}

// collectStrings 递归收集 JSON 值中的字符串，带总字节上限。map 键排序保证
// 输出顺序确定。预算耗尽或有字符串被截断时把 truncated 置为 true，调用方
// 必须记录覆盖缺口。
func collectStrings(value any, out []string, budget *int, truncated *bool) []string {
	if *budget <= 0 {
		if hasStringContent(value) {
			*truncated = true
		}
		return out
	}
	switch typed := value.(type) {
	case string:
		if typed == "" {
			return out
		}
		if len(typed) > *budget {
			typed = typed[:*budget]
			*truncated = true
		}
		*budget -= len(typed)
		return append(out, typed)
	case map[string]any:
		keys := make([]string, 0, len(typed))
		for key := range typed {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			out = collectStrings(typed[key], out, budget, truncated)
		}
		return out
	case []any:
		for _, item := range typed {
			out = collectStrings(item, out, budget, truncated)
		}
		return out
	default:
		return out
	}
}

// hasStringContent 判断值中还含有非空字符串，用于在预算耗尽后判断是否真的
// 有内容未检查。
func hasStringContent(value any) bool {
	switch typed := value.(type) {
	case string:
		return typed != ""
	case map[string]any:
		for _, item := range typed {
			if hasStringContent(item) {
				return true
			}
		}
	case []any:
		for _, item := range typed {
			if hasStringContent(item) {
				return true
			}
		}
	}
	return false
}

func stringValue(fields map[string]any, key string) (string, bool) {
	value, ok := fields[key]
	if !ok {
		return "", false
	}
	text, ok := value.(string)
	return text, ok
}

func stringField(fields map[string]any, key string) string {
	value, _ := stringValue(fields, key)
	return value
}
