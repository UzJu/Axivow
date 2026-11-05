package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/audit"
)

func ledgerEntry(action string) audit.Entry {
	return audit.Entry{
		OccurredAt:       time.Date(2026, 11, 3, 12, 0, 0, 0, time.UTC),
		Source:           audit.SourceHTTP,
		ActorType:        "user",
		ActorID:          "00000000-0000-4000-8000-0000000000ff",
		ActorSnapshot:    map[string]any{"username": "admin"},
		Action:           action,
		ActionVersion:    "1",
		TargetType:       "endpoint",
		TargetID:         "endpoint-1",
		TargetSnapshot:   map[string]any{"hostname": "host-ledger"},
		Outcome:          audit.OutcomeRequested,
		ReasonCode:       "operator_request",
		Reason:           "ledger integration test",
		RequestID:        "req-ledger",
		TraceID:          "trace-ledger",
		CommandID:        "cmd-ledger",
		Payload:          map[string]any{"scope": "endpoint"},
		RedactionVersion: "1",
		ChainID:          "default",
	}
}

func appendLedger(t *testing.T, store *Store, orgID, action string) audit.Entry {
	t.Helper()
	entry, err := store.AppendAuditEvent(context.Background(), orgID, ledgerEntry(action))
	if err != nil {
		t.Fatalf("AppendAuditEvent: %v", err)
	}
	return entry
}

// TestAuditLedgerAppendAndVerify checks that two appends form one chain, the
// head advances, and a full-range verification passes.
func TestAuditLedgerAppendAndVerify(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-0000000000a1"
	bootstrapOrg(ctx, t, store, orgID, "org-ledger", "admin")

	first := appendLedger(t, store, orgID, "endpoint.disable")
	second := appendLedger(t, store, orgID, "endpoint.disable.ack")
	if first.Seq != 1 || second.Seq != 2 {
		t.Fatalf("seq = %d,%d，期望 1,2", first.Seq, second.Seq)
	}
	if first.PrevHash != "" {
		t.Fatalf("链首 prev_hash 应为空，实际 %q", first.PrevHash)
	}
	if second.PrevHash != first.Hash {
		t.Fatalf("第二条 prev_hash(%q) != 第一条 hash(%q)", second.PrevHash, first.Hash)
	}

	head, err := store.AuditChainHead(ctx, orgID)
	if err != nil {
		t.Fatalf("AuditChainHead: %v", err)
	}
	if head.NextSeq != 3 || head.LastHash != second.Hash {
		t.Fatalf("链头 = %+v，期望 next_seq=3 last_hash=%s", head, second.Hash)
	}

	verification, err := store.VerifyAuditChain(ctx, orgID, 1, 0)
	if err != nil {
		t.Fatalf("VerifyAuditChain: %v", err)
	}
	if !verification.OK || verification.Checked != 2 {
		t.Fatalf("校验应通过，实际 %+v", verification)
	}

	segment, err := store.VerifyAuditChain(ctx, orgID, 2, 2)
	if err != nil {
		t.Fatalf("VerifyAuditChain segment: %v", err)
	}
	if !segment.OK || segment.Checked != 1 {
		t.Fatalf("从 seq 2 开始的区间应通过，实际 %+v", segment)
	}
}

// setAuditAppendOnlyTriggers enables or disables the append-only trigger on the
// partitioned audit_events table. PostgreSQL recurses to the partitions.
// Disabling is only used to simulate a privileged maintenance rewrite;
// verification must still detect it.
func setAuditAppendOnlyTriggers(t *testing.T, store *Store, enable bool) {
	t.Helper()
	action := "DISABLE"
	if enable {
		action = "ENABLE"
	}
	if _, err := store.pool.Exec(context.Background(),
		`ALTER TABLE audit_events `+action+` TRIGGER USER`); err != nil {
		t.Fatalf("%s append-only trigger: %v", action, err)
	}
}

// TestAuditLedgerDetectsPayloadTampering rewrites a stored payload with the
// append-only trigger disabled (as a maintenance/superuser path could) and
// expects verification to report the broken hash.
func TestAuditLedgerDetectsPayloadTampering(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-0000000000a2"
	bootstrapOrg(ctx, t, store, orgID, "org-ledger-tamper", "admin")

	appendLedger(t, store, orgID, "endpoint.disable")
	appendLedger(t, store, orgID, "endpoint.enable")

	// The trigger blocks UPDATE in normal operation; disable it to simulate a
	// privileged rewrite. The chain hash is the second line of defense.
	setAuditAppendOnlyTriggers(t, store, false)
	defer setAuditAppendOnlyTriggers(t, store, true)
	if _, err := store.pool.Exec(ctx, `
UPDATE audit_events SET payload = '{"scope":"organization"}'::jsonb
WHERE organization_id = $1 AND seq = 1`, orgID); err != nil {
		t.Fatalf("篡改 payload: %v", err)
	}
	setAuditAppendOnlyTriggers(t, store, true)

	verification, err := store.VerifyAuditChain(ctx, orgID, 1, 0)
	if err != nil {
		t.Fatalf("VerifyAuditChain: %v", err)
	}
	if verification.OK || verification.Reason != audit.VerifyReasonHashMismatch {
		t.Fatalf("篡改应被检测为 hash_mismatch，实际 %+v", verification)
	}
	if verification.FailureSeq != 1 {
		t.Fatalf("首个失败位置应为 seq 1，实际 %+v", verification)
	}
}

// TestAuditLedgerRejectsDelete checks the append-only trigger.
func TestAuditLedgerRejectsDelete(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-0000000000a3"
	bootstrapOrg(ctx, t, store, orgID, "org-ledger-delete", "admin")

	appendLedger(t, store, orgID, "endpoint.disable")

	if _, err := store.pool.Exec(ctx,
		`DELETE FROM audit_events WHERE organization_id = $1 AND seq = 1`, orgID); err == nil {
		t.Fatal("DELETE 必须被 append-only trigger 拒绝")
	}
	var count int
	if err := store.pool.QueryRow(ctx,
		`SELECT count(*) FROM audit_events WHERE organization_id = $1`, orgID).Scan(&count); err != nil {
		t.Fatalf("count audit_events: %v", err)
	}
	if count != 1 {
		t.Fatalf("删除失败后审计行应保留，实际 %d", count)
	}
}

// TestAuditLedgerConcurrentAppends runs ten appends in parallel and expects a
// gap-free, duplicate-free sequence allocated by the chain head row lock.
func TestAuditLedgerConcurrentAppends(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-0000000000a4"
	bootstrapOrg(ctx, t, store, orgID, "org-ledger-concurrent", "admin")

	const writers = 10
	seqs := make([]int64, 0, writers)
	var mu sync.Mutex
	var wg sync.WaitGroup
	errs := make(chan error, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			entry, err := store.AppendAuditEvent(ctx, orgID, ledgerEntry("endpoint.batch"))
			if err != nil {
				errs <- err
				return
			}
			mu.Lock()
			seqs = append(seqs, entry.Seq)
			mu.Unlock()
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("并发 AppendAuditEvent: %v", err)
	}

	sort.Slice(seqs, func(i, j int) bool { return seqs[i] < seqs[j] })
	if len(seqs) != writers {
		t.Fatalf("写入条数 = %d，期望 %d", len(seqs), writers)
	}
	for i, seq := range seqs {
		if seq != int64(i+1) {
			t.Fatalf("seq 不连续或有重复: %v", seqs)
		}
	}

	verification, err := store.VerifyAuditChain(ctx, orgID, 1, 0)
	if err != nil {
		t.Fatalf("VerifyAuditChain: %v", err)
	}
	if !verification.OK || verification.Checked != writers {
		t.Fatalf("并发写入后的链应通过校验，实际 %+v", verification)
	}

	head, err := store.AuditChainHead(ctx, orgID)
	if err != nil {
		t.Fatalf("AuditChainHead: %v", err)
	}
	if head.NextSeq != writers+1 {
		t.Fatalf("链头 next_seq = %d，期望 %d", head.NextSeq, writers+1)
	}
}

// TestAuditLedgerOrganizationIsolation checks that each organization has its
// own independent sequence and chain.
func TestAuditLedgerOrganizationIsolation(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgA := "00000000-0000-4000-8000-0000000000a5"
	orgB := "00000000-0000-4000-8000-0000000000a6"
	bootstrapOrg(ctx, t, store, orgA, "org-ledger-a", "admin-a")
	bootstrapOrg(ctx, t, store, orgB, "org-ledger-b", "admin-b")

	a1 := appendLedger(t, store, orgA, "endpoint.disable")
	a2 := appendLedger(t, store, orgA, "endpoint.enable")
	b1 := appendLedger(t, store, orgB, "endpoint.disable")

	if a1.Seq != 1 || a2.Seq != 2 || b1.Seq != 1 {
		t.Fatalf("组织间序号应独立，实际 A=%d,%d B=%d", a1.Seq, a2.Seq, b1.Seq)
	}
	if b1.PrevHash != "" {
		t.Fatalf("另一组织链首 prev_hash 应为空，实际 %q", b1.PrevHash)
	}

	for _, orgID := range []string{orgA, orgB} {
		verification, err := store.VerifyAuditChain(ctx, orgID, 1, 0)
		if err != nil {
			t.Fatalf("VerifyAuditChain %s: %v", orgID, err)
		}
		if !verification.OK {
			t.Fatalf("组织 %s 的链应独立通过校验，实际 %+v", orgID, verification)
		}
	}

	headA, err := store.AuditChainHead(ctx, orgA)
	if err != nil {
		t.Fatalf("AuditChainHead A: %v", err)
	}
	headB, err := store.AuditChainHead(ctx, orgB)
	if err != nil {
		t.Fatalf("AuditChainHead B: %v", err)
	}
	if headA.NextSeq != 3 || headB.NextSeq != 2 {
		t.Fatalf("链头应独立，实际 A=%d B=%d", headA.NextSeq, headB.NextSeq)
	}
}

// TestAppendAuditEventTxSharesTransaction verifies the tx variant joins the
// caller's transaction: a rollback removes the event and leaves the chain head
// untouched, so business writes and their audit fail together.
func TestAppendAuditEventTxSharesTransaction(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-0000000000a7"
	bootstrapOrg(ctx, t, store, orgID, "org-ledger-tx", "admin")

	tx, err := store.pool.Begin(ctx)
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}
	written, err := store.AppendAuditEventTx(ctx, tx, orgID, ledgerEntry("endpoint.disable"))
	if err != nil {
		t.Fatalf("AppendAuditEventTx: %v", err)
	}
	if written.Seq != 1 {
		t.Fatalf("事务内 seq = %d，期望 1", written.Seq)
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatalf("Rollback: %v", err)
	}

	var count int
	if err := store.pool.QueryRow(ctx,
		`SELECT count(*) FROM audit_events WHERE organization_id = $1`, orgID).Scan(&count); err != nil {
		t.Fatalf("count audit_events: %v", err)
	}
	if count != 0 {
		t.Fatalf("回滚后不应留下审计事件，实际 %d", count)
	}
	head, err := store.AuditChainHead(ctx, orgID)
	if err != nil {
		t.Fatalf("AuditChainHead: %v", err)
	}
	if head.NextSeq != 1 || head.LastHash != "" {
		t.Fatalf("回滚后链头不应推进，实际 %+v", head)
	}
}

func TestAppendAuditEventRejectsCallerSeq(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-0000000000a8"
	bootstrapOrg(ctx, t, store, orgID, "org-ledger-seq", "admin")

	entry := ledgerEntry("endpoint.disable")
	entry.Seq = 42
	if _, err := store.AppendAuditEvent(ctx, orgID, entry); err == nil {
		t.Fatal("调用方指定 seq 必须被拒绝")
	}

	entry = ledgerEntry("endpoint.disable")
	entry.OrgID = "00000000-0000-4000-8000-0000000000a9"
	if _, err := store.AppendAuditEvent(ctx, orgID, entry); err == nil {
		t.Fatal("组织不匹配的审计事件必须被拒绝")
	}
}

// TestListAuditEventsPagesBySeq checks ascending seq order, the seq cursor and
// the action prefix/outcome/since filters used by the ledger console.
func TestListAuditEventsPagesBySeq(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-0000000000b1"
	bootstrapOrg(ctx, t, store, orgID, "org-ledger-list", "admin")

	base := time.Date(2026, 11, 3, 12, 0, 0, 0, time.UTC)
	for i, action := range []string{"endpoint.disable", "endpoint.enable", "action.approved"} {
		entry := ledgerEntry(action)
		entry.OccurredAt = base.Add(time.Duration(i) * time.Minute)
		if _, err := store.AppendAuditEvent(ctx, orgID, entry); err != nil {
			t.Fatalf("AppendAuditEvent %s: %v", action, err)
		}
	}

	first, next, err := store.ListAuditEvents(ctx, orgID, audit.ListFilter{Limit: 2})
	if err != nil {
		t.Fatalf("ListAuditEvents: %v", err)
	}
	if len(first) != 2 || first[0].Seq != 1 || first[1].Seq != 2 {
		t.Fatalf("首屏 seq 应为 1,2，实际 %+v", first)
	}
	if next != "2" {
		t.Fatalf("next cursor = %q，期望 2", next)
	}

	second, next, err := store.ListAuditEvents(ctx, orgID, audit.ListFilter{Limit: 2, Cursor: next})
	if err != nil {
		t.Fatalf("ListAuditEvents page 2: %v", err)
	}
	if len(second) != 1 || second[0].Seq != 3 || next != "" {
		t.Fatalf("第二页应为 seq 3 且无更多，实际 %+v next=%q", second, next)
	}

	prefixed, _, err := store.ListAuditEvents(ctx, orgID, audit.ListFilter{Action: "endpoint"})
	if err != nil {
		t.Fatalf("ListAuditEvents action prefix: %v", err)
	}
	if len(prefixed) != 2 {
		t.Fatalf("动作前缀应匹配 2 条，实际 %d", len(prefixed))
	}

	outcome, _, err := store.ListAuditEvents(ctx, orgID, audit.ListFilter{Outcome: audit.OutcomeRequested})
	if err != nil {
		t.Fatalf("ListAuditEvents outcome: %v", err)
	}
	if len(outcome) != 3 {
		t.Fatalf("outcome 过滤应匹配 3 条，实际 %d", len(outcome))
	}

	since := base.Add(90 * time.Second)
	windowed, _, err := store.ListAuditEvents(ctx, orgID, audit.ListFilter{Since: &since})
	if err != nil {
		t.Fatalf("ListAuditEvents since: %v", err)
	}
	if len(windowed) != 1 || windowed[0].Seq != 3 {
		t.Fatalf("since 过滤应只剩 seq 3，实际 %+v", windowed)
	}

	if _, _, err := store.ListAuditEvents(ctx, orgID, audit.ListFilter{Cursor: "not-a-seq"}); !errors.Is(err, audit.ErrInvalidCursor) {
		t.Fatalf("非法 cursor 应返回 ErrInvalidCursor，实际 %v", err)
	}
}

// TestListAuditEventsOrganizationIsolation checks that a listing never crosses
// the organization boundary even when seq values overlap.
func TestListAuditEventsOrganizationIsolation(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgA := "00000000-0000-4000-8000-0000000000b2"
	orgB := "00000000-0000-4000-8000-0000000000b3"
	bootstrapOrg(ctx, t, store, orgA, "org-ledger-list-a", "admin-a")
	bootstrapOrg(ctx, t, store, orgB, "org-ledger-list-b", "admin-b")

	appendLedger(t, store, orgA, "endpoint.disable")
	appendLedger(t, store, orgA, "endpoint.enable")
	appendLedger(t, store, orgB, "endpoint.disable")

	entries, _, err := store.ListAuditEvents(ctx, orgA, audit.ListFilter{Limit: 10})
	if err != nil {
		t.Fatalf("ListAuditEvents A: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("组织 A 应只有 2 条，实际 %d", len(entries))
	}
	for _, entry := range entries {
		if entry.OrgID != orgA {
			t.Fatalf("列表返回了其他组织的事件: %+v", entry)
		}
	}
}

// TestVerifyAuditChainRange checks an explicit seq range: a valid middle
// segment passes and a range that starts past the chain end reports the
// missing predecessor instead of silently succeeding.
func TestVerifyAuditChainRange(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-0000000000b4"
	bootstrapOrg(ctx, t, store, orgID, "org-ledger-range", "admin")

	appendLedger(t, store, orgID, "endpoint.disable")
	appendLedger(t, store, orgID, "endpoint.enable")
	appendLedger(t, store, orgID, "action.approved")

	verification, err := store.VerifyAuditChain(ctx, orgID, 2, 3)
	if err != nil {
		t.Fatalf("VerifyAuditChain range: %v", err)
	}
	if !verification.OK || verification.Checked != 2 ||
		verification.FirstSeq != 2 || verification.LastSeq != 3 {
		t.Fatalf("2..3 区间应通过，实际 %+v", verification)
	}

	missing, err := store.VerifyAuditChain(ctx, orgID, 9, 10)
	if err != nil {
		t.Fatalf("VerifyAuditChain missing: %v", err)
	}
	if missing.OK || missing.Reason != audit.VerifyReasonMissingPredecessor || missing.FailureSeq != 9 {
		t.Fatalf("缺失前驱应报告 missing_predecessor，实际 %+v", missing)
	}
}

// TestAppendAuditExportJobCompleted records a completed sync export and checks
// that only the filter envelope, digest and count are stored.
func TestAppendAuditExportJobCompleted(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-0000000000b5"
	bootstrapOrg(ctx, t, store, orgID, "org-ledger-export", "admin")

	job := audit.ExportJob{
		Status:         "completed",
		Format:         "jsonl",
		Filter:         map[string]any{"action": "endpoint", "from_seq": 1},
		RequestedBy:    "00000000-0000-4000-8000-0000000000ff",
		ArtifactPath:   "inline",
		ArtifactSHA256: "abc123",
		RecordCount:    7,
	}
	if err := store.AppendAuditExportJob(ctx, orgID, job); err != nil {
		t.Fatalf("AppendAuditExportJob: %v", err)
	}

	var status, artifactSHA, requestedBy, format string
	var filter []byte
	var completedAt *time.Time
	if err := store.pool.QueryRow(ctx, `
SELECT status, format, filter, artifact_sha256, requested_by, completed_at
FROM audit_export_jobs WHERE organization_id = $1`, orgID).Scan(
		&status, &format, &filter, &artifactSHA, &requestedBy, &completedAt); err != nil {
		t.Fatalf("读取导出任务: %v", err)
	}
	if status != "completed" || format != "jsonl" || artifactSHA != "abc123" {
		t.Fatalf("导出任务字段错误: status=%q format=%q sha=%q", status, format, artifactSHA)
	}
	if completedAt == nil {
		t.Fatal("completed 导出应写入 completed_at")
	}
	var envelope struct {
		Filter      map[string]any `json:"filter"`
		RecordCount int64          `json:"record_count"`
	}
	if err := json.Unmarshal(filter, &envelope); err != nil {
		t.Fatalf("解析 filter envelope: %v", err)
	}
	if envelope.RecordCount != 7 || envelope.Filter["action"] != "endpoint" {
		t.Fatalf("filter envelope = %+v", envelope)
	}
}
