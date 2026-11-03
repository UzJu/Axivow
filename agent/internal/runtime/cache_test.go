package runtime

import (
	"os"
	"path/filepath"
	goruntime "runtime"
	"testing"
	"time"
)

func TestSaveAndLoadPolicyRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "policy-cache.json")
	want := Policy{
		Version:           "rev-7",
		Mode:              ModeBlock,
		ExpiresAtUnixNano: time.Now().Add(time.Hour).UnixNano(),
		FailureMode:       FailureModeClosed,
		Rules: []Rule{{
			ID: "r1", Priority: 100, Event: "PreToolUse", Field: "tool_input",
			Detector: "secret.api_key", Action: ActionDeny,
		}},
	}
	if err := SavePolicy(path, want); err != nil {
		t.Fatalf("SavePolicy 失败: %v", err)
	}
	got := LoadPolicy(path)
	if got.Version != want.Version || got.Mode != want.Mode {
		t.Fatalf("版本/模式未往返: %+v", got)
	}
	if got.ExpiresAtUnixNano != want.ExpiresAtUnixNano {
		t.Fatalf("过期时间未持久化: got=%d want=%d", got.ExpiresAtUnixNano, want.ExpiresAtUnixNano)
	}
	if got.FailureMode != want.FailureMode {
		t.Fatalf("failureMode 未持久化: got=%q want=%q", got.FailureMode, want.FailureMode)
	}
	if len(got.Rules) != 1 || got.Rules[0] != want.Rules[0] {
		t.Fatalf("规则未往返: %+v", got.Rules)
	}
	if got.Status != PolicyStatusActive {
		t.Fatalf("未过期策略应为 active，得到 %q（%s）", got.Status, got.StatusReason)
	}
}

func TestSavePolicyFilePermissions(t *testing.T) {
	if goruntime.GOOS == "windows" {
		t.Skip("Windows 使用 ACL 而非 Unix mode；0600/0644 断言不适用")
	}
	path := filepath.Join(t.TempDir(), "shared", "policy-cache.json")
	if err := SavePolicy(path, DefaultObservePolicy()); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	// 策略不是秘密，用户级 Hook 需要读取；POSIX 上文件权限必须为 0644。
	// Windows 不落实 POSIX 权限位，只断言文件已写出。
	if goruntime.GOOS != "windows" {
		if mode := info.Mode().Perm(); mode != 0o644 {
			t.Fatalf("策略缓存文件权限应为 0644，得到 %o", mode)
		}
	}
}

func TestLoadPolicyMissingFallsBackObserve(t *testing.T) {
	got := LoadPolicy(filepath.Join(t.TempDir(), "absent.json"))
	if got.Mode != ModeObserve || got.Status != PolicyStatusMissing {
		t.Fatalf("缺失缓存应回退 Observe 并标记 missing，得到 %+v", got)
	}
}

func TestLoadPolicyCorruptFallsBackObserve(t *testing.T) {
	path := filepath.Join(t.TempDir(), "policy.json")
	if err := os.WriteFile(path, []byte("not-json"), 0o600); err != nil {
		t.Fatal(err)
	}
	got := LoadPolicy(path)
	if got.Mode != ModeObserve || got.Status != PolicyStatusInvalid {
		t.Fatalf("损坏缓存应回退 Observe 并标记 invalid，得到 %+v", got)
	}
}

func TestLoadPolicyInvalidModeFallsBackObserve(t *testing.T) {
	path := filepath.Join(t.TempDir(), "policy.json")
	if err := os.WriteFile(path, []byte(`{"version":"1","mode":"enforce"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	got := LoadPolicy(path)
	if got.Mode != ModeObserve || got.Status != PolicyStatusInvalid {
		t.Fatalf("非法模式应回退 Observe 并标记 invalid，得到 %+v", got)
	}
}

func TestLoadPolicyExpiredFailOpen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "policy.json")
	expired := Policy{
		Version:           "rev-old",
		Mode:              ModeBlock,
		ExpiresAtUnixNano: time.Now().Add(-time.Minute).UnixNano(),
		FailureMode:       FailureModeOpen,
		Rules: []Rule{{
			ID: "r1", Priority: 1, Event: "UserPromptSubmit",
			Detector: "secret.api_key", Action: ActionDeny,
		}},
	}
	if err := SavePolicy(path, expired); err != nil {
		t.Fatal(err)
	}
	got := LoadPolicy(path)
	if got.Mode != ModeObserve {
		t.Fatalf("过期 fail open 应降级 Observe，得到 %q", got.Mode)
	}
	if got.Status != PolicyStatusExpiredFailOpen || got.StatusReason == "" {
		t.Fatalf("应记录过期 fail open 状态与原因，得到 %+v", got)
	}
	if len(got.Rules) != 0 {
		t.Fatalf("过期策略不应保留可执行规则，得到 %+v", got.Rules)
	}
	d := Decide(got, event("UserPromptSubmit"), map[string]bool{"secret.api_key": true})
	if d.Action == ActionDeny {
		t.Fatal("过期 fail open 策略不得阻断")
	}
}

func TestLoadPolicyExpiredFailClosed(t *testing.T) {
	path := filepath.Join(t.TempDir(), "policy.json")
	expired := Policy{
		Version:           "rev-old",
		Mode:              ModeBlock,
		ExpiresAtUnixNano: time.Now().Add(-time.Minute).UnixNano(),
		FailureMode:       FailureModeClosed,
		Rules: []Rule{{
			ID: "r1", Priority: 1, Event: "UserPromptSubmit",
			Detector: "secret.api_key", Action: ActionDeny,
		}},
	}
	if err := SavePolicy(path, expired); err != nil {
		t.Fatal(err)
	}
	got := LoadPolicy(path)
	if got.Mode != ModeBlock || got.FailureMode != FailureModeClosed {
		t.Fatalf("过期 fail closed 应返回 block+closed，得到 %+v", got)
	}
	if got.Status != PolicyStatusExpiredFailClosed || got.StatusReason == "" {
		t.Fatalf("应记录过期 fail closed 状态与原因，得到 %+v", got)
	}
	if len(got.Rules) != 0 {
		t.Fatalf("过期 fail closed 不应执行原规则，得到 %+v", got.Rules)
	}
	for _, name := range []string{"UserPromptSubmit", "PreToolUse"} {
		d := Decide(got, event(name), map[string]bool{})
		if d.Action != ActionDeny {
			t.Errorf("过期 fail closed 应在 %s 拒绝，得到 %q", name, d.Action)
		}
	}
	d := Decide(got, event("PostToolUse"), map[string]bool{})
	if d.Action == ActionDeny {
		t.Error("PostToolUse 不支持同步阻断，不应返回 deny")
	}
}
