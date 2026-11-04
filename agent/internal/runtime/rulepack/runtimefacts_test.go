package rulepack

import (
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
)

func usageEvent(product, messageID string, tokens int64) adapter.RuntimeEvent {
	return adapter.RuntimeEvent{
		Product:         adapter.ProductID(product),
		NativeEventName: "assistant/message",
		NativeSessionID: "session-1",
		Fields: map[string]any{
			"message_id":   messageID,
			"usage":        map[string]any{"totalTokens": tokens},
			"usage_tokens": tokens,
		},
	}
}

// 同一条原生消息重投只累计一次用量。
func TestUsageAccumulatesOncePerMessage(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	event := usageEvent("deepseek-harness", "m1", 20)
	for i := 0; i < 3; i++ {
		EvaluateWithOptions(event, nil, Options{SessionID: "session-1", StateDir: dir, Now: now})
	}
	store, err := loadSessionStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	state := store.state("session-1")
	if state.UsageTokens != 20 || !state.UsageObserved {
		t.Fatalf("usage = %+v, want one 20-token message", state)
	}

	EvaluateWithOptions(usageEvent("deepseek-harness", "m2", 5), nil, Options{SessionID: "session-1", StateDir: dir, Now: now})
	store, _ = loadSessionStore(dir)
	if got := store.state("session-1").UsageTokens; got != 25 {
		t.Fatalf("usage = %d, want 25", got)
	}
}

// 缺少消息身份时不累计，并记录覆盖缺口，避免重复计费。
func TestUsageWithoutMessageIdentityIsNotCounted(t *testing.T) {
	dir := t.TempDir()
	event := usageEvent("deepseek-harness", "", 20)
	result := EvaluateWithOptions(event, nil, Options{SessionID: "session-1", StateDir: dir, Now: time.Now()})
	store, _ := loadSessionStore(dir)
	if state := store.state("session-1"); state.UsageTokens != 0 || state.UsageObserved {
		t.Fatalf("unidentified usage counted: %+v", state)
	}
	found := false
	for _, coverage := range result.Coverage {
		if coverage.Path == "usage_message_id" {
			found = true
		}
	}
	if !found {
		t.Fatalf("missing identity coverage not reported: %+v", result.Coverage)
	}
}

// 子会话只按显式 origin 记录委派边。
func TestDelegationRequiresExplicitSubagentOrigin(t *testing.T) {
	dir := t.TempDir()
	delegated := &facts{}
	store, _ := loadSessionStore(dir)
	event := adapter.RuntimeEvent{
		Product:         "deepseek-harness",
		NativeEventName: "session/created",
		NativeAgentID:   "agent-child",
		Fields: map[string]any{
			"origin": "subagent", "parent_session_id": "parent-1",
		},
	}
	load := func() (*sessionStore, string) { return store, "" }
	recordRuntimeFacts(delegated, event, load, "child-1", time.Now())
	if err := store.save(time.Now()); err != nil {
		t.Fatal(err)
	}
	loaded, _ := loadSessionStore(dir)
	state := loaded.state("child-1")
	if state.DelegationDepth != 1 || len(state.DelegationSeen) != 1 {
		t.Fatalf("delegation = %+v", state)
	}

	plain := event
	plain.Fields = map[string]any{}
	forkFacts := &facts{}
	recordRuntimeFacts(forkFacts, plain, load, "child-2", time.Now())
	if len(forkFacts.coverage) != 0 {
		t.Fatalf("plain fork produced coverage: %+v", forkFacts.coverage)
	}
}
