package postgres

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

func TestEnrollmentTokenSingleUseAndExpiry(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000001"
	bootstrapOrg(ctx, t, store, orgID, "org-a", "admin")

	// Single use: the first consume succeeds, the second is refused.
	if _, err := store.CreateEnrollmentToken(ctx, orgID, "hash-single", "darwin", nil, time.Now().Add(time.Minute), "00000000-0000-4000-8000-000000000002"); err != nil {
		t.Fatalf("CreateEnrollmentToken: %v", err)
	}
	if _, err := store.ConsumeEnrollmentToken(ctx, orgID, "hash-single"); err != nil {
		t.Fatalf("首次消费应成功: %v", err)
	}
	if _, err := store.ConsumeEnrollmentToken(ctx, orgID, "hash-single"); !errors.Is(err, inventory.ErrEnrollmentTokenConsumed) {
		t.Fatalf("第二次消费应报 consumed，得到 %v", err)
	}

	// Expiry: a token created already-expired is refused as expired.
	if _, err := store.CreateEnrollmentToken(ctx, orgID, "hash-expired", "linux", nil, time.Now().Add(-time.Second), "00000000-0000-4000-8000-000000000002"); err != nil {
		t.Fatalf("CreateEnrollmentToken(expired): %v", err)
	}
	if _, err := store.ConsumeEnrollmentToken(ctx, orgID, "hash-expired"); !errors.Is(err, inventory.ErrEnrollmentTokenExpired) {
		t.Fatalf("过期 token 应报 expired，得到 %v", err)
	}

	// Unknown token is not found.
	if _, err := store.ConsumeEnrollmentToken(ctx, orgID, "hash-missing"); !errors.Is(err, inventory.ErrNotFound) {
		t.Fatalf("未知 token 应报 not found，得到 %v", err)
	}
}
