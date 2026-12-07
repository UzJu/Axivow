package postgres

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

func TestAntigravityHookDenialCreatesScopedAlert(t *testing.T) {
	store, ctx, orgID, endpoint := alertTestSetup(t)
	hook := runtime.Event{
		InstallationID: "inst-agy", EndpointID: endpoint.ID, EventID: "agy-hook", Sequence: 1,
		AgentProduct: "antigravity", Surface: "cli", NativeEventName: "PreToolUse",
		NativeSessionID: "agy-native", OSUserID: "501", AgentInstanceID: "agy-instance", SessionIDSource: "native",
		ObservedAt: time.Now().UTC(),
	}
	deny := hook
	deny.EventID, deny.NativeEventName, deny.Sequence = "agy-deny", "AxivowPolicyDecision", 2
	deny.NormalizedJSON = json.RawMessage(`{"action":"denied","execution_status":"emitted_deny","control_point":"PreToolUse","rule_id":"self-protection","target_event_id":"agy-hook"}`)
	shadow := deny
	shadow.EventID, shadow.Sequence = "agy-shadow", 3
	shadow.NormalizedJSON = json.RawMessage(`{"action":"would_block","execution_status":"not_applied","control_point":"PreToolUse"}`)
	if n, err := store.IngestEvents(ctx, orgID, []runtime.Event{hook, deny, shadow}); err != nil || n != 3 {
		t.Fatalf("initial ingest: %d, %v", n, err)
	}
	if n, err := store.IngestEvents(ctx, orgID, []runtime.Event{deny}); err != nil || n != 0 {
		t.Fatalf("retry ingest: %d, %v", n, err)
	}
	page, err := store.ListAlerts(ctx, orgID, runtime.AlertFilter{})
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("alerts = %+v, %v", page, err)
	}
	alert := page.Items[0]
	if alert.Scope.AgentProduct != "antigravity" || alert.Scope.RuntimeSessionID == "" ||
		alert.ProtectionID != "self-protection" || alert.DecisionAction != "denied" {
		t.Fatalf("wrong alert: %+v", alert)
	}
	tree, err := store.SessionTree(ctx, orgID, 10)
	if err != nil || tree.TotalSessions != 1 {
		t.Fatalf("tree = %+v, %v", tree, err)
	}
	agent := tree.Endpoints[0].Users[0].Agents[0]
	if agent.AgentProduct != "antigravity" || agent.Surface != "cli" || agent.Sessions[0].ID != alert.Scope.RuntimeSessionID {
		t.Fatalf("wrong session attribution: %+v", agent)
	}
}
