//go:build unix

package fsread

import (
	"strings"
	"syscall"
	"testing"
	"time"
)

// Opening a FIFO for reading blocks until a writer appears. Discovery runs on
// the daemon's hot path, so a user-writable FIFO in place of a settings file
// must be rejected before it is opened, not waited on.
func TestReadFileRejectsFIFOWithoutBlocking(t *testing.T) {
	path := t.TempDir() + "/settings.json"
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Skipf("创建 FIFO 失败: %v", err)
	}

	done := make(chan error, 1)
	go func() {
		_, err := ReadFile(path)
		done <- err
	}()

	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), ErrNotRegular.Error()) {
			t.Fatalf("FIFO 未拒绝: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("读取 FIFO 阻塞了")
	}
}
