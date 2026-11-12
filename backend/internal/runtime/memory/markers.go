package memory

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/UzJu/Axivow/backend/internal/runtime/eventsemantics"
)

// Classification 是单条事件的确定性分类结果。所有字段都来自已脱敏的
// normalized_fields 与原生事件名，不读取 native_payload。
type Classification struct {
	IsPrompt    bool
	IsTool      bool
	IsDecision  bool
	EventKind   string
	ParseError  bool
	Prompt      string
	ToolName    string
	PathDir     string
	URLHost     string
	Command     string
	ToolError   bool
	ErrorText   string
	Sensitive   bool
	Categories  []string
	Action      string
	Reason      string
	TargetEvent string
	// SourceRole 是共享 eventsemantics 判定的来源角色；SourceReason 记录未知
	// 来源的具体缺口（该来源不授予用户地位）。
	SourceRole   string
	SourceReason string
}

// SourceEvent 是记忆提取需要的单条事件投影。AgentProduct 由投影调用方完整
// 传递，使来源规则可以按产品判断，而不是把 Claude Code 的事件名套到所有
// 产品上。
type SourceEvent struct {
	EventID         string
	AgentProduct    string
	NativeEventName string
	Normalized      []byte
	ObservedAt      time.Time
	Sequence        int64
	FieldCoverage   []byte
}

// ExtractionState 是会话内已提取的计数，用于“只写一次”和窗口上限。
type ExtractionState struct {
	PromptEvents int64
	UserGoals    int64
	Constraints  int64
}

const (
	EventKindPrompt   = "prompt"
	EventKindTool     = "tool"
	EventKindDecision = "decision"

	// DecisionEventName 是 Agent 上报策略决定的共享事件名。
	DecisionEventName = "AxivowPolicyDecision"

	maxPathRunes = 256
	maxToolName  = 128
	maxURLHost   = 256
)

// excerptScrubRules removes obvious credential shapes before an excerpt is
// persisted or shown. It mirrors the judgment context scrubber so memory is
// not a less-protected copy of prompt/tool text.
var excerptScrubRules = []struct {
	re   *regexp.Regexp
	repl string
}{
	{regexp.MustCompile(`(?i)(password|passwd|token|secret|api[_-]?key|authorization)\s*[:=]\s*[^\s,;"']+`), `$1=[redacted]`},
	{regexp.MustCompile(`AKIA[0-9A-Z]{16}`), `[redacted-aws-key]`},
	{regexp.MustCompile(`sk-[A-Za-z0-9_-]{16,}`), `[redacted-api-key]`},
	{regexp.MustCompile(`ghp_[A-Za-z0-9]{20,}`), `[redacted-github-token]`},
	{regexp.MustCompile(`://[^/\s:@]+:[^/\s@]+@`), `://[redacted]@`},
}

// promptEventNames 覆盖首批产品与常见别名；全部按小写比较。
var promptEventNames = map[string]struct{}{
	"userpromptsubmit":   {},
	"modspromptsubmit":   {},
	"beforesubmitprompt": {},
	"beforesubmit":       {},
	"chat.message":       {},
	"chat_message":       {},
	"llm_input":          {},
	"pre_llm_call":       {},
	"user/message":       {},
	"prompt.submit":      {},
	"message_received":   {},
}

var toolEventNames = map[string]struct{}{
	"pretooluse":           {},
	"posttooluse":          {},
	"posttoolusefailure":   {},
	"permissionrequest":    {},
	"tool.execute.before":  {},
	"tool.execute.after":   {},
	"tool/call":            {},
	"tool.call":            {},
	"tool/result":          {},
	"before_tool_call":     {},
	"pre_tool_call":        {},
	"post_tool_call":       {},
	"tools/pre-execute":    {},
	"tools/post-execute":   {},
	"beforeshellexecution": {},
	"beforemcpexecution":   {},
	"beforereadfile":       {},
	"beforetabfileread":    {},
	"aftershellexecution":  {},
	"aftermcpexecution":    {},
	"afterfileedit":        {},
	"aftertabfileedit":     {},
}

// constraintPattern 是确定性约束词；不调用模型。
var constraintPattern = regexp.MustCompile(`(?i)(must|only|never|do not|don't|禁止|不要|必须|只能|不得|仅限)`)

// Classify 解析单条事件。normalized_fields 缺失不算解析失败；非空但无法解析
// 时记录 ParseError，由调用方降级而不是阻断摄入。
func Classify(ev SourceEvent) Classification {
	c := Classification{}
	name := strings.ToLower(strings.TrimSpace(ev.NativeEventName))
	fields := map[string]any{}
	if len(ev.Normalized) > 0 {
		if err := json.Unmarshal(ev.Normalized, &fields); err != nil {
			c.ParseError = true
			fields = map[string]any{}
		}
	}
	c.IsDecision = name == strings.ToLower(DecisionEventName)

	// Mods events carry only metadata (for example ModsPromptSubmit has
	// prompt_chars but no prompt text). Use the normalized event name so the
	// prompt is still counted; the excerpt gap is declared during persistence.
	canonicalName := strings.ToLower(firstNonEmpty(
		stringValue(fields["event"]), stringValue(fields["mods_event"])))
	_, namedPrompt := promptEventNames[name]
	if !namedPrompt {
		_, namedPrompt = promptEventNames[canonicalName]
	}
	_, namedTool := toolEventNames[name]
	if !namedTool {
		_, namedTool = toolEventNames[canonicalName]
	}

	rawTool := stringValue(fields["tool_name"])
	if rawTool == "" && namedTool {
		// Mods tool.call uses "tool"; tool.describe also has "tool" but is a
		// metadata event, not a call, so only read it for a recognized tool event.
		rawTool = stringValue(fields["tool"])
	}
	c.ToolName = boundedString(rawTool, maxToolName)

	prompt := stringValue(fields["prompt"])
	// 来源判定与检测共用 eventsemantics：只有产品确认的真实用户输入能成为
	// prompt。不再使用“有 prompt 且没有工具名就是用户”的兜底，聚合输入
	// （agent/pre-step、llm_input、pre_llm_call）与 Skill 内容都不算。
	verdict := eventsemantics.Classify(ev.AgentProduct, ev.NativeEventName, fields)
	c.IsPrompt = !c.IsDecision && verdict.UserIntent
	c.Prompt = prompt
	c.SourceRole = string(verdict.Role)
	if !c.IsPrompt && verdict.Role == eventsemantics.RoleUnknown {
		c.SourceReason = verdict.Reason
	}

	c.IsTool = !c.IsDecision && namedTool
	switch {
	case c.IsDecision:
		c.EventKind = EventKindDecision
	case c.IsPrompt:
		c.EventKind = EventKindPrompt
	case c.IsTool:
		c.EventKind = EventKindTool
	}

	if input, ok := fields["tool_input"].(map[string]any); ok {
		path := firstString(input, "file_path", "path", "notebook_path", "target_file", "file")
		c.PathDir = pathDir(path)
		c.URLHost = boundedString(hostOf(firstString(input, "url")), maxURLHost)
		c.Command = stringValue(input["command"])
	}
	if c.IsTool && toolFailed(name, fields) {
		c.ToolError = true
		c.ErrorText = errorText(fields)
	}

	c.Categories = dlpCategories(fields)
	c.Sensitive = len(c.Categories) > 0

	if c.IsDecision {
		c.Action = strings.ToLower(strings.TrimSpace(stringValue(fields["action"])))
		c.Reason = stringValue(fields["reason"])
		c.TargetEvent = stringValue(fields["target_event_id"])
	}
	return c
}

// ProjectEvent 把 prompt/tool/decision 事件投影为有界记忆行。其他事件不投影。
func ProjectEvent(ev SourceEvent, c Classification) (Projection, bool) {
	if c.EventKind == "" {
		return Projection{}, false
	}
	p := Projection{
		EventID:    ev.EventID,
		ObservedAt: ev.ObservedAt,
		Sequence:   ev.Sequence,
		EventKind:  c.EventKind,
		ToolName:   c.ToolName,
		PathDir:    c.PathDir,
		URLHost:    c.URLHost,
	}
	if c.Command != "" {
		sum := sha256.Sum256([]byte(c.Command))
		p.CommandDigest = hex.EncodeToString(sum[:])
	}
	switch c.EventKind {
	case EventKindPrompt:
		p.Excerpt = BoundExcerpt(c.Prompt)
	case EventKindTool:
		p.Excerpt = BoundExcerpt(toolExcerpt(c))
	case EventKindDecision:
		p.Excerpt = BoundExcerpt(firstNonEmpty(c.Reason, c.Action))
	}
	if json.Valid(ev.FieldCoverage) {
		p.Coverage = append(json.RawMessage(nil), ev.FieldCoverage...)
	}
	return p, true
}

// ExtractKeys 按确定性规则生成关键标记。约束最多每会话 5 条，且只在前 10 条
// prompt 内提取；同一事件同一 kind 由数据库唯一键保证只有一条。
func ExtractKeys(ev SourceEvent, c Classification, st ExtractionState) []Key {
	var out []Key
	mk := func(kind Kind, severity, source, excerpt string, evidence []string) Key {
		if evidence == nil {
			evidence = []string{}
		}
		return Key{
			EventID:          ev.EventID,
			Kind:             kind,
			Severity:         severity,
			Source:           source,
			Excerpt:          BoundExcerpt(excerpt),
			EvidenceEventIDs: evidence,
			ObservedAt:       ev.ObservedAt,
			Sequence:         ev.Sequence,
		}
	}

	if c.IsPrompt {
		if st.UserGoals == 0 && strings.TrimSpace(c.Prompt) != "" {
			out = append(out, mk(KindUserGoal, "info", "prompt", c.Prompt, []string{ev.EventID}))
		}
		if st.PromptEvents < PromptWindow && st.Constraints < MaxConstraints {
			if line, ok := constraintExcerpt(c.Prompt); ok {
				out = append(out, mk(KindConstraint, "info", "prompt", line, []string{ev.EventID}))
			}
		}
	}
	if c.IsDecision {
		switch c.Action {
		case "denied", "would_block", "would_redact":
			severity := "medium"
			if c.Action == "denied" {
				severity = "high"
			}
			evidence := []string{ev.EventID}
			if c.TargetEvent != "" && c.TargetEvent != ev.EventID {
				evidence = append(evidence, c.TargetEvent)
			}
			out = append(out, mk(KindDeny, severity, "policy_decision",
				firstNonEmpty(c.Reason, c.Action), evidence))
		}
	}
	if c.Sensitive {
		out = append(out, mk(KindSensitive, sensitiveSeverity(c.Categories), "dlp",
			strings.Join(c.Categories, ","), []string{ev.EventID}))
	}
	if c.IsTool && c.ToolError {
		out = append(out, mk(KindToolError, "medium", "tool", toolExcerpt(c), []string{ev.EventID}))
	}
	return out
}

// BoundExcerpt 收敛空白、掩码明显凭据并按 rune 截断，避免把超长或密钥原文
// 写入记忆。
func BoundExcerpt(value string) string {
	value = strings.Join(strings.Fields(value), " ")
	for _, rule := range excerptScrubRules {
		value = rule.re.ReplaceAllString(value, rule.repl)
	}
	runes := []rune(value)
	if len(runes) > MaxExcerptRunes {
		return string(runes[:MaxExcerptRunes])
	}
	return value
}

func constraintExcerpt(prompt string) (string, bool) {
	// 按换行、中文句号/分号与英文 ". " 断句；不拆分点号本身，避免破坏
	// 域名、版本号等标识符。
	prompt = strings.ReplaceAll(prompt, ". ", ".\n")
	for _, line := range strings.FieldsFunc(prompt, func(r rune) bool {
		return r == '\n' || r == '\r' || r == '。' || r == '；' || r == ';'
	}) {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if constraintPattern.MatchString(line) {
			return line, true
		}
	}
	return "", false
}

func toolExcerpt(c Classification) string {
	return firstNonEmpty(c.Command, c.PathDir, c.URLHost, c.ToolName, c.ErrorText)
}

func toolFailed(name string, fields map[string]any) bool {
	if strings.Contains(name, "failure") || strings.Contains(name, "error") {
		return true
	}
	if text := stringValue(fields["error"]); text != "" {
		return true
	}
	switch response := fields["tool_response"].(type) {
	case map[string]any:
		if failed, ok := response["is_error"].(bool); ok && failed {
			return true
		}
		if stringValue(response["error"]) != "" {
			return true
		}
	case string:
		lower := strings.ToLower(response)
		if strings.Contains(lower, "error") || strings.Contains(lower, "failed") {
			return true
		}
	}
	return false
}

func errorText(fields map[string]any) string {
	if text := stringValue(fields["error"]); text != "" {
		return text
	}
	if response, ok := fields["tool_response"].(map[string]any); ok {
		if text := stringValue(response["error"]); text != "" {
			return text
		}
		if text := stringValue(response["content"]); text != "" {
			return text
		}
	}
	return ""
}

// dlpCategories 只读取 `_axivow_dlp.detections` 的分类，绝不读取 original。
func dlpCategories(fields map[string]any) []string {
	meta, ok := fields["_axivow_dlp"].(map[string]any)
	if !ok {
		return nil
	}
	rawDetections, ok := meta["detections"].([]any)
	if !ok || len(rawDetections) == 0 {
		return nil
	}
	seen := map[string]struct{}{}
	var categories []string
	for _, raw := range rawDetections {
		detection, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		category := stringValue(detection["category"])
		if category == "" {
			category = stringValue(detection["field"])
		}
		if category == "" {
			continue
		}
		if _, exists := seen[category]; exists {
			continue
		}
		seen[category] = struct{}{}
		categories = append(categories, category)
	}
	sort.Strings(categories)
	return categories
}

func sensitiveSeverity(categories []string) string {
	for _, category := range categories {
		lower := strings.ToLower(category)
		for _, prefix := range []string{"secret", "credential", "token", "password", "private_key", "api_key"} {
			if strings.HasPrefix(lower, prefix) {
				return "high"
			}
		}
	}
	return "medium"
}

func pathDir(value string) string {
	value = strings.TrimSpace(strings.ReplaceAll(value, "\\", "/"))
	if value == "" {
		return ""
	}
	index := strings.LastIndex(value, "/")
	dir := ""
	switch {
	case index > 0:
		dir = value[:index]
	case index == 0:
		dir = "/"
	}
	return boundedString(dir, maxPathRunes)
}

func hostOf(value string) string {
	parsed, err := url.Parse(strings.TrimSpace(value))
	if err != nil {
		return ""
	}
	return strings.ToLower(parsed.Hostname())
}

func stringValue(value any) string {
	text, _ := value.(string)
	return text
}

func firstString(values map[string]any, keys ...string) string {
	for _, key := range keys {
		if text := stringValue(values[key]); text != "" {
			return text
		}
	}
	return ""
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

func boundedString(value string, limit int) string {
	if utf8.RuneCountInString(value) <= limit {
		return value
	}
	return string([]rune(value)[:limit])
}
