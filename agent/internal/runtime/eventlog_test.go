package runtime

import (
	"os"
	"path/filepath"
	"testing"
)

func TestTruncateEventFileFullyReadSkipsWhenNewDataAppended(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "events.jsonl")
	content := []byte("{\"event_id\":\"a\"}\n")
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	// readOffset is stale: the file has more bytes than the consumer read.
	truncated, err := TruncateEventFileFullyRead(path, 1, int64(len(content)-1))
	if err != nil {
		t.Fatal(err)
	}
	if truncated {
		t.Fatal("存在未读字节时不得截断")
	}
	if info, _ := os.Stat(path); info.Size() != int64(len(content)) {
		t.Fatal("文件不应被修改")
	}

	truncated, err = TruncateEventFileFullyRead(path, 1, int64(len(content)))
	if err != nil {
		t.Fatal(err)
	}
	if !truncated {
		t.Fatal("全部读取且超过上限时应截断")
	}
	if info, _ := os.Stat(path); info.Size() != 0 {
		t.Fatal("截断后应为空")
	}
}

func TestTruncateEventFileFullyReadKeepsSmallFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "events.jsonl")
	content := []byte("x")
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	truncated, err := TruncateEventFileFullyRead(path, 1<<20, int64(len(content)))
	if err != nil {
		t.Fatal(err)
	}
	if truncated {
		t.Fatal("未超过上限不得截断")
	}
}
