package app

import (
	"os"
	"path/filepath"
	"testing"
)

// 机器服务以 root/SYSTEM 运行时，能力探测必须使用真实用户 home，而不是
// 服务账号自己的 /var/root 或 systemprofile。
func TestPreferredCapabilityHomeSkipsServiceAccount(t *testing.T) {
	daemonHome := t.TempDir()
	userHome := t.TempDir()
	got := preferredCapabilityHome(daemonHome, []string{daemonHome, userHome})
	if got != userHome {
		t.Fatalf("capability home = %q，期望 %q", got, userHome)
	}
}

func TestPreferredCapabilityHomeSkipsWindowsPseudoProfiles(t *testing.T) {
	root := t.TempDir()
	public := filepath.Join(root, "Public")
	kye := filepath.Join(root, "kye")
	for _, dir := range []string{public, kye} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if got := preferredCapabilityHome("", []string{public, kye}); got != kye {
		t.Fatalf("capability home = %q，期望 %q", got, kye)
	}
}

func TestPreferredCapabilityHomeFallsBackToOnlyMatch(t *testing.T) {
	only := t.TempDir()
	if got := preferredCapabilityHome(only, []string{only}); got != only {
		t.Fatalf("capability home = %q，期望 %q", got, only)
	}
	if got := preferredCapabilityHome("", nil); got != "" {
		t.Fatalf("无匹配时 = %q，期望空", got)
	}
}
