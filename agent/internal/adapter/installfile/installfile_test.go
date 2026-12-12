package installfile

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"sync"
	"testing"
	"time"
)

func writeFile(t *testing.T, path string, data []byte, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, data, mode); err != nil {
		t.Fatal(err)
	}
}

func backups(t *testing.T, path string) []string {
	t.Helper()
	matches, err := filepath.Glob(path + ".axivow.*.bak")
	if err != nil {
		t.Fatal(err)
	}
	return matches
}

func TestUpdateSerializesConcurrentWriters(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	writeFile(t, path, []byte("0"), 0o600)

	const writers = 12
	var wg sync.WaitGroup
	errs := make(chan error, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- Update(path, func(original []byte) ([]byte, error) {
				n, err := strconv.Atoi(string(original))
				if err != nil {
					return nil, err
				}
				return []byte(strconv.Itoa(n + 1)), nil
			})
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("Update: %v", err)
		}
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	got, err := strconv.Atoi(string(data))
	if err != nil {
		t.Fatalf("读取结果 %q: %v", data, err)
	}
	if got != writers {
		t.Fatalf("并发 Update 丢失写入: got %d, want %d", got, writers)
	}
}

func TestUpdateMutateErrorLeavesFileUntouched(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	original := []byte(`{"model":"claude-sonnet"}`)
	writeFile(t, path, original, 0o600)

	sentinel := errors.New("mutate 失败")
	err := Update(path, func([]byte) ([]byte, error) {
		return []byte(`{"model":"changed"}`), sentinel
	})
	if !errors.Is(err, sentinel) {
		t.Fatalf("应返回 mutate 的错误，实际 %v", err)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != string(original) {
		t.Fatalf("mutate 失败后原文件被改写: %q", data)
	}
	if got := backups(t, path); len(got) != 0 {
		t.Fatalf("mutate 失败时不应产生备份: %v", got)
	}
	temps, _ := filepath.Glob(filepath.Join(dir, ".axivow-settings-*"))
	if len(temps) != 0 {
		t.Fatalf("mutate 失败时不应留下临时文件: %v", temps)
	}
	if _, err := os.Stat(path + ".axivow.lock"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Update 结束后锁文件应被释放: %v", err)
	}
}

func TestUpdateSkipsWriteWhenContentUnchanged(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	writeFile(t, path, []byte(`{"a":1}`), 0o600)

	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	err = Update(path, func(original []byte) ([]byte, error) {
		return append([]byte(nil), original...), nil
	})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	after, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(before, after) {
		t.Fatal("内容未变化时不应重写文件")
	}
	if got := backups(t, path); len(got) != 0 {
		t.Fatalf("内容未变化时不应产生备份: %v", got)
	}
}

func TestUpdateMutateNilMeansNoWrite(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	var seen []byte
	seenSet := false

	if err := Update(path, func(original []byte) ([]byte, error) {
		seen, seenSet = original, true
		return nil, nil
	}); err != nil {
		t.Fatalf("Update: %v", err)
	}
	if !seenSet {
		t.Fatal("文件不存在时也应调用 mutate")
	}
	if seen != nil {
		t.Fatalf("文件不存在时应向 mutate 传入 nil，实际 %q", seen)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("mutate 返回 nil 时不应创建文件: %v", err)
	}
}

func TestUpdateCreatesMissingFileWithoutBackup(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")

	if err := Update(path, func(original []byte) ([]byte, error) {
		if original != nil {
			t.Fatalf("文件不存在时应传入 nil，实际 %q", original)
		}
		return []byte("{}\n"), nil
	}); err != nil {
		t.Fatalf("Update: %v", err)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "{}\n" {
		t.Fatalf("内容 = %q", data)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 && runtime.GOOS != "windows" {
		t.Fatalf("新建文件权限 = %o，期望 600", info.Mode().Perm())
	}
	if got := backups(t, path); len(got) != 0 {
		t.Fatalf("新建文件不应产生备份: %v", got)
	}
}

func TestUpdateBackupUsesOriginalContentAndMode(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	writeFile(t, path, []byte("old"), 0o600)

	if err := Update(path, func([]byte) ([]byte, error) {
		return []byte("new"), nil
	}); err != nil {
		t.Fatalf("Update: %v", err)
	}

	found := backups(t, path)
	if len(found) != 1 {
		t.Fatalf("应恰好有 1 个备份，实际 %v", found)
	}
	data, err := os.ReadFile(found[0])
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "old" {
		t.Fatalf("备份内容 = %q，期望原内容", data)
	}
	info, err := os.Stat(found[0])
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 && runtime.GOOS != "windows" {
		t.Fatalf("备份权限 = %o，期望 600", info.Mode().Perm())
	}
}

func TestUpdatePreservesOriginalFileMode(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	writeFile(t, path, []byte("old"), 0o640)

	if err := Update(path, func([]byte) ([]byte, error) {
		return []byte("new"), nil
	}); err != nil {
		t.Fatalf("Update: %v", err)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o640 && runtime.GOOS != "windows" {
		t.Fatalf("原文件权限 = %o，期望 640", info.Mode().Perm())
	}
	found := backups(t, path)
	if len(found) != 1 {
		t.Fatalf("应恰好有 1 个备份，实际 %v", found)
	}
	backupInfo, err := os.Stat(found[0])
	if err != nil {
		t.Fatal(err)
	}
	if backupInfo.Mode().Perm() != 0o640 && runtime.GOOS != "windows" {
		t.Fatalf("备份权限 = %o，期望 640", backupInfo.Mode().Perm())
	}
}

func TestUpdateWriteFailureLeavesOriginalIntact(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 不支持用目录只读权限模拟写入失败")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	writeFile(t, path, []byte("old"), 0o600)
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })

	err := Update(path, func([]byte) ([]byte, error) {
		if err := os.Chmod(dir, 0o500); err != nil {
			return nil, err
		}
		return []byte("new"), nil
	})
	if err == nil {
		t.Fatal("目录不可写时 Update 应返回错误")
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}

	data, readErr := os.ReadFile(path)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if string(data) != "old" {
		t.Fatalf("写入失败后原文件被破坏: %q", data)
	}
	temps, _ := filepath.Glob(filepath.Join(dir, ".axivow-settings-*"))
	if len(temps) != 0 {
		t.Fatalf("写入失败留下临时文件: %v", temps)
	}
}

func TestRemoveOwnedBackupsOnlyRemovesOwnFiles(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	writeFile(t, path, []byte("{}"), 0o600)

	own1 := path + ".axivow.20260101T000000.000000000.bak"
	own2 := path + ".axivow.20260102T000000.000000000.bak"
	other := path + ".bak"
	unrelated := filepath.Join(dir, "other.json.axivow.20260101T000000.000000000.bak")
	for _, p := range []string{own1, own2, other, unrelated} {
		writeFile(t, p, []byte("x"), 0o600)
	}

	RemoveOwnedBackups(path)

	for _, p := range []string{own1, own2} {
		if _, err := os.Stat(p); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("应删除自有备份 %s: %v", p, err)
		}
	}
	for _, p := range []string{other, unrelated, path} {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("不应删除 %s: %v", p, err)
		}
	}
}

func TestUpdateIfExistsDoesNotCreateMissingTarget(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "missing")
	path := filepath.Join(dir, "settings.json")
	err := UpdateIfExists(path, func([]byte) ([]byte, error) {
		return []byte("{}"), nil
	})
	if err != nil {
		t.Fatalf("UpdateIfExists: %v", err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("目标不存在时不应创建父目录: %v", err)
	}
}

// TestUpdateRecoversFromStaleLock 覆盖持锁进程被杀死后的遗留锁：超过安全阈值
// 的锁文件应被删除并立即重试，而不是让后续安装/卸载永久超时。
func TestUpdateRecoversFromStaleLock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	writeFile(t, path, []byte("0"), 0o600)
	lock := path + lockSuffix
	writeFile(t, lock, nil, 0o600)
	stale := time.Now().Add(-2 * lockStaleAfter)
	if err := os.Chtimes(lock, stale, stale); err != nil {
		t.Fatal(err)
	}

	if err := Update(path, func(original []byte) ([]byte, error) {
		return []byte("1"), nil
	}); err != nil {
		t.Fatalf("stale 锁应被安全清理后重试: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "1" {
		t.Fatalf("内容 = %q，期望 1", data)
	}
	if _, err := os.Stat(lock); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("完成后锁文件应被释放: %v", err)
	}
}

// TestUpdateTimesOutOnActiveLock 确认活跃锁仍按既有超时失败，不会因 stale
// 检测误删刚创建的锁。
func TestUpdateTimesOutOnActiveLock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	writeFile(t, path, []byte("old"), 0o600)
	lock := path + lockSuffix
	writeFile(t, lock, nil, 0o600)

	err := Update(path, func([]byte) ([]byte, error) {
		return []byte("new"), nil
	})
	if err == nil {
		t.Fatal("活跃锁期间 Update 应超时失败")
	}
	data, readErr := os.ReadFile(path)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if string(data) != "old" {
		t.Fatalf("超时不应改写目标文件: %q", data)
	}
	if _, statErr := os.Stat(lock); statErr != nil {
		t.Fatalf("活跃锁不应被删除: %v", statErr)
	}
}

// TestUpdateFollowsSymlinkAndPreservesLink 覆盖 dotfiles 符号链接：写入必须
// 落到链接目标，备份与替换都作用在目标路径，链接本身保持不动。
func TestUpdateFollowsSymlinkAndPreservesLink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 创建符号链接需要额外权限")
	}
	dir := t.TempDir()
	target := filepath.Join(dir, "dotfiles", "settings.json")
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, target, []byte("old"), 0o640)
	link := filepath.Join(dir, "settings.json")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}

	if err := Update(link, func(original []byte) ([]byte, error) {
		if string(original) != "old" {
			t.Fatalf("应通过链接读取原内容，实际 %q", original)
		}
		return []byte("new"), nil
	}); err != nil {
		t.Fatalf("Update: %v", err)
	}

	info, err := os.Lstat(link)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("符号链接被替换成了普通文件: %v", info.Mode())
	}
	dest, err := os.Readlink(link)
	if err != nil {
		t.Fatal(err)
	}
	if dest != target {
		t.Fatalf("链接目标 = %q，期望 %q", dest, target)
	}
	data, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "new" {
		t.Fatalf("目标内容 = %q，期望 new", data)
	}
	if got := backups(t, target); len(got) != 1 {
		t.Fatalf("备份应写入链接目标旁，实际 %v", got)
	}
	if got := backups(t, link); len(got) != 0 {
		t.Fatalf("不应在链接路径旁产生备份: %v", got)
	}
	// 卸载清理同样按链接路径执行，必须能找到目标路径旁的备份。
	RemoveOwnedBackups(link)
	if got := backups(t, target); len(got) != 0 {
		t.Fatalf("RemoveOwnedBackups 应清理目标路径旁的备份，实际 %v", got)
	}
}
