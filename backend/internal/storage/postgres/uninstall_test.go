package postgres

import (
	"context"
	"crypto/rand"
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
	if bound, err := store.BindUninstallDispatch(ctx, orgID, action.ID, ep.ID, installation, installation+"-hash"); err != nil || !bound {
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
	report := runtime.UninstallVerification{UninstallVerificationTarget: target.UninstallVerificationTarget, ObservedAt: time.Now().UTC(), Service: "absent", Processes: "absent", Files: "absent", Source: "operator_os_postcheck"}
	submit := func(v runtime.UninstallVerification) error {
		return store.RecordUninstallOperatorReport(ctx, orgID, "fixture-admin", action.ID, ep.ID, v)
	}
	for _, change := range []func(*runtime.UninstallVerification){
		func(v *runtime.UninstallVerification) { v.InstallationID = "another-installation" },
		func(v *runtime.UninstallVerification) { v.ActionID = "another-action" },
		func(v *runtime.UninstallVerification) { v.EndpointID = "another-endpoint" },
		func(v *runtime.UninstallVerification) { v.StateVersion-- },
		func(v *runtime.UninstallVerification) { v.ObservedAt = target.DeliveredAt.Add(-time.Second) },
		func(v *runtime.UninstallVerification) { v.Source = "machine_verified" },
	} {
		bad := report
		change(&bad)
		if err := submit(bad); !errors.Is(err, runtime.ErrActionStateConflict) && !errors.Is(err, runtime.ErrInvalidActionTransition) {
			t.Fatalf("bad report accepted: %v", err)
		}
	}
	if err := store.RecordUninstallOperatorReport(ctx, "00000000-0000-4000-8000-000000000099", "fixture-admin", action.ID, ep.ID, report); !errors.Is(err, runtime.ErrNotFound) {
		t.Fatalf("cross-org report: %v", err)
	}
	submitted := make(chan error, 2)
	for range 2 {
		go func() { submitted <- submit(report) }()
	}
	for range 2 {
		if err := <-submitted; err != nil {
			t.Fatal(err)
		}
	}
	adverse := report
	adverse.Service, adverse.Processes, adverse.Files = "running", "query_failed", "pending_reboot"
	if err := submit(adverse); err != nil {
		t.Fatal(err)
	}
	result, err := store.GetAction(ctx, orgID, action.ID)
	if err != nil || result.Status != runtime.ActionPartial || result.ResultEvidence["pending_reboot"] != true {
		t.Fatalf("machine outcome changed: %+v %v", result, err)
	}
	expectEndpoint(inventory.EndpointUninstallPartial)
	if _, err := store.GetAgentInstallationByToken(ctx, installation+"-hash"); err != nil {
		t.Fatal(err)
	}
	sibling := installation + "-new"
	if _, err := store.pool.Exec(ctx, `INSERT INTO agent_installations (organization_id, endpoint_id, installation_id, agent_version, token_hash) VALUES ($1,$2,$3,'fixture',$4)`, orgID, ep.ID, sibling, sibling+"-hash"); err != nil {
		t.Fatal(err)
	}
	heartbeat := func(id string) {
		t.Helper()
		if err := store.RecordHeartbeat(ctx, orgID, ep.ID, inventory.EndpointHeartbeat{Status: inventory.EndpointOnline, InstallationID: id, TokenHash: id + "-hash"}); err != nil {
			t.Fatal(err)
		}
	}
	heartbeat(sibling)
	target, err = store.GetUninstallVerificationTarget(ctx, orgID, action.ID, ep.ID)
	if err != nil || target.LastHeartbeatAt != nil {
		t.Fatalf("sibling heartbeat attributed to target: %+v %v", target, err)
	}
	heartbeat(installation)
	target, err = store.GetUninstallVerificationTarget(ctx, orgID, action.ID, ep.ID)
	if err != nil || target.LastHeartbeatAt == nil || !target.LastHeartbeatAt.After(report.ObservedAt) {
		t.Fatalf("target heartbeat not attributed: %+v %v", target, err)
	}
	revoke := func(id string) (string, error) {
		return store.RevokeUninstallCredential(ctx, orgID, "fixture-admin", action.ID, ep.ID, id)
	}
	if _, err := revoke(sibling); !errors.Is(err, runtime.ErrActionStateConflict) {
		t.Fatalf("sibling revoke: %v", err)
	}
	if _, err := store.RevokeUninstallCredential(ctx, "00000000-0000-4000-8000-000000000099", "fixture-admin", action.ID, ep.ID, installation); !errors.Is(err, runtime.ErrNotFound) {
		t.Fatalf("wrong org revoke: %v", err)
	}
	if _, err := store.pool.Exec(ctx, `UPDATE agent_installations SET token_hash=$2 WHERE installation_id=$1`, installation, installation+"-replacement"); err != nil {
		t.Fatal(err)
	}
	if _, err := revoke(installation); !errors.Is(err, runtime.ErrActionStateConflict) {
		t.Fatalf("replacement token revoke: %v", err)
	}
	if _, err := store.GetAgentInstallationByToken(ctx, installation+"-replacement"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.pool.Exec(ctx, `UPDATE agent_installations SET token_hash=$2 WHERE installation_id=$1`, installation, installation+"-hash"); err != nil {
		t.Fatal(err)
	}
	revocations := make(chan string, 2)
	for range 2 {
		go func() {
			state, err := revoke(installation)
			if err != nil {
				state = err.Error()
			}
			revocations <- state
		}()
	}
	first, second := <-revocations, <-revocations
	if !(first == "revoked" && second == "already_revoked" || second == "revoked" && first == "already_revoked") {
		t.Fatalf("concurrent revoke: %s %s", first, second)
	}
	expectEndpoint(inventory.EndpointUninstallPartial)
	if _, err := store.GetAgentInstallationByToken(ctx, sibling+"-hash"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.GetAgentInstallationByToken(ctx, installation+"-hash"); !errors.Is(err, inventory.ErrNotFound) {
		t.Fatalf("dispatch token still valid: %v", err)
	}
	before, err := store.GetEndpoint(ctx, orgID, ep.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.RecordHeartbeat(ctx, orgID, ep.ID, inventory.EndpointHeartbeat{Status: inventory.EndpointOnline, InstallationID: installation, TokenHash: installation + "-hash"}); !errors.Is(err, inventory.ErrNotFound) {
		t.Fatalf("revoked stream heartbeat: %v", err)
	}
	after, err := store.GetEndpoint(ctx, orgID, ep.ID)
	if err != nil || !after.LastHeartbeatAt.Equal(*before.LastHeartbeatAt) {
		t.Fatalf("revoked stream changed endpoint heartbeat: %v", err)
	}
	// A historical dispatch without a token snapshot cannot target a live token.
	if _, err := store.pool.Exec(ctx, `UPDATE control_actions SET uninstall_token_hash=NULL WHERE id=$1`, action.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := revoke(installation); !errors.Is(err, runtime.ErrActionStateConflict) {
		t.Fatalf("legacy revoke: %v", err)
	}
	events, err := store.ListActionEvents(ctx, orgID, action.ID)
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	for _, event := range events {
		counts[event.EventType]++
	}
	if counts[runtime.UninstallOperatorReportEvent] != 2 || counts[runtime.UninstallCredentialRevokedEvent] != 1 {
		t.Fatalf("event counts: %v", counts)
	}
}
