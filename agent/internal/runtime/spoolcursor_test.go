package runtime

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func newUserSpoolSegment(t *testing.T, content []byte) (stateDir, segment string, info os.FileInfo) {
	t.Helper()
	stateDir = t.TempDir()
	home := t.TempDir()
	segment = filepath.Join(home, ".axivow", "events.jsonl"+EventSegmentSuffix)
	writeSpoolFile(t, segment, content)
	info, err := os.Stat(segment)
	if err != nil {
		t.Fatal(err)
	}
	return stateDir, segment, info
}

// TestWriteReclaimCursorRoundTrip 断言游标只记录路径哈希、大小、偏移和文件身份，
// 且读取后与写入一致。
func TestWriteReclaimCursorRoundTrip(t *testing.T) {
	stateDir, segment, info := newUserSpoolSegment(t, []byte("{\"event_id\":\"e1\"}\n"))
	cursor := EventCursor{info: info, offset: info.Size()}
	if err := WriteReclaimCursor(stateDir, segment, cursor); err != nil {
		t.Fatalf("WriteReclaimCursor: %v", err)
	}
	got, err := readReclaimCursor(stateDir, segment)
	if err != nil || got == nil {
		t.Fatalf("readReclaimCursor = %+v, %v", got, err)
	}
	if got.PathHash != spoolPathHash(segment) {
		t.Fatalf("path hash = %q", got.PathHash)
	}
	if got.Size != info.Size() || got.Offset != info.Size() {
		t.Fatalf("size/offset = %d/%d，期望 %d", got.Size, got.Offset, info.Size())
	}
}

// TestReclaimUserSpoolSegmentDeletesFullyReadSegment 断言 helper 只有在游标
// 覆盖完整 .1 段时才删除它。
func TestReclaimUserSpoolSegmentDeletesFullyReadSegment(t *testing.T) {
	stateDir, segment, info := newUserSpoolSegment(t, []byte("{\"event_id\":\"e1\"}\n"))
	cursor := EventCursor{info: info, offset: info.Size()}
	if err := WriteReclaimCursor(stateDir, segment, cursor); err != nil {
		t.Fatal(err)
	}
	removed, err := ReclaimUserSpoolSegment(stateDir, segment)
	if err != nil || !removed {
		t.Fatalf("ReclaimUserSpoolSegment = %v, %v", removed, err)
	}
	if _, err := os.Stat(segment); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf(".1 段未被删除: %v", err)
	}
}

// TestReclaimUserSpoolSegmentSkipsPartial 断言未读完的 .1 段不能删除。
func TestReclaimUserSpoolSegmentSkipsPartial(t *testing.T) {
	stateDir, segment, info := newUserSpoolSegment(t, []byte("{\"event_id\":\"e1\"}\n"))
	cursor := EventCursor{info: info, offset: info.Size() - 1}
	if err := WriteReclaimCursor(stateDir, segment, cursor); err != nil {
		t.Fatal(err)
	}
	removed, err := ReclaimUserSpoolSegment(stateDir, segment)
	if err != nil || removed {
		t.Fatalf("ReclaimUserSpoolSegment = %v, %v，期望跳过", removed, err)
	}
	if _, err := os.Stat(segment); err != nil {
		t.Fatalf("未读完的 .1 段被删除: %v", err)
	}
}

// TestReclaimUserSpoolSegmentSkipsActive 断言活动段永远不由 helper 截断。
func TestReclaimUserSpoolSegmentSkipsActive(t *testing.T) {
	stateDir, segment, info := newUserSpoolSegment(t, []byte("{\"event_id\":\"e1\"}\n"))
	active := filepath.Join(filepath.Dir(segment), "events.jsonl")
	if err := os.Rename(segment, active); err != nil {
		t.Fatal(err)
	}
	cursor := EventCursor{info: info, offset: info.Size()}
	if err := WriteReclaimCursor(stateDir, active, cursor); err != nil {
		t.Fatal(err)
	}
	removed, err := ReclaimUserSpoolSegment(stateDir, active)
	if err != nil || removed {
		t.Fatalf("ReclaimUserSpoolSegment(active) = %v, %v，期望跳过", removed, err)
	}
	if _, err := os.Stat(active); err != nil {
		t.Fatalf("活动段被删除: %v", err)
	}
}

// TestReclaimUserSpoolSegmentRejectsReplacedFile 断言 inode 被替换后不会按
// 旧游标删除新文件。
func TestReclaimUserSpoolSegmentRejectsReplacedFile(t *testing.T) {
	stateDir, segment, info := newUserSpoolSegment(t, []byte("old\n"))
	cursor := EventCursor{info: info, offset: info.Size()}
	if err := WriteReclaimCursor(stateDir, segment, cursor); err != nil {
		t.Fatal(err)
	}
	stored, err := readReclaimCursor(stateDir, segment)
	if err != nil || stored == nil {
		t.Fatal(err)
	}
	if !stored.HasIdentity {
		t.Skip("当前平台不提供设备号/inode")
	}
	if err := os.Remove(segment); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(segment, []byte("new\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// 旧段删除后 inode 可能被立即复用；用修改时间模拟一个明确的新段。
	later := info.ModTime().Add(time.Minute)
	if err := os.Chtimes(segment, later, later); err != nil {
		t.Fatal(err)
	}
	removed, err := ReclaimUserSpoolSegment(stateDir, segment)
	if err != nil || removed {
		t.Fatalf("替换后的文件被删除: %v, %v", removed, err)
	}
}

// TestReclaimUserSpoolSegmentRejectsSymlink 断言 helper 不跟随符号链接删除目标。
func TestReclaimUserSpoolSegmentRejectsSymlink(t *testing.T) {
	stateDir := t.TempDir()
	home := t.TempDir()
	target := filepath.Join(home, "target.jsonl")
	writeSpoolFile(t, target, []byte("x\n"))
	segment := filepath.Join(home, ".axivow", "events.jsonl"+EventSegmentSuffix)
	if err := os.MkdirAll(filepath.Dir(segment), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, segment); err != nil {
		t.Skipf("无法创建符号链接: %v", err)
	}
	info, err := os.Lstat(segment)
	if err != nil {
		t.Fatal(err)
	}
	if err := WriteReclaimCursor(stateDir, segment, EventCursor{info: info, offset: info.Size()}); err != nil {
		t.Fatal(err)
	}
	if _, err := ReclaimUserSpoolSegment(stateDir, segment); !errors.Is(err, ErrUnsafeSpool) {
		t.Fatalf("符号链接应返回 ErrUnsafeSpool，得到 %v", err)
	}
	if _, err := os.Stat(target); err != nil {
		t.Fatalf("链接目标被删除: %v", err)
	}
}

func writeRawReclaimCursor(t *testing.T, stateDir, segment string, cur reclaimCursor) {
	t.Helper()
	dir := filepath.Join(stateDir, reclaimCursorDirName)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(cur)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(reclaimCursorPath(stateDir, segment), append(data, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestReclaimUserSpoolSegmentUsesModTimeWithoutIdentity 覆盖 Windows 没有
// Dev/Ino 的情况：必须用大小 + 修改时间确认仍是同一 .1 段。
func TestReclaimUserSpoolSegmentUsesModTimeWithoutIdentity(t *testing.T) {
	stateDir, segment, info := newUserSpoolSegment(t, []byte("x\n"))
	cur := reclaimCursor{
		PathHash:        spoolPathHash(segment),
		Size:            info.Size(),
		Offset:          info.Size(),
		HasIdentity:     false,
		ModTimeUnixNano: info.ModTime().Add(-time.Second).UnixNano(),
	}
	writeRawReclaimCursor(t, stateDir, segment, cur)
	removed, err := ReclaimUserSpoolSegment(stateDir, segment)
	if err != nil || removed {
		t.Fatalf("修改时间不符仍删除: %v, %v", removed, err)
	}
	cur.ModTimeUnixNano = info.ModTime().UnixNano()
	writeRawReclaimCursor(t, stateDir, segment, cur)
	removed, err = ReclaimUserSpoolSegment(stateDir, segment)
	if err != nil || !removed {
		t.Fatalf("修改时间一致未删除: %v, %v", removed, err)
	}
}
