package postgres

import (
	"context"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

func TestDiscoveryScopeOutcomeRoundTrip(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000031"
	bootstrapOrg(ctx, t, store, orgID, "org-scope-outcome", "admin")
	endpointID := newAssetTestEndpoint(t, store, ctx, orgID, "scope-outcome-host")

	err := store.ReplaceDiscoveryScopes(ctx, orgID, endpointID, "cline", []inventory.DiscoveryScope{
		{ScopeKey: "cline-desktop", Kind: "install", Complete: false, Outcome: "unsupported", Reason: "platform"},
		{ScopeKey: "home:/home/u", Kind: "home", Complete: true},
	}, true)
	if err != nil {
		t.Fatalf("ReplaceDiscoveryScopes: %v", err)
	}

	scopes, err := store.ListDiscoveryScopes(ctx, orgID, endpointID)
	if err != nil {
		t.Fatalf("ListDiscoveryScopes: %v", err)
	}
	got := map[string]string{}
	for _, s := range scopes {
		got[s.ScopeKey] = s.Outcome
	}
	if got["cline-desktop"] != "unsupported" {
		t.Fatalf("cline-desktop outcome = %q, want unsupported", got["cline-desktop"])
	}
	if got["home:/home/u"] != "" {
		t.Fatalf("未上报 outcome 应为空串，实际 %q", got["home:/home/u"])
	}

	summaries, err := store.EndpointInventorySummaries(ctx, orgID, []string{endpointID})
	if err != nil {
		t.Fatalf("EndpointInventorySummaries: %v", err)
	}
	if len(summaries) != 1 {
		t.Fatalf("summaries = %d, want 1", len(summaries))
	}
	var foundDesktop, foundHome bool
	for _, s := range summaries[0].Scopes {
		switch s.ScopeKey {
		case "cline-desktop":
			foundDesktop = true
			if s.Outcome != "unsupported" {
				t.Fatalf("summary cline-desktop outcome = %q, want unsupported", s.Outcome)
			}
		case "home:/home/u":
			foundHome = true
			if s.Outcome != "" {
				t.Fatalf("summary home:/home/u outcome = %q, want empty", s.Outcome)
			}
		}
	}
	if !foundDesktop {
		t.Fatal("summary 缺少 cline-desktop scope")
	}
	if !foundHome {
		t.Fatal("summary 缺少 home:/home/u scope")
	}

	// 二次上报改写 outcome，验证 ON CONFLICT DO UPDATE 真正生效。
	err = store.ReplaceDiscoveryScopes(ctx, orgID, endpointID, "cline", []inventory.DiscoveryScope{
		{ScopeKey: "cline-desktop", Kind: "install", Complete: false, Outcome: "partial", Reason: "documents unknown"},
		{ScopeKey: "home:/home/u", Kind: "home", Complete: true, Outcome: "complete"},
	}, true)
	if err != nil {
		t.Fatalf("ReplaceDiscoveryScopes (second): %v", err)
	}
	scopes, err = store.ListDiscoveryScopes(ctx, orgID, endpointID)
	if err != nil {
		t.Fatalf("ListDiscoveryScopes (second): %v", err)
	}
	updated := map[string]string{}
	for _, s := range scopes {
		updated[s.ScopeKey] = s.Outcome
	}
	if updated["cline-desktop"] != "partial" {
		t.Fatalf("二次上报后 cline-desktop outcome = %q, want partial", updated["cline-desktop"])
	}
	if updated["home:/home/u"] != "complete" {
		t.Fatalf("二次上报后 home:/home/u outcome = %q, want complete", updated["home:/home/u"])
	}
}
