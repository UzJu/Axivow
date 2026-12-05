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

// 工具与数据授权已从产品移除：helper 不可用时，回退路径不得再按授权/失败
// 策略拒绝工具调用，也不得伪造放行决策；只有持久阻断投影可以拒绝。
func TestFailClosedFallbackNeverAuthorizesTools(t *testing.T) {
	cases := []struct {
		name       string
		policyJSON string
		failClosed bool
		offline    bool
	}{
		{"observe", `{"version":"v1","mode":"observe"}`, false, false},
		{"block", `{"version":"v1","mode":"block"}`, false, false},
		{"fail_closed", `{"version":"v1","mode":"block"}`, true, false},
		{"offline", `{"version":"v1","mode":"block"}`, true, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			opts := fallbackOpts(t, tc.policyJSON, tc.failClosed, tc.offline)
			for _, tool := range []string{"Bash", "Edit", "Write"} {
				payload := []byte(`{"hook_event_name":"PreToolUse","session_id":"s1","tool_name":"` + tool + `","tool_input":{"command":"echo hi"}}`)
				out := FailClosedFallback(opts, "claude-code", payload, "inst")
				if len(out) != 0 {
					t.Fatalf("%s 模式 helper 离线时 %s 不得输出 block: %s", tc.name, tool, out)
				}
			}
			if hasDecision(readSpoolRecords(t, opts.SpoolPath)) {
				t.Fatal("回退放行不得写 AxivowPolicyDecision")
			}
		})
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
	if len(out) == 0 || !strings.Contains(string(out), "deny") || !strings.Contains(string(out), "persistent_block") {
		t.Fatalf("blocked session must deny even for read-only tools: %s", out)
	}
}
