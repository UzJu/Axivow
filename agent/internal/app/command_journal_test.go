package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	goruntime "runtime"
	"testing"
	"time"

	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
	"google.golang.org/protobuf/encoding/protojson"
)

func testCommandJournal(t *testing.T) (*commandJournal, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), commandJournalFileName)
	return newCommandJournal(path), path
}

func testActionResult(commandID string, status agentv1.ActionStatus, reason string) *agentv1.ActionResult {
	return &agentv1.ActionResult{
		ActionId:            commandID,
		CommandId:           commandID,
		Status:              status,
		Reason:              reason,
		CompletedAtUnixNano: time.Now().UnixNano(),
	}
}

func writeRawJournal(t *testing.T, path string, file commandJournalFile) {
	t.Helper()
	data, err := json.Marshal(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func readJournalFile(t *testing.T, path string) commandJournalFile {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取命令日志: %v", err)
	}
	var file commandJournalFile
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatalf("解析命令日志: %v", err)
	}
	return file
}

func mustEntry(t *testing.T, commandID, nonce string, receivedAt time.Time, status agentv1.ActionStatus) commandJournalEntry {
	t.Helper()
	data, err := protojson.Marshal(testActionResult(commandID, status, "recorded"))
	if err != nil {
		t.Fatal(err)
	}
	return commandJournalEntry{
		CommandID:  commandID,
		Nonce:      nonce,
		ReceivedAt: receivedAt,
		Status:     status.String(),
		Reason:     "recorded",
		Result:     data,
	}
}

func TestCommandJournalRecordAndLookup(t *testing.T) {
	journal, path := testCommandJournal(t)
	result := testActionResult("cmd-1", agentv1.ActionStatus_ACTION_STATUS_SUCCEEDED, "ok")
	if err := journal.record("cmd-1", "nonce-1", result); err != nil {
		t.Fatalf("record: %v", err)
	}
	got, found, err := journal.lookup("cmd-1", "nonce-1")
	if err != nil || !found {
		t.Fatalf("lookup found=%v err=%v", found, err)
	}
	if got.Status != result.Status || got.Reason != result.Reason || got.CompletedAtUnixNano != result.CompletedAtUnixNano {
		t.Fatalf("lookup = %+v, want %+v", got, result)
	}
	if _, found, err := journal.lookup("cmd-1", "other-nonce"); err != nil || found {
		t.Fatalf("不同 nonce 不应命中：found=%v err=%v", found, err)
	}
	if _, found, err := journal.lookup("cmd-2", "nonce-1"); err != nil || found {
		t.Fatalf("不同 command_id 不应命中：found=%v err=%v", found, err)
	}
	// A new instance must read the persisted result.
	reopened := newCommandJournal(path)
	if _, found, err := reopened.lookup("cmd-1", "nonce-1"); err != nil || !found {
		t.Fatalf("重启后 lookup found=%v err=%v", found, err)
	}
	if goruntime.GOOS != "windows" {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Fatalf("命令日志权限 = %o, want 600", perm)
		}
	}
}

func TestCommandJournalReplacesDuplicateKey(t *testing.T) {
	journal, path := testCommandJournal(t)
	if err := journal.record("cmd-1", "nonce-1", testActionResult("cmd-1", agentv1.ActionStatus_ACTION_STATUS_FAILED, "first")); err != nil {
		t.Fatal(err)
	}
	if err := journal.record("cmd-1", "nonce-1", testActionResult("cmd-1", agentv1.ActionStatus_ACTION_STATUS_SUCCEEDED, "second")); err != nil {
		t.Fatal(err)
	}
	file := readJournalFile(t, path)
	if len(file.Entries) != 1 {
		t.Fatalf("entries = %d, want 1", len(file.Entries))
	}
	got, found, err := journal.lookup("cmd-1", "nonce-1")
	if err != nil || !found || got.Status != agentv1.ActionStatus_ACTION_STATUS_SUCCEEDED || got.Reason != "second" {
		t.Fatalf("lookup = %+v found=%v err=%v", got, found, err)
	}
}

func TestCommandJournalPrunesExpiredEntriesOnLoad(t *testing.T) {
	journal, path := testCommandJournal(t)
	now := time.Now().UTC()
	writeRawJournal(t, path, commandJournalFile{
		Version: commandJournalVersion,
		Entries: []commandJournalEntry{
			mustEntry(t, "old", "n-old", now.Add(-commandJournalTTL-time.Minute), agentv1.ActionStatus_ACTION_STATUS_SUCCEEDED),
			mustEntry(t, "fresh", "n-fresh", now.Add(-time.Minute), agentv1.ActionStatus_ACTION_STATUS_SUCCEEDED),
		},
	})
	if _, found, err := journal.lookup("old", "n-old"); err != nil || found {
		t.Fatalf("过期条目应被清理：found=%v err=%v", found, err)
	}
	if _, found, err := journal.lookup("fresh", "n-fresh"); err != nil || !found {
		t.Fatalf("未过期条目必须保留：found=%v err=%v", found, err)
	}
}

func TestCommandJournalCapsEntryCount(t *testing.T) {
	journal, path := testCommandJournal(t)
	journal.maxEntries = 3
	now := time.Now().UTC()
	entries := make([]commandJournalEntry, 0, 5)
	for i := 0; i < 5; i++ {
		id := "cmd-" + string(rune('a'+i))
		entries = append(entries, mustEntry(t, id, "nonce-"+id, now.Add(time.Duration(i-4)*time.Minute), agentv1.ActionStatus_ACTION_STATUS_SUCCEEDED))
	}
	writeRawJournal(t, path, commandJournalFile{Version: commandJournalVersion, Entries: entries})
	if err := journal.record("cmd-new", "nonce-new", testActionResult("cmd-new", agentv1.ActionStatus_ACTION_STATUS_SUCCEEDED, "new")); err != nil {
		t.Fatal(err)
	}
	file := readJournalFile(t, path)
	if len(file.Entries) != 3 {
		t.Fatalf("entries = %d, want 3", len(file.Entries))
	}
	if file.Entries[len(file.Entries)-1].CommandID != "cmd-new" {
		t.Fatalf("最新条目应保留，got %q", file.Entries[len(file.Entries)-1].CommandID)
	}
}

func TestCommandJournalCorruptFailsClosedAndIsNotReset(t *testing.T) {
	journal, path := testCommandJournal(t)
	corrupt := []byte("{broken")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, corrupt, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := journal.lookup("cmd-1", "nonce-1"); err == nil {
		t.Fatal("损坏日志 lookup 必须返回错误")
	}
	if err := journal.record("cmd-1", "nonce-1", testActionResult("cmd-1", agentv1.ActionStatus_ACTION_STATUS_SUCCEEDED, "ok")); err == nil {
		t.Fatal("损坏日志 record 必须返回错误")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != string(corrupt) {
		t.Fatal("不得静默重置损坏的命令日志")
	}
}

func TestCommandJournalRejectsUnsupportedVersion(t *testing.T) {
	journal, path := testCommandJournal(t)
	writeRawJournal(t, path, commandJournalFile{Version: commandJournalVersion + 1})
	if _, _, err := journal.lookup("cmd-1", "nonce-1"); err == nil {
		t.Fatal("不支持的日志版本必须 fail closed")
	}
}
