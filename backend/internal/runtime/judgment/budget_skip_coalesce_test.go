package judgment

import (
	"context"
	"testing"
	"time"
)

// coalescingBudgetStore reports a fixed newest judgment and records jobs that
// were completed without a result row.
type coalescingBudgetStore struct {
	windowBudgetStore
	latest    []Judgment
	completed int
}

func (s *coalescingBudgetStore) ListBySession(context.Context, string, string, int) ([]Judgment, SessionJudgmentSummary, error) {
	return s.latest, SessionJudgmentSummary{}, nil
}

func (s *coalescingBudgetStore) CompleteJudgmentJobWithoutResult(context.Context, Job) error {
	s.completed++
	return nil
}

func TestBudgetSkipIsCoalescedPerSession(t *testing.T) {
	now := time.Date(2026, 12, 7, 8, 0, 0, 0, time.UTC)
	store := &coalescingBudgetStore{}
	runner := &Runner{Store: store, Now: func() time.Time { return now }}
	job := Job{OrganizationID: "org", SessionID: "s1", EventID: "e3", Attempt: 1}
	cause := &sessionBudgetError{Used: 5000, SoftLimit: 1000, HardLimit: 2000, Window: time.Hour}
	judgment := Judgment{OrganizationID: "org", SessionID: "s1", EventID: "e3", CreatedAt: now}

	// First hard stop records the skip.
	if _, err := runner.saveSkipped(context.Background(), job, judgment, "session_token_budget", cause); err != nil {
		t.Fatalf("saveSkipped: %v", err)
	}
	if len(store.saved) != 1 || store.completed != 0 {
		t.Fatalf("首次跳过应落一条研判: saved=%d completed=%d", len(store.saved), store.completed)
	}

	// A second event while the session is still paused completes the job
	// without writing another "undetermined / not analyzed" row.
	store.latest = []Judgment{{
		Status: StatusSkipped, ErrorCode: "session_token_budget", CreatedAt: now.Add(-time.Minute),
	}}
	job.EventID = "e4"
	if _, err := runner.saveSkipped(context.Background(), job, Judgment{EventID: "e4", CreatedAt: now}, "session_token_budget", cause); err != nil {
		t.Fatalf("saveSkipped: %v", err)
	}
	if len(store.saved) != 1 || store.completed != 1 {
		t.Fatalf("暂停期间不应重复落库: saved=%d completed=%d", len(store.saved), store.completed)
	}

	// After the coalesce window a fresh row makes the paused state visible again.
	store.latest[0].CreatedAt = now.Add(-budgetSkipCoalesceWindow - time.Minute)
	if _, err := runner.saveSkipped(context.Background(), job, Judgment{EventID: "e5", CreatedAt: now}, "session_token_budget", cause); err != nil {
		t.Fatalf("saveSkipped: %v", err)
	}
	if len(store.saved) != 2 || store.completed != 1 {
		t.Fatalf("超出合并窗口应重新落库: saved=%d completed=%d", len(store.saved), store.completed)
	}
}

func TestBudgetSkipCoalesceIgnoresOtherSkipReasons(t *testing.T) {
	now := time.Date(2026, 12, 7, 8, 0, 0, 0, time.UTC)
	store := &coalescingBudgetStore{latest: []Judgment{{
		Status: StatusSkipped, ErrorCode: "risk_gate_skipped", CreatedAt: now.Add(-time.Minute),
	}}}
	runner := &Runner{Store: store, Now: func() time.Time { return now }}
	job := Job{OrganizationID: "org", SessionID: "s1", EventID: "e4", Attempt: 1}
	if _, err := runner.saveSkipped(context.Background(), job, Judgment{EventID: "e4", CreatedAt: now}, "session_token_budget", &sessionBudgetError{}); err != nil {
		t.Fatalf("saveSkipped: %v", err)
	}
	if len(store.saved) != 1 || store.completed != 0 {
		t.Fatalf("其他跳过原因不得吞掉预算记录: saved=%d completed=%d", len(store.saved), store.completed)
	}
}
