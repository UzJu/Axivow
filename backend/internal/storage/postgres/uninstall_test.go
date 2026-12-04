package postgres

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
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
	if _, err := store.pool.Exec(ctx, `INSERT INTO agent_installations (organization_id, endpoint_id, installation_id, agent_version, token_hash) VALUES ($1,$2,$3,'fixture',$4)`, orgID, ep.ID, installation, installation+"-hash"); err != nil {
		t.Fatal(err)
	}
	expectEndpoint := func(want inventory.EndpointStatus) {
		t.Helper()
		got, err := store.GetEndpoint(ctx, orgID, ep.ID)
		if err != nil || got.Status != want {
			t.Fatalf("endpoint status=%s, err=%v, want %s", got.Status, err, want)
		}
	}
	action, err := store.CreateAction(ctx, orgID, runtime.Action{Type: "uninstall", TargetType: "endpoint", TargetID: ep.ID, Status: runtime.ActionApproved, ApprovalGrantID: orgID, IdempotencyKey: "isolated-uninstall-fixture"})
	if err != nil {
		t.Fatal(err)
	}
	expectEndpoint(inventory.EndpointOnline)
	if bound, err := store.BindUninstallDispatch(ctx, orgID, action.ID, ep.ID, installation); err != nil || !bound {
		t.Fatalf("bind dispatch: %v, %v", bound, err)
	}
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
	ev := runtime.Event{InstallationID: installation, EndpointID: ep.ID, EventID: "local-uninstall-00112233445566778899aabbccddeeff", Sequence: 1, Surface: "cli", NativeEventName: "AxivowLocalUninstallDenied", ObservedAt: time.Now().UTC(), NormalizedJSON: []byte(`{"reason":"credentials_denied"}`)}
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
	if _, err := store.TransitionAction(ctx, orgID, action.ID, runtime.ActionAcknowledged, runtime.ActionVerified, "agent", installation, "self-report", map[string]any{"verified": true}); !errors.Is(err, runtime.ErrInvalidActionTransition) {
		t.Fatalf("self-report: %v", err)
	}
	if _, err := store.TransitionAction(ctx, orgID, action.ID, runtime.ActionAcknowledged, runtime.ActionPartial, "agent", installation, "await reboot", map[string]any{"endpoint_status": "uninstall_partial", "pending_reboot": true}); err != nil {
		t.Fatal(err)
	}
	target, err := store.GetUninstallVerificationTarget(ctx, orgID, action.ID, ep.ID)
	if err != nil {
		t.Fatal(err)
	}
	evidence := runtime.UninstallVerification{UninstallVerificationTarget: target, ObservedAt: time.Now().UTC(), Service: "absent", Processes: "absent", Files: "absent", Source: "operator_os_postcheck"}
	submit := func(proof runtime.UninstallVerification) error {
		body, _ := json.Marshal(proof)
		var fields map[string]any
		if err := json.Unmarshal(body, &fields); err != nil {
			return err
		}
		_, err := store.TransitionAction(ctx, orgID, action.ID, runtime.ActionPartial, runtime.ActionVerified, runtime.UninstallVerifierActor, "fixture-admin", "os postcheck", fields)
		return err
	}
	for _, edit := range []func(*runtime.UninstallVerification){
		func(v *runtime.UninstallVerification) { v.InstallationID = "another-installation" },
		func(v *runtime.UninstallVerification) { v.ActionID = "another-action" },
		func(v *runtime.UninstallVerification) { v.EndpointID = "another-endpoint" },
		func(v *runtime.UninstallVerification) { v.StateVersion-- },
		func(v *runtime.UninstallVerification) { v.ObservedAt = target.DeliveredAt.Add(-time.Second) },
		func(v *runtime.UninstallVerification) { v.Service = "running" },
		func(v *runtime.UninstallVerification) { v.Processes = "running" },
		func(v *runtime.UninstallVerification) { v.Files = "pending_reboot" },
	} {
		v := evidence
		edit(&v)
		if err := submit(v); !errors.Is(err, runtime.ErrActionStateConflict) && !errors.Is(err, runtime.ErrInvalidActionTransition) {
			t.Fatalf("bad evidence accepted: %+v, %v", v, err)
		}
	}
	expectEndpoint(inventory.EndpointUninstallPartial)
	if _, err := store.GetAgentInstallationByToken(ctx, installation+"-hash"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.GetUninstallVerificationTarget(ctx, "00000000-0000-4000-8000-000000000099", action.ID, ep.ID); !errors.Is(err, runtime.ErrNotFound) {
		t.Fatalf("cross-organization evidence lookup: %v", err)
	}
	// Simulate a second credential attached to the same logical endpoint.
	sibling := installation + "-new"
	if _, err := store.pool.Exec(ctx, `INSERT INTO agent_installations (organization_id, endpoint_id, installation_id, agent_version, token_hash) VALUES ($1,$2,$3,'fixture',$4)`, orgID, ep.ID, sibling, sibling+"-hash"); err != nil {
		t.Fatal(err)
	}
	results := make(chan error, 2)
	for range 2 {
		go func() { results <- submit(evidence) }()
	}
	first, second := <-results, <-results
	if (first == nil) == (second == nil) || (first != nil && !errors.Is(first, runtime.ErrActionStateConflict)) || (second != nil && !errors.Is(second, runtime.ErrActionStateConflict)) {
		t.Fatalf("concurrent verification: %v, %v", first, second)
	}
	result, err := store.GetAction(ctx, orgID, action.ID)
	if err != nil || result.Status != runtime.ActionVerified || result.ResultEvidence["source"] != "operator_os_postcheck" {
		t.Fatalf("result=%+v err=%v", result, err)
	}
	events, err := store.ListActionEvents(ctx, orgID, action.ID)
	if err != nil {
		t.Fatal(err)
	}
	var verified int
	for _, event := range events {
		if event.ToStatus == runtime.ActionVerified {
			verified++
		}
	}
	if verified != 1 {
		t.Fatalf("verification events: %d", verified)
	}
	expectEndpoint(inventory.EndpointUninstallPartial)
	if err := store.RecordHeartbeat(ctx, orgID, ep.ID, inventory.EndpointHeartbeat{Status: inventory.EndpointOnline}); err != nil {
		t.Fatal(err)
	}
	expectEndpoint(inventory.EndpointUninstallPartial)

	if _, err := store.GetAgentInstallationByToken(ctx, sibling+"-hash"); err != nil {
		t.Fatalf("unrelated installation lost its credential: %v", err)
	}
	var cleared bool
	if err := store.pool.QueryRow(ctx, `SELECT token_hash IS NULL FROM agent_installations WHERE installation_id=$1`, installation).Scan(&cleared); err != nil || !cleared {
		t.Fatalf("token cleared=%t, err=%v", cleared, err)
	}
}
