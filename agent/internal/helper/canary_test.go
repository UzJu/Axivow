package helper

import (
	"context"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/judgebridge"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// 同一 session 的不同 payload 必须落在同一 canary arm；旧实现按 payload
// sha256 分桶，同一会话会跨 arm 抖动。
func TestStableCanaryBucketSessionStableAcrossPayloads(t *testing.T) {
	sessionID := "sess-stable-1"
	identity := canaryIdentity(sessionID, "inst-1", "", "")
	wantBucket := stableCanaryBucket(identity)
	wantAllowed := canaryAllows(50, identity)
	for i := 0; i < 256; i++ {
		payload := []byte(strings.Repeat("x", i) + sessionID)
		payloadHash := hashPayload(payload)
		eventIdentity := canaryIdentity(sessionID, "inst-1", "event-"+payloadHash, payloadHash)
		if got := stableCanaryBucket(eventIdentity); got != wantBucket {
			t.Fatalf("同一 session 的 payload#%d 落桶变化: got %d want %d", i, got, wantBucket)
		}
		if got := canaryAllows(50, eventIdentity); got != wantAllowed {
			t.Fatalf("同一 session 的 payload#%d arm 变化: got %v want %v", i, got, wantAllowed)
		}
	}
	// 有 session 时 payload 哈希不得参与 identity。
	if a, b := canaryIdentity(sessionID, "inst-1", "", "hash-a"), canaryIdentity(sessionID, "inst-1", "", "hash-b"); a != b {
		t.Fatalf("payload 哈希泄漏进 session identity: %q != %q", a, b)
	}
}

// 不同 session 应大致均匀分布到 0-99 桶；50% canary 的命中率应接近 50%。
func TestStableCanaryBucketDistributesSessions(t *testing.T) {
	const sessions = 5000
	seen := make(map[int]struct{}, 100)
	allowed := 0
	for i := 0; i < sessions; i++ {
		identity := canaryIdentity("session-"+strconv.Itoa(i), "", "", "")
		bucket := stableCanaryBucket(identity)
		if bucket < 0 || bucket > 99 {
			t.Fatalf("bucket 越界: %d", bucket)
		}
		seen[bucket] = struct{}{}
		if canaryAllows(50, identity) {
			allowed++
		}
	}
	if len(seen) != 100 {
		t.Fatalf("5000 个 session 只覆盖 %d 个桶，分布不均", len(seen))
	}
	ratio := float64(allowed) / sessions
	if ratio < 0.45 || ratio > 0.55 {
		t.Fatalf("50%% canary 命中率 %.4f 偏离期望", ratio)
	}
}

// 0/100 边界保持现有策略语义：0 与 100 都表示全量研判；1..99 使用稳定桶，
// 且仅当 bucket < percent 时命中（bucket=99 在 99% 时不命中）。
func TestCanaryAllowsBoundarySemantics(t *testing.T) {
	identity := canaryIdentity("boundary-session", "", "", "")
	if !canaryAllows(0, identity) {
		t.Fatal("CanaryPercent=0 应按现有语义全量研判")
	}
	if !canaryAllows(100, identity) {
		t.Fatal("CanaryPercent=100 应全量研判")
	}
	low := identityForBucket(t, 0)
	high := identityForBucket(t, 99)
	belowHigh := identityForBucket(t, 98)
	if !canaryAllows(1, low) {
		t.Fatal("bucket=0 在 1% 时应命中")
	}
	if !canaryAllows(99, belowHigh) {
		t.Fatal("bucket=98 在 99% 时应命中")
	}
	if canaryAllows(99, high) {
		t.Fatal("bucket=99 在 99% 时不应命中")
	}
	if !canaryAllows(100, high) {
		t.Fatal("bucket=99 在 100% 时应命中")
	}
}

// 端到端校验同步研判使用 session 分桶而不是 payload 分桶。
func TestJudgeSyncCanaryStablePerSession(t *testing.T) {
	var calls atomic.Int32
	srv, err := judgebridge.Start(judgebridge.Options{
		Handler: func(context.Context, judgebridge.Request) (judgebridge.Response, error) {
			calls.Add(1)
			return judgebridge.Response{Verdict: "benign", Confidence: 0.9}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	home := t.TempDir()
	if err := judgebridge.SaveState(judgebridge.StatePath(home), judgebridge.State{URL: srv.URL(), Capability: srv.Capability()}); err != nil {
		t.Fatal(err)
	}
	policy := runtime.PolicyBundle{
		Version: "p-canary",
		Runtime: runtime.Policy{
			Mode: runtime.ModeObserve,
			Judgment: &runtime.JudgmentPolicy{Sync: runtime.JudgmentSync{
				Enabled: true, Events: []string{"PreToolUse"}, TimeoutMS: 1000, CanaryPercent: 50,
			}},
		},
	}
	judged, skipped := canarySessionsFor(50)
	opts := Options{Home: home}
	for _, command := range []string{"echo one", "echo two"} {
		payload := []byte(`{"hook_event_name":"PreToolUse","session_id":"` + skipped +
			`","tool_name":"Bash","tool_input":{"command":"` + command + `"}}`)
		if out := judgeSync(context.Background(), opts, "claude-code", payload, policy, "inst-1", judgeHistory{}); out != nil {
			t.Fatalf("canary 外 session 不应研判: %q", string(out))
		}
	}
	if calls.Load() != 0 {
		t.Fatalf("canary 外 session 的不同 payload 不得调用模型，实际调用 %d 次", calls.Load())
	}
	payload := []byte(`{"hook_event_name":"PreToolUse","session_id":"` + judged +
		`","tool_name":"Bash","tool_input":{"command":"echo hi"}}`)
	if out := judgeSync(context.Background(), opts, "claude-code", payload, policy, "inst-1", judgeHistory{}); out != nil {
		t.Fatalf("benign 研判不应产生 deny: %q", string(out))
	}
	if calls.Load() != 1 {
		t.Fatalf("canary 内 session 应调用一次模型，实际 %d 次", calls.Load())
	}
}

// session 为空时按安装/端点标识、事件标识、payload 哈希依次回退。
func TestCanaryIdentityFallbackOrder(t *testing.T) {
	cases := []struct {
		name                                 string
		sessionID, instanceID, eventID, hash string
		want                                 string
	}{
		{"session", "s", "i", "e", "p", "session\x00s"},
		{"instance", "", "i", "e", "p", "instance\x00i"},
		{"event", "", "", "e", "p", "event\x00e"},
		{"payload", "", "", "", "p", "payload\x00p"},
	}
	for _, tc := range cases {
		if got := canaryIdentity(tc.sessionID, tc.instanceID, tc.eventID, tc.hash); got != tc.want {
			t.Fatalf("%s 回退错误: got %q want %q", tc.name, got, tc.want)
		}
	}
}

func identityForBucket(t *testing.T, want int) string {
	t.Helper()
	for i := 0; i < 1_000_000; i++ {
		identity := canaryIdentity("bucket-"+strconv.Itoa(i), "", "", "")
		if stableCanaryBucket(identity) == want {
			return identity
		}
	}
	t.Fatalf("找不到 bucket=%d 的 identity", want)
	return ""
}

func canarySessionsFor(percent int) (judged, skipped string) {
	for i := 0; i < 1000; i++ {
		id := "canary-session-" + strconv.Itoa(i)
		if canaryAllows(percent, canaryIdentity(id, "inst-1", "", "")) {
			if judged == "" {
				judged = id
			}
		} else if skipped == "" {
			skipped = id
		}
		if judged != "" && skipped != "" {
			return judged, skipped
		}
	}
	return judged, skipped
}
