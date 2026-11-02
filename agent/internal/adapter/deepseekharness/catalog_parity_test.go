package deepseekharness

import (
	"sort"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// TestDeepSeekSessionEventCatalogParity 防止桥接目录与 Agent 事件目录漂移：
// 插件能发送的事件必须与 runtime.RegisterProductEvents 注册的集合完全一致。
func TestDeepSeekSessionEventCatalogParity(t *testing.T) {
	registered := runtime.RegisteredEventsFor(productID)
	local := append([]string(nil), observeEvents...)
	sort.Strings(local)
	if len(registered) != len(local) {
		t.Fatalf("catalog mismatch:\nadapter = %v\nruntime = %v", local, registered)
	}
	for i := range local {
		if local[i] != registered[i] {
			t.Fatalf("catalog mismatch at %d: %q != %q\nadapter = %v\nruntime = %v",
				i, local[i], registered[i], local, registered)
		}
	}
}

// TestDeepSeekLifecycleEventsAreObservableOnly 断言新增生命周期事件只观察，
// 不成为可阻断控制点。
func TestDeepSeekLifecycleEventsAreObservableOnly(t *testing.T) {
	for _, name := range []string{"agent/created", "agent/disposed", "agent/status", "session/disposed"} {
		found := false
		for _, event := range observeEvents {
			if event == name {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("%q missing from the bridge catalog", name)
		}
	}
	for _, name := range synchronousEvents {
		switch name {
		case "agent/created", "agent/disposed", "agent/status", "session/disposed":
			t.Fatalf("%q must not be a synchronous control point", name)
		}
	}
}
