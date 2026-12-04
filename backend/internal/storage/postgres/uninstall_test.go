package postgres

import (
	"context"
	"crypto/rand"
	"fmt"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/runtime"
)

func TestIsolatedUninstallLifecycleAndOfflineDenialReplay(t *testing.T) {
	port, err := strconv.Atoi(os.Getenv("AXIVOW_UNINSTALL_FIXTURE_PORT"))
	if err != nil {
		t.Skip("isolated PostgreSQL fixture not configured")
	}
	cfg := Config{Host: "127.0.0.1", Port: port, Database: "postgres", User: "postgres", SSLMode: "disable"}
	if err := Migrate(cfg, "../../../migrations"); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	store, err := New(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		t.Fatal(err)
	}
	orgID := fmt.Sprintf("%x-%x-%x-%x-%x", id[:4], id[4:6], id[6:8], id[8:10], id[10:])
	bootstrapOrg(ctx, t, store, orgID, "uninstall-fixture-"+orgID, "admin")
	ep, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{Hostname: "isolated-uninstall-fixture", OS: "windows", Architecture: "amd64", Status: inventory.EndpointOnline})
	if err != nil {
		t.Fatal(err)
	}
	installation := "uninstall-fixture-" + orgID
	if _, err := store.pool.Exec(ctx, `INSERT INTO agent_installations (organization_id, endpoint_id, installation_id, agent_version, token_hash) VALUES ($1,$2,$3,'fixture','fixture-hash')`, orgID, ep.ID, installation); err != nil {
		t.Fatal(err)
	}
	expectEndpoint := func(want inventory.EndpointStatus) {
		t.Helper()
		got, err := store.GetEndpoint(ctx, orgID, ep.ID)
		if err != nil || got.Status != want {
			t.Fatalf("endpoint status=%s, err=%v, want %s", got.Status, err, want)
		}
	}
	action, err := store.CreateAction(ctx, orgID, runtime.Action{Type: "uninstall", TargetType: "endpoint", TargetID: ep.ID, Status: runtime.ActionRequested, IdempotencyKey: "isolated-uninstall-fixture"})
	if err != nil {
		t.Fatal(err)
	}
	expectEndpoint(inventory.EndpointOnline)
	if err := store.MarkActionDelivered(ctx, orgID, action.ID); err != nil {
		t.Fatal(err)
	}
	expectEndpoint(inventory.EndpointOnline)
	if _, err := store.TransitionAction(ctx, orgID, action.ID, runtime.ActionDispatched, runtime.ActionAcknowledged, "agent", installation, "receipt", map[string]any{"endpoint_status": "uninstalling"}); err != nil {
		t.Fatal(err)
	}
	expectEndpoint(inventory.EndpointUninstalling)
	if _, err := store.MarkStaleEndpointsOffline(ctx, orgID, time.Second); err != nil {
		t.Fatal(err)
	}
	expectEndpoint(inventory.EndpointUninstallLost)
	if err := store.RecordHeartbeat(ctx, orgID, ep.ID, inventory.EndpointHeartbeat{Status: inventory.EndpointOnline}); err != nil {
		t.Fatal(err)
	}
	expectEndpoint(inventory.EndpointUninstalling)
	ev := runtime.Event{InstallationID: installation, EndpointID: ep.ID, EventID: "local-uninstall-00112233445566778899aabbccddeeff", Sequence: 1, Surface: "cli", NativeEventName: "AxivowLocalUninstallDenied", ObservedAt: time.Now().UTC(), NormalizedJSON: []byte(`{"reason":"os_admin_required"}`)}
	for _, want := range []int{1, 0} {
		n, err := store.IngestEvents(ctx, orgID, []runtime.Event{ev})
		if err != nil || n != want {
			t.Fatalf("ingest=%d, err=%v, want %d", n, err, want)
		}
	}
	alerts, err := store.ListAlerts(ctx, orgID, runtime.AlertFilter{EndpointID: ep.ID})
	if err != nil || len(alerts.Items) != 1 || alerts.Items[0].Count != 1 {
		t.Fatalf("offline replay alert=%+v err=%v", alerts, err)
	}
	result, err := store.TransitionAction(ctx, orgID, action.ID, runtime.ActionAcknowledged, runtime.ActionVerified, "agent", installation, "post-check", map[string]any{"endpoint_status": "uninstalled", "verified": true})
	if err != nil || result.Status != runtime.ActionVerified || result.ResultEvidence["verified"] != true {
		t.Fatalf("result=%+v err=%v", result, err)
	}
	expectEndpoint(inventory.EndpointUninstalled)
	if err := store.RecordHeartbeat(ctx, orgID, ep.ID, inventory.EndpointHeartbeat{Status: inventory.EndpointOnline}); err != nil {
		t.Fatal(err)
	}
	expectEndpoint(inventory.EndpointUninstalled)
	var cleared bool
	if err := store.pool.QueryRow(ctx, `SELECT token_hash IS NULL FROM agent_installations WHERE installation_id=$1`, installation).Scan(&cleared); err != nil || !cleared {
		t.Fatalf("token cleared=%t, err=%v", cleared, err)
	}
}
