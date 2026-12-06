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
	for _, s := range summaries[0].Scopes {
		if s.ScopeKey == "cline-desktop" && s.Outcome != "unsupported" {
			t.Fatalf("summary outcome = %q, want unsupported", s.Outcome)
		}
	}
}
