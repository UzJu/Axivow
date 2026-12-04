package postgres

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/runtime"
)

func TestEndpointProductVersionsKeepInstancesAndRejectLegacyVersion(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	org := "00000000-0000-4000-8000-000000000001"
	bootstrapOrg(ctx, t, store, org, "versions", "admin")
	endpoint, err := store.CreateEndpoint(ctx, org, inventory.Endpoint{
		Hostname: "version-host", OS: "windows", Architecture: "amd64", Status: inventory.EndpointRegistered,
	})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	base := runtime.Event{
		InstallationID: "axivow-1", EndpointID: endpoint.ID, AgentProduct: "codex", Surface: "cli",
		OSUserID: "100", NativeSessionID: "same-id", SessionIDSource: "native",
		NativeEventName: "SessionStart", ObservedAt: now, NativeSchemaVersion: "v1",
		NormalizedJSON: json.RawMessage(`{"_axivow_product_version_source":"codex-session-meta"}`),
	}
	old, newer, legacy := base, base, base
	old.EventID, old.Sequence, old.AgentInstanceID, old.SessionRunID, old.ProductVersion = "a", 1, "instance-a", "run-a", "0.173.0"
	newer.EventID, newer.Sequence, newer.AgentInstanceID, newer.SessionRunID, newer.ProductVersion = "b", 2, "instance-b", "run-b", "0.174.0"
	legacy.EventID, legacy.Sequence, legacy.AgentInstanceID, legacy.SessionRunID, legacy.ProductVersion = "c", 3, "instance-c", "run-c", "0.1.0"
	legacy.AgentProduct, legacy.NormalizedJSON = "kilocode", nil
	if n, err := store.IngestEvents(ctx, org, []runtime.Event{old, newer, legacy}); err != nil || n != 3 {
		t.Fatalf("IngestEvents = %d, %v", n, err)
	}
	rows, err := store.EndpointProductVersions(ctx, org, endpoint.ID, now.Add(-time.Hour))
	if err != nil || len(rows) != 3 {
		t.Fatalf("EndpointProductVersions = %+v, %v", rows, err)
	}
	want := map[string]string{"instance-a": "0.173.0", "instance-b": "0.174.0", "instance-c": ""}
	for _, row := range rows {
		if version, ok := want[row.AgentInstanceID]; !ok || row.Version != version || row.ProtocolVersion != "v1" {
			t.Errorf("unexpected observation: %+v", row)
		}
		delete(want, row.AgentInstanceID)
	}
}
