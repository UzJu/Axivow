package app

import (
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/config"
	agentruntime "github.com/UzJu/Axivow/agent/internal/runtime"
)

// 超出 runtime.run_map_max_entries 时淘汰最久未出现的条目。
func TestRunMapEvictsOldestWhenFull(t *testing.T) {
	now := time.Now().UTC()
	a := &App{
		config:  config.Config{Runtime: config.RuntimeConfig{RunMapMaxEntries: 2}},
		runByID: map[string]string{},
	}
	a.runByID["a"] = encodeRunValue("run-a", now)
	a.runByID["b"] = encodeRunValue("run-b", now.Add(time.Second))
	a.runByID["c"] = encodeRunValue("run-c", now.Add(2*time.Second))
	a.pruneRunMap(now.Add(3 * time.Second))
	if len(a.runByID) != 2 {
		t.Fatalf("len=%d", len(a.runByID))
	}
	if _, ok := a.runByID["a"]; ok {
		t.Fatalf("最旧条目未被淘汰")
	}
}

// 每个新会话开启 run 时都必须保持映射有界。
func TestCurrentRunKeepsMapBounded(t *testing.T) {
	a := &App{
		installationID: "inst-1",
		config:         config.Config{Runtime: config.RuntimeConfig{RunMapMaxEntries: 2}},
		runByID:        map[string]string{},
	}
	for _, session := range []string{"s1", "s2", "s3", "s4"} {
		rec := agentruntime.EventRecord{
			EventID: "e-" + session, NativeEventName: "SessionStart",
			AgentProduct: "claude-code", NativeSessionID: session,
			OSUserID: "501", AgentInstanceID: "claude-a", ObservedAt: time.Now().UTC(),
		}
		if got := a.currentRun(rec); got == "" {
			t.Fatalf("session %s 未分配 run", session)
		}
	}
	if len(a.runByID) > 2 {
		t.Fatalf("runByID 有 %d 条，超过上限 2", len(a.runByID))
	}
}

// 已有 run 命中时刷新 lastSeen，且返回未编码的 run id。
func TestCurrentRunRefreshesRecency(t *testing.T) {
	a := &App{
		installationID: "inst-1",
		config:         config.Config{Runtime: config.RuntimeConfig{RunMapMaxEntries: 2}},
		runByID:        map[string]string{},
	}
	rec := agentruntime.EventRecord{
		EventID: "e1", NativeEventName: "SessionStart",
		AgentProduct: "claude-code", NativeSessionID: "s1",
		OSUserID: "501", AgentInstanceID: "claude-a", ObservedAt: time.Now().UTC(),
	}
	runID := a.currentRun(rec)
	key := "claude-code\x00501\x00claude-a\x00s1"
	if stored := a.runByID[key]; stored == "" {
		t.Fatal("runByID 未写入")
	}
	plain := agentruntime.EventRecord{
		EventID: "e2", NativeEventName: "PreToolUse",
		AgentProduct: "claude-code", NativeSessionID: "s1",
		OSUserID: "501", AgentInstanceID: "claude-a",
	}
	if got := a.currentRun(plain); got != runID {
		t.Fatalf("后续事件 run=%q，期望 %q", got, runID)
	}
	storedID, at := decodeRunValue(a.runByID[key])
	if storedID != runID || at.IsZero() {
		t.Fatalf("lastSeen 未刷新: id=%q at=%v", storedID, at)
	}
}

// 旧格式（纯 run id）仍可读取，并按最旧处理。
func TestDecodeRunValueLegacy(t *testing.T) {
	id, at := decodeRunValue("run-legacy")
	if id != "run-legacy" || !at.IsZero() {
		t.Fatalf("id=%q at=%v", id, at)
	}
	now := time.Now().UTC().Truncate(time.Nanosecond)
	encoded := encodeRunValue("run-x", now)
	gotID, gotAt := decodeRunValue(encoded)
	if gotID != "run-x" || !gotAt.Equal(now) {
		t.Fatalf("id=%q at=%v", gotID, gotAt)
	}
}
