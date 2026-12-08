package runtime

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func writeSpoolFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestReadEventBatchRejectsSymlink 断言 glob 命中符号链接时拒绝读取，不能
// 跟随链接读取任意文件。
func TestReadEventBatchRejectsSymlink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "victim.jsonl")
	writeSpoolFile(t, target, []byte("{\"event_id\":\"v\"}\n"))
	link := filepath.Join(dir, "events.jsonl")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("无法创建符号链接: %v", err)
	}
	if _, err := ReadEventBatch(link, EventCursor{}, 0); !errors.Is(err, ErrUnsafeSpool) {
		t.Fatalf("符号链接应被拒绝，err=%v", err)
	}
}

// TestReclaimRejectsSymlinkReplacement 覆盖 TOCTOU 基本用例：读取后路径被替换
// 为指向其他文件的符号链接，Reclaim 必须拒绝且不改动目标文件。
func TestReclaimRejectsSymlinkReplacement(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "events.jsonl")
	writeSpoolFile(t, path, append(bytes.Repeat([]byte("x"), 63), '\n'))
	batch, err := ReadEventBatch(path, EventCursor{}, 0)
	if err != nil || batch == nil {
		t.Fatalf("ReadEventBatch: %v", err)
	}
	victim := filepath.Join(dir, "victim.jsonl")
	writeSpoolFile(t, victim, []byte("keep"))
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(victim, path); err != nil {
		t.Skipf("无法创建符号链接: %v", err)
	}
	if _, err := batch.Reclaim(path, 0); !errors.Is(err, ErrUnsafeSpool) {
		t.Fatalf("替换为符号链接后 Reclaim 应被拒绝，err=%v", err)
	}
	data, err := os.ReadFile(victim)
	if err != nil || string(data) != "keep" {
		t.Fatalf("目标文件被改动: %q err=%v", data, err)
	}
}

// TestValidateSpoolInfoOwnerMismatch 断言属主与 home 不一致时拒绝；属主匹配
// 时放行。不依赖 root chown。
func TestValidateSpoolInfoOwnerMismatch(t *testing.T) {
	path := filepath.Join(t.TempDir(), "events.jsonl")
	writeSpoolFile(t, path, []byte("{}\n"))
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	uid, ok := spoolFileOwner(info)
	if !ok {
		t.Skip("平台不提供文件属主字段")
	}
	if err := validateSpoolInfo(info, uid, true); err != nil {
		t.Fatalf("属主一致时应放行: %v", err)
	}
	if err := validateSpoolInfo(info, uid+1, true); !errors.Is(err, ErrUnsafeSpool) {
		t.Fatalf("属主不一致必须拒绝，err=%v", err)
	}
}

// TestExpectedSpoolOwnerFromHome 断言 `<home>/.axivow/events.jsonl` 的期望属主
// 取自对应 home 目录。
func TestExpectedSpoolOwnerFromHome(t *testing.T) {
	dir := t.TempDir()
	home := filepath.Join(dir, "alice")
	path := filepath.Join(home, ".axivow", "events.jsonl")
	writeSpoolFile(t, path, []byte("{}\n"))
	expected, ok := expectedSpoolOwner(path)
	if !ok {
		t.Skip("平台不提供文件属主字段")
	}
	homeInfo, err := os.Stat(home)
	if err != nil {
		t.Fatal(err)
	}
	uid, _ := spoolFileOwner(homeInfo)
	if expected != uid {
		t.Fatalf("expected=%d，期望 home 属主 %d", expected, uid)
	}
	info, _ := os.Lstat(path)
	if err := validateSpoolInfo(info, expected, true); err != nil {
		t.Fatalf("属主一致时应放行: %v", err)
	}
}

// TestReclaimBlockedErrorClassification 断言只读/权限错误被识别为可观测阻塞。
func TestReclaimBlockedErrorClassification(t *testing.T) {
	for _, err := range []error{syscall.EROFS, syscall.EPERM, os.ErrPermission} {
		if blocked := reclaimBlockedErr("lock", err); !errors.Is(blocked, ErrReclaimBlocked) {
			t.Fatalf("%v 应识别为 ErrReclaimBlocked，得到 %v", err, blocked)
		}
	}
	if blocked := reclaimBlockedErr("lock", errors.New("boom")); blocked != nil {
		t.Fatalf("普通错误不应识别为阻塞: %v", blocked)
	}
}

// TestReclaimBlockedOnReadOnlyDirectory 断言只读路径不再静默 no-op。
func TestReclaimBlockedOnReadOnlyDirectory(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "events.jsonl")
	writeSpoolFile(t, path, append(bytes.Repeat([]byte("x"), 63), '\n'))
	batch, err := ReadEventBatch(path, EventCursor{}, 0)
	if err != nil || batch == nil {
		t.Fatalf("ReadEventBatch: %v", err)
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Skipf("无法设置目录权限: %v", err)
	}
	defer func() { _ = os.Chmod(dir, 0o700) }()
	cleared, err := batch.Reclaim(path, 1)
	if err == nil {
		t.Skip("当前身份可绕过目录权限（疑似 root）")
	}
	if cleared || !errors.Is(err, ErrReclaimBlocked) {
		t.Fatalf("只读路径应返回 ErrReclaimBlocked: cleared=%v err=%v", cleared, err)
	}
}
