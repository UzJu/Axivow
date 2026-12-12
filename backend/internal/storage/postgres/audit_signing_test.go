package postgres

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/audit"
)

// 注意：本文件是 PostgreSQL 集成测试，依赖 00068/00076 迁移和共享测试库
// axivow_test。运行会 DROP 并重建 public schema，必须与并行任务串行执行。
// 本任务只编译，不执行。

func newTestAuditSigner(t *testing.T) audit.Signer {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("生成审计签名密钥: %v", err)
	}
	return audit.FunctionSigner{
		SignFn:     func(data []byte) []byte { return ed25519.Sign(priv, data) },
		KeyIDValue: audit.KeyIDForPublicKey(pub),
		Public:     pub,
	}
}

func auditVerifier(t *testing.T, signer audit.Signer) ed25519.PublicKey {
	t.Helper()
	pub, ok := signer.(audit.PublicKeySigner)
	if !ok {
		t.Fatal("测试签名器必须暴露公钥")
	}
	return pub.PublicKey()
}

// TestAuditLedgerSignsEntries 校验配置签名器后，事件签名覆盖链 hash 且
// key_id 与固定公钥指纹一致；未配置签名器时保持明确的未签名状态。
func TestAuditLedgerSignsEntries(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-0000000000c1"
	bootstrapOrg(ctx, t, store, orgID, "org-audit-sign", "admin")

	signer := newTestAuditSigner(t)
	store.SetAuditSigner(signer)
	entry := appendLedger(t, store, orgID, "endpoint.disable")
	if entry.Signature == "" || entry.KeyID == "" {
		t.Fatalf("配置签名器后事件必须带 signature/key_id: %+v", entry)
	}
	if entry.KeyID != signer.KeyID() {
		t.Fatalf("key_id = %q，期望 %q", entry.KeyID, signer.KeyID())
	}
	pub := auditVerifier(t, signer)
	if err := audit.VerifyEntrySignature(pub, entry); err != nil {
		t.Fatalf("事件签名校验失败: %v", err)
	}

	// The entry signature covers the chain hash; rewriting the hash invalidates
	// it. Payload tampering is caught by recomputing the chain hash instead.
	entry.Hash = "tampered-hash"
	if err := audit.VerifyEntrySignature(pub, entry); err == nil {
		t.Fatal("篡改 hash 后签名必须失败")
	}

	verification, err := store.VerifyAuditChain(ctx, orgID, 1, 0)
	if err != nil || !verification.OK {
		t.Fatalf("签名不应改变链校验: %+v err=%v", verification, err)
	}
}

func TestAuditLedgerUnsignedWithoutSigner(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-0000000000c2"
	bootstrapOrg(ctx, t, store, orgID, "org-audit-unsigned", "admin")

	entry := appendLedger(t, store, orgID, "endpoint.disable")
	if entry.Signature != "" || entry.KeyID != "" {
		t.Fatalf("无签名器时必须保持未签名: %+v", entry)
	}
	if _, err := store.CreateAuditCheckpoint(ctx, orgID); !errors.Is(err, audit.ErrSignerNotConfigured) {
		t.Fatalf("无签名器时 checkpoint 必须失败，实际 %v", err)
	}
}

func TestAuditCheckpointSignsHeadAndVerifies(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-0000000000c3"
	bootstrapOrg(ctx, t, store, orgID, "org-audit-checkpoint", "admin")
	signer := newTestAuditSigner(t)
	store.SetAuditSigner(signer)

	appendLedger(t, store, orgID, "endpoint.disable")
	second := appendLedger(t, store, orgID, "endpoint.enable")

	checkpoint, err := store.CreateAuditCheckpoint(ctx, orgID)
	if err != nil {
		t.Fatalf("CreateAuditCheckpoint: %v", err)
	}
	if checkpoint.Seq != 2 || checkpoint.Hash != second.Hash || !checkpoint.Signed {
		t.Fatalf("checkpoint = %+v，期望 seq=2 hash=%s", checkpoint, second.Hash)
	}
	again, err := store.CreateAuditCheckpoint(ctx, orgID)
	if err != nil || again.ID != checkpoint.ID || again.Seq != checkpoint.Seq {
		t.Fatalf("重复 checkpoint 应幂等: %+v err=%v", again, err)
	}

	verified, err := store.VerifyAuditCheckpoint(ctx, orgID, 2)
	if err != nil {
		t.Fatalf("VerifyAuditCheckpoint: %v", err)
	}
	if !verified.OK || !verified.SignatureValid || !verified.HashMatch || verified.ChainHash != second.Hash {
		t.Fatalf("checkpoint 校验 = %+v", verified)
	}

	// An unsigned checkpoint seq (seq 1) is reported missing, not OK.
	missing, err := store.VerifyAuditCheckpoint(ctx, orgID, 1)
	if err != nil || missing.OK || missing.Reason != audit.VerifyReasonCheckpointMissing {
		t.Fatalf("缺失 checkpoint 应报告 checkpoint_missing: %+v err=%v", missing, err)
	}

	list, _, err := store.ListAuditCheckpoints(ctx, orgID, "", 10)
	if err != nil || len(list) != 1 || list[0].Seq != 2 {
		t.Fatalf("ListAuditCheckpoints = %+v err=%v", list, err)
	}
}

func TestAuditCheckpointDetectsTampering(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-0000000000c4"
	bootstrapOrg(ctx, t, store, orgID, "org-audit-checkpoint-tamper", "admin")
	store.SetAuditSigner(newTestAuditSigner(t))

	appendLedger(t, store, orgID, "endpoint.disable")
	if _, err := store.CreateAuditCheckpoint(ctx, orgID); err != nil {
		t.Fatalf("CreateAuditCheckpoint: %v", err)
	}

	// Rewrite the signed hash: the signature no longer covers it.
	if _, err := store.pool.Exec(ctx, `
UPDATE audit_checkpoints SET hash = repeat('0', 64)
WHERE organization_id = $1 AND seq = 1`, orgID); err != nil {
		t.Fatalf("篡改 checkpoint: %v", err)
	}
	verified, err := store.VerifyAuditCheckpoint(ctx, orgID, 1)
	if err != nil {
		t.Fatalf("VerifyAuditCheckpoint: %v", err)
	}
	if verified.OK || verified.SignatureValid || verified.Reason != audit.VerifyReasonCheckpointSignature {
		t.Fatalf("篡改 checkpoint 应签名失败: %+v", verified)
	}

	// Restore coverage with a fresh checkpoint at a new seq, then rewrite that
	// event's payload. The checkpoint hash recomputation must detect it.
	appendLedger(t, store, orgID, "endpoint.enable")
	if _, err := store.CreateAuditCheckpoint(ctx, orgID); err != nil {
		t.Fatalf("CreateAuditCheckpoint(seq 2): %v", err)
	}
	setAuditAppendOnlyTriggers(t, store, false)
	if _, err := store.pool.Exec(ctx, `
UPDATE audit_events SET payload = '{"scope":"organization"}'::jsonb
WHERE organization_id = $1 AND seq = 2`, orgID); err != nil {
		t.Fatalf("篡改审计 payload: %v", err)
	}
	setAuditAppendOnlyTriggers(t, store, true)
	tampered, err := store.VerifyAuditCheckpoint(ctx, orgID, 2)
	if err != nil {
		t.Fatalf("VerifyAuditCheckpoint: %v", err)
	}
	if tampered.OK || tampered.HashMatch || tampered.Reason != audit.VerifyReasonHashMismatch {
		t.Fatalf("篡改审计事件应 hash_mismatch: %+v", tampered)
	}
}

// TestPruneAuditEventsRespectsLegalHold 校验保留清理只删除可删除的连续前缀；
// 被 action 法律保留命中的事件阻止其后所有行被删除，删除边界写入
// audit_chain_prunes，保留链仍可校验，并产生 audit.retention 元事件。
func TestPruneAuditEventsRespectsLegalHold(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-0000000000c5"
	bootstrapOrg(ctx, t, store, orgID, "org-audit-retention", "admin")
	store.SetAuditSigner(newTestAuditSigner(t))

	old := time.Now().UTC().Add(-60 * 24 * time.Hour)
	deletable := ledgerEntry("endpoint.disable")
	deletable.OccurredAt = old
	first, err := store.AppendAuditEvent(ctx, orgID, deletable)
	if err != nil {
		t.Fatalf("AppendAuditEvent: %v", err)
	}
	held := ledgerEntry("endpoint.held")
	held.OccurredAt = old
	if _, err := store.AppendAuditEvent(ctx, orgID, held); err != nil {
		t.Fatalf("AppendAuditEvent: %v", err)
	}
	recent := ledgerEntry("endpoint.enable")
	recent.OccurredAt = time.Now().UTC()
	if _, err := store.AppendAuditEvent(ctx, orgID, recent); err != nil {
		t.Fatalf("AppendAuditEvent: %v", err)
	}

	if _, err := store.CreateAuditLegalHold(ctx, orgID, audit.LegalHold{
		Scope: audit.LegalHoldScopeAction, Action: "endpoint.held",
		Reason: "litigation", CreatedBy: "admin",
	}); err != nil {
		t.Fatalf("CreateAuditLegalHold: %v", err)
	}

	checkpoint, err := store.CreateAuditCheckpoint(ctx, orgID)
	if err != nil {
		t.Fatalf("CreateAuditCheckpoint: %v", err)
	}
	cutoff := time.Now().UTC().Add(-30 * 24 * time.Hour)
	result, err := store.PruneAuditEvents(ctx, orgID, cutoff, checkpoint.Seq)
	if err != nil {
		t.Fatalf("PruneAuditEvents: %v", err)
	}
	if result.PrunedThrough != 1 || result.DeletedCount != 1 || result.BoundaryHash != first.Hash {
		t.Fatalf("prune = %+v，期望只删除 seq 1", result)
	}

	verification, err := store.VerifyAuditChain(ctx, orgID, 1, 0)
	if err != nil || !verification.OK || verification.PrunedThrough != 1 {
		t.Fatalf("前缀删除后保留链应可校验: %+v err=%v", verification, err)
	}

	entries, _, err := store.ListAuditEvents(ctx, orgID, audit.ListFilter{Limit: 10})
	if err != nil {
		t.Fatalf("ListAuditEvents: %v", err)
	}
	var meta audit.Entry
	foundHeld := false
	for _, entry := range entries {
		if entry.Action == "endpoint.held" {
			foundHeld = true
		}
		if entry.Action == "audit.retention" {
			meta = entry
		}
	}
	if !foundHeld {
		t.Fatal("法律保留事件不得被删除")
	}
	if meta.Action == "" {
		t.Fatal("保留清理必须写入 audit.retention 元事件")
	}
	if meta.Outcome != audit.OutcomeSucceeded || meta.Source != audit.SourceWorker {
		t.Fatalf("元事件 = %+v", meta)
	}
	if meta.Payload["deleted_count"] != json.Number("1") {
		t.Fatalf("元事件 payload = %+v", meta.Payload)
	}
	if meta.Signature == "" {
		t.Fatal("元事件也必须签名")
	}

	// A global hold skips the organization entirely.
	if _, err := store.CreateAuditLegalHold(ctx, orgID, audit.LegalHold{
		Scope: audit.LegalHoldScopeGlobal, Reason: "global litigation", CreatedBy: "admin",
	}); err != nil {
		t.Fatalf("CreateAuditLegalHold(global): %v", err)
	}
	skipped, err := store.PruneAuditEvents(ctx, orgID, cutoff, checkpoint.Seq)
	if err != nil || !skipped.Skipped || skipped.DeletedCount != 0 {
		t.Fatalf("全局法律保留应跳过删除: %+v err=%v", skipped, err)
	}
}

// TestAuditExportJobClaimLeaseAndRetry 校验异步导出任务的领取租约、attempt
// 令牌、完成/重试/终态和记录数字段。
func TestAuditExportJobClaimLeaseAndRetry(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-0000000000c6"
	otherOrg := "00000000-0000-4000-8000-0000000000c7"
	bootstrapOrg(ctx, t, store, orgID, "org-audit-export", "admin")
	bootstrapOrg(ctx, t, store, otherOrg, "org-audit-export-other", "admin")

	job, err := store.CreateAuditExportJob(ctx, orgID, audit.ExportJob{
		Filter:      map[string]any{"action": "endpoint"},
		RequestedBy: "user-1",
	})
	if err != nil {
		t.Fatalf("CreateAuditExportJob: %v", err)
	}
	if job.Status != audit.ExportJobPending || job.Attempts != 0 {
		t.Fatalf("新任务 = %+v", job)
	}
	if _, err := store.GetAuditExportJob(ctx, otherOrg, job.ID); !errors.Is(err, audit.ErrExportJobNotFound) {
		t.Fatalf("跨组织读取应 not found，实际 %v", err)
	}

	now := time.Now().UTC()
	claimed, ok, err := store.ClaimAuditExportJob(ctx, now, time.Minute)
	if err != nil || !ok {
		t.Fatalf("ClaimAuditExportJob = %v,%v", ok, err)
	}
	if claimed.ID != job.ID || claimed.Attempts != 1 || claimed.Status != audit.ExportJobRunning {
		t.Fatalf("领取结果 = %+v", claimed)
	}
	if _, ok, err := store.ClaimAuditExportJob(ctx, now, time.Minute); err != nil || ok {
		t.Fatalf("租约内不得重复领取: ok=%v err=%v", ok, err)
	}

	if err := store.CompleteAuditExportJob(ctx, job.ID, 1, "/tmp/a.jsonl",
		"digest", "sig", "/tmp/a.jsonl.sig", "key", 3, now); err != nil {
		t.Fatalf("CompleteAuditExportJob: %v", err)
	}
	done, err := store.GetAuditExportJob(ctx, orgID, job.ID)
	if err != nil {
		t.Fatalf("GetAuditExportJob: %v", err)
	}
	if done.Status != audit.ExportJobCompleted || done.RecordCount != 3 ||
		done.ArtifactSHA256 != "digest" || done.Signature != "sig" || done.KeyID != "key" {
		t.Fatalf("完成任务 = %+v", done)
	}
	if err := store.CompleteAuditExportJob(ctx, job.ID, 1, "", "", "", "", "", 0, now); err == nil {
		t.Fatal("过期 attempt 不得覆盖完成任务")
	}

	second, err := store.CreateAuditExportJob(ctx, orgID, audit.ExportJob{
		Filter: map[string]any{}, RequestedBy: "user-1",
	})
	if err != nil {
		t.Fatalf("CreateAuditExportJob: %v", err)
	}
	claimed, ok, err = store.ClaimAuditExportJob(ctx, now.Add(time.Second), time.Minute)
	if err != nil || !ok || claimed.ID != second.ID || claimed.Attempts != 1 {
		t.Fatalf("第二次领取 = %+v ok=%v err=%v", claimed, ok, err)
	}
	if err := store.RetryAuditExportJob(ctx, second.ID, 1, "暂时失败", now); err != nil {
		t.Fatalf("RetryAuditExportJob: %v", err)
	}
	reclaimed, ok, err := store.ClaimAuditExportJob(ctx, now.Add(2*time.Second), time.Minute)
	if err != nil || !ok || reclaimed.ID != second.ID || reclaimed.Attempts != 2 {
		t.Fatalf("重试领取 = %+v ok=%v err=%v", reclaimed, ok, err)
	}
	if err := store.FailAuditExportJob(ctx, second.ID, 2, "终态失败", now); err != nil {
		t.Fatalf("FailAuditExportJob: %v", err)
	}
	failed, err := store.GetAuditExportJob(ctx, orgID, second.ID)
	if err != nil || failed.Status != audit.ExportJobFailed || failed.Error != "终态失败" {
		t.Fatalf("失败任务 = %+v err=%v", failed, err)
	}
}

func TestAuditLegalHoldCRUD(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-0000000000c8"
	bootstrapOrg(ctx, t, store, orgID, "org-audit-hold", "admin")

	hold, err := store.CreateAuditLegalHold(ctx, orgID, audit.LegalHold{
		Scope: audit.LegalHoldScopeTarget, TargetType: "endpoint", TargetID: "e1",
		Reason: "litigation", CreatedBy: "admin",
	})
	if err != nil {
		t.Fatalf("CreateAuditLegalHold: %v", err)
	}
	if !hold.Active || hold.ReleasedAt != nil {
		t.Fatalf("新建保留应 active: %+v", hold)
	}
	if _, err := store.CreateAuditLegalHold(ctx, orgID, audit.LegalHold{
		Scope: audit.LegalHoldScopeAction, Reason: "missing action",
	}); err == nil {
		t.Fatal("action 范围缺少 action 必须被拒绝")
	}

	list, next, err := store.ListAuditLegalHolds(ctx, orgID, "", 50)
	if err != nil || len(list) != 1 || list[0].ID != hold.ID || next != "" {
		t.Fatalf("ListAuditLegalHolds = %+v next=%q err=%v", list, next, err)
	}
	released, err := store.ReleaseAuditLegalHold(ctx, orgID, hold.ID, "admin")
	if err != nil || released.Active || released.ReleasedAt == nil || released.ReleasedBy != "admin" {
		t.Fatalf("ReleaseAuditLegalHold = %+v err=%v", released, err)
	}
	again, err := store.ReleaseAuditLegalHold(ctx, orgID, hold.ID, "admin")
	if err != nil || again.ID != hold.ID {
		t.Fatalf("重复释放应幂等: %+v err=%v", again, err)
	}
	if _, err := store.ReleaseAuditLegalHold(ctx, orgID, "not-a-uuid", "admin"); !errors.Is(err, audit.ErrLegalHoldNotFound) {
		t.Fatalf("未知保留应 not found，实际 %v", err)
	}
}
