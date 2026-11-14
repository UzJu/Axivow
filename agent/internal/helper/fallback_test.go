package helper

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

func fallbackOptions(t *testing.T, blockedSession string) Options {
	t.Helper()
	dir := t.TempDir()
	policy := filepath.Join(dir, "policy-cache.json")
	if err := os.WriteFile(policy, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if blockedSession != "" {
		file := helperBlockFile{
			Version:   1,
			UpdatedAt: time.Now().UTC(),
			Blocks: []helperBlockRecord{{
				Product:    "claude-code",
				TargetType: "session",
				SessionID:  blockedSession,
				Reason:     "persistent_block: test",
				CreatedAt:  time.Now().UTC(),
				ExpiresAt:  time.Now().UTC().Add(time.Hour),
			}},
		}
		data, err := json.Marshal(file)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, persistentBlockFileName), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return Options{PolicyPath: policy, SpoolPath: filepath.Join(dir, "events.jsonl")}
}

// fallbackOpts 写一份本地策略缓存并构造 fail_closed/offline 选项。
func fallbackOpts(t *testing.T, policyJSON string, failClosed, offline bool) Options {
	t.Helper()
	dir := t.TempDir()
	policy := filepath.Join(dir, "policy.json")
	if err := os.WriteFile(policy, []byte(policyJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	return Options{
		PolicyPath: policy,
		SpoolPath:  filepath.Join(dir, "events.jsonl"),
		FailClosed: map[adapter.ProductID]bool{"claude-code": failClosed},
		Offline:    offline,
	}
}

var bashPayload = []byte(`{"hook_event_name":"PreToolUse","session_id":"s1","tool_name":"Bash","tool_input":{"command":"rm -rf /tmp/x"}}`)

func readSpoolRecords(t *testing.T, spoolPath string) []runtime.EventRecord {
	t.Helper()
	recs, _, err := runtime.ReadEventRecords(spoolPath, 0)
	if err != nil {
		t.Fatal(err)
	}
	return recs
}

func hasGapReason(recs []runtime.EventRecord, reason string) bool {
	for _, rec := range recs {
		if rec.NativeEventName == runtime.CoverageGapEventName && rec.Fields["reason"] == reason {
			return true
		}
	}
	return false
}

func hasDecision(recs []runtime.EventRecord) bool {
	for _, rec := range recs {
		if rec.NativeEventName == "AxivowPolicyDecision" {
			return true
		}
	}
	return false
}

func TestFailClosedFallbackObserveModeNeverDenies(t *testing.T) {
	opts := fallbackOpts(t, `{"version":"v1","mode":"observe"}`, false, false)
	for _, tool := range []string{"Bash", "Edit", "Write"} {
		payload := []byte(`{"hook_event_name":"PreToolUse","session_id":"s1","tool_name":"` + tool + `","tool_input":{"command":"echo hi"}}`)
		out := FailClosedFallback(opts, "claude-code", payload, "inst")
		if len(out) != 0 {
			t.Fatalf("observe 模式 helper 离线时 %s 不得输出 block: %s", tool, out)
		}
	}
	if !hasGapReason(readSpoolRecords(t, opts.SpoolPath), "hook_fallback_observe") {
		t.Fatal("observe 降级必须记录 hook_fallback_observe 缺口")
	}
	if hasDecision(readSpoolRecords(t, opts.SpoolPath)) {
		t.Fatal("observe 降级不得写 AxivowPolicyDecision")
	}
}

func TestFailClosedFallbackExplicitFailClosedDenies(t *testing.T) {
	opts := fallbackOpts(t, `{"version":"v1","mode":"block"}`, true, false)
	out := FailClosedFallback(opts, "claude-code", bashPayload, "inst")
	if len(out) == 0 || !containsAll(string(out), "deny", "fail closed") {
		t.Fatalf("显式 fail_closed 必须拒绝: %s", out)
	}
	recs := readSpoolRecords(t, opts.SpoolPath)
	if !hasDecision(recs) {
		t.Fatalf("拒绝必须写 AxivowPolicyDecision: %+v", recs)
	}
	if hasGapReason(recs, "hook_fallback_observe") {
		t.Fatalf("拒绝路径不应记录 observe 缺口: %+v", recs)
	}
}

func TestFailClosedFallbackBlockWithoutFailClosedAllowsWithGap(t *testing.T) {
	opts := fallbackOpts(t, `{"version":"v1","mode":"block"}`, false, false)
	out := FailClosedFallback(opts, "claude-code", bashPayload, "inst")
	if len(out) != 0 {
		t.Fatalf("未显式 fail_closed 时 helper 离线不得无条件拒绝: %s", out)
	}
	recs := readSpoolRecords(t, opts.SpoolPath)
	if !hasGapReason(recs, "helper_unavailable_fail_open") {
		t.Fatalf("降级放行必须记录缺口: %+v", recs)
	}
	if hasDecision(recs) {
		t.Fatalf("放行不得伪造决策: %+v", recs)
	}
}

func TestFailClosedFallbackOfflineModeIsExplicit(t *testing.T) {
	opts := fallbackOpts(t, `{"version":"v1","mode":"block"}`, true, true)
	out := FailClosedFallback(opts, "claude-code", bashPayload, "inst")
	if len(out) != 0 {
		t.Fatalf("backend.offline 下不得把「无控制面」伪装成阻断: %s", out)
	}
	if !hasGapReason(readSpoolRecords(t, opts.SpoolPath), "offline_no_control_plane") {
		t.Fatal("offline 必须记录 offline_no_control_plane 缺口")
	}
}

func TestFailClosedFallbackAllowsReadOnlyTool(t *testing.T) {
	out := FailClosedFallback(fallbackOptions(t, ""), adapter.ProductID("claude-code"),
		[]byte(`{"hook_event_name":"PreToolUse","session_id":"s1","tool_name":"Read","tool_input":{"file_path":"/tmp/a"}}`), "inst-1")
	if len(out) != 0 {
		t.Fatalf("read-only fallback should not deny: %s", out)
	}
}

func TestFailClosedFallbackHonorsPersistentBlock(t *testing.T) {
	out := FailClosedFallback(fallbackOptions(t, "blocked-session"), adapter.ProductID("claude-code"),
		[]byte(`{"hook_event_name":"PreToolUse","session_id":"blocked-session","tool_name":"Read","tool_input":{"file_path":"/tmp/a"}}`), "inst-1")
	if len(out) == 0 || !containsAll(string(out), "deny", "persistent_block") {
		t.Fatalf("blocked session must deny even for read-only tools: %s", out)
	}
}

func containsAll(value string, parts ...string) bool {
	for _, part := range parts {
		if !strings.Contains(value, part) {
			return false
		}
	}
	return true
}
