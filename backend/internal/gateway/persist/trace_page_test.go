package persist

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/gateway/trace"
)

// TestQueryKeysetCursorNoGapsOrDuplicates pages through traces that share a
// started_at timestamp; the (started_at, id) keyset must stay stable.
func TestQueryKeysetCursorNoGapsOrDuplicates(t *testing.T) {
	pool := newTestPool(t)
	ctx := context.Background()
	store := NewTraces(pool)
	store.SetOrganizationID(testOrg)
	at := time.Now().UTC().Truncate(time.Second)

	for _, id := range []string{"a", "b", "c", "d", "e"} {
		if err := store.Write(ctx, trace.Trace{ID: id, StartedAt: at}); err != nil {
			t.Fatal(err)
		}
	}
	// A newer trace must come first without disturbing the tie ordering.
	if err := store.Write(ctx, trace.Trace{ID: "newest", StartedAt: at.Add(time.Minute)}); err != nil {
		t.Fatal(err)
	}

	from, to := at.Add(-time.Hour), at.Add(time.Hour)
	var seen []string
	cursor := ""
	for pages := 0; pages < 10; pages++ {
		page, err := store.Query(ctx, trace.Query{From: from, To: to, Limit: 2, Cursor: cursor})
		if err != nil {
			t.Fatalf("page %d: %v", pages, err)
		}
		for _, item := range page.Items {
			seen = append(seen, item.ID)
		}
		if !page.HasMore {
			break
		}
		if page.NextCursor == "" {
			t.Fatal("has_more without next_cursor")
		}
		cursor = page.NextCursor
	}
	want := []string{"newest", "e", "d", "c", "b", "a"}
	if len(seen) != len(want) {
		t.Fatalf("paged ids = %v, want %v", seen, want)
	}
	for i := range want {
		if seen[i] != want[i] {
			t.Fatalf("paged ids = %v, want %v", seen, want)
		}
	}
}

func TestQueryRejectsInvalidCursor(t *testing.T) {
	pool := newTestPool(t)
	store := NewTraces(pool)
	store.SetOrganizationID(testOrg)
	now := time.Now().UTC()
	for _, cursor := range []string{"!!!not-base64", "aGVsbG8", trace.EncodeCursor(now, "")} {
		_, err := store.Query(context.Background(), trace.Query{From: now.Add(-time.Hour), To: now, Cursor: cursor})
		if !errors.Is(err, trace.ErrInvalidCursor) {
			t.Fatalf("cursor %q error = %v, want ErrInvalidCursor", cursor, err)
		}
	}
}

func TestPurgeContentBatches(t *testing.T) {
	pool := newTestPool(t)
	ctx := context.Background()
	store := NewTraces(pool)
	store.SetOrganizationID(testOrg)
	now := time.Now().UTC()
	old := now.Add(-8 * 24 * time.Hour)

	if err := store.PutContent(ctx, "old-1", old, []byte("sealed-old")); err != nil {
		t.Fatal(err)
	}
	if err := store.PutContent(ctx, "old-2", old.Add(-time.Hour), []byte("sealed-old-2")); err != nil {
		t.Fatal(err)
	}
	if err := store.PutContent(ctx, "new", now, []byte("sealed-new")); err != nil {
		t.Fatal(err)
	}

	n, err := store.PurgeContent(ctx, now.Add(-7*24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Fatalf("purged %d rows, want 2", n)
	}
	if _, ok, err := store.GetContent(ctx, "new"); err != nil || !ok {
		t.Fatalf("new content removed: ok=%v err=%v", ok, err)
	}
	if _, ok, _ := store.GetContent(ctx, "old-1"); ok {
		t.Fatal("old content still present")
	}

	// Nothing left to remove is not an error.
	if again, err := store.PurgeContent(ctx, now.Add(-7*24*time.Hour)); err != nil || again != 0 {
		t.Fatalf("second purge = %d, %v", again, err)
	}
}
