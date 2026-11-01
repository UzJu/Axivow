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
	fromModel string
	toModel   string
	injection []string
	coverage  []runtime.FieldCoverage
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
		f.injection = collectStrings(value, f.injection, &budget)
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

// collectStrings 递归收集 JSON 值中的字符串，带总字节上限。map 键排序保证
// 输出顺序确定。
func collectStrings(value any, out []string, budget *int) []string {
	if *budget <= 0 {
		return out
	}
	switch typed := value.(type) {
	case string:
		if typed == "" {
			return out
		}
		if len(typed) > *budget {
			typed = typed[:*budget]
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
			out = collectStrings(typed[key], out, budget)
		}
		return out
	case []any:
		for _, item := range typed {
			out = collectStrings(item, out, budget)
		}
		return out
	default:
		return out
	}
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
