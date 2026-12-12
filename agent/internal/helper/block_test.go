package helper

import (
	"encoding/json"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

func writeBlockProjection(t *testing.T, dir string, records ...helperBlockRecord) string {
	t.Helper()
	path := filepath.Join(dir, persistentBlockFileName)
	file := helperBlockFile{Version: 1, UpdatedAt: time.Now().UTC(), Blocks: records}
	data, err := json.Marshal(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func blockTestOptions(t *testing.T) (Options, string) {
	t.Helper()
	dir := t.TempDir()
	return Options{
		PolicyPath: filepath.Join(dir, "policy.json"),
		SpoolPath:  filepath.Join(dir, "events.jsonl"),
		Home:       dir,
	}, dir
}

func blockEnvelope(t *testing.T, product, event, session string) Envelope {
	t.Helper()
	env := NormalizeEnvelope(map[string]any{
		"hook_event_name": event,
		"session_id":      session,
		"product":         product,
	})
	if env.CoverageGap != "" {
		t.Fatalf("envelope gap: %s", env.CoverageGap)
	}
	return env
}

func TestPersistentBlockDeniesMatchingSession(t *testing.T) {
	opts, dir := blockTestOptions(t)
	writeBlockProjection(t, dir, helperBlockRecord{
		Product: "claude-code", TargetType: "session", SessionID: "s-1",
		Reason:    "persistent_block：Kill Switch 终止后保持阻断",
		ExpiresAt: time.Now().Add(time.Hour),
	})
	deny := persistentBlockDecision(opts, "claude-code", blockEnvelope(t, "claude-code", "PreToolUse", "s-1"), "inst-1", runtime.DefaultObserveBundle())
	if len(deny) == 0 {
		t.Fatal("命中的会话必须被拒绝")
	}
	if !strings.Contains(string(deny), "persistent_block") {
		t.Fatalf("deny 必须明确 persistent_block: %s", deny)
	}
}

func TestPersistentBlockIgnoresExpiredAndOtherSessions(t *testing.T) {
	opts, dir := blockTestOptions(t)
	writeBlockProjection(t, dir,
		helperBlockRecord{Product: "claude-code", TargetType: "session", SessionID: "expired", ExpiresAt: time.Now().Add(-time.Minute)},
		helperBlockRecord{Product: "claude-code", TargetType: "session", SessionID: "other", ExpiresAt: time.Now().Add(time.Hour)},
	)
	if deny := persistentBlockDecision(opts, "claude-code", blockEnvelope(t, "claude-code", "PreToolUse", "expired"), "inst-1", runtime.DefaultObserveBundle()); len(deny) != 0 {
		t.Fatalf("过期记录不应阻断: %s", deny)
	}
	if deny := persistentBlockDecision(opts, "claude-code", blockEnvelope(t, "claude-code", "PreToolUse", "s-1"), "inst-1", runtime.DefaultObserveBundle()); len(deny) != 0 {
		t.Fatalf("其他会话不应阻断: %s", deny)
	}
	if deny := persistentBlockDecision(opts, "codex", blockEnvelope(t, "codex", "PreToolUse", "other"), "inst-1", runtime.DefaultObserveBundle()); len(deny) != 0 {
		t.Fatalf("产品不匹配不应阻断: %s", deny)
	}
}

func TestPersistentBlockAgentInstanceHit(t *testing.T) {
	opts, dir := blockTestOptions(t)
	writeBlockProjection(t, dir, helperBlockRecord{
		Product: "codex", TargetType: "agent", AgentInstanceID: "inst-blocked",
		ExpiresAt: time.Now().Add(time.Hour),
	})
	deny := persistentBlockDecision(opts, "codex", blockEnvelope(t, "codex", "PreToolUse", "any-session"), "inst-blocked", runtime.DefaultObserveBundle())
	if len(deny) == 0 || !strings.Contains(string(deny), "persistent_block") {
		t.Fatalf("agent 实例命中必须拒绝: %s", deny)
	}
	if deny := persistentBlockDecision(opts, "codex", blockEnvelope(t, "codex", "PreToolUse", "any-session"), "inst-other", runtime.DefaultObserveBundle()); len(deny) != 0 {
		t.Fatalf("其他实例不应阻断: %s", deny)
	}
}

func TestPersistentBlockMissingStateAllows(t *testing.T) {
	opts, _ := blockTestOptions(t)
	if deny := persistentBlockDecision(opts, "claude-code", blockEnvelope(t, "claude-code", "PreToolUse", "s-1"), "inst-1", runtime.DefaultObserveBundle()); len(deny) != 0 {
		t.Fatalf("缺失状态文件表示无阻断: %s", deny)
	}
}

func TestPersistentBlockCorruptStateFollowsFailureMatrix(t *testing.T) {
	opts, dir := blockTestOptions(t)
	path := filepath.Join(dir, persistentBlockFileName)
	if err := os.WriteFile(path, []byte("{not-json"), 0o644); err != nil {
		t.Fatal(err)
	}
	// observe：无法确认阻断时放行并记录缺口，绝不伪装成拒绝。
	if deny := persistentBlockDecision(opts, "claude-code", blockEnvelope(t, "claude-code", "PreToolUse", "s-1"), "inst-1", runtime.DefaultObserveBundle()); len(deny) != 0 {
		t.Fatalf("observe 下损坏状态不得拒绝: %s", deny)
	}
	events, _, err := runtime.ReadEventRecords(opts.SpoolPath, 0)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, rec := range events {
		if rec.Fields["reason"] == persistentBlockGapState {
			found = true
		}
	}
	if !found {
		t.Fatalf("必须记录覆盖缺口 %s: %+v", persistentBlockGapState, events)
	}

	// block + 显式 fail_closed：才允许拒绝。
	opts.FailClosed = map[adapter.ProductID]bool{"claude-code": true}
	blockPolicy := runtime.PolicyBundle{Runtime: runtime.Policy{Mode: runtime.ModeBlock, Status: runtime.PolicyStatusActive}}
	deny := persistentBlockDecision(opts, "claude-code", blockEnvelope(t, "claude-code", "PreToolUse", "s-1"), "inst-1", blockPolicy)
	if len(deny) == 0 || !strings.Contains(string(deny), "persistent_block") {
		t.Fatalf("显式 fail_closed 下损坏状态必须拒绝: %s", deny)
	}
}

func TestPersistentBlockUnreadableStateFollowsFailureMatrix(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root 忽略文件权限，无法构造不可读状态")
	}
	if goruntime.GOOS == "windows" {
		t.Skip("Windows chmod 不提供 Unix 不可读文件语义")
	}
	opts, dir := blockTestOptions(t)
	path := writeBlockProjection(t, dir)
	if err := os.Chmod(path, 0o000); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(path, 0o644)
	if deny := persistentBlockDecision(opts, "claude-code", blockEnvelope(t, "claude-code", "PreToolUse", "s-1"), "inst-1", runtime.DefaultObserveBundle()); len(deny) != 0 {
		t.Fatalf("observe 下不可读状态不得拒绝: %s", deny)
	}
	opts.FailClosed = map[adapter.ProductID]bool{"claude-code": true}
	blockPolicy := runtime.PolicyBundle{Runtime: runtime.Policy{Mode: runtime.ModeBlock, Status: runtime.PolicyStatusActive}}
	if deny := persistentBlockDecision(opts, "claude-code", blockEnvelope(t, "claude-code", "PreToolUse", "s-1"), "inst-1", blockPolicy); len(deny) == 0 {
		t.Fatal("显式 fail_closed 下不可读状态必须拒绝")
	}
}

func TestStartupCheckRecordsGapForCorruptState(t *testing.T) {
	opts, dir := blockTestOptions(t)
	if err := os.WriteFile(filepath.Join(dir, persistentBlockFileName), []byte("{bad"), 0o644); err != nil {
		t.Fatal(err)
	}
	checkPersistentBlockStateAtStartup(opts)
	events, _, err := runtime.ReadEventRecords(opts.SpoolPath, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) == 0 {
		t.Fatal("启动检查必须记录损坏状态的覆盖缺口")
	}
	if events[0].Fields["reason"] != persistentBlockGapState {
		t.Fatalf("gap reason = %v", events[0].Fields["reason"])
	}
}

func TestServerAppliesPersistentBlockBeforeOtherDecisions(t *testing.T) {
	_, statePath := startTestHelper(t, Options{Adapter: stubAdapter{decision: `{}`}})
	dir := filepath.Dir(statePath)
	writeBlockProjection(t, dir, helperBlockRecord{
		Product: "claude-code", TargetType: "session", SessionID: "s-blocked",
		Reason:    "persistent_block：Kill Switch 终止后保持阻断",
		ExpiresAt: time.Now().Add(time.Hour),
	})
	out, err := Evaluate(statePath, "claude-code", []byte(`{"hook_event_name":"PreToolUse","session_id":"s-blocked"}`), 5*time.Second)
	if err != nil {
		t.Fatalf("Evaluate: %v", err)
	}
	if !strings.Contains(string(out), "persistent_block") || !strings.Contains(string(out), "deny") {
		t.Fatalf("命中会话的同步 Hook 必须返回 deny: %s", out)
	}
	// 其他会话继续原流程（stub 的 {} 无意见）。
	out, err = Evaluate(statePath, "claude-code", []byte(`{"hook_event_name":"PreToolUse","session_id":"s-other"}`), 5*time.Second)
	if err != nil {
		t.Fatalf("Evaluate: %v", err)
	}
	if strings.Contains(string(out), "persistent_block") {
		t.Fatalf("未命中的会话不应被阻断: %s", out)
	}
}

func TestServerPersistentBlockBeatsDeterministicAllow(t *testing.T) {
	// adapter 明确返回 allow 也不能覆盖持久阻断。
	_, statePath := startTestHelper(t, Options{Adapter: stubAdapter{
		decision: `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"allow"}}`,
	}})
	dir := filepath.Dir(statePath)
	writeBlockProjection(t, dir, helperBlockRecord{
		Product: "claude-code", TargetType: "session", SessionID: "s-blocked",
		ExpiresAt: time.Now().Add(time.Hour),
	})
	out, err := Evaluate(statePath, "claude-code", []byte(`{"hook_event_name":"PreToolUse","session_id":"s-blocked"}`), 5*time.Second)
	if err != nil {
		t.Fatalf("Evaluate: %v", err)
	}
	if !strings.Contains(string(out), "persistent_block") {
		t.Fatalf("持久阻断必须优先于 adapter allow: %s", out)
	}
}

func TestPersistentBlockStatePathUsesPolicyDir(t *testing.T) {
	if got := persistentBlockStatePath(Options{}); got != "" {
		t.Fatalf("空 PolicyPath 应返回空路径: %q", got)
	}
	got := persistentBlockStatePath(Options{PolicyPath: "/tmp/x/policy.json"})
	if got != filepath.Join("/tmp/x", persistentBlockFileName) {
		t.Fatalf("path = %q", got)
	}
}

func TestPersistentBlockMatchesEmptyProductRecord(t *testing.T) {
	rec := helperBlockRecord{TargetType: "session", SessionID: "s-1"}
	if !persistentBlockMatches(rec, adapter.ProductID(""), blockEnvelope(t, "claude-code", "PreToolUse", "s-1"), "") {
		t.Fatal("空产品记录的 session 命中应生效")
	}
	if persistentBlockMatches(rec, "claude-code", blockEnvelope(t, "claude-code", "PreToolUse", ""), "") {
		t.Fatal("缺少会话 ID 不应命中")
	}
}
