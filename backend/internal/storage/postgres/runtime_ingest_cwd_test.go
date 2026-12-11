package postgres

import (
	"context"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// TestIngestSessionCwd 验证 cwd 从 normalized_fields 补齐到会话行，
// 且后续不带 cwd 或只含空白的事件不会清掉已观测的工作目录。
func TestIngestSessionCwd(t *testing.T) {
	store := newIngestBatchStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-0000000000c1"
	bootstrapOrg(ctx, t, store, orgID, "org-cwd", "admin")
	endpointID := ingestBatchEndpoint(t, store, orgID)

	t0 := time.Date(2026, 11, 4, 1, 0, 0, 0, time.UTC)
	start := batchEvent(endpointID, "cwd-1", "sess-cwd", 1, t0)
	start.NativeEventName = "SessionStart"
	start.NormalizedJSON = []byte(`{"cwd":"/tmp/work-one"}`)
	noCwd := batchEvent(endpointID, "cwd-2", "sess-cwd", 2, t0.Add(time.Minute))
	noCwd.NormalizedJSON = []byte(`{}`)

	if _, err := store.IngestEvents(ctx, orgID, []runtime.Event{start, noCwd}); err != nil {
		t.Fatalf("IngestEvents: %v", err)
	}
	readCwd := func() string {
		t.Helper()
		var cwd string
		if err := store.pool.QueryRow(ctx, `
SELECT cwd FROM agent_sessions WHERE organization_id = $1 AND native_session_id = $2`,
			orgID, "sess-cwd").Scan(&cwd); err != nil {
			t.Fatalf("读取 cwd: %v", err)
		}
		return cwd
	}
	if cwd := readCwd(); cwd != "/tmp/work-one" {
		t.Fatalf("cwd = %q，期望 /tmp/work-one", cwd)
	}

	empty := batchEvent(endpointID, "cwd-3", "sess-cwd", 3, t0.Add(2*time.Minute))
	empty.NormalizedJSON = []byte(`{"cwd":"  "}`)
	if _, err := store.IngestEvents(ctx, orgID, []runtime.Event{empty}); err != nil {
		t.Fatalf("IngestEvents empty cwd: %v", err)
	}
	if cwd := readCwd(); cwd != "/tmp/work-one" {
		t.Fatalf("空 cwd 覆盖了已有值: %q", cwd)
	}
}
