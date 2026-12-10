package modelprovider

import (
	"context"
	"errors"
	"testing"
	"time"
)

func testProfileClient(total int) *profileClient {
	return newProfileClient(Profile{ID: "p", Model: "m", MaxConcurrency: total, MaxOutputTokens: 1000}, Provider{ID: "v"})
}

func mustAcquire(t *testing.T, p *profileClient, class WorkloadClass) func() {
	t.Helper()
	release, err := p.acquire(context.Background(), class)
	if err != nil {
		t.Fatalf("acquire class=%d: %v", class, err)
	}
	return release
}

func TestReviewKeepsReservedCapacityDuringJudgmentFlood(t *testing.T) {
	p := testProfileClient(4) // judgment cap 3, review reserve 1
	releases := make([]func(), 0, 3)
	for i := 0; i < 3; i++ {
		releases = append(releases, mustAcquire(t, p, WorkloadJudgment))
	}
	// The reserved slot must still admit a review immediately.
	reviewRelease := mustAcquire(t, p, WorkloadReview)
	// With every total slot held, synchronous calls still fail fast.
	if _, err := p.acquire(context.Background(), -1); err != ErrBusy {
		t.Fatalf("sync acquire must be busy, got %v", err)
	}
	reviewRelease()
	for _, release := range releases {
		release()
	}
}

func TestJudgmentWaitsInsteadOfFailingWhenCapReached(t *testing.T) {
	p := testProfileClient(4)
	releases := make([]func(), 0, 3)
	for i := 0; i < 3; i++ {
		releases = append(releases, mustAcquire(t, p, WorkloadJudgment))
	}
	acquired := make(chan func(), 1)
	go func() {
		release, err := p.acquire(context.Background(), WorkloadJudgment)
		if err != nil {
			acquired <- nil
			return
		}
		acquired <- release
	}()
	select {
	case <-time.After(100 * time.Millisecond):
	case release := <-acquired:
		if release != nil {
			release()
		}
		t.Fatal("judgment acquire must wait while its capacity is exhausted")
	}
	releases[0]()
	select {
	case release := <-acquired:
		if release == nil {
			t.Fatal("waiting judgment failed to acquire after release")
		}
		release()
	case <-time.After(2 * time.Second):
		t.Fatal("waiting judgment did not acquire after capacity was released")
	}
	releases[1]()
	releases[2]()
}

func TestQueuedAcquireHonorsContextDeadline(t *testing.T) {
	p := testProfileClient(2)
	for i := 0; i < 2; i++ {
		mustAcquire(t, p, WorkloadReview)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if _, err := p.acquire(ctx, WorkloadReview); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("queued acquire must end with the context deadline, got %v", err)
	}
}
