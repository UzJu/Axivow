package jobs

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/audit"
)

type integrityVerifyCall struct {
	orgID   string
	fromSeq int64
	toSeq   int64
}

type fakeAuditIntegrityStore struct {
	orgs          []string
	listErr       error
	heads         map[string]audit.ChainHead
	headErrs      map[string]error
	verifications map[string]audit.Verification
	verifyErrs    map[string]error
	calls         []integrityVerifyCall
}

func (f *fakeAuditIntegrityStore) ListAuditOrganizations(context.Context) ([]string, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	return f.orgs, nil
}

func (f *fakeAuditIntegrityStore) AuditChainHead(_ context.Context, orgID string) (audit.ChainHead, error) {
	if err := f.headErrs[orgID]; err != nil {
		return audit.ChainHead{}, err
	}
	return f.heads[orgID], nil
}

func (f *fakeAuditIntegrityStore) VerifyAuditChain(_ context.Context, orgID string, fromSeq, toSeq int64) (audit.Verification, error) {
	f.calls = append(f.calls, integrityVerifyCall{orgID: orgID, fromSeq: fromSeq, toSeq: toSeq})
	if err := f.verifyErrs[orgID]; err != nil {
		return audit.Verification{}, err
	}
	return f.verifications[orgID], nil
}

func newIntegrityTestWorker(store *fakeAuditIntegrityStore, monitor *audit.IntegrityMonitor, buf *bytes.Buffer) *AuditIntegrityWorker {
	logger := slog.New(slog.NewTextHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	return NewAuditIntegrityWorker(logger, store, monitor, time.Minute).
		WithWindow(50).
		WithClock(func() time.Time { return time.Date(2026, 11, 5, 12, 0, 0, 0, time.UTC) })
}

func TestAuditIntegrityWorkerDefaults(t *testing.T) {
	worker := NewAuditIntegrityWorker(nil, &fakeAuditIntegrityStore{}, nil, 0)
	if worker.interval != defaultAuditIntegrityInterval {
		t.Fatalf("interval = %s，期望 %s", worker.interval, defaultAuditIntegrityInterval)
	}
	if worker.window != defaultAuditIntegrityWindow {
		t.Fatalf("window = %d，期望 %d", worker.window, defaultAuditIntegrityWindow)
	}
}

func TestAuditIntegrityWorkerVerifiesRecentWindowPerOrganization(t *testing.T) {
	store := &fakeAuditIntegrityStore{
		orgs: []string{"org-a", "org-b"},
		heads: map[string]audit.ChainHead{
			"org-a": {OrgID: "org-a", NextSeq: 101},
			"org-b": {OrgID: "org-b", NextSeq: 1},
		},
		verifications: map[string]audit.Verification{
			"org-a": {OK: true, Checked: 4, FirstSeq: 51, LastSeq: 54},
			"org-b": {OK: true},
		},
	}
	monitor := audit.NewIntegrityMonitor()
	var logs bytes.Buffer
	worker := newIntegrityTestWorker(store, monitor, &logs)

	orgs, err := worker.ProcessOnce(context.Background())
	if err != nil {
		t.Fatalf("ProcessOnce: %v", err)
	}
	if orgs != 2 {
		t.Fatalf("orgs = %d，期望 2", orgs)
	}
	if len(store.calls) != 2 {
		t.Fatalf("verify 调用 = %d，期望 2", len(store.calls))
	}
	if store.calls[0].fromSeq != 51 || store.calls[0].toSeq != 0 {
		t.Fatalf("org-a 范围 = %d..%d，期望 51..latest", store.calls[0].fromSeq, store.calls[0].toSeq)
	}
	if store.calls[1].fromSeq != 1 {
		t.Fatalf("org-b 空链应从 1 开始，实际 %d", store.calls[1].fromSeq)
	}
	status := monitor.IntegrityStatus()
	if status.State != audit.IntegrityOK || status.LastOK == nil || !*status.LastOK {
		t.Fatalf("状态 = %#v", status)
	}
	if status.Organizations != 2 || status.CheckedEntries != 4 || status.FailedOrganizations != 0 {
		t.Fatalf("计数 = %#v", status)
	}
}

func TestAuditIntegrityWorkerReportsBrokenChainAndNeverPanics(t *testing.T) {
	store := &fakeAuditIntegrityStore{
		orgs: []string{"org-good", "org-bad"},
		heads: map[string]audit.ChainHead{
			"org-good": {OrgID: "org-good", NextSeq: 11},
			"org-bad":  {OrgID: "org-bad", NextSeq: 91},
		},
		verifications: map[string]audit.Verification{
			"org-good": {OK: true, Checked: 3},
			"org-bad":  {OK: false, FailureSeq: 42, Reason: audit.VerifyReasonHashMismatch},
		},
	}
	monitor := audit.NewIntegrityMonitor()
	var logs bytes.Buffer
	worker := newIntegrityTestWorker(store, monitor, &logs)

	if _, err := worker.ProcessOnce(context.Background()); err != nil {
		t.Fatalf("单组织失败不应中断巡检: %v", err)
	}
	status := monitor.IntegrityStatus()
	if status.State != audit.IntegrityFailed {
		t.Fatalf("state = %q，期望 failed", status.State)
	}
	if status.FailureSeq != 42 || status.FailureReason != audit.VerifyReasonHashMismatch ||
		status.FailureOrganizationID != "org-bad" {
		t.Fatalf("失败详情 = %#v", status)
	}
	if status.FailedOrganizations != 1 || status.Organizations != 2 {
		t.Fatalf("组织计数 = %#v", status)
	}
	if !strings.Contains(logs.String(), "level=ERROR") || !strings.Contains(logs.String(), "审计链完整性校验失败") {
		t.Fatalf("失败必须写 ERROR 日志，实际日志: %s", logs.String())
	}
}

func TestAuditIntegrityWorkerMarksListFailure(t *testing.T) {
	store := &fakeAuditIntegrityStore{listErr: errors.New("db down")}
	monitor := audit.NewIntegrityMonitor()
	var logs bytes.Buffer
	worker := newIntegrityTestWorker(store, monitor, &logs)

	if _, err := worker.ProcessOnce(context.Background()); err == nil {
		t.Fatalf("列出组织失败应返回 error")
	}
	status := monitor.IntegrityStatus()
	if status.State != audit.IntegrityFailed || status.FailureReason != "organizations_unavailable" {
		t.Fatalf("状态 = %#v", status)
	}
	if status.LastOK == nil || *status.LastOK {
		t.Fatalf("last_ok = %v，期望 false", status.LastOK)
	}
	if !strings.Contains(logs.String(), "level=ERROR") {
		t.Fatalf("巡检失败必须写 ERROR 日志: %s", logs.String())
	}
}

func TestAuditIntegrityWorkerReportsHeadAndVerifyErrors(t *testing.T) {
	store := &fakeAuditIntegrityStore{
		orgs:          []string{"org-head", "org-verify"},
		headErrs:      map[string]error{"org-head": errors.New("head unavailable")},
		heads:         map[string]audit.ChainHead{"org-verify": {OrgID: "org-verify", NextSeq: 2}},
		verifyErrs:    map[string]error{"org-verify": errors.New("verify unavailable")},
		verifications: map[string]audit.Verification{},
	}
	monitor := audit.NewIntegrityMonitor()
	var logs bytes.Buffer
	worker := newIntegrityTestWorker(store, monitor, &logs)

	if _, err := worker.ProcessOnce(context.Background()); err != nil {
		t.Fatalf("ProcessOnce: %v", err)
	}
	status := monitor.IntegrityStatus()
	if status.State != audit.IntegrityFailed || status.FailedOrganizations != 2 {
		t.Fatalf("状态 = %#v", status)
	}
	if status.FailureReason != "chain_head_unavailable" {
		t.Fatalf("首个失败原因 = %q", status.FailureReason)
	}
}
