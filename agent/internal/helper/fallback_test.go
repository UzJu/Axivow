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

func hasDecision(recs []runtime.EventRecord) bool {
	for _, rec := range recs {
		if rec.NativeEventName == "AxivowPolicyDecision" {
			return true
		}
	}
	return false
}

// helper 不可用时按 D1=C：observe/offline/未显式 fail_closed/非同步控制点一律
// 放行并记录缺口；enforce + 显式 fail_closed 的同步控制点按失败关闭拒绝，
// 并写 AxivowPolicyDecision。
func TestFailClosedFallbackAppliesFailureMatrix(t *testing.T) {
	cases := []struct {
		name       string
		payload    []byte
		policyJSON string
		failClosed bool
		offline    bool
		wantDeny   bool
	}{
		{"observe", bashPayload, `{"version":"v1","mode":"observe"}`, false, false, false},
		{"block", bashPayload, `{"version":"v1","mode":"block"}`, false, false, false},
		{"fail_closed", bashPayload, `{"version":"v1","mode":"block"}`, true, false, true},
		{"offline", bashPayload, `{"version":"v1","mode":"block"}`, true, true, false},
		{"observe_event", []byte(`{"hook_event_name":"PostToolUse","session_id":"s1","tool_name":"Bash","tool_input":{"command":"echo hi"}}`),
			`{"version":"v1","mode":"block"}`, true, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			opts := fallbackOpts(t, tc.policyJSON, tc.failClosed, tc.offline)
			out := FailClosedFallback(opts, "claude-code", tc.payload, "inst")
			records := readSpoolRecords(t, opts.SpoolPath)
			if tc.wantDeny {
				if !strings.Contains(string(out), "deny") {
					t.Fatalf("%s 模式必须按 fail_closed 拒绝: %s", tc.name, out)
				}
				if !hasDecision(records) {
					t.Fatal("fail_closed 拒绝必须写 AxivowPolicyDecision")
				}
				return
			}
			if len(out) != 0 {
				t.Fatalf("%s 模式不得输出阻断决策: %s", tc.name, out)
			}
			if hasDecision(records) {
				t.Fatal("回退放行不得写 AxivowPolicyDecision")
			}
			if !hasGap(records) {
				t.Fatal("回退放行必须记录覆盖缺口")
			}
		})
	}
}

func hasGap(recs []runtime.EventRecord) bool {
	for _, rec := range recs {
		if rec.NativeEventName == runtime.CoverageGapEventName {
			return true
		}
	}
	return false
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
	if len(out) == 0 || !strings.Contains(string(out), "deny") || !strings.Contains(string(out), "persistent_block") {
		t.Fatalf("blocked session must deny even for read-only tools: %s", out)
	}
}
