package spool

import (
	"crypto/aes"
	"crypto/cipher"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func testKey() []byte {
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 1)
	}
	return key
}

func newTestAEAD(t *testing.T) cipher.AEAD {
	t.Helper()
	block, err := aes.NewCipher(testKey())
	if err != nil {
		t.Fatal(err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	return aead
}

func testAEAD(t *testing.T) cipher.AEAD { return newTestAEAD(t) }

// testOptions 使用较长刷写间隔，避免后台任务干扰断言。
func testOptions() Options {
	return Options{MaxBytes: 512 << 20, SegmentBytes: 1 << 20, SyncInterval: time.Hour}
}

func openTestFileSpool(t *testing.T, dir string) *FileSpool {
	t.Helper()
	return openTestFileSpoolWith(t, dir, testOptions())
}

func openTestFileSpoolWith(t *testing.T, dir string, opts Options) *FileSpool {
	t.Helper()
	if opts.SyncInterval == 0 {
		opts.SyncInterval = time.Hour
	}
	s, err := OpenFileSpoolWithOptions(dir, opts)
	if err != nil {
		t.Fatalf("OpenFileSpoolWithOptions: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// singleSegmentPath 返回目录中唯一的段文件路径。
func singleSegmentPath(t *testing.T, dir string) string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var segs []string
	for _, e := range entries {
		if _, ok := parseSegmentName(e.Name()); ok {
			segs = append(segs, filepath.Join(dir, e.Name()))
		}
	}
	if len(segs) != 1 {
		t.Fatalf("期望 1 个段，实际 %d: %v", len(segs), segs)
	}
	return segs[0]
}

// activeSegmentPath 返回当前活动段路径。
func activeSegmentPath(t *testing.T, s *FileSpool) string {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.segs) == 0 {
		t.Fatal("没有活动段")
	}
	return s.segs[len(s.segs)-1].path
}

func contains(entries []os.DirEntry, name string) bool {
	for _, e := range entries {
		if e.Name() == name {
			return true
		}
	}
	return false
}
