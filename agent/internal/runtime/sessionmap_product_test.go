package runtime

import (
	"path/filepath"
	"testing"
)

func TestRecordSessionPIDStoresProduct(t *testing.T) {
	// 注入空进程表：本用例只校验产品落盘，不应触发真实进程枚举。
	fakeProcessEnumeration(t, nil)
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	if err := RecordSessionPID(spool, "sess-qoder", ProductQoder, 4242, PIDKindHook); err != nil {
		t.Fatalf("RecordSessionPID: %v", err)
	}
	rec, err := LoadSessionPID(filepath.Dir(spool), "sess-qoder")
	if err != nil {
		t.Fatalf("LoadSessionPID: %v", err)
	}
	if rec.Product != ProductQoder {
		t.Fatalf("product = %q，期望 qoder", rec.Product)
	}
	if rec.PIDKind != PIDKindHook {
		t.Fatalf("pid_kind = %q，期望 hook", rec.PIDKind)
	}
	if rec.PID != 4242 {
		t.Fatalf("pid = %d", rec.PID)
	}
}
