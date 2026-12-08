package postgres

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/runtime"
)

func reviewVersionFixture(t *testing.T) (*Store, context.Context, string, inventory.Endpoint, time.Time) {
	t.Helper()
	store := newTestStore(t)
	ctx := context.Background()
	org := "00000000-0000-4000-8000-000000000001"
	bootstrapOrg(ctx, t, store, org, "review-versions", "admin")
	endpoint, err := store.CreateEndpoint(ctx, org, inventory.Endpoint{Hostname: "review", OS: "windows", Architecture: "amd64", Status: inventory.EndpointRegistered})
	if err != nil {
		t.Fatal(err)
	}
	return store, ctx, org, endpoint, time.Now().UTC().Add(-time.Hour)
}
func reviewVersionEvent(endpointID string, now time.Time) runtime.Event {
	return runtime.Event{InstallationID: "review", EndpointID: endpointID, AgentProduct: "codex", Surface: "cli", OSUserID: "100", NativeSessionID: "review-session", SessionIDSource: "native", NativeEventName: "SessionStart", ObservedAt: now, NativeSchemaVersion: "v1", NormalizedJSON: json.RawMessage(`{"_axivow_product_version_source":"codex-session-meta"}`), AgentInstanceID: "review-instance", SessionRunID: "review-run", ProductVersion: "0.174.0"}
}
func TestReviewVersionWindowRetainsStartup(t *testing.T) {
	store, ctx, org, endpoint, now := reviewVersionFixture(t)
	start := reviewVersionEvent(endpoint.ID, now)
	events := make([]runtime.Event, 2049)
	for i := range events {
		events[i] = start
		events[i].EventID = fmt.Sprintf("review-event-%d", i)
		events[i].Sequence = int64(i + 1)
		events[i].ObservedAt = now.Add(time.Duration(i) * time.Millisecond)
		if i > 0 {
			events[i].NativeEventName = "PreToolUse"
			events[i].ProductVersion = ""
			events[i].NormalizedJSON = nil
		}
	}
	if n, err := store.IngestEvents(ctx, org, events); err != nil || n != len(events) {
		t.Fatalf("ingest=%d err=%v", n, err)
	}
	rows, err := store.EndpointProductVersions(ctx, org, endpoint.ID, now.Add(-time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Version != "0.174.0" || rows[0].Truncated {
		t.Fatalf("startup version lost after 2048 later events: %+v", rows)
	}
}
func TestReviewVersionIsolationAndVariants(t *testing.T) {
	store, ctx, org, endpoint, now := reviewVersionFixture(t)
	start := reviewVersionEvent(endpoint.ID, now)
	start.EventID, start.Sequence = "review-first", 1
	second := start
	second.EventID, second.Sequence, second.ProductVersion, second.ObservedAt = "review-second", 2, "0.175.0", now.Add(time.Second)
	synthetic := second
	synthetic.EventID, synthetic.Sequence, synthetic.NativeEventName, synthetic.ProductVersion = "review-synthetic", 3, "AxivowPolicyDecision", "9.9.9"
	if n, err := store.IngestEvents(ctx, org, []runtime.Event{start, second, synthetic}); err != nil || n != 3 {
		t.Fatalf("ingest=%d err=%v", n, err)
	}
	rows, err := store.EndpointProductVersions(ctx, org, endpoint.ID, now.Add(-time.Minute))
	if err != nil || len(rows) != 2 {
		t.Fatalf("variants/synthetic=%+v err=%v", rows, err)
	}
	versions := map[string]bool{}
	for _, row := range rows {
		versions[row.Version] = true
	}
	if !versions["0.174.0"] || !versions["0.175.0"] {
		t.Fatal(versions)
	}
	foreign := "00000000-0000-4000-8000-000000000002"
	rows, err = store.EndpointProductVersions(ctx, foreign, endpoint.ID, now.Add(-time.Minute))
	if err != nil || len(rows) != 0 {
		t.Fatalf("foreign organization=%+v err=%v", rows, err)
	}
	other, err := store.CreateEndpoint(ctx, org, inventory.Endpoint{Hostname: "other", OS: "windows", Architecture: "amd64", Status: inventory.EndpointRegistered})
	if err != nil {
		t.Fatal(err)
	}
	rows, err = store.EndpointProductVersions(ctx, org, other.ID, now.Add(-time.Minute))
	if err != nil || len(rows) != 0 {
		t.Fatalf("foreign endpoint=%+v err=%v", rows, err)
	}
}

func TestEndpointProductVersionsProductAndInstanceQuotas(t *testing.T) {
	store, ctx, org, endpoint, now := reviewVersionFixture(t)
	var events []runtime.Event
	for i := 0; i < 102; i++ {
		event := reviewVersionEvent(endpoint.ID, now.Add(time.Duration(i)*time.Millisecond))
		event.EventID = fmt.Sprintf("quota-%d", i)
		event.Sequence = int64(i + 1)
		event.SessionRunID = event.EventID
		if i == 0 {
			event.AgentInstanceID = "older-instance"
		}
		if i == 1 {
			event.AgentProduct = "claude-code"
			event.NormalizedJSON = json.RawMessage(`{"_axivow_product_version_source":"claude-hook-tool-transcript"}`)
			event.ProductVersion = "2.1.329"
		}
		events = append(events, event)
	}
	if n, err := store.IngestEvents(ctx, org, events); err != nil || n != len(events) {
		t.Fatalf("ingested %d: %v", n, err)
	}
	rows, err := store.EndpointProductVersions(ctx, org, endpoint.ID, now)
	if err != nil || len(rows) != 101 {
		t.Fatalf("rows=%d err=%v", len(rows), err)
	}
	var older, claude bool
	for _, row := range rows {
		if row.Product == "claude-code" {
			claude = row.Version == "2.1.329" && !row.Truncated
			continue
		}
		if !row.Truncated {
			t.Fatalf("missing truncation for %+v", row)
		}
		older = older || row.AgentInstanceID == "older-instance"
	}
	if !older || !claude {
		t.Fatalf("other instance=%v other product=%v", older, claude)
	}
}

func TestEndpointProductVersionsPagesKeepQuietUnknownInstance(t *testing.T) {
	store, ctx, org, endpoint, now := reviewVersionFixture(t)
	events := make([]runtime.Event, 2152)
	for i := range events {
		e := reviewVersionEvent(endpoint.ID, now.Add(time.Duration(i)*time.Millisecond))
		e.EventID, e.Sequence = fmt.Sprint("mixed-", i), int64(i+1)
		switch {
		case i == 0:
			e.AgentInstanceID, e.NativeSessionID, e.SessionRunID = "quiet", "quiet-session", "quiet-run"
			e.ProductVersion, e.NormalizedJSON = "", nil
		case i == 1:
			e.AgentProduct, e.NativeSessionID, e.SessionRunID = "claude-code", "other-session", "other-run"
			e.ProductVersion, e.NormalizedJSON = "", nil
		case i < 104:
			e.SessionRunID = e.EventID
		default:
			e.NativeEventName, e.SessionRunID = "PreToolUse", "mixed-103"
			e.ProductVersion, e.NormalizedJSON = "", nil
		}
		events[i] = e
	}
	if n, err := store.IngestEvents(ctx, org, events); err != nil || n != len(events) {
		t.Fatalf("ingest=%d: %v", n, err)
	}
	until := now.Add(time.Minute)
	first, err := store.EndpointProductVersionsPage(ctx, org, endpoint.ID, now, until, 100, 0)
	if err != nil || first.Total != 104 || len(first.Rows) != 100 || len(first.Products) != 2 {
		t.Fatalf("first page: total=%d size=%d products=%v err=%v", first.Total, len(first.Rows), first.Products, err)
	}
	second, err := store.EndpointProductVersionsPage(ctx, org, endpoint.ID, now, until, 100, 100)
	if err != nil || second.Total != 104 || len(second.Rows) != 4 {
		t.Fatalf("second page: %+v %v", second, err)
	}
	keys := map[string]bool{}
	quiet, other := false, false
	for _, row := range append(first.Rows, second.Rows...) {
		key := row.SessionID + "/" + row.RunID
		if row.Truncated || keys[key] {
			t.Fatalf("duplicate/truncated: %+v", row)
		}
		keys[key] = true
		quiet = quiet || row.AgentInstanceID == "quiet" && row.Version == ""
		other = other || row.Product == "claude-code" && row.Version == ""
	}
	if !quiet || !other {
		t.Fatalf("quiet=%t other=%t", quiet, other)
	}
	empty, err := store.EndpointProductVersionsPage(ctx, org, endpoint.ID, now, until, 100, 200)
	if err != nil || empty.Total != 104 || len(empty.Rows) != 0 {
		t.Fatalf("out of range page: %+v %v", empty, err)
	}
	t.Log("2152 events, 104 distinct observations, 100+4 rows, both unknown instances retained")
}

func TestEndpointProductVersionsKeepsLaunchProofSeparate(t *testing.T) {
	store, ctx, org, endpoint, now := reviewVersionFixture(t)
	const launchA = "claude-launch-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const launchB = "claude-launch-bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	type evidence struct{ run, version, id, path string }
	var events []runtime.Event
	for i, v := range []evidence{
		{"first", "2.1.328", launchA, "D:/one/claude.exe"},
		{"first", "2.1.329", launchB, "D:/two/claude.exe"},
		{"first", "2.1.329", launchB, "D:/alias-conflict/claude.exe"},
		{"resumed", "", launchA, "D:/one/claude.exe"},
		{"no-proof", "2.1.329", "", ""},
	} {
		e := reviewVersionEvent(endpoint.ID, now.Add(time.Duration(i)*time.Millisecond))
		e.AgentProduct, e.EventID, e.Sequence, e.SessionRunID, e.ProductVersion = "claude-code", fmt.Sprint("launch-", i), int64(i+1), v.run, v.version
		fields := map[string]any{"_axivow_product_version_source": "claude-hook-tool-transcript"}
		if v.id != "" {
			fields["_axivow_claude_launch_image"] = map[string]string{"instance_id": v.id, "path": v.path, "source": "claude-windows-mapped-image", "observed_at": e.ObservedAt.Format(time.RFC3339Nano)}
		}
		e.NormalizedJSON, _ = json.Marshal(fields)
		events = append(events, e)
	}
	if n, err := store.IngestEvents(ctx, org, events); err != nil || n != len(events) {
		t.Fatalf("ingest=%d: %v", n, err)
	}
	rows, err := store.EndpointProductVersions(ctx, org, endpoint.ID, now)
	if err != nil || len(rows) != 4 {
		t.Fatalf("rows=%+v: %v", rows, err)
	}
	for _, row := range rows {
		switch {
		case row.RunID == "resumed" && row.Version == "" && row.LaunchPath == "D:/one/claude.exe":
		case row.RunID == "first" && row.Version == "2.1.328" && row.LaunchInstanceID == launchA && row.LaunchPath == "D:/one/claude.exe" && row.LaunchObservedAt != nil:
		case row.RunID == "first" && row.Version == "2.1.329" && row.LaunchInstanceID == launchB && row.LaunchConflict && row.LaunchPath == "":
		case row.RunID == "no-proof" && row.Version == "2.1.329" && row.LaunchPath == "" && row.LaunchInstanceID == "":
		default:
			t.Fatalf("unexpected evidence projection: %+v", row)
		}
	}
}

func TestEndpointProductVersionsKeepsUnixClaimsSeparate(t *testing.T) {
	store, ctx, org, endpoint, now := reviewVersionFixture(t)
	type sample struct{ id, run, path, source string }
	const linux = "claude-linux-proc-exe"
	const mac = "claude-macos-proc-image"
	const a = "claude-launch-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const b = "claude-launch-bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	const c = "claude-launch-cccccccccccccccccccccccccccccccc"
	var events []runtime.Event
	for i, v := range []sample{{a, "one", "/a/claude", linux}, {b, "one", "/b/claude", linux},
		{c, "resumed", "/A/claude", mac}, {c, "resumed", "/a/claude", mac}} {
		e := reviewVersionEvent(endpoint.ID, now.Add(time.Duration(i)*time.Millisecond))
		e.AgentProduct, e.EventID, e.Sequence, e.SessionRunID = "claude-code", fmt.Sprint("unix-launch-", i), int64(i+1), v.run
		e.NormalizedJSON, _ = json.Marshal(map[string]any{"_axivow_claude_launch_image": map[string]any{
			"instance_id": v.id, "path": v.path, "source": v.source, "observed_at": e.ObservedAt.Format(time.RFC3339Nano),
			"release_hint": "2.1.329", "sha256": strings.Repeat("a", 64), "size": 377545232,
		}})
		events = append(events, e)
	}
	if n, err := store.IngestEvents(ctx, org, events); err != nil || n != len(events) {
		t.Fatalf("ingest=%d: %v", n, err)
	}
	rows, err := store.EndpointProductVersions(ctx, org, endpoint.ID, now)
	if err != nil || len(rows) != 3 {
		t.Fatalf("rows=%+v: %v", rows, err)
	}
	for _, row := range rows {
		if row.LaunchPath != "" || row.Version != "" {
			t.Fatalf("unverified claim in public fields: %+v", row)
		}
		if row.LaunchInstanceID == c {
			if !row.LaunchConflict || row.LaunchClaim != nil {
				t.Fatalf("case-sensitive path conflict lost: %+v", row)
			}
			continue
		}
		want := map[string]string{a: "/a/claude", b: "/b/claude"}[row.LaunchInstanceID]
		if want == "" || row.LaunchClaim == nil || row.LaunchClaim.Path != want || row.LaunchClaim.Size != 377545232 {
			t.Fatalf("same-name instance lost: %+v", row)
		}
	}
}
