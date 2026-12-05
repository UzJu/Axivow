package postgres

import (
	"testing"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// S7：DeepSeek Harness 执行前阶段的任务键稳定性。身份齐全时同一调用只产生
// 一个键；缺任一身份时不合并（回到 event id 幂等）。

func harnessPreEvent(eventID, name, runID, toolID string, fields string) runtime.Event {
	return runtime.Event{
		EventID:         eventID,
		InstallationID:  "install-1",
		AgentProduct:    "deepseek-harness",
		AgentInstanceID: "agent-instance-1",
		SessionRunID:    runID,
		NativeToolID:    toolID,
		NativeEventName: name,
		NormalizedJSON:  []byte(fields),
	}
}

func TestActionKeySharedByPrePhaseEntries(t *testing.T) {
	pre := harnessPreEvent("e-pre", "tools/pre-execute", "run-1", "call-1", `{}`)
	call := harnessPreEvent("e-call", "tool/call", "run-1", "call-1", `{"tool_call_id":"call-1"}`)
	preKey, ok := actionKeyFor(pre, "session-1")
	if !ok {
		t.Fatal("完整身份应产生阶段键")
	}
	callKey, ok := actionKeyFor(call, "session-1")
	if !ok || callKey != preKey {
		t.Fatalf("同一次调用必须共享阶段键: %q vs %q", preKey, callKey)
	}

	// 任一身份变化都必须换键，不能把不同调用合并。
	variants := map[string]runtime.Event{
		"其他调用":   func() runtime.Event { e := call; e.NativeToolID = "call-2"; return e }(),
		"其他 run": func() runtime.Event { e := call; e.SessionRunID = "run-2"; return e }(),
		"其他安装":   func() runtime.Event { e := call; e.InstallationID = "install-2"; return e }(),
		"其他实例":   func() runtime.Event { e := call; e.AgentInstanceID = "agent-instance-2"; return e }(),
		"其他产品":   func() runtime.Event { e := call; e.AgentProduct = "codex"; return e }(),
	}
	for name, event := range variants {
		key, ok := actionKeyFor(event, "session-1")
		if !ok {
			t.Fatalf("%s 应仍可产生键（身份齐全）", name)
		}
		if key == preKey {
			t.Fatalf("%s 不得与基准调用共享阶段键", name)
		}
	}
	if _, ok := actionKeyFor(call, "session-2"); !ok {
		t.Fatal("其他会话仍可产生独立键")
	}
}

func TestActionKeyMissingIdentityFallsBack(t *testing.T) {
	cases := map[string]runtime.Event{
		"缺 call id": harnessPreEvent("e1", "tool/call", "run-1", "", `{}`),
		"缺 run id":  harnessPreEvent("e2", "tool/call", "", "call-1", `{}`),
		"缺安装": func() runtime.Event {
			e := harnessPreEvent("e3", "tool/call", "run-1", "call-1", `{}`)
			e.InstallationID = ""
			return e
		}(),
		"缺产品实例": func() runtime.Event {
			e := harnessPreEvent("e4", "tool/call", "run-1", "call-1", `{}`)
			e.AgentInstanceID = ""
			return e
		}(),
	}
	for name, event := range cases {
		if key, ok := actionKeyFor(event, "session-1"); ok || key != "" {
			t.Fatalf("%s 不得产生阶段键: %q", name, key)
		}
	}
	// call id 也可以来自已入库的 normalized 字段。
	fallback := harnessPreEvent("e5", "tools/pre-execute", "run-1", "", `{"tool_call_id":"call-9"}`)
	if _, ok := actionKeyFor(fallback, "session-1"); !ok {
		t.Fatal("normalized tool_call_id 应可作为调用身份")
	}
}

func TestPrePhaseEventRoles(t *testing.T) {
	if primary, ok := prePhaseEvent("tools/pre-execute"); !ok || !primary {
		t.Fatal("tools/pre-execute 是立即调度的主入口")
	}
	if primary, ok := prePhaseEvent("tool/call"); !ok || primary {
		t.Fatal("tool/call 是延迟的降级入口")
	}
	if _, ok := prePhaseEvent("tool/result"); ok {
		t.Fatal("结果阶段不共享执行前阶段键")
	}
}
