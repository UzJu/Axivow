//go:build !windows

package helper

import (
	"path/filepath"
	"testing"
)

func TestAcquireSingleInstanceExcludesSecondHelper(t *testing.T) {
	path := filepath.Join(t.TempDir(), "helper.lock")
	release, ok, err := AcquireSingleInstance(path)
	if err != nil || !ok {
		t.Fatalf("首次获取锁失败: ok=%v err=%v", ok, err)
	}
	if _, second, err := AcquireSingleInstance(path); err != nil || second {
		t.Fatalf("第二个实例应被拒绝: ok=%v err=%v", second, err)
	}
	release()
	release2, ok, err := AcquireSingleInstance(path)
	if err != nil || !ok {
		t.Fatalf("释放后重新获取锁失败: ok=%v err=%v", ok, err)
	}
	release2()
}
