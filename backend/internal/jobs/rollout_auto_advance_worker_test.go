package jobs

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/rollout"
)

// fakeAutoAdvanceService records scans and replays configured per-plan results
// or errors. It is safe for the worker's single goroutine plus test access.
type fakeAutoAdvanceService struct {
	mu           sync.Mutex
	listCalls    int
	backfills    int
	reconciles   int
	candidates   []rollout.AutoAdvanceCandidate
	listErr      error
	backfillErr  error
	reconcileErr error
	backfillN    int
	reconcileN   int
	results      map[string]rollout.AutoAdvanceResult
	errors       map[string]error
	advanceCalls []string
	listCh       chan struct{}
	callCh       chan string
}

func newFakeAutoAdvanceService() *fakeAutoAdvanceService {
	return &fakeAutoAdvanceService{
		results: map[string]rollout.AutoAdvanceResult{},
		errors:  map[string]error{},
		listCh:  make(chan struct{}, 64),
		callCh:  make(chan string, 64),
	}
}

func (f *fakeAutoAdvanceService) ListAutoAdvance(_ context.Context, _ time.Time) ([]rollout.AutoAdvanceCandidate, error) {
	f.mu.Lock()
	f.listCalls++
	err := f.listErr
	out := append([]rollout.AutoAdvanceCandidate(nil), f.candidates...)
	f.mu.Unlock()
	select {
	case f.listCh <- struct{}{}:
	default:
	}
	return out, err
}

func (f *fakeAutoAdvanceService) AutoAdvance(_ context.Context, orgID, rolloutID string) (rollout.AutoAdvanceResult, error) {
	f.mu.Lock()
	f.advanceCalls = append(f.advanceCalls, rolloutID)
	res := f.results[rolloutID]
	err := f.errors[rolloutID]
	f.mu.Unlock()
	select {
	case f.callCh <- rolloutID:
	default:
	}
	return res, err
}

func (f *fakeAutoAdvanceService) BackfillMaterialization(context.Context) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.backfills++
	return f.backfillN, f.backfillErr
}

func (f *fakeAutoAdvanceService) ReconcileOfferedTargets(context.Context, time.Time) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reconciles++
	return f.reconcileN, f.reconcileErr
}

func (f *fakeAutoAdvanceService) counts() (backfills, reconciles int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.backfills, f.reconciles
}

func (f *fakeAutoAdvanceService) listCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.listCalls
}

func (f *fakeAutoAdvanceService) advancedIDs() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.advanceCalls...)
}

func waitForAutoAdvanceScans(t *testing.T, svc *fakeAutoAdvanceService, want int) {
	t.Helper()
	timeout := time.After(2 * time.Second)
	for svc.listCount() < want {
		select {
		case <-svc.listCh:
		case <-timeout:
			t.Fatalf("等待 %d 次扫描超时，实际 %d 次", want, svc.listCount())
		}
	}
}

func waitForAutoAdvanceCalls(t *testing.T, svc *fakeAutoAdvanceService, want int) []string {
	t.Helper()
	timeout := time.After(2 * time.Second)
	for len(svc.advancedIDs()) < want {
		select {
		case <-svc.callCh:
		case <-timeout:
			t.Fatalf("等待 %d 次 AutoAdvance 超时，实际 %d 次", want, len(svc.advancedIDs()))
		}
	}
	return svc.advancedIDs()
}

func TestRolloutAutoAdvanceWorkerScansImmediatelyAndOnInterval(t *testing.T) {
	svc := newFakeAutoAdvanceService()
	worker := NewRolloutAutoAdvanceWorker(nil, svc, nil, 10*time.Millisecond)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- worker.Run(ctx) }()

	waitForAutoAdvanceScans(t, svc, 3)
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run 返回错误: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("ctx 取消后 Worker 未退出")
	}
}

func TestRolloutAutoAdvanceWorkerRunsBackfillAndReconcile(t *testing.T) {
	svc := newFakeAutoAdvanceService()
	worker := NewRolloutAutoAdvanceWorker(nil, svc, nil, 10*time.Millisecond)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- worker.Run(ctx) }()

	waitForAutoAdvanceScans(t, svc, 2)
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run 返回错误: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("ctx 取消后 Worker 未退出")
	}
	backfills, reconciles := svc.counts()
	if backfills < 2 || reconciles < 2 {
		t.Fatalf("每轮扫描必须执行补物化与收敛，得到 backfill=%d reconcile=%d", backfills, reconciles)
	}
}

func TestRolloutAutoAdvanceWorkerContinuesAfterPlanError(t *testing.T) {
	svc := newFakeAutoAdvanceService()
	svc.candidates = []rollout.AutoAdvanceCandidate{
		{OrgID: "org-1", RolloutID: "rollout-a"},
		{OrgID: "org-1", RolloutID: "rollout-b"},
	}
	svc.errors["rollout-a"] = errors.New("db down")
	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	worker := NewRolloutAutoAdvanceWorker(logger, svc, nil, time.Hour)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- worker.Run(ctx) }()

	ids := waitForAutoAdvanceCalls(t, svc, 2)
	if len(ids) != 2 || ids[0] != "rollout-a" || ids[1] != "rollout-b" {
		t.Fatalf("单个计划失败后未继续处理其他计划: %v", ids)
	}
	logged := buf.String()
	if !strings.Contains(logged, "level=WARN") || !strings.Contains(logged, "Agent 灰度自动推进失败") {
		t.Fatalf("计划失败必须记录 WARN 日志: %s", logged)
	}
	if !strings.Contains(logged, "rollout_id=rollout-a") {
		t.Fatalf("WARN 日志缺少 rollout_id: %s", logged)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run 返回错误: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("ctx 取消后 Worker 未退出")
	}
}

func TestRolloutAutoAdvanceWorkerStopsOnCancelledContext(t *testing.T) {
	svc := newFakeAutoAdvanceService()
	worker := NewRolloutAutoAdvanceWorker(nil, svc, nil, time.Hour)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	done := make(chan error, 1)
	go func() { done <- worker.Run(ctx) }()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run 返回错误: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("已取消的 ctx 未使 Worker 退出")
	}
	if got := svc.listCount(); got != 0 {
		t.Fatalf("ctx 已取消时不应发起扫描，实际 %d 次", got)
	}
}

func TestRolloutAutoAdvanceWorkerDefaultInterval(t *testing.T) {
	worker := NewRolloutAutoAdvanceWorker(nil, newFakeAutoAdvanceService(), nil, 0)
	if worker.interval != 15*time.Second {
		t.Fatalf("默认间隔 = %v，期望 15s", worker.interval)
	}
}

func newCapturingWorker(t *testing.T, auditWriter AuditWriter, buf *bytes.Buffer) *RolloutAutoAdvanceWorker {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	return NewRolloutAutoAdvanceWorker(logger, newFakeAutoAdvanceService(), auditWriter, time.Hour)
}

func TestRolloutAutoAdvanceWorkerRecordsPausedResult(t *testing.T) {
	var buf bytes.Buffer
	auditWriter := &fakeAuditWriter{}
	worker := newCapturingWorker(t, auditWriter, &buf)

	worker.recordResult(context.Background(), rollout.AutoAdvanceResult{
		OrgID: "org-1", RolloutID: "rollout-1",
		Paused: true, PauseReason: rollout.PauseReasonFailureRate,
		Failed: 2, Finished: 4, FailureRate: 0.5,
	})

	if len(auditWriter.records) != 1 {
		t.Fatalf("审计条数 = %d，期望 1", len(auditWriter.records))
	}
	rec := auditWriter.records[0]
	if rec.Action != "agent.rollout.pause" || rec.ActorType != "system" || rec.ActorID != "system" {
		t.Fatalf("审计记录 = %+v", rec)
	}
	if rec.TargetType != "agent_rollout" || rec.TargetID != "rollout-1" || rec.Result != "success" {
		t.Fatalf("审计目标/结果 = %+v", rec)
	}
	if rec.Diff["trigger"] != "auto" || rec.Diff["reason"] != rollout.PauseReasonFailureRate {
		t.Fatalf("审计 diff = %+v", rec.Diff)
	}
	if rec.Diff["failed"] != 2 || rec.Diff["finished"] != 4 || rec.Diff["failure_rate"] != 0.5 {
		t.Fatalf("审计统计 = %+v", rec.Diff)
	}
	logged := buf.String()
	if !strings.Contains(logged, "level=WARN") || !strings.Contains(logged, "Agent 灰度计划自动暂停") {
		t.Fatalf("暂停必须写结构化 WARN 日志: %s", logged)
	}
	if !strings.Contains(logged, "reason="+rollout.PauseReasonFailureRate) {
		t.Fatalf("WARN 日志缺少 reason: %s", logged)
	}
}

func TestRolloutAutoAdvanceWorkerRecordsPromoteResult(t *testing.T) {
	var buf bytes.Buffer
	auditWriter := &fakeAuditWriter{}
	worker := newCapturingWorker(t, auditWriter, &buf)

	worker.recordResult(context.Background(), rollout.AutoAdvanceResult{
		OrgID: "org-1", RolloutID: "rollout-1", Advanced: true, PromotedWave: 2,
	})

	if len(auditWriter.records) != 1 {
		t.Fatalf("审计条数 = %d，期望 1", len(auditWriter.records))
	}
	rec := auditWriter.records[0]
	if rec.Action != "agent.rollout.promote" || rec.TargetID != "rollout-1" {
		t.Fatalf("审计记录 = %+v", rec)
	}
	if rec.Diff["trigger"] != "auto" || rec.Diff["wave_seq"] != 2 {
		t.Fatalf("审计 diff = %+v", rec.Diff)
	}
	if strings.Contains(buf.String(), "level=WARN") {
		t.Fatalf("推进不应写 WARN 日志: %s", buf.String())
	}
}

func TestRolloutAutoAdvanceWorkerRecordsStartResult(t *testing.T) {
	var buf bytes.Buffer
	auditWriter := &fakeAuditWriter{}
	worker := newCapturingWorker(t, auditWriter, &buf)

	worker.recordResult(context.Background(), rollout.AutoAdvanceResult{
		OrgID: "org-1", RolloutID: "rollout-1", Started: true,
	})

	if len(auditWriter.records) != 1 {
		t.Fatalf("审计条数 = %d，期望 1", len(auditWriter.records))
	}
	rec := auditWriter.records[0]
	if rec.Action != "agent.rollout.start" || rec.TargetID != "rollout-1" {
		t.Fatalf("审计记录 = %+v", rec)
	}
	if rec.ActorType != "system" || rec.ActorID != "system" || rec.Diff["trigger"] != "auto" {
		t.Fatalf("审计记录 = %+v", rec)
	}
	if strings.Contains(buf.String(), "level=WARN") {
		t.Fatalf("自动启动不应写 WARN 日志: %s", buf.String())
	}
}

func TestRolloutAutoAdvanceWorkerRecordsCompletedResult(t *testing.T) {
	var buf bytes.Buffer
	auditWriter := &fakeAuditWriter{}
	worker := newCapturingWorker(t, auditWriter, &buf)

	// 最后一波完成后 Service 同时置 Advanced 与 Completed；Worker 必须写
	// complete 审计，而不是 wave_seq=0 的 promote。
	worker.recordResult(context.Background(), rollout.AutoAdvanceResult{
		OrgID: "org-1", RolloutID: "rollout-1", Advanced: true, Completed: true,
	})

	if len(auditWriter.records) != 1 {
		t.Fatalf("审计条数 = %d，期望 1", len(auditWriter.records))
	}
	rec := auditWriter.records[0]
	if rec.Action != "agent.rollout.complete" || rec.Diff["trigger"] != "auto" {
		t.Fatalf("审计记录 = %+v", rec)
	}
}

func TestRolloutAutoAdvanceWorkerSkipsAuditForNoop(t *testing.T) {
	var buf bytes.Buffer
	auditWriter := &fakeAuditWriter{}
	worker := newCapturingWorker(t, auditWriter, &buf)

	worker.recordResult(context.Background(), rollout.AutoAdvanceResult{
		OrgID: "org-1", RolloutID: "rollout-1",
	})

	if len(auditWriter.records) != 0 {
		t.Fatalf("no-op 不得写审计: %+v", auditWriter.records)
	}
	if strings.Contains(buf.String(), "level=WARN") {
		t.Fatalf("no-op 不应写 WARN 日志: %s", buf.String())
	}
}
