//go:build windows

package integration

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWindowsHomeForPath(t *testing.T) {
	cases := []struct {
		path string
		want string
		ok   bool
	}{
		{`C:\Users\alice\.codex\hooks.json`, `C:\Users\alice`, true},
		{`C:\Users\alice`, `C:\Users\alice`, true},
		{`D:\Users\bob\AppData\settings.json`, `D:\Users\bob`, true},
		{`C:\ProgramData\Axivow\agent.yaml`, "", false},
		{`C:\Users`, "", false},
		{`relative\Users\alice`, "", false},
	}
	for _, tc := range cases {
		got, ok := windowsHomeForPath(tc.path)
		if ok != tc.ok || got != tc.want {
			t.Errorf("windowsHomeForPath(%q) = (%q, %v), want (%q, %v)", tc.path, got, ok, tc.want, tc.ok)
		}
	}
}

func TestStatPathOwnerUsesACLSentinel(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "settings.json")
	if err := os.WriteFile(file, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	owner, ok := statPathOwner(file)
	if !ok {
		t.Fatalf("statPathOwner 未识别已存在文件")
	}
	if owner.uid != windowsACLOwnerUID || owner.gid != 0 {
		t.Fatalf("statPathOwner = %+v, want uid=%d", owner, windowsACLOwnerUID)
	}
	if _, ok := statPathOwner(filepath.Join(dir, "missing.json")); ok {
		t.Fatalf("不存在的路径不应报告为 managed")
	}
}
