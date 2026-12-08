//go:build !windows

package egress

import (
	"os"
	"path/filepath"
	"testing"
)

// TestWriteFileAtomicFallsBackWhenDirectoryReadOnly 覆盖 systemd
// ProtectSystem=strict 的白名单语义：目标文件可写但父目录只读时，创建临时
// 文件会失败，必须退回原地写入，而不是让整个 DNS 层失败。
func TestWriteFileAtomicFallsBackWhenDirectoryReadOnly(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root 不受目录只读限制，无法模拟")
	}
	dir := t.TempDir()
	target := filepath.Join(dir, "hosts")
	if err := os.WriteFile(target, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })

	if err := writeFileAtomic(target, []byte("new"), 0o644); err != nil {
		t.Fatalf("父目录只读时应退回原地写入: %v", err)
	}
	data, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "new" {
		t.Fatalf("内容 = %q，期望 new", data)
	}
}
