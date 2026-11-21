package runtime

import (
	"os"
	"path/filepath"
	"testing"
)

func TestEventBatchReplacement(t *testing.T) {
	path := filepath.Join(t.TempDir(), "events.1")
	write := func(target, id string) {
		t.Helper()
		if err := os.WriteFile(target, []byte("{\"event_id\":\""+id+"\"}\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(path, "a")
	old, err := ReadEventBatch(path, EventCursor{}, 0)
	if err != nil || old == nil || len(old.Records) != 1 {
		t.Fatalf("first batch: %v, %v", old, err)
	}
	write(path+".new", "b")
	if err := os.Rename(path+".new", path); err != nil {
		t.Fatal(err)
	}
	if cleared, err := old.Reclaim(path, 0); cleared || err != nil {
		t.Fatalf("reclaimed replacement: %v, %v", cleared, err)
	}
	next, err := ReadEventBatch(path, old.Cursor(), 0)
	if err != nil || next == nil || len(next.Records) != 1 || next.Records[0].EventID != "b" {
		t.Fatalf("replacement batch: %v, %v", next, err)
	}
}
