package conversation

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

func TestProjectModsAnswerBecomesAssistantFinal(t *testing.T) {
	events := []runtime.StoredEvent{
		conversationEvent("p1", 1, "ModsPromptSubmit", map[string]any{"prompt_chars": 2},
			map[string]any{"payload": map[string]any{"text": "hi"}}),
		conversationEvent("c1", 2, "ModsTurnComplete", map[string]any{"model": "claude-sonnet"},
			map[string]any{"payload": map[string]any{"answer": "mods answer"}}),
	}
	result := projectTest(events, true, DefaultTurnLimit)
	users := findItems(result, KindUserMessage)
	if len(users) != 1 || users[0].Text != "hi" || users[0].Source != SourceNativePayload {
		t.Fatalf("mods prompt should project from payload.text: %+v", users)
	}
	assistants := findItems(result, KindAssistantMessage)
	if len(assistants) != 1 || assistants[0].Text != "mods answer" {
		t.Fatalf("mods answer must become the assistant final: %+v", assistants)
	}
	if assistants[0].Source != SourceNativePayload {
		t.Fatalf("mods answer source = %q, want native_payload", assistants[0].Source)
	}

	// Without runtime:read_sensitive the answer must be withheld but the item
	// still reports that a reply exists.
	hidden := projectTest(events, false, DefaultTurnLimit)
	assistants = findItems(hidden, KindAssistantMessage)
	if len(assistants) != 1 || assistants[0].Text != "" || assistants[0].TextState != TextPermissionDenied {
		t.Fatalf("mods answer must be hidden without permission: %+v", assistants)
	}
}

func TestProjectClassicStopFallsBackToNativePayload(t *testing.T) {
	events := []runtime.StoredEvent{
		conversationEvent("u1", 1, "UserPromptSubmit", map[string]any{"prompt": "hi", "prompt_id": "p1"}, nil),
		// classic.<Event> fallback keeps last_assistant_message only in the
		// scrubbed native payload.
		conversationEvent("s1", 2, "Stop", map[string]any{},
			map[string]any{"payload": map[string]any{"last_assistant_message": "classic final"}}),
	}
	result := projectTest(events, true, DefaultTurnLimit)
	assistants := findItems(result, KindAssistantMessage)
	if len(assistants) != 1 || assistants[0].Text != "classic final" {
		t.Fatalf("classic Stop fallback failed: %+v", assistants)
	}
	if assistants[0].Source != SourceNativePayload {
		t.Fatalf("classic fallback source = %q", assistants[0].Source)
	}

	hidden := projectTest(events, false, DefaultTurnLimit)
	assistants = findItems(hidden, KindAssistantMessage)
	if len(assistants) != 1 || assistants[0].Text != "" || assistants[0].TextState != TextPermissionDenied {
		t.Fatalf("classic body must be hidden without permission: %+v", assistants)
	}
}

func TestProjectSessionAppendMessagesJoinTextBlocks(t *testing.T) {
	events := []runtime.StoredEvent{
		conversationEvent("u1", 1, "UserPromptSubmit", map[string]any{"prompt": "hi", "prompt_id": "p1"}, nil),
		conversationEvent("a1", 2, "session.append", map[string]any{"mods_event": "session.append"},
			map[string]any{"payload": map[string]any{"message": map[string]any{
				"role": "assistant",
				"content": []any{
					map[string]any{"type": "text", "text": "part one"},
					map[string]any{"type": "text", "text": "part two"},
				},
			}}}),
	}
	result := projectTest(events, true, DefaultTurnLimit)
	assistants := findItems(result, KindAssistantMessage)
	if len(assistants) != 1 || assistants[0].Text != "part one\npart two" {
		t.Fatalf("session.append text blocks must be joined: %+v", assistants)
	}
	if assistants[0].Source != SourceNativePayload {
		t.Fatalf("session.append source = %q", assistants[0].Source)
	}

	hidden := projectTest(events, false, DefaultTurnLimit)
	encoded, _ := json.Marshal(hidden)
	if strings.Contains(string(encoded), "part one") || strings.Contains(string(encoded), "part two") {
		t.Fatalf("non-sensitive response leaked session.append body: %s", encoded)
	}
	if systems := findItems(hidden, KindSystemEvent); len(systems) == 0 {
		t.Fatal("non-sensitive session.append should stay a system anchor")
	}
}

func TestProjectSessionAppendUserMessage(t *testing.T) {
	events := []runtime.StoredEvent{
		conversationEvent("a1", 1, "session.append", map[string]any{"mods_event": "session.append"},
			map[string]any{"payload": map[string]any{"message": map[string]any{
				"role": "user", "content": "typed into the session",
			}}}),
	}
	result := projectTest(events, true, DefaultTurnLimit)
	users := findItems(result, KindUserMessage)
	if len(users) != 1 || users[0].Text != "typed into the session" {
		t.Fatalf("session.append user message failed: %+v", users)
	}
	if users[0].Attrs["native_event_name"] != "session.append" {
		t.Fatalf("append user attrs = %+v", users[0].Attrs)
	}

	hidden := projectTest(events, false, DefaultTurnLimit)
	if users := findItems(hidden, KindUserMessage); len(users) != 0 {
		t.Fatalf("non-sensitive append role must not be guessed: %+v", users)
	}
}

func TestProjectModsToolEventsAreNotMissing(t *testing.T) {
	events := []runtime.StoredEvent{
		conversationEvent("u1", 1, "UserPromptSubmit", map[string]any{"prompt": "run", "prompt_id": "p1"}, nil),
		conversationEvent("t1", 2, "ModsToolCall", map[string]any{
			"server": "github", "tool": "create_issue", "args_keys": []any{"title"},
		}, nil),
		conversationEvent("t2", 3, "ModsToolCheck", map[string]any{
			"server": "github", "tool": "create_issue",
		}, nil),
	}
	result := projectTest(events, true, DefaultTurnLimit)
	tools := findItems(result, KindToolCall)
	if len(tools) != 1 || tools[0].Tool == nil || tools[0].Tool.Name != "create_issue" {
		t.Fatalf("ModsToolCall must project a tool call: %+v", tools)
	}
	if tools[0].Tool.Status != ToolUnpaired {
		t.Fatalf("standalone Mods tool observation status = %q", tools[0].Tool.Status)
	}
	if tools[0].Attrs["native_event_name"] != "ModsToolCall" {
		t.Fatalf("tool attrs = %+v", tools[0].Attrs)
	}
	systems := findItems(result, KindSystemEvent)
	found := false
	for _, item := range systems {
		if item.Attrs["native_event_name"] == "ModsToolCheck" {
			found = true
			if item.Attrs["tool"] != "create_issue" || item.Attrs["server"] != "github" {
				t.Fatalf("ModsToolCheck attrs = %+v", item.Attrs)
			}
		}
	}
	if !found {
		t.Fatalf("ModsToolCheck must render a system anchor: %+v", systems)
	}

	hidden := projectTest(events, false, DefaultTurnLimit)
	tools = findItems(hidden, KindToolCall)
	if len(tools) != 1 || tools[0].TextState != TextPermissionDenied {
		t.Fatalf("non-sensitive Mods tool body must be hidden: %+v", tools)
	}
}

func TestProjectKeepsUserTurnsSeparatedByModsBoundaries(t *testing.T) {
	events := []runtime.StoredEvent{
		conversationEvent("u1", 1, "UserPromptSubmit", map[string]any{"prompt": "one", "prompt_id": "p1"}, nil),
		conversationEvent("ts1", 2, "ModsTurnStart", map[string]any{"model": "sonnet"}, nil),
		conversationEvent("tc1", 3, "ModsTurnComplete", map[string]any{"model": "sonnet"},
			map[string]any{"payload": map[string]any{"answer": "reply one"}}),
		conversationEvent("u2", 4, "UserPromptSubmit", map[string]any{"prompt": "two", "prompt_id": "p2"}, nil),
		conversationEvent("ts2", 5, "ModsTurnStart", map[string]any{"model": "sonnet"}, nil),
		conversationEvent("tc2", 6, "ModsTurnComplete", map[string]any{"model": "sonnet"},
			map[string]any{"payload": map[string]any{"answer": "reply two"}}),
	}
	result := projectTest(events, true, DefaultTurnLimit)
	users := findItems(result, KindUserMessage)
	if len(users) != 2 || users[0].Text != "one" || users[1].Text != "two" {
		t.Fatalf("consecutive user turns must not merge: %+v", users)
	}
	assistants := findItems(result, KindAssistantMessage)
	if len(assistants) != 2 {
		t.Fatalf("assistant items = %d, want 2: %+v", len(assistants), assistants)
	}
}

func TestProjectModsOnlyTurnsStaySeparate(t *testing.T) {
	events := []runtime.StoredEvent{
		conversationEvent("p1", 1, "ModsPromptSubmit", map[string]any{"prompt_chars": 5},
			map[string]any{"payload": map[string]any{"text": "first"}}),
		conversationEvent("c1", 2, "ModsTurnComplete", map[string]any{},
			map[string]any{"payload": map[string]any{"answer": "r1"}}),
		conversationEvent("p2", 3, "ModsPromptSubmit", map[string]any{"prompt_chars": 6},
			map[string]any{"payload": map[string]any{"text": "second"}}),
		conversationEvent("c2", 4, "ModsTurnComplete", map[string]any{},
			map[string]any{"payload": map[string]any{"answer": "r2"}}),
	}
	result := projectTest(events, true, DefaultTurnLimit)
	users := findItems(result, KindUserMessage)
	if len(users) != 2 || users[0].Text != "first" || users[1].Text != "second" {
		t.Fatalf("mods-only user turns = %+v", users)
	}
	assistants := findItems(result, KindAssistantMessage)
	if len(assistants) != 2 || assistants[0].Text != "r1" || assistants[1].Text != "r2" {
		t.Fatalf("mods-only assistant turns = %+v", assistants)
	}
}

func TestProjectDedupesHookFinalAndModsAnswer(t *testing.T) {
	for _, tc := range []struct {
		name    string
		stopSeq int64
		modsSeq int64
	}{
		{name: "hook-first", stopSeq: 2, modsSeq: 3},
		{name: "mods-first", stopSeq: 3, modsSeq: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			events := []runtime.StoredEvent{
				conversationEvent("u1", 1, "UserPromptSubmit", map[string]any{"prompt": "hi", "prompt_id": "p1"}, nil),
				conversationEvent("s1", tc.stopSeq, "Stop", map[string]any{"last_assistant_message": "same answer"}, nil),
				conversationEvent("c1", tc.modsSeq, "ModsTurnComplete", map[string]any{},
					map[string]any{"payload": map[string]any{"answer": "same answer"}}),
			}
			result := projectTest(events, true, DefaultTurnLimit)
			assistants := findItems(result, KindAssistantMessage)
			if len(assistants) != 1 || assistants[0].Text != "same answer" {
				t.Fatalf("%s: duplicate assistant reply: %+v", tc.name, assistants)
			}
		})
	}

	// Different bodies for the same turn still collapse to one item, and the
	// verified Hook body wins over the Mods answer.
	events := []runtime.StoredEvent{
		conversationEvent("u1", 1, "UserPromptSubmit", map[string]any{"prompt": "hi", "prompt_id": "p1"}, nil),
		conversationEvent("c1", 2, "ModsTurnComplete", map[string]any{},
			map[string]any{"payload": map[string]any{"answer": "mods answer"}}),
		conversationEvent("s1", 3, "Stop", map[string]any{"last_assistant_message": "hook answer"}, nil),
	}
	result := projectTest(events, true, DefaultTurnLimit)
	assistants := findItems(result, KindAssistantMessage)
	if len(assistants) != 1 || assistants[0].Text != "hook answer" {
		t.Fatalf("hook final must win: %+v", assistants)
	}
}

func TestProjectByteTruncationReturnsCursorForTail(t *testing.T) {
	const turns = 40
	const body = 8000
	big := strings.Repeat("x", body)
	var events []runtime.StoredEvent
	sequence := int64(0)
	for i := 0; i < turns; i++ {
		sequence++
		events = append(events, conversationEvent(
			"u"+strconvI(i), sequence, "UserPromptSubmit",
			map[string]any{"prompt": big, "prompt_id": "p" + strconvI(i)}, nil,
		))
		sequence++
		events = append(events, conversationEvent(
			"s"+strconvI(i), sequence, "Stop",
			map[string]any{"last_assistant_message": big}, nil,
		))
	}
	var after time.Time
	var afterSeq int64
	users, assistants := 0, 0
	for page := 0; page < 10; page++ {
		var window []runtime.StoredEvent
		for _, event := range events {
			if event.ObservedAt.After(after) || (event.ObservedAt.Equal(after) && event.Sequence > afterSeq) {
				window = append(window, event)
			}
		}
		result := Project(Options{
			SessionID: "session-1", Product: "claude-code", Events: window,
			Sensitive: true, TurnLimit: MaxTurnLimit,
		})
		users += len(findItems(result, KindUserMessage))
		assistants += len(findItems(result, KindAssistantMessage))
		if result.NextCursor == "" {
			break
		}
		if page == 0 && !result.Truncated {
			t.Fatalf("first byte-truncated page must report truncated")
		}
		observedAt, seq, err := DecodeCursor(result.NextCursor)
		if err != nil {
			t.Fatalf("decode cursor: %v", err)
		}
		after, afterSeq = observedAt, seq
	}
	if users != turns {
		t.Fatalf("user items across pages = %d, want %d", users, turns)
	}
	if assistants != turns {
		t.Fatalf("assistant items across pages = %d, want %d", assistants, turns)
	}
}

func strconvI(value int) string {
	return strconv.FormatInt(int64(value), 10)
}
