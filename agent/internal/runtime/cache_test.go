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
		Detectors: []DetectorSpec{{
			Category: "secret.api_key", Pattern: `sk-[A-Za-z0-9]{20,}`, Validator: "none",
		}},
		CaptureOriginal: true,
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
	if len(got.Detectors) != 1 || got.Detectors[0].Category != "secret.api_key" || !got.CaptureOriginal {
		t.Fatalf("detectors 未往返: %+v", got)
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

func TestSavePolicyRepairsRestrictiveDir(t *testing.T) {
	if goruntime.GOOS == "windows" {
		t.Skip("Windows 使用 ACL 而非 Unix mode")
	}
	dir := filepath.Join(t.TempDir(), "machine-state")
	// 机器服务可能先以 0700 创建状态目录（身份目录的父级），非 root 的
	// 用户 helper 将无法读取其中的策略缓存。
	if err := os.MkdirAll(filepath.Join(dir, "identity"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := SavePolicy(filepath.Join(dir, "policy-cache.json"), DefaultObservePolicy()); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if mode := info.Mode().Perm(); mode != 0o755 {
		t.Fatalf("写入策略后目录权限应为 0755，得到 %o", mode)
	}
	identity, err := os.Stat(filepath.Join(dir, "identity"))
	if err != nil {
		t.Fatal(err)
	}
	if mode := identity.Mode().Perm(); mode != 0o700 {
		t.Fatalf("身份子目录应保持 0700，得到 %o", mode)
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

func TestLoadPolicyExpiredDowngradesToObserve(t *testing.T) {
	path := filepath.Join(t.TempDir(), "policy.json")
	expired := Policy{
		Version:           "rev-old",
		Mode:              ModeBlock,
		ExpiresAtUnixNano: time.Now().Add(-time.Minute).UnixNano(),
		FailureMode:       FailureModeClosed,
	}
	if err := SavePolicy(path, expired); err != nil {
		t.Fatal(err)
	}
	got := LoadPolicy(path)
	if got.Mode != ModeObserve {
		t.Fatalf("过期策略应降级 Observe，得到 %q", got.Mode)
	}
	if got.Status != PolicyStatusExpiredFailOpen || got.StatusReason == "" {
		t.Fatalf("应记录过期状态与原因，得到 %+v", got)
	}
}
