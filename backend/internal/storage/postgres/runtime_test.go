package postgres

import (
	"context"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/runtime"
)

func TestRuntimeEventDeduplication(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000001"
	bootstrapOrg(ctx, t, store, orgID, "org-a", "admin")
	endpoint, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: "host", OS: "darwin", Architecture: "arm64", Status: inventory.EndpointRegistered,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint: %v", err)
	}

	ev := runtime.Event{
		InstallationID:  "inst-1",
		EndpointID:      endpoint.ID,
		EventID:         "evt-1",
		Sequence:        1,
		AgentProduct:    "claude-code",
		Surface:         "cli",
		NativeEventName: "PreToolUse",
		ObservedAt:      time.Now().UTC(),
	}

	if n, err := store.IngestEvents(ctx, orgID, []runtime.Event{ev}); err != nil || n != 1 {
		t.Fatalf("首次摄入应写入 1 条，得到 n=%d err=%v", n, err)
	}
	// 重复事件（同 installation_id + event_id）不重复写入。
	if n, err := store.IngestEvents(ctx, orgID, []runtime.Event{ev}); err != nil || n != 0 {
		t.Fatalf("重复摄入应写入 0 条，得到 n=%d err=%v", n, err)
	}
	// 不同事件正常写入。
	ev2 := ev
	ev2.EventID = "evt-2"
	ev2.Sequence = 2
	if n, err := store.IngestEvents(ctx, orgID, []runtime.Event{ev2}); err != nil || n != 1 {
		t.Fatalf("新事件应写入 1 条，得到 n=%d err=%v", n, err)
	}
}
