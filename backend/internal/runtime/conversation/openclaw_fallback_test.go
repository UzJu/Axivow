package conversation

import (
	"testing"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

func openClawEvent(id string, sequence int64, name string, normalized map[string]any) runtime.StoredEvent {
	event := conversationEvent(id, sequence, name, normalized, nil)
	event.AgentProduct = "openclaw"
	return event
}

func projectOpenClaw(events []runtime.StoredEvent, windowFull bool) Result {
	return Project(Options{
		SessionID:  "openclaw-session",
		Product:    "openclaw",
		Events:     events,
		Sensitive:  true,
		TurnLimit:  DefaultTurnLimit,
		WindowFull: windowFull,
	})
}

// OpenClaw 2026.4.x 没有 before_agent_run：用户输入应从每个 run 的首条
// llm_input 派生，且同一 run 的后续 llm_input 不重复开启轮次。
func TestProjectDerivesOpenClawUserPromptFromLLMInput(t *testing.T) {
	events := []runtime.StoredEvent{
		openClawEvent("s1", 1, "session_start", map[string]any{}),
		openClawEvent("i1", 2, "llm_input", map[string]any{"prompt": "hi", "run_id": "r1"}),
		openClawEvent("o1", 3, "llm_output", map[string]any{"output": "hello", "run_id": "r1"}),
		// 同一个用户轮次会触发多次模型调用，每次 prompt 相同但 run_id 不同：
		// 必须折叠为同一个用户轮次。
		openClawEvent("i1b", 4, "llm_input", map[string]any{"prompt": "hi", "run_id": "r3"}),
		openClawEvent("i2", 5, "llm_input", map[string]any{"prompt": "next", "run_id": "r2"}),
		openClawEvent("o2", 6, "llm_output", map[string]any{"output": "answer", "run_id": "r2"}),
	}
	result := projectOpenClaw(events, false)

	users := findItems(result, KindUserMessage)
	if len(users) != 2 {
		t.Fatalf("user items = %d, want 2: %+v", len(users), result.Items)
	}
	if users[0].Text != "hi" || users[1].Text != "next" {
		t.Fatalf("user texts = %q, %q", users[0].Text, users[1].Text)
	}
	for _, item := range users {
		if item.TextState != TextObserved {
			t.Fatalf("text state = %q, want observed", item.TextState)
		}
		if item.Attrs["derived_from"] != OpenClawUserPromptSourceLLMInput {
			t.Fatalf("derived_from = %v, want %q", item.Attrs["derived_from"], OpenClawUserPromptSourceLLMInput)
		}
	}
	if users[0].TurnID == users[1].TurnID {
		t.Fatalf("derived turns must differ: %q", users[0].TurnID)
	}
	assistants := findItems(result, KindAssistantMessage)
	if len(assistants) != 2 {
		t.Fatalf("assistant items = %d, want 2: %+v", len(assistants), result.Items)
	}
	if assistants[0].Text != "hello" || assistants[1].Text != "answer" {
		t.Fatalf("assistant texts = %q, %q", assistants[0].Text, assistants[1].Text)
	}
	if result.Coverage.Prompt != CoverageObserved {
		t.Fatalf("prompt coverage = %q, want observed", result.Coverage.Prompt)
	}
}

// 有 before_agent_run 的会话保持原投影：llm_input 只作模型输入，不生成第二个用户轮次。
func TestProjectKeepsBeforeAgentRunAsPrimaryUserTurn(t *testing.T) {
	events := []runtime.StoredEvent{
		openClawEvent("s1", 1, "session_start", map[string]any{}),
		openClawEvent("a1", 2, "before_agent_run", map[string]any{"prompt": "hi"}),
		openClawEvent("i1", 3, "llm_input", map[string]any{"prompt": "hi", "run_id": "r1"}),
		openClawEvent("o1", 4, "llm_output", map[string]any{"output": "hello", "run_id": "r1"}),
	}
	result := projectOpenClaw(events, false)
	users := findItems(result, KindUserMessage)
	if len(users) != 1 {
		t.Fatalf("user items = %d, want 1: %+v", len(users), result.Items)
	}
	if users[0].Text != "hi" || users[0].ID != "user:a1" {
		t.Fatalf("primary user item changed: %+v", users[0])
	}
	if _, derived := users[0].Attrs["derived_from"]; derived {
		t.Fatalf("before_agent_run must not be marked derived: %+v", users[0].Attrs)
	}
}

// 不完整的窗口不做派生：第一页可能只看到某个 run 中段的 llm_input。
func TestProjectSkipsOpenClawFallbackOnPartialWindow(t *testing.T) {
	events := []runtime.StoredEvent{
		openClawEvent("i1", 1, "llm_input", map[string]any{"prompt": "hi", "run_id": "r1"}),
		openClawEvent("o1", 2, "llm_output", map[string]any{"output": "hello", "run_id": "r1"}),
	}
	result := projectOpenClaw(events, true)
	if users := findItems(result, KindUserMessage); len(users) != 0 {
		t.Fatalf("partial window must not derive users: %+v", users)
	}
}

// 非 OpenClaw 产品不受影响。
func TestProjectFallbackIsOpenClawOnly(t *testing.T) {
	events := []runtime.StoredEvent{
		conversationEvent("i1", 1, "llm_input", map[string]any{"prompt": "hi", "run_id": "r1"}, nil),
	}
	result := projectTest(events, true, DefaultTurnLimit)
	if users := findItems(result, KindUserMessage); len(users) != 0 {
		t.Fatalf("claude-code must not derive users from llm_input: %+v", users)
	}
}
