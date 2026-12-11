package postgres

import (
	"context"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

func TestRecordHeartbeatUpdatesHostnameButKeepsOnEmpty(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000001"
	bootstrapOrg(ctx, t, store, orgID, "org-a", "admin")

	ep, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: "old-name", OS: "darwin", Architecture: "arm64", Status: inventory.EndpointRegistered,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint: %v", err)
	}

	if err := store.RecordHeartbeat(ctx, orgID, ep.ID, inventory.EndpointHeartbeat{Status: inventory.EndpointOnline, Hostname: "new-name"}); err != nil {
		t.Fatalf("RecordHeartbeat: %v", err)
	}
	got, err := store.GetEndpoint(ctx, orgID, ep.ID)
	if err != nil {
		t.Fatalf("GetEndpoint: %v", err)
	}
	if got.Hostname != "new-name" {
		t.Fatalf("hostname = %q", got.Hostname)
	}

	// 空 hostname（旧 Agent 或采集失败）不能把已有名称清空。
	if err := store.RecordHeartbeat(ctx, orgID, ep.ID, inventory.EndpointHeartbeat{Status: inventory.EndpointOnline}); err != nil {
		t.Fatalf("RecordHeartbeat(empty): %v", err)
	}
	got, err = store.GetEndpoint(ctx, orgID, ep.ID)
	if err != nil {
		t.Fatalf("GetEndpoint: %v", err)
	}
	if got.Hostname != "new-name" {
		t.Fatalf("空 hostname 不应覆盖，得到 %q", got.Hostname)
	}
}
