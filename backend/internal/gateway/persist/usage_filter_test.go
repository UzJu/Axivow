package persist

import (
	"context"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/gateway/trace"
)

func TestUsageFilteredSplitsTokensAndNarrowsDimensions(t *testing.T) {
	pool := newTestPool(t)
	ctx := context.Background()
	store := NewTraces(pool)
	store.SetOrganizationID(testOrg)
	now := time.Now().UTC().Truncate(time.Second)

	rows := []trace.Trace{
		{ID: "a1", AppID: "app-a", Model: "m1", KeyID: "key-1", Provider: "p1", Status: "200",
			StartedAt: now.Add(-3 * time.Minute), InputTokens: 10, OutputTokens: 5, TTFTMS: 100},
		{ID: "a2", AppID: "app-a", Model: "m2", KeyID: "key-1", Provider: "p2", Status: "200",
			StartedAt: now.Add(-2 * time.Minute), InputTokens: 20, OutputTokens: 10},
		{ID: "b1", AppID: "app-b", Model: "m1", KeyID: "key-2", Provider: "p1", Status: "200",
			StartedAt: now.Add(-time.Minute), InputTokens: 7, OutputTokens: 3},
	}
	for _, row := range rows {
		if err := store.Write(ctx, row); err != nil {
			t.Fatal(err)
		}
	}
	from := now.Add(-time.Hour)

	all, err := store.SeriesFiltered(ctx, from, UsageFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 1 {
		t.Fatalf("series buckets = %d, want 1", len(all))
	}
	if all[0].Requests != 3 || all[0].Tokens != 55 ||
		all[0].InputTokens != 37 || all[0].OutputTokens != 18 {
		t.Fatalf("unfiltered series = %+v", all[0])
	}

	appA, err := store.SeriesFiltered(ctx, from, UsageFilter{AppID: "app-a"})
	if err != nil {
		t.Fatal(err)
	}
	if len(appA) != 1 || appA[0].Requests != 2 || appA[0].Tokens != 45 ||
		appA[0].InputTokens != 30 || appA[0].OutputTokens != 15 {
		t.Fatalf("app filter series = %+v", appA)
	}

	models, err := store.ModelsFiltered(ctx, from, UsageFilter{Model: "m1"})
	if err != nil {
		t.Fatal(err)
	}
	if len(models) != 1 || models[0].Model != "m1" || models[0].Requests != 2 ||
		models[0].Tokens != 25 || models[0].InputTokens != 17 || models[0].OutputTokens != 8 {
		t.Fatalf("model filter = %+v", models)
	}

	byKey, err := store.SeriesFiltered(ctx, from, UsageFilter{KeyID: "key-1"})
	if err != nil {
		t.Fatal(err)
	}
	if len(byKey) != 1 || byKey[0].Requests != 2 || byKey[0].Tokens != 45 {
		t.Fatalf("key filter series = %+v", byKey)
	}

	byProvider, err := store.ModelsFiltered(ctx, from, UsageFilter{Provider: "p1"})
	if err != nil {
		t.Fatal(err)
	}
	if len(byProvider) != 1 || byProvider[0].Model != "m1" || byProvider[0].Requests != 2 ||
		byProvider[0].Tokens != 25 {
		t.Fatalf("provider filter = %+v", byProvider)
	}

	h, err := store.HealthFiltered(ctx, from, UsageFilter{KeyID: "key-1"})
	if err != nil {
		t.Fatal(err)
	}
	if h.Requests != 2 || h.Coverage.Unchecked != 2 {
		t.Fatalf("key filter health = %+v", h)
	}
}
