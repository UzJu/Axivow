package postgres

import (
	"context"
	"errors"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/runtime/judgment"
)

func TestClaimJobSkipsSessionWithRunningJob(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-0000000000e1"
	bootstrapOrg(ctx, t, store, orgID, "org-claim-serial", "admin")

	if err := store.Enqueue(ctx, orgID, "", "e1", "session-claim", judgment.TriggerSessionEvent, "", true); err != nil {
		t.Fatalf("Enqueue e1: %v", err)
	}
	if err := store.Enqueue(ctx, orgID, "", "e2", "session-claim", judgment.TriggerSessionEvent, "", true); err != nil {
		t.Fatalf("Enqueue e2: %v", err)
	}
	if _, err := store.ClaimJob(ctx); err != nil {
		t.Fatalf("ClaimJob first: %v", err)
	}
	if _, err := store.ClaimJob(ctx); !errors.Is(err, judgment.ErrNoJob) {
		t.Fatalf("同一会话已有 running job 时不应再领取，err=%v", err)
	}
}
