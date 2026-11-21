//go:build !windows

package installfile

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestUpdateRestoresOwnerWhenRunningAsRoot(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	writeFile(t, path, []byte(`{"model":"before"}`), 0o640)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		t.Fatal("stat 没有 uid")
	}
	wantUID, wantGID := int(st.Uid), int(st.Gid)

	origEuid, origChown := geteuid, chownFile
	t.Cleanup(func() {
		geteuid = origEuid
		chownFile = origChown
	})
	geteuid = func() int { return 0 }
	type call struct {
		base string
		uid  int
		gid  int
	}
	var calls []call
	chownFile = func(p string, uid, gid int) error {
		calls = append(calls, call{base: filepath.Base(p), uid: uid, gid: gid})
		return nil
	}

	if err := Update(path, func([]byte) ([]byte, error) {
		return []byte(`{"model":"after"}`), nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 2 {
		t.Fatalf("chown 次数 = %d，want 2（备份和目标）: %+v", len(calls), calls)
	}
	for _, c := range calls {
		if c.uid != wantUID || c.gid != wantGID {
			t.Fatalf("chown %s uid/gid = %d/%d，want %d/%d", c.base, c.uid, c.gid, wantUID, wantGID)
		}
	}
	if calls[1].base != "settings.json" {
		t.Fatalf("最后一次 chown = %s，want settings.json", calls[1].base)
	}
}

func TestUpdateAssignsNewFileToDirectoryOwnerWhenRoot(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	info, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	st := info.Sys().(*syscall.Stat_t)

	origEuid, origChown := geteuid, chownFile
	t.Cleanup(func() {
		geteuid = origEuid
		chownFile = origChown
	})
	geteuid = func() int { return 0 }
	var gotUID, gotGID int
	var gotPath string
	chownFile = func(p string, uid, gid int) error {
		gotPath, gotUID, gotGID = p, uid, gid
		return nil
	}

	if err := Update(path, func([]byte) ([]byte, error) {
		return []byte(`{}`), nil
	}); err != nil {
		t.Fatal(err)
	}
	if gotPath != path || gotUID != int(st.Uid) || gotGID != int(st.Gid) {
		t.Fatalf("新建文件 chown = %s %d/%d，want %s %d/%d", gotPath, gotUID, gotGID, path, st.Uid, st.Gid)
	}
}
