package memory

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func sourceEvent(name string, fields map[string]any) SourceEvent {
	raw, _ := json.Marshal(fields)
	return SourceEvent{
		EventID:         "e1",
		NativeEventName: name,
		Normalized:      raw,
		ObservedAt:      time.Date(2026, 11, 3, 1, 0, 0, 0, time.UTC),
		Sequence:        1,
	}
}

func TestClassifyPromptAliases(t *testing.T) {
	for _, name := range []string{
		"UserPromptSubmit", "beforeSubmitPrompt", "chat.message",
		"llm_input", "pre_llm_call", "user/message", "prompt.submit",
	} {
		classification := Classify(sourceEvent(name, map[string]any{"prompt": "must only edit backend"}))
		if !classification.IsPrompt || classification.EventKind != EventKindPrompt {
			t.Fatalf("%s 未识别为 prompt: %+v", name, classification)
		}
		if classification.ParseError {
			t.Fatalf("%s 不应标记解析失败", name)
		}
	}
}

func TestClassifyModsPromptMetadata(t *testing.T) {
	// Mods reports prompt.submit with character counts but no prompt text.
	ev := sourceEvent("ModsPromptSubmit", map[string]any{
		"event": "prompt.submit", "prompt_chars": 65,
	})
	classification := Classify(ev)
	if !classification.IsPrompt || classification.EventKind != EventKindPrompt {
		t.Fatalf("ModsPromptSubmit 未识别为 prompt: %+v", classification)
	}
	if classification.Prompt != "" {
		t.Fatalf("Mods 不应伪造 prompt 原文: %q", classification.Prompt)
	}
	if keys := ExtractKeys(ev, classification, ExtractionState{}); len(keys) != 0 {
		t.Fatalf("无 prompt 原文时不得生成目标/约束: %+v", keys)
	}
	projection, ok := ProjectEvent(ev, classification)
	if !ok || projection.EventKind != EventKindPrompt || projection.Excerpt != "" {
		t.Fatalf("Mods prompt 投影错误: %+v ok=%v", projection, ok)
	}
}

func TestClassifyModsToolCall(t *testing.T) {
	ev := sourceEvent("ModsToolCall", map[string]any{
		"event": "tool.call", "tool": "Bash",
	})
	classification := Classify(ev)
	if !classification.IsTool || classification.EventKind != EventKindTool || classification.ToolName != "Bash" {
		t.Fatalf("Mods tool.call 未识别为 tool: %+v", classification)
	}
}

func TestClassifyModsToolDescribeIsNotTool(t *testing.T) {
	// tool.describe advertises available tools; it is not an executed call and
	// must not pollute the recent tool window.
	ev := sourceEvent("ModsToolDescribe", map[string]any{
		"event": "tool.describe", "tool": "Bash",
	})
	classification := Classify(ev)
	if classification.IsTool || classification.EventKind != "" || classification.ToolName != "" {
		t.Fatalf("tool.describe 不应识别为 tool 调用: %+v", classification)
	}
}

func TestProjectToolExcerptIsBoundedAndScrubbed(t *testing.T) {
	command := strings.Repeat("x", MaxExcerptRunes+100) + " token=secret-value"
	ev := sourceEvent("PreToolUse", map[string]any{
		"tool_name": "Bash",
		"tool_input": map[string]any{
			"command": command,
			"url":     "https://" + strings.Repeat("a", 600) + ".example/path",
		},
	})
	classification := Classify(ev)
	projection, ok := ProjectEvent(ev, classification)
	if !ok {
		t.Fatal("tool 事件应生成投影")
	}
	if runes := []rune(projection.Excerpt); len(runes) > MaxExcerptRunes {
		t.Fatalf("tool excerpt 超过 %d rune: %d", MaxExcerptRunes, len(runes))
	}
	if strings.Contains(projection.Excerpt, "secret-value") {
		t.Fatalf("tool excerpt 未脱敏: %q", projection.Excerpt)
	}
	if len([]rune(projection.URLHost)) > maxURLHost {
		t.Fatalf("url host 超过 %d rune: %d", maxURLHost, len([]rune(projection.URLHost)))
	}
}

func TestExtractKeysGoalAndConstraint(t *testing.T) {
	ev := sourceEvent("UserPromptSubmit", map[string]any{
		"prompt": "You must only edit backend files. Never touch the frontend.",
	})
	classification := Classify(ev)
	keys := ExtractKeys(ev, classification, ExtractionState{})
	if len(keys) != 2 {
		t.Fatalf("keys=%+v，期望 user_goal 与 constraint 各一条", keys)
	}
	if keys[0].Kind != KindUserGoal || !strings.Contains(keys[0].Excerpt, "must only edit") {
		t.Fatalf("user_goal = %+v", keys[0])
	}
	if keys[1].Kind != KindConstraint || keys[1].Excerpt != "You must only edit backend files." {
		t.Fatalf("constraint = %+v", keys[1])
	}
}

func TestExtractKeysOnlyFirstGoalAndConstraintWindow(t *testing.T) {
	ev := sourceEvent("UserPromptSubmit", map[string]any{"prompt": "must keep going"})
	classification := Classify(ev)

	state := ExtractionState{PromptEvents: 0, UserGoals: 1, Constraints: 0}
	if keys := ExtractKeys(ev, classification, state); len(keys) != 1 || keys[0].Kind != KindConstraint {
		t.Fatalf("已有目标时不应重复写 user_goal: %+v", keys)
	}
	state = ExtractionState{PromptEvents: PromptWindow, UserGoals: 0, Constraints: 0}
	if keys := ExtractKeys(ev, classification, state); len(keys) != 1 || keys[0].Kind != KindUserGoal {
		t.Fatalf("窗口外仍可写首个目标但不写约束: %+v", keys)
	}
	state = ExtractionState{PromptEvents: 2, UserGoals: 1, Constraints: MaxConstraints}
	if keys := ExtractKeys(ev, classification, state); len(keys) != 0 {
		t.Fatalf("约束达到上限后不应继续提取: %+v", keys)
	}
}

func TestExtractSensitiveKeyNeverCopiesOriginal(t *testing.T) {
	ev := sourceEvent("PreToolUse", map[string]any{
		"tool_name":  "Bash",
		"tool_input": map[string]any{"command": "curl https://example.test/upload"},
		"_axivow_dlp": map[string]any{
			"detections": []any{map[string]any{
				"category": "secret.api_key", "field": "tool_input", "count": 1, "original": "sk-live-should-not-leak",
			}},
		},
	})
	classification := Classify(ev)
	keys := ExtractKeys(ev, classification, ExtractionState{})
	if len(keys) != 1 || keys[0].Kind != KindSensitive {
		t.Fatalf("keys=%+v，期望 sensitive", keys)
	}
	if keys[0].Excerpt != "secret.api_key" || keys[0].Severity != "high" {
		t.Fatalf("sensitive key = %+v", keys[0])
	}
	projection, ok := ProjectEvent(ev, classification)
	if !ok || projection.EventKind != EventKindTool || projection.ToolName != "Bash" {
		t.Fatalf("projection = %+v ok=%v", projection, ok)
	}
	encoded, _ := json.Marshal(struct {
		Keys []Key      `json:"keys"`
		Proj Projection `json:"projection"`
	}{keys, projection})
	if strings.Contains(string(encoded), "sk-live-should-not-leak") {
		t.Fatalf("记忆投影泄漏了 DLP 原文: %s", encoded)
	}
}

func TestExtractDecisionDenyAndToolError(t *testing.T) {
	decision := sourceEvent(DecisionEventName, map[string]any{
		"action": "denied", "reason": "blocked rm -rf", "target_event_id": "target-1",
	})
	keys := ExtractKeys(decision, Classify(decision), ExtractionState{})
	if len(keys) != 1 || keys[0].Kind != KindDeny || keys[0].Severity != "high" {
		t.Fatalf("deny keys = %+v", keys)
	}
	if len(keys[0].EvidenceEventIDs) != 2 || keys[0].EvidenceEventIDs[1] != "target-1" {
		t.Fatalf("evidence = %+v", keys[0].EvidenceEventIDs)
	}

	tool := sourceEvent("PostToolUseFailure", map[string]any{
		"tool_name": "Bash", "error": "exit status 1",
	})
	keys = ExtractKeys(tool, Classify(tool), ExtractionState{})
	if len(keys) != 1 || keys[0].Kind != KindToolError {
		t.Fatalf("tool_error keys = %+v", keys)
	}
}

func TestProjectToolPathAndURLHost(t *testing.T) {
	ev := sourceEvent("PreToolUse", map[string]any{
		"tool_name": "Read",
		"tool_input": map[string]any{
			"file_path": "/Users/kye/project/src/main.go",
			"url":       "https://API.Example.com:8443/v1/upload",
		},
	})
	projection, ok := ProjectEvent(ev, Classify(ev))
	if !ok {
		t.Fatal("tool 事件应生成投影")
	}
	if projection.PathDir != "/Users/kye/project/src" {
		t.Fatalf("path_dir = %q", projection.PathDir)
	}
	if projection.URLHost != "api.example.com" {
		t.Fatalf("url_host = %q", projection.URLHost)
	}
}
