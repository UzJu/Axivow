package runtime

import (
	"path/filepath"
	"testing"
)

func TestRecordSessionPIDStoresProduct(t *testing.T) {
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	if err := RecordSessionPID(spool, "sess-qoder", "qoder", 4242); err != nil {
		t.Fatalf("RecordSessionPID: %v", err)
	}
	rec, err := LoadSessionPID(filepath.Dir(spool), "sess-qoder")
	if err != nil {
		t.Fatalf("LoadSessionPID: %v", err)
	}
	if rec.Product != "qoder" {
		t.Fatalf("product = %q，期望 qoder", rec.Product)
	}
	if rec.PID != 4242 {
		t.Fatalf("pid = %d", rec.PID)
	}
}
