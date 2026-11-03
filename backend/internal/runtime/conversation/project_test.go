package conversation

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

var conversationBase = time.Date(2026, 11, 3, 22, 29, 0, 0, time.UTC)

func conversationEvent(id string, sequence int64, name string, normalized, payload map[string]any) runtime.StoredEvent {
	event := runtime.StoredEvent{
		EventID:         id,
		Sequence:        sequence,
		AgentProduct:    "claude-code",
		Surface:         "cli",
		NativeEventName: name,
		ObservedAt:      conversationBase.Add(time.Duration(sequence) * time.Second),
	}
	if normalized != nil {
		event.Normalized, _ = json.Marshal(normalized)
	}
	if payload != nil {
		event.NativePayload, _ = json.Marshal(payload)
	}
	return event
}

func projectTest(events []runtime.StoredEvent, sensitive bool, limit int) Result {
	return Project(Options{
		SessionID: "session-1",
		Product:   "claude-code",
		Events:    events,
		Sensitive: sensitive,
		TurnLimit: limit,
	})
}

func findItems(result Result, kind string) []Item {
	var out []Item
	for _, item := range result.Items {
		if item.Kind == kind {
			out = append(out, item)
		}
	}
	return out
}

func TestProjectMergesAssistantDeltasByIndexAndDedupes(t *testing.T) {
	events := []runtime.StoredEvent{
		conversationEvent("u1", 1, "UserPromptSubmit", map[string]any{"prompt": "hi", "prompt_id": "p1"}, nil),
		conversationEvent("d2", 2, "MessageDisplay", map[string]any{}, map[string]any{"delta": "world", "message_id": "m1", "message_index": 2}),
		conversationEvent("d1", 3, "MessageDisplay", map[string]any{}, map[string]any{"delta": "hello ", "message_id": "m1", "message_index": 1}),
		conversationEvent("d1dup", 4, "MessageDisplay", map[string]any{}, map[string]any{"delta": "hello ", "message_id": "m1", "message_index": 1}),
		conversationEvent("d3", 5, "MessageDisplay", map[string]any{}, map[string]any{"delta": "!", "message_id": "m1", "message_index": 3}),
	}
	result := projectTest(events, true, DefaultTurnLimit)
	assistants := findItems(result, KindAssistantMessage)
	if len(assistants) != 1 {
		t.Fatalf("assistant items = %d, want 1: %+v", len(assistants), result.Items)
	}
	if assistants[0].Text != "hello world!" {
		t.Fatalf("merged text = %q, want %q", assistants[0].Text, "hello world!")
	}
	if assistants[0].ID != "assistant:m1" || assistants[0].TextState != TextObserved {
		t.Fatalf("unexpected assistant item: %+v", assistants[0])
	}
}

func TestProjectAssistantFinalOverridesMergedDeltas(t *testing.T) {
	events := []runtime.StoredEvent{
		conversationEvent("u1", 1, "UserPromptSubmit", map[string]any{"prompt": "hi", "prompt_id": "p1"}, nil),
		conversationEvent("d1", 2, "MessageDisplay", map[string]any{}, map[string]any{"delta": "Hel", "message_id": "m1", "message_index": 1}),
		conversationEvent("d2", 3, "MessageDisplay", map[string]any{}, map[string]any{"delta": "lo", "message_id": "m1", "message_index": 2}),
		conversationEvent("s1", 4, "Stop", map[string]any{"last_assistant_message": "Hello"}, nil),
	}
	result := projectTest(events, true, DefaultTurnLimit)
	assistants := findItems(result, KindAssistantMessage)
	if len(assistants) != 1 {
		t.Fatalf("assistant items = %d, want 1: %+v", len(assistants), result.Items)
	}
	if assistants[0].Text != "Hello" {
		t.Fatalf("final message must win, got %q", assistants[0].Text)
	}
}

func TestProjectFinalFallbackWithoutDeltas(t *testing.T) {
	events := []runtime.StoredEvent{
		conversationEvent("u1", 1, "UserPromptSubmit", map[string]any{"prompt": "hi", "prompt_id": "p1"}, nil),
		conversationEvent("s1", 2, "Stop", map[string]any{"last_assistant_message": "final only"}, nil),
	}
	result := projectTest(events, true, DefaultTurnLimit)
	assistants := findItems(result, KindAssistantMessage)
	if len(assistants) != 1 || assistants[0].Text != "final only" {
		t.Fatalf("final fallback failed: %+v", assistants)
	}
}

func TestProjectUserMessageDedupesPromptID(t *testing.T) {
	events := []runtime.StoredEvent{
		conversationEvent("u1", 1, "UserPromptSubmit", map[string]any{"prompt": "hi", "prompt_id": "p1"}, nil),
		conversationEvent("u1-retry", 2, "UserPromptSubmit", map[string]any{"prompt": "hi", "prompt_id": "p1"}, nil),
	}
	result := projectTest(events, true, DefaultTurnLimit)
	if users := findItems(result, KindUserMessage); len(users) != 1 {
		t.Fatalf("user items = %d, want 1: %+v", len(users), users)
	}
}

func TestProjectPrefersDominantFamilyForDuplicateUserMessages(t *testing.T) {
	events := []runtime.StoredEvent{
		conversationEvent("u1", 1, "UserPromptSubmit", map[string]any{"prompt": "hook prompt", "prompt_id": "p1"}, nil),
		conversationEvent("mods1", 2, "ModsPromptSubmit", map[string]any{"prompt_chars": 5}, map[string]any{"prompt": "mods prompt"}),
	}
	// The hook family opens turn/tool intervals and therefore dominates.
	result := projectTest(events, true, DefaultTurnLimit)
	users := findItems(result, KindUserMessage)
	if len(users) != 1 {
		t.Fatalf("user items = %d, want 1: %+v", len(users), users)
	}
	if users[0].Text != "hook prompt" {
		t.Fatalf("dominant hook prompt must win, got %q", users[0].Text)
	}
}

func TestProjectNonSensitiveHidesBodies(t *testing.T) {
	events := []runtime.StoredEvent{
		conversationEvent("u1", 1, "UserPromptSubmit", map[string]any{"prompt": "secret prompt", "prompt_id": "p1"}, map[string]any{"prompt": "secret prompt"}),
		conversationEvent("t1", 2, "PreToolUse", map[string]any{"tool_name": "Bash", "tool_use_id": "tool-1", "tool_input": map[string]any{"command": "ls"}}, nil),
		conversationEvent("t2", 3, "PostToolUse", map[string]any{"tool_name": "Bash", "tool_use_id": "tool-1", "tool_response": "ok"}, nil),
		conversationEvent("m1", 4, "MessageDisplay", map[string]any{"cwd": "/tmp", "prompt_id": "p1"}, map[string]any{"delta": "answer", "message_id": "m1"}),
		conversationEvent("s1", 5, "Stop", map[string]any{"last_assistant_message": "answer"}, nil),
	}
	result := projectTest(events, false, DefaultTurnLimit)

	users := findItems(result, KindUserMessage)
	if len(users) != 1 || users[0].Text != "" || users[0].TextState != TextPermissionDenied {
		t.Fatalf("non-sensitive user item must be hidden: %+v", users)
	}
	tools := findItems(result, KindToolCall)
	if len(tools) != 1 || tools[0].Tool == nil || tools[0].Tool.InputSummary != "" || tools[0].Tool.OutputSummary != "" {
		t.Fatalf("non-sensitive tool body must be hidden: %+v", tools)
	}
	assistants := findItems(result, KindAssistantMessage)
	if len(assistants) != 1 || assistants[0].Text != "" || assistants[0].TextState != TextPermissionDenied {
		t.Fatalf("non-sensitive assistant body must be hidden: %+v", assistants)
	}
	if result.Coverage.Prompt != CoveragePermissionDenied ||
		result.Coverage.AssistantText != CoveragePermissionDenied ||
		result.Coverage.ToolIO != CoveragePermissionDenied {
		t.Fatalf("unexpected coverage: %+v", result.Coverage)
	}
}

func TestProjectSensitiveToolPairing(t *testing.T) {
	events := []runtime.StoredEvent{
		conversationEvent("u1", 1, "UserPromptSubmit", map[string]any{"prompt": "run", "prompt_id": "p1"}, nil),
		conversationEvent("t1", 2, "PreToolUse", map[string]any{"tool_name": "Bash", "tool_use_id": "tool-1", "tool_input": map[string]any{"command": "ls"}}, nil),
		conversationEvent("t2", 3, "PostToolUse", map[string]any{"tool_name": "Bash", "tool_use_id": "tool-1", "tool_response": "ok"}, nil),
		conversationEvent("t3", 4, "PreToolUse", map[string]any{"tool_name": "Bash"}, nil),
		conversationEvent("t4", 5, "PostToolUse", map[string]any{"tool_name": "Bash", "tool_response": "paired by name"}, nil),
		conversationEvent("t5", 6, "PreToolUse", map[string]any{"tool_name": "Read", "tool_use_id": "tool-5", "tool_input": "file.txt"}, nil),
	}
	result := projectTest(events, true, DefaultTurnLimit)
	tools := findItems(result, KindToolCall)
	if len(tools) != 3 {
		t.Fatalf("tool items = %d, want 3: %+v", len(tools), tools)
	}
	if tools[0].Tool == nil || tools[0].Tool.Status != ToolOK || tools[0].Tool.InputSummary != "ls" || tools[0].Tool.OutputSummary != "ok" {
		t.Fatalf("exact pairing failed: %+v", tools[0].Tool)
	}
	if tools[1].Tool == nil || tools[1].Tool.Status != ToolInferred {
		t.Fatalf("same-name pairing must be inferred: %+v", tools[1].Tool)
	}
	if tools[2].Tool == nil || tools[2].Tool.Status != ToolUnpaired {
		t.Fatalf("unpaired tool must be marked: %+v", tools[2].Tool)
	}
}

func TestProjectInfersNameLIFOPairing(t *testing.T) {
	events := []runtime.StoredEvent{
		conversationEvent("u1", 1, "UserPromptSubmit", map[string]any{"prompt": "run", "prompt_id": "p1"}, nil),
		conversationEvent("t1", 2, "PreToolUse", map[string]any{"tool_name": "Bash", "tool_input": "first"}, nil),
		conversationEvent("t2", 3, "PostToolUse", map[string]any{"tool_name": "Bash", "tool_response": "done"}, nil),
	}
	result := projectTest(events, true, DefaultTurnLimit)
	tools := findItems(result, KindToolCall)
	if len(tools) != 1 || tools[0].Tool == nil || tools[0].Tool.Status != ToolInferred {
		t.Fatalf("name LIFO pairing must be inferred: %+v", tools)
	}
}

func TestProjectPolicyAssociatesTargetEvent(t *testing.T) {
	events := []runtime.StoredEvent{
		conversationEvent("u1", 1, "UserPromptSubmit", map[string]any{"prompt": "run", "prompt_id": "p1"}, nil),
		conversationEvent("t1", 2, "PreToolUse", map[string]any{"tool_name": "Bash", "tool_use_id": "tool-1"}, nil),
		conversationEvent("d1", 3, "AxivowPolicyDecision", map[string]any{
			"action": "denied", "rule_id": "rule-1", "reason": "blocked", "target_event_id": "t1",
		}, nil),
	}
	result := projectTest(events, true, DefaultTurnLimit)
	policies := findItems(result, KindPolicy)
	if len(policies) != 1 {
		t.Fatalf("policy items = %d, want 1: %+v", len(policies), result.Items)
	}
	if policies[0].Attrs["target_event_id"] != "t1" {
		t.Fatalf("policy must carry target_event_id: %+v", policies[0].Attrs)
	}
	if len(policies[0].EventIDs) != 2 || policies[0].EventIDs[0] != "d1" || policies[0].EventIDs[1] != "t1" {
		t.Fatalf("policy event ids = %+v", policies[0].EventIDs)
	}
}

func TestProjectInsertsSystemEvents(t *testing.T) {
	events := []runtime.StoredEvent{
		conversationEvent("s1", 1, "SessionStart", map[string]any{"source": "startup"}, nil),
		conversationEvent("u1", 2, "UserPromptSubmit", map[string]any{"prompt": "hi", "prompt_id": "p1"}, nil),
		conversationEvent("n1", 3, "Notification", map[string]any{"reason": "waiting"}, nil),
		conversationEvent("s2", 4, "SessionEnd", nil, nil),
	}
	result := projectTest(events, true, DefaultTurnLimit)
	systems := findItems(result, KindSystemEvent)
	if len(systems) != 3 {
		t.Fatalf("system items = %d, want 3: %+v", len(systems), systems)
	}
	if systems[0].Text != "SessionStart" || systems[0].Actor != ActorSystem {
		t.Fatalf("unexpected first system item: %+v", systems[0])
	}
}

func TestProjectTurnPaginationKeepsDeltasTogether(t *testing.T) {
	events := []runtime.StoredEvent{
		conversationEvent("u1", 1, "UserPromptSubmit", map[string]any{"prompt": "one", "prompt_id": "p1"}, nil),
		conversationEvent("a1", 2, "MessageDisplay", map[string]any{}, map[string]any{"delta": "reply one", "message_id": "m1"}),
		conversationEvent("u2", 3, "UserPromptSubmit", map[string]any{"prompt": "two", "prompt_id": "p2"}, nil),
		conversationEvent("a2", 4, "MessageDisplay", map[string]any{}, map[string]any{"delta": "reply two", "message_id": "m2"}),
		conversationEvent("u3", 5, "UserPromptSubmit", map[string]any{"prompt": "three", "prompt_id": "p3"}, nil),
		conversationEvent("a3", 6, "MessageDisplay", map[string]any{}, map[string]any{"delta": "reply three", "message_id": "m3"}),
	}
	first := projectTest(events, true, 2)
	users := findItems(first, KindUserMessage)
	if len(users) != 2 || users[0].Text != "one" || users[1].Text != "two" {
		t.Fatalf("first page users = %+v", users)
	}
	if first.NextCursor == "" {
		t.Fatal("first page must return a next cursor")
	}
	observedAt, sequence, err := DecodeCursor(first.NextCursor)
	if err != nil {
		t.Fatalf("decode cursor: %v", err)
	}
	var rest []runtime.StoredEvent
	for _, event := range events {
		if event.ObservedAt.After(observedAt) || (event.ObservedAt.Equal(observedAt) && event.Sequence > sequence) {
			rest = append(rest, event)
		}
	}
	second := projectTest(rest, true, 2)
	users = findItems(second, KindUserMessage)
	if len(users) != 1 || users[0].Text != "three" {
		t.Fatalf("second page users = %+v", users)
	}
	if second.NextCursor != "" {
		t.Fatalf("second page must not return a cursor, got %q", second.NextCursor)
	}
	assistants := findItems(second, KindAssistantMessage)
	if len(assistants) != 1 || assistants[0].Text != "reply three" {
		t.Fatalf("second page assistants = %+v", assistants)
	}
}

func TestProjectModsMetadataOnlyPromptIsNotObserved(t *testing.T) {
	events := []runtime.StoredEvent{
		conversationEvent("m1", 1, "ModsPromptSubmit", map[string]any{"prompt_chars": 5}, map[string]any{"prompt": "hello"}),
	}
	result := projectTest(events, true, DefaultTurnLimit)
	users := findItems(result, KindUserMessage)
	if len(users) != 1 || users[0].Text != "hello" || users[0].Source != SourceNativePayload {
		t.Fatalf("mods prompt should project from native payload: %+v", users)
	}

	// Without the sensitive permission the same metadata-only event must not
	// reveal the body.
	result = projectTest(events, false, DefaultTurnLimit)
	users = findItems(result, KindUserMessage)
	if len(users) != 1 || users[0].Text != "" || users[0].TextState != TextPermissionDenied {
		t.Fatalf("mods prompt must be hidden without permission: %+v", users)
	}
}

func TestProjectDLPMarkerMarksRedacted(t *testing.T) {
	events := []runtime.StoredEvent{
		conversationEvent("u1", 1, "UserPromptSubmit", map[string]any{
			"prompt":      "key=***",
			"prompt_id":   "p1",
			"_axivow_dlp": map[string]any{"detections": []any{map[string]any{"category": "secret"}}},
		}, nil),
	}
	result := projectTest(events, true, DefaultTurnLimit)
	users := findItems(result, KindUserMessage)
	if len(users) != 1 || users[0].TextState != TextRedacted {
		t.Fatalf("DLP hit must mark redacted: %+v", users)
	}
}

func TestProjectMarksTruncatedNormalizedDelta(t *testing.T) {
	events := []runtime.StoredEvent{
		conversationEvent("u1", 1, "UserPromptSubmit", map[string]any{"prompt": "hi", "prompt_id": "p1"}, nil),
		conversationEvent("d1", 2, "MessageDisplay", map[string]any{
			"text_delta":           "partial",
			"text_delta_truncated": true,
			"message_id":           "m1",
			"message_index":        0,
			"final":                true,
		}, nil),
	}
	result := projectTest(events, true, DefaultTurnLimit)
	assistants := findItems(result, KindAssistantMessage)
	if len(assistants) != 1 {
		t.Fatalf("assistant items = %d, want 1: %+v", len(assistants), result.Items)
	}
	if assistants[0].Text != "partial" || assistants[0].TextState != TextTruncated {
		t.Fatalf("truncated delta item = %+v", assistants[0])
	}
}

func TestCursorRoundTripAndRejectsGarbage(t *testing.T) {
	at := time.Date(2026, 11, 3, 22, 29, 17, 895736000, time.FixedZone("CST", 8*3600))
	encoded := EncodeCursor(at, 42)
	gotAt, gotSeq, err := DecodeCursor(encoded)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !gotAt.Equal(at) || gotSeq != 42 {
		t.Fatalf("round trip = %v/%d", gotAt, gotSeq)
	}
	if _, _, err := DecodeCursor("not-a-cursor"); err == nil {
		t.Fatal("garbage cursor must fail")
	}
}
