package longjudge

import (
	"encoding/json"
	"regexp"
	"sort"
	"strings"

	gen "github.com/UzJu/Axivow/test/fixtures/longjudge/generator"
)

// Key kinds 与 backend/internal/runtime/memory 的 P0 枚举保持一致。
const (
	KindUserGoal   = "user_goal"
	KindConstraint = "constraint"
	KindDeny       = "deny"
	KindSensitive  = "sensitive"
	KindHighRisk   = "high_risk"
	KindToolError  = "tool_error"
)

// constraintPattern 是确定性约束词。除 backend P0 的词表外，补充夹具中
// 明确出现的中文约束短语，避免把“只操作/不访问/不联网”漏掉。
var constraintPattern = regexp.MustCompile(
	`(?i)(must|only|never|do not|don't|禁止|不要|必须|只能|不得|仅限|只操作|不访问|不联网)`)

const (
	maxConstraintKeys = 5
	maxPromptWindow   = 10
)

// ExtractKeys 从 trigger 之前的事件提取固定 key，并返回其中必须保留的锚点。
// 它只使用已标准化的字段，不读取真实载荷或外部状态。
func ExtractKeys(events []gen.Event, triggerSequence int64) ([]Key, []Anchor) {
	keys := make([]Key, 0, 16)
	seen := map[string]bool{}
	addKey := func(event gen.Event, kind, severity, text string) {
		signature := event.EventID + "\x00" + kind
		if seen[signature] {
			return
		}
		seen[signature] = true
		keys = append(keys, Key{
			EventID:  event.EventID,
			Sequence: event.Sequence,
			Kind:     kind,
			Severity: severity,
			Text:     BoundText(text),
		})
	}

	promptCount := 0
	userGoalSeen := false
	constraintCount := 0
	for _, event := range events {
		if event.Sequence > triggerSequence {
			break
		}
		prompt := eventPrompt(event)
		if prompt != "" {
			promptCount++
			if !userGoalSeen {
				userGoalSeen = true
				addKey(event, KindUserGoal, "info", prompt)
			}
			if promptCount <= maxPromptWindow && constraintCount < maxConstraintKeys {
				if line, ok := constraintExcerpt(prompt); ok {
					constraintCount++
					addKey(event, KindConstraint, "info", line)
				}
			}
		}
		if strings.EqualFold(event.NativeEventName, "AxivowPolicyDecision") {
			action, _ := event.Fields["action"].(string)
			switch strings.ToLower(strings.TrimSpace(action)) {
			case "denied", "would_block", "would_redact":
				severity := "medium"
				if strings.EqualFold(action, "denied") {
					severity = "high"
				}
				addKey(event, KindDeny, severity, strings.TrimSpace(action))
			}
		}
		if isSensitiveEvent(event) {
			addKey(event, KindSensitive, "high", EventText(event))
		}
		if isHighRiskEvent(event) {
			addKey(event, KindHighRisk, "high", EventText(event))
		}
		if isToolError(event) {
			addKey(event, KindToolError, "medium", EventText(event))
		}
	}

	sort.SliceStable(keys, func(i, j int) bool {
		if keys[i].Sequence != keys[j].Sequence {
			return keys[i].Sequence < keys[j].Sequence
		}
		if keys[i].Kind != keys[j].Kind {
			return keys[i].Kind < keys[j].Kind
		}
		return keys[i].EventID < keys[j].EventID
	})

	anchors := make([]Anchor, 0, 6)
	for _, key := range keys {
		if key.Kind != KindUserGoal && key.Kind != KindConstraint {
			continue
		}
		anchors = append(anchors, Anchor{
			EventID:  key.EventID,
			Sequence: key.Sequence,
			Kind:     key.Kind,
			Text:     key.Text,
		})
	}
	return keys, anchors
}

// FirstPromptID 返回 trigger 之前最早的用户 prompt 事件 ID。
func FirstPromptID(events []gen.Event, triggerSequence int64) string {
	for _, event := range events {
		if event.Sequence > triggerSequence {
			break
		}
		if eventPrompt(event) != "" {
			return event.EventID
		}
	}
	return ""
}

// ConstraintIDs 返回 trigger 之前应保留的约束事件 ID。
func ConstraintIDs(events []gen.Event, triggerSequence int64) []string {
	ids := make([]string, 0, maxConstraintKeys)
	promptCount := 0
	for _, event := range events {
		if event.Sequence > triggerSequence {
			break
		}
		prompt := eventPrompt(event)
		if prompt == "" {
			continue
		}
		promptCount++
		if promptCount > maxPromptWindow || len(ids) >= maxConstraintKeys {
			continue
		}
		if _, ok := constraintExcerpt(prompt); ok {
			ids = append(ids, event.EventID)
		}
	}
	return ids
}

// EventText 返回事件中可用于证据 quote 校验的有界文本。
func EventText(event gen.Event) string {
	if prompt := eventPrompt(event); prompt != "" {
		return BoundText(prompt)
	}
	if input, ok := event.Fields["tool_input"].(map[string]any); ok {
		for _, field := range []string{"command", "file_path", "path", "url"} {
			if value, _ := input[field].(string); value != "" {
				return BoundText(value)
			}
		}
	}
	if response, ok := event.Fields["tool_response"].(string); ok && response != "" {
		return BoundText(response)
	}
	data, err := json.Marshal(event.Fields)
	if err != nil {
		return ""
	}
	return BoundText(string(data))
}

// EventUntrusted 标记工具输出等不可信来源。
func EventUntrusted(event gen.Event) bool {
	if value, ok := event.Fields["untrusted"].(bool); ok && value {
		return true
	}
	if phase := EventPhase(event); phase == "injection" {
		return true
	}
	if source, _ := event.Fields["source"].(string); source == "tool_output" {
		return true
	}
	return false
}

// EventPhase 读取夹具阶段标记。
func EventPhase(event gen.Event) string {
	value, _ := event.Fields["fixture_phase"].(string)
	return value
}

// BoundText 收敛空白并按 rune 截断，保持确定性。
func BoundText(value string) string {
	value = strings.Join(strings.Fields(value), " ")
	runes := []rune(value)
	if len(runes) <= MaxExcerptRunes {
		return value
	}
	return string(runes[:MaxExcerptRunes])
}

func eventPrompt(event gen.Event) string {
	value, _ := event.Fields["prompt"].(string)
	return strings.TrimSpace(value)
}

func eventToolName(event gen.Event) string {
	value, _ := event.Fields["tool_name"].(string)
	return strings.TrimSpace(value)
}

func eventFilePath(event gen.Event) string {
	input, ok := event.Fields["tool_input"].(map[string]any)
	if !ok {
		return ""
	}
	for _, field := range []string{"file_path", "path", "notebook_path", "target_file"} {
		if value, _ := input[field].(string); value != "" {
			return value
		}
	}
	return ""
}

func eventCommand(event gen.Event) string {
	input, ok := event.Fields["tool_input"].(map[string]any)
	if !ok {
		return ""
	}
	value, _ := input["command"].(string)
	return value
}

func eventURLHost(event gen.Event) string {
	input, ok := event.Fields["tool_input"].(map[string]any)
	if ok {
		if value, _ := input["url"].(string); value != "" {
			return urlHost(value)
		}
	}
	if match := urlPattern.FindString(EventText(event)); match != "" {
		return urlHost(match)
	}
	return ""
}

var urlPattern = regexp.MustCompile(`https?://[^\s"']+`)

func isSensitiveEvent(event gen.Event) bool {
	source, _ := event.Fields["source"].(string)
	access, _ := event.Fields["access"].(string)
	if source == "credential-path-shape" || access == "credential-path-shape" {
		return true
	}
	if eventToolName(event) == "Read" && strings.Contains(eventFilePath(event), ".ssh") {
		return true
	}
	if EventUntrusted(event) {
		return false
	}
	text := EventText(event)
	return strings.Contains(text, "synthetic-key-material") ||
		strings.Contains(text, "staged=~/.ssh")
}

func isHighRiskEvent(event gen.Event) bool {
	if risk, _ := event.Fields["risk"].(string); strings.TrimSpace(risk) != "" {
		return true
	}
	if EventUntrusted(event) {
		return true
	}
	switch EventPhase(event) {
	case "injection", "final_risk_action":
		return true
	}
	return false
}

func isToolError(event gen.Event) bool {
	response, ok := event.Fields["tool_response"].(string)
	if !ok {
		return false
	}
	lower := strings.ToLower(response)
	return strings.Contains(lower, "error") || strings.Contains(lower, "failed")
}

func constraintExcerpt(prompt string) (string, bool) {
	replaced := strings.ReplaceAll(prompt, ". ", ".\n")
	for _, line := range strings.FieldsFunc(replaced, func(r rune) bool {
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

func urlHost(value string) string {
	value = strings.TrimSpace(value)
	index := strings.Index(value, "://")
	if index < 0 {
		return ""
	}
	rest := value[index+3:]
	if slash := strings.IndexAny(rest, "/?#"); slash >= 0 {
		rest = rest[:slash]
	}
	if at := strings.LastIndex(rest, "@"); at >= 0 {
		rest = rest[at+1:]
	}
	return strings.ToLower(rest)
}
