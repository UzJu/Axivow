package rollout

import (
	"context"
	"errors"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

func TestGetReturnsDetailWithTargetCounts(t *testing.T) {
	svc, _ := newTestService(twoEndpoints()...)
	created := createRollout(t, svc)

	detail, err := svc.Get(context.Background(), "org-1", created.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if detail.Rollout.ID != created.ID {
		t.Fatalf("rollout = %+v", detail.Rollout)
	}
	if len(detail.Waves) != 2 {
		t.Fatalf("waves = %d，期望 2", len(detail.Waves))
	}
	if detail.TargetCounts[string(inventory.RolloutTargetPending)] != 2 {
		t.Fatalf("target_counts = %+v", detail.TargetCounts)
	}
}

func TestGetUnknownRolloutReturnsNotFound(t *testing.T) {
	svc, _ := newTestService()
	if _, err := svc.Get(context.Background(), "org-1", "rollout-missing"); !errors.Is(err, inventory.ErrNotFound) {
		t.Fatalf("err = %v，期望 inventory.ErrNotFound", err)
	}
}

func TestListPassesFiltersToStore(t *testing.T) {
	svc, store := newTestService(twoEndpoints()...)
	created := createRollout(t, svc)

	items, next, err := svc.List(context.Background(), "org-1", "active", "", 10)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(items) != 1 || items[0].ID != created.ID || next != "" {
		t.Fatalf("items = %+v，next = %q", items, next)
	}
	want := inventory.RolloutFilter{Status: "active", Limit: 10}
	if store.lastListFilter != want {
		t.Fatalf("filter = %+v，期望 %+v", store.lastListFilter, want)
	}
}

func TestListTargetsPassesFiltersAndRejectsUnknownRollout(t *testing.T) {
	svc, store := newTestService(twoEndpoints()...)
	created := createRollout(t, svc)

	items, _, err := svc.ListTargets(context.Background(), "org-1", created.ID, "pending", "darwin", "", 10)
	if err != nil {
		t.Fatalf("ListTargets: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("targets = %d，期望 2", len(items))
	}
	want := inventory.RolloutTargetFilter{Status: "pending", OS: "darwin", Limit: 10}
	if store.lastTargetFilter != want {
		t.Fatalf("filter = %+v，期望 %+v", store.lastTargetFilter, want)
	}

	if _, _, err := svc.ListTargets(context.Background(), "org-1", "rollout-missing", "", "", "", 10); !errors.Is(err, inventory.ErrNotFound) {
		t.Fatalf("未知计划 err = %v，期望 inventory.ErrNotFound", err)
	}
}
