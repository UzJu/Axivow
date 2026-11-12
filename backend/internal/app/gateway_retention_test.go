package app

import (
	"context"
	"testing"
	"time"
)

type retentionCall struct {
	name   string
	before time.Time
}

// TestRunGatewayRetentionRunsEveryJob proves the hourly retention loop runs
// every configured job once at startup, passes now-retention as the cutoff,
// and keeps the historical 7-day fallback for a zero retention.
func TestRunGatewayRetentionRunsEveryJob(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	calls := make(chan retentionCall, 3)
	job := func(name string, retention time.Duration) retentionJob {
		return retentionJob{name: name, retention: retention, purge: func(_ context.Context, before time.Time) (int64, error) {
			calls <- retentionCall{name: name, before: before}
			return 0, nil
		}}
	}
	start := time.Now().UTC()
	jobs := []retentionJob{
		job("trace content", 24*time.Hour),
		job("request log", 48*time.Hour),
		job("audit", 0), // zero falls back to 7 days
	}

	done := make(chan struct{})
	go func() {
		runGatewayRetention(ctx, nil, jobs)
		close(done)
	}()

	want := map[string]time.Duration{
		"trace content": 24 * time.Hour,
		"request log":   48 * time.Hour,
		"audit":         7 * 24 * time.Hour,
	}
	seen := map[string]bool{}
	for i := 0; i < len(jobs); i++ {
		select {
		case call := <-calls:
			retention, ok := want[call.name]
			if !ok {
				t.Fatalf("unexpected job %q", call.name)
			}
			// Allow a small scheduling window around now-retention.
			window := call.before.Add(retention).Sub(start)
			if window < -5*time.Second || window > 5*time.Second {
				t.Fatalf("%s cutoff = %v, want ≈ now-%v", call.name, call.before, retention)
			}
			seen[call.name] = true
		case <-time.After(5 * time.Second):
			t.Fatalf("retention job not run; seen %v", seen)
		}
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("retention loop did not stop after context cancellation")
	}
}

type partitionCall struct {
	today     time.Time
	daysAhead int
}

type fakePartitionMaintainer struct {
	ensures chan partitionCall
	drops   chan time.Time
}

func (f *fakePartitionMaintainer) EnsurePartitions(_ context.Context, today time.Time, daysAhead int) error {
	f.ensures <- partitionCall{today: today, daysAhead: daysAhead}
	return nil
}

func (f *fakePartitionMaintainer) DropExpiredPartitions(_ context.Context, before time.Time) ([]string, error) {
	f.drops <- before
	return nil, nil
}

// TestRunTracePartitionKeeperMaintainsAtStartup proves the daily partition
// keeper creates ahead-of-today partitions and drops partitions older than
// the trace retention as soon as the API process starts.
func TestRunTracePartitionKeeperMaintainsAtStartup(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	fake := &fakePartitionMaintainer{
		ensures: make(chan partitionCall, 1),
		drops:   make(chan time.Time, 1),
	}
	start := time.Now().UTC()
	done := make(chan struct{})
	go func() {
		runTracePartitionKeeper(ctx, nil, fake, tracePartitionDaysAhead, 90*24*time.Hour)
		close(done)
	}()

	select {
	case call := <-fake.ensures:
		if call.daysAhead != tracePartitionDaysAhead {
			t.Fatalf("daysAhead = %d, want %d", call.daysAhead, tracePartitionDaysAhead)
		}
		if delta := call.today.Sub(start); delta < -time.Minute || delta > time.Minute {
			t.Fatalf("today = %v, want ≈ %v", call.today, start)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("EnsurePartitions was not called at startup")
	}
	select {
	case before := <-fake.drops:
		retention := clockDuration(start.Sub(before))
		if retention < 90*24*time.Hour-time.Minute || retention > 90*24*time.Hour+time.Minute {
			t.Fatalf("drop cutoff retention = %v, want 90d", retention)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("DropExpiredPartitions was not called at startup")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("partition keeper did not stop after context cancellation")
	}
}

func clockDuration(d time.Duration) time.Duration {
	if d < 0 {
		return -d
	}
	return d
}
