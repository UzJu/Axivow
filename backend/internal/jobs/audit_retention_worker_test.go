package jobs

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/audit"
)

type fakeRetentionStore struct {
	orgs       []string
	orgsErr    error
	checkpoint audit.Checkpoint
	cpErr      error
	prune      audit.PruneResult
	pruneErr   error

	calls         []string
	cutoff        time.Time
	cpSeq         int64
	checkpointOrg string
	pruneOrg      string
}

func (f *fakeRetentionStore) AuditOrganizationsBefore(_ context.Context, cutoff time.Time) ([]string, error) {
	f.cutoff = cutoff
	if f.orgsErr != nil {
		return nil, f.orgsErr
	}
	return f.orgs, nil
}

func (f *fakeRetentionStore) CreateAuditCheckpoint(_ context.Context, orgID string) (audit.Checkpoint, error) {
	f.calls = append(f.calls, "checkpoint")
	f.checkpointOrg = orgID
	if f.cpErr != nil {
		return audit.Checkpoint{}, f.cpErr
	}
	return f.checkpoint, nil
}

func (f *fakeRetentionStore) PruneAuditEvents(_ context.Context, orgID string, cutoff time.Time, checkpointSeq int64) (audit.PruneResult, error) {
	f.calls = append(f.calls, "prune")
	f.pruneOrg = orgID
	f.cutoff = cutoff
	f.cpSeq = checkpointSeq
	if f.pruneErr != nil {
		return audit.PruneResult{}, f.pruneErr
	}
	result := f.prune
	result.OrgID = orgID
	result.CheckpointSeq = checkpointSeq
	return result, nil
}

func TestAuditRetentionWorkerCheckpointsBeforePrune(t *testing.T) {
	now := time.Date(2026, 11, 5, 12, 0, 0, 0, time.UTC)
	store := &fakeRetentionStore{
		orgs:       []string{"org-1", "org-2"},
		checkpoint: audit.Checkpoint{Seq: 42},
		prune:      audit.PruneResult{DeletedCount: 7, PrunedThrough: 40},
	}
	w := NewAuditRetentionWorker(nil, store, 30, false, time.Hour).
		WithClock(func() time.Time { return now })

	deleted, err := w.ProcessOnce(context.Background())
	if err != nil {
		t.Fatalf("ProcessOnce: %v", err)
	}
	if deleted != 14 {
		t.Fatalf("删除总数 = %d，期望 14", deleted)
	}
	if len(store.calls) != 4 {
		t.Fatalf("调用顺序 = %v", store.calls)
	}
	for i := 0; i < len(store.calls); i += 2 {
		if store.calls[i] != "checkpoint" || store.calls[i+1] != "prune" {
			t.Fatalf("每个组织必须先创建 checkpoint 再删除: %v", store.calls)
		}
	}
	if !store.cutoff.Equal(now.Add(-30 * 24 * time.Hour)) {
		t.Fatalf("cutoff = %v", store.cutoff)
	}
	if store.cpSeq != 42 {
		t.Fatalf("prune 未收到 checkpoint seq: %d", store.cpSeq)
	}
}

func TestAuditRetentionWorkerCheckpointFailureSkipsPrune(t *testing.T) {
	store := &fakeRetentionStore{
		orgs:  []string{"org-1"},
		cpErr: errors.New("签名器不可用"),
	}
	w := NewAuditRetentionWorker(nil, store, 7, false, time.Hour)
	deleted, err := w.ProcessOnce(context.Background())
	if err != nil {
		t.Fatalf("ProcessOnce: %v", err)
	}
	if deleted != 0 {
		t.Fatalf("checkpoint 失败时不应删除，deleted=%d", deleted)
	}
	if len(store.calls) != 1 || store.calls[0] != "checkpoint" {
		t.Fatalf("checkpoint 失败后不得调用 prune: %v", store.calls)
	}
}

func TestAuditRetentionWorkerDisabledAndGlobalHold(t *testing.T) {
	for name, tc := range map[string]struct {
		days int
		hold bool
	}{
		"retention_disabled": {days: 0},
		"global_legal_hold":  {days: 30, hold: true},
	} {
		store := &fakeRetentionStore{orgs: []string{"org-1"}}
		w := NewAuditRetentionWorker(nil, store, tc.days, tc.hold, time.Hour)
		deleted, err := w.ProcessOnce(context.Background())
		if err != nil || deleted != 0 {
			t.Fatalf("%s: deleted=%d err=%v", name, deleted, err)
		}
		if len(store.calls) != 0 {
			t.Fatalf("%s: 不应调用存储，实际 %v", name, store.calls)
		}
	}
}

func TestAuditRetentionWorkerSkipsHeldOrganization(t *testing.T) {
	store := &fakeRetentionStore{
		orgs:       []string{"org-1"},
		checkpoint: audit.Checkpoint{Seq: 3},
		prune:      audit.PruneResult{Skipped: true, Reason: "active_global_legal_hold"},
	}
	w := NewAuditRetentionWorker(nil, store, 30, false, time.Hour)
	deleted, err := w.ProcessOnce(context.Background())
	if err != nil {
		t.Fatalf("ProcessOnce: %v", err)
	}
	if deleted != 0 {
		t.Fatalf("被法律保留的组织不应删除，deleted=%d", deleted)
	}
}
