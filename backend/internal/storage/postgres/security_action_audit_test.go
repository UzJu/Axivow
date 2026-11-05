package postgres

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/approval"
	"github.com/UzJu/Axivow/backend/internal/audit"
	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// 注意：本文件是 PostgreSQL 集成测试，依赖 00068/00069/00070 迁移和共享测试库
// axivow_test。运行会 DROP 并重建 public schema，必须与并行任务串行执行。
// 本任务只编译，不执行。

const securityAuditTestOrg = "00000000-0000-4000-8000-0000000000e1"

// failAuditInserts 安装/移除一个让 audit_events INSERT 必然失败的触发器，用于
// 验证安全动作在审计写入失败时整笔回滚（fail-closed）。父表上的行触发器会
// 递归到分区。
func failAuditInserts(t *testing.T, store *Store, enable bool) {
	t.Helper()
	ctx := context.Background()
	if enable {
		if _, err := store.pool.Exec(ctx, `
CREATE OR REPLACE FUNCTION audit_events_test_fail() RETURNS trigger AS $$
BEGIN
    RAISE EXCEPTION 'audit failure injected by test' USING ERRCODE = 'raise_exception';
END;
$$ LANGUAGE plpgsql`); err != nil {
			t.Fatalf("创建审计失败函数: %v", err)
		}
		if _, err := store.pool.Exec(ctx, `
CREATE TRIGGER audit_events_test_fail_trg
BEFORE INSERT ON audit_events
FOR EACH ROW EXECUTE FUNCTION audit_events_test_fail()`); err != nil {
			t.Fatalf("创建审计失败触发器: %v", err)
		}
		return
	}
	if _, err := store.pool.Exec(ctx, `DROP TRIGGER IF EXISTS audit_events_test_fail_trg ON audit_events`); err != nil {
		t.Fatalf("移除审计失败触发器: %v", err)
	}
	if _, err := store.pool.Exec(ctx, `DROP FUNCTION IF EXISTS audit_events_test_fail()`); err != nil {
		t.Fatalf("移除审计失败函数: %v", err)
	}
}

func bootstrapSecurityAuditOrg(t *testing.T, store *Store) string {
	t.Helper()
	bootstrapOrg(context.Background(), t, store, securityAuditTestOrg, "org-security-audit", "admin")
	return securityAuditTestOrg
}

func auditEntriesByCommand(t *testing.T, store *Store, orgID, commandID string) []audit.Entry {
	t.Helper()
	entries, _, err := store.ListAuditEvents(context.Background(), orgID, audit.ListFilter{
		CommandID: commandID,
		Limit:     50,
	})
	if err != nil {
		t.Fatalf("ListAuditEvents(command=%s): %v", commandID, err)
	}
	return entries
}

func findAuditAction(entries []audit.Entry, action string) (audit.Entry, bool) {
	for _, entry := range entries {
		if entry.Action == action {
			return entry, true
		}
	}
	return audit.Entry{}, false
}

// TestCreateActionWritesAuditEntry 校验动作创建与审计同事务落链，字段映射符合
// control-action-1 约定。
func TestCreateActionWritesAuditEntry(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := bootstrapSecurityAuditOrg(t, store)

	action, err := store.CreateAction(ctx, orgID, runtime.Action{
		Type:               "kill_switch",
		TargetType:         "endpoint",
		TargetID:           "00000000-0000-4000-8000-0000000000aa",
		Status:             runtime.ActionRequested,
		Reason:             "operator request",
		IdempotencyKey:     "audit-create-1",
		IntentHash:         "intent-create-1",
		RequiredCapability: "kill_switch",
		CreatedByActorType: "user",
		CreatedByActorID:   "operator-1",
	})
	if err != nil {
		t.Fatalf("CreateAction: %v", err)
	}

	entries := auditEntriesByCommand(t, store, orgID, action.ID)
	entry, ok := findAuditAction(entries, "action.kill_switch")
	if !ok {
		t.Fatalf("缺少 action.kill_switch 审计事件: %+v", entries)
	}
	if entry.Source != audit.SourceHTTP || entry.ActorType != "user" || entry.ActorID != "operator-1" {
		t.Fatalf("source/actor = %s/%s/%s", entry.Source, entry.ActorType, entry.ActorID)
	}
	if entry.ActionVersion != controlActionAuditVersion {
		t.Fatalf("action_version = %q", entry.ActionVersion)
	}
	if entry.TargetType != "endpoint" || entry.TargetID != action.TargetID {
		t.Fatalf("target = %s/%s", entry.TargetType, entry.TargetID)
	}
	if entry.Outcome != audit.OutcomeRequested {
		t.Fatalf("outcome = %q，期望 requested", entry.Outcome)
	}
	if entry.CommandID != action.ID {
		t.Fatalf("command_id = %q，期望 %q", entry.CommandID, action.ID)
	}
	for key, want := range map[string]any{
		"action_id":           action.ID,
		"status":              string(runtime.ActionRequested),
		"required_capability": "kill_switch",
		"intent_hash":         "intent-create-1",
	} {
		if entry.Payload[key] != want {
			t.Fatalf("payload[%s] = %v，期望 %v", key, entry.Payload[key], want)
		}
	}

	verification, err := store.VerifyAuditChain(ctx, orgID, 1, 0)
	if err != nil || !verification.OK {
		t.Fatalf("审计链校验 = %+v err=%v", verification, err)
	}
}

// TestCreateActionAuditFailureRollsBack 校验审计写入失败时动作行不落库。
func TestCreateActionAuditFailureRollsBack(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := bootstrapSecurityAuditOrg(t, store)

	failAuditInserts(t, store, true)
	defer failAuditInserts(t, store, false)

	_, err := store.CreateAction(ctx, orgID, runtime.Action{
		Type:           "kill_switch",
		TargetType:     "endpoint",
		TargetID:       "00000000-0000-4000-8000-0000000000aa",
		Status:         runtime.ActionRequested,
		Reason:         "audit failure",
		IdempotencyKey: "audit-create-fail-1",
	})
	if err == nil {
		t.Fatal("审计写入失败时 CreateAction 必须返回错误")
	}

	var count int
	if err := store.pool.QueryRow(ctx,
		`SELECT count(*) FROM control_actions WHERE organization_id = $1`, orgID).Scan(&count); err != nil {
		t.Fatalf("count control_actions: %v", err)
	}
	if count != 0 {
		t.Fatalf("审计失败后动作不应创建，实际 %d 行", count)
	}
	head, err := store.AuditChainHead(ctx, orgID)
	if err != nil {
		t.Fatalf("AuditChainHead: %v", err)
	}
	if head.NextSeq != 1 || head.LastHash != "" {
		t.Fatalf("审计失败后链头不应推进，实际 %+v", head)
	}
}

// TestTransitionActionWritesAuditEntry 校验状态迁移审计：from/to、版本、actor、
// command_id 与证据脱敏。
func TestTransitionActionWritesAuditEntry(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := bootstrapSecurityAuditOrg(t, store)
	action := createTestAction(t, store, ctx, orgID, "audit-transition-1", runtime.ActionRequested)

	updated, err := store.TransitionAction(ctx, orgID, action.ID,
		runtime.ActionRequested, runtime.ActionApproved, "user", "approver-1", "approved by operator",
		map[string]any{"exit_code": 0, "token": "super-secret-value"})
	if err != nil {
		t.Fatalf("TransitionAction: %v", err)
	}

	entries := auditEntriesByCommand(t, store, orgID, action.ID)
	entry, ok := findAuditAction(entries, "action.approved")
	if !ok {
		t.Fatalf("缺少 action.approved 审计事件: %+v", entries)
	}
	if entry.Outcome != string(runtime.ActionApproved) || entry.ActionVersion != controlActionAuditVersion {
		t.Fatalf("outcome/version = %q/%q", entry.Outcome, entry.ActionVersion)
	}
	if entry.Source != audit.SourceHTTP || entry.ActorType != "user" || entry.ActorID != "approver-1" {
		t.Fatalf("source/actor = %s/%s/%s", entry.Source, entry.ActorType, entry.ActorID)
	}
	if entry.Payload["from_status"] != string(runtime.ActionRequested) ||
		entry.Payload["to_status"] != string(runtime.ActionApproved) {
		t.Fatalf("payload from/to = %v/%v", entry.Payload["from_status"], entry.Payload["to_status"])
	}
	if fmt.Sprint(entry.Payload["state_version"]) != fmt.Sprint(updated.StateVersion) {
		t.Fatalf("payload state_version = %v，期望 %d", entry.Payload["state_version"], updated.StateVersion)
	}
	evidence, _ := entry.Payload["evidence"].(map[string]any)
	if evidence["token"] != "[redacted]" {
		t.Fatalf("证据中的敏感字段未脱敏: %+v", evidence)
	}
	if _, ok := evidence["exit_code"]; !ok {
		t.Fatalf("非敏感证据字段应保留: %+v", evidence)
	}

	verification, err := store.VerifyAuditChain(ctx, orgID, 1, 0)
	if err != nil || !verification.OK {
		t.Fatalf("审计链校验 = %+v err=%v", verification, err)
	}
}

// TestTransitionActionAuditFailureRollsBack 校验审计失败时状态、事件和版本全部
// 回滚，不得吞错。
func TestTransitionActionAuditFailureRollsBack(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := bootstrapSecurityAuditOrg(t, store)
	action := createTestAction(t, store, ctx, orgID, "audit-transition-fail-1", runtime.ActionRequested)

	failAuditInserts(t, store, true)
	_, err := store.TransitionAction(ctx, orgID, action.ID,
		runtime.ActionRequested, runtime.ActionApproved, "user", "approver-1", "approved", nil)
	failAuditInserts(t, store, false)
	if err == nil {
		t.Fatal("审计写入失败时 TransitionAction 必须返回错误")
	}

	current, err := store.GetAction(ctx, orgID, action.ID)
	if err != nil {
		t.Fatalf("GetAction: %v", err)
	}
	if current.Status != runtime.ActionRequested || current.StateVersion != action.StateVersion {
		t.Fatalf("审计失败后状态不应变化: status=%s version=%d", current.Status, current.StateVersion)
	}
	events, err := store.ListActionEvents(ctx, orgID, action.ID)
	if err != nil {
		t.Fatalf("ListActionEvents: %v", err)
	}
	if len(events) != 0 {
		t.Fatalf("审计失败后不应留下状态事件，实际 %d 条", len(events))
	}
}

// TestExpireDueActionsWritesAuditEntry 校验系统过期写 worker 审计且不会递归
// 产生重复事件。
func TestExpireDueActionsWritesAuditEntry(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := bootstrapSecurityAuditOrg(t, store)
	expiresAt := time.Now().Add(-time.Minute)
	action, err := store.CreateAction(ctx, orgID, runtime.Action{
		Type:           "uninstall",
		TargetType:     "endpoint",
		TargetID:       "00000000-0000-4000-8000-0000000000aa",
		Status:         runtime.ActionRequested,
		Reason:         "expire me",
		IdempotencyKey: "audit-expire-1",
		ExpiresAt:      &expiresAt,
	})
	if err != nil {
		t.Fatalf("CreateAction: %v", err)
	}

	expired, err := store.ExpireDueActions(ctx, orgID, time.Now(), 10)
	if err != nil {
		t.Fatalf("ExpireDueActions: %v", err)
	}
	if expired != 1 {
		t.Fatalf("过期行数 = %d，期望 1", expired)
	}

	entries := auditEntriesByCommand(t, store, orgID, action.ID)
	var expirations []audit.Entry
	for _, entry := range entries {
		if entry.Action == "action.expired" {
			expirations = append(expirations, entry)
		}
	}
	if len(expirations) != 1 {
		t.Fatalf("action.expired 审计条数 = %d，期望 1（不得递归审计）", len(expirations))
	}
	entry := expirations[0]
	if entry.Source != audit.SourceWorker || entry.ActorType != "system" || entry.ActorID != "" {
		t.Fatalf("source/actor = %s/%s/%s", entry.Source, entry.ActorType, entry.ActorID)
	}
	if entry.Reason != actionExpiryReason || entry.Outcome != string(runtime.ActionExpired) {
		t.Fatalf("reason/outcome = %q/%q", entry.Reason, entry.Outcome)
	}
	if entry.Payload["from_status"] != string(runtime.ActionRequested) ||
		entry.Payload["to_status"] != string(runtime.ActionExpired) {
		t.Fatalf("payload from/to = %v/%v", entry.Payload["from_status"], entry.Payload["to_status"])
	}

	verification, err := store.VerifyAuditChain(ctx, orgID, 1, 0)
	if err != nil || !verification.OK {
		t.Fatalf("审计链校验 = %+v err=%v", verification, err)
	}
}

// TestApprovalDecisionAuditEntries 校验批准、拒绝、撤销分别写
// approval.approved/denied/revoked，且不含审批正文。
func TestApprovalDecisionAuditEntries(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := bootstrapSecurityAuditOrg(t, store)
	svc := approval.NewService(store)

	approveReq := createApprovalRequest(t, svc, orgID, "user-a", "audit-hash-approve", 1)
	if _, grant, err := svc.Approve(ctx, orgID, approveReq.ID, "user-b", identity.RoleSecurityAdmin, "同意", approval.DefaultGrantTTL); err != nil {
		t.Fatalf("Approve: %v", err)
	} else {
		entries, _, err := store.ListAuditEvents(ctx, orgID, audit.ListFilter{ApprovalID: grant.ID, Limit: 10})
		if err != nil {
			t.Fatalf("ListAuditEvents(approval): %v", err)
		}
		entry, ok := findAuditAction(entries, "approval.approved")
		if !ok {
			t.Fatalf("缺少 approval.approved: %+v", entries)
		}
		if entry.Source != audit.SourceHTTP || entry.ActorType != "user" || entry.ActorID != "user-b" {
			t.Fatalf("source/actor = %s/%s/%s", entry.Source, entry.ActorType, entry.ActorID)
		}
		if entry.TargetType != "approval_request" || entry.TargetID != approveReq.ID || entry.ApprovalID != grant.ID {
			t.Fatalf("target = %s/%s approval=%s", entry.TargetType, entry.TargetID, entry.ApprovalID)
		}
		if entry.Payload["final"] != true || entry.Payload["request_id"] != approveReq.ID {
			t.Fatalf("payload = %+v", entry.Payload)
		}
	}

	denyReq := createApprovalRequest(t, svc, orgID, "user-a", "audit-hash-deny", 1)
	if _, err := svc.Deny(ctx, orgID, denyReq.ID, "user-c", identity.RoleSecurityAdmin, "拒绝"); err != nil {
		t.Fatalf("Deny: %v", err)
	}
	denyEntries, _, err := store.ListAuditEvents(ctx, orgID, audit.ListFilter{
		TargetType: "approval_request", TargetID: denyReq.ID, Limit: 10,
	})
	if err != nil {
		t.Fatalf("ListAuditEvents(deny): %v", err)
	}
	deniedEntry, ok := findAuditAction(denyEntries, "approval.denied")
	if !ok {
		t.Fatalf("缺少 approval.denied: %+v", denyEntries)
	}
	if deniedEntry.ActorID != "user-c" || deniedEntry.Outcome != audit.OutcomeDenied {
		t.Fatalf("denied actor/outcome = %s/%s", deniedEntry.ActorID, deniedEntry.Outcome)
	}

	revokeReq := createApprovalRequest(t, svc, orgID, "user-a", "audit-hash-revoke", 1)
	_, revokeGrant, err := svc.Approve(ctx, orgID, revokeReq.ID, "user-d", identity.RoleSecurityAdmin, "同意", approval.DefaultGrantTTL)
	if err != nil {
		t.Fatalf("Approve(revoke): %v", err)
	}
	if _, err := svc.RevokeGrant(ctx, orgID, revokeGrant.ID, "user-e", identity.RoleSecurityAdmin, "撤销"); err != nil {
		t.Fatalf("RevokeGrant: %v", err)
	}
	revokeEntries, _, err := store.ListAuditEvents(ctx, orgID, audit.ListFilter{ApprovalID: revokeGrant.ID, Limit: 10})
	if err != nil {
		t.Fatalf("ListAuditEvents(revoke): %v", err)
	}
	revokedEntry, ok := findAuditAction(revokeEntries, "approval.revoked")
	if !ok {
		t.Fatalf("缺少 approval.revoked: %+v", revokeEntries)
	}
	if revokedEntry.TargetType != "approval_grant" || revokedEntry.TargetID != revokeGrant.ID {
		t.Fatalf("revoked target = %s/%s", revokedEntry.TargetType, revokedEntry.TargetID)
	}
	// RevokeGrant carries the actual revoker; it must not be attributed to the
	// grant's original approver.
	if revokedEntry.ActorType != "user" || revokedEntry.ActorID != "user-e" {
		t.Fatalf("revoked actor = %s/%s", revokedEntry.ActorType, revokedEntry.ActorID)
	}
	if revokedEntry.Payload["request_revoked"] != true {
		t.Fatalf("revoked payload = %+v", revokedEntry.Payload)
	}

	verification, err := store.VerifyAuditChain(ctx, orgID, 1, 0)
	if err != nil || !verification.OK {
		t.Fatalf("审计链校验 = %+v err=%v", verification, err)
	}
}

// TestApprovalAuditFailureRollsBack 校验审批审计失败时 grant 与请求状态一并
// 回滚。
func TestApprovalAuditFailureRollsBack(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := bootstrapSecurityAuditOrg(t, store)
	svc := approval.NewService(store)
	req := createApprovalRequest(t, svc, orgID, "user-a", "audit-hash-approve-fail", 1)

	failAuditInserts(t, store, true)
	_, _, err := svc.Approve(ctx, orgID, req.ID, "user-b", identity.RoleSecurityAdmin, "同意", approval.DefaultGrantTTL)
	failAuditInserts(t, store, false)
	if err == nil {
		t.Fatal("审计写入失败时 Approve 必须返回错误")
	}

	got, err := svc.GetRequest(ctx, orgID, req.ID)
	if err != nil {
		t.Fatalf("GetRequest: %v", err)
	}
	if got.Status != approval.StatusPending {
		t.Fatalf("审计失败后请求状态 = %s，期望 pending", got.Status)
	}
	if len(got.Grants) != 0 {
		t.Fatalf("审计失败后不应留下 grant，实际 %d 条", len(got.Grants))
	}
}

// TestSecurityAuditPayloadLimits 校验白名单与大小上限：未知字段、超限 payload
// 都会被拒绝，调用方事务必须回滚。
func TestSecurityAuditPayloadLimits(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := bootstrapSecurityAuditOrg(t, store)

	tx, err := store.pool.Begin(ctx)
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if err := store.appendSecurityAuditTx(ctx, tx, orgID, audit.Entry{
		Source:    audit.SourceSystem,
		ActorType: "system",
		Action:    "action.test",
		Outcome:   audit.OutcomeRequested,
	}, map[string]any{"not_allowed": "x"}, actionCreateAuditPayloadKeys); err == nil ||
		!strings.Contains(err.Error(), "未白名单") {
		t.Fatalf("未知 payload 字段 err = %v", err)
	}

	oversized := strings.Repeat("a", maxSecurityAuditPayloadBytes)
	if err := store.appendSecurityAuditTx(ctx, tx, orgID, audit.Entry{
		Source:    audit.SourceSystem,
		ActorType: "system",
		Action:    "action.test",
		Outcome:   audit.OutcomeRequested,
	}, map[string]any{"evidence": map[string]any{"blob": oversized}}, actionTransitionAuditPayloadKeys); err == nil ||
		!strings.Contains(err.Error(), "超过上限") {
		t.Fatalf("超限 payload err = %v", err)
	}
	if err := tx.Rollback(ctx); err != nil && !errors.Is(err, context.Canceled) {
		// 回滚只为释放事务，错误本身不影响断言。
		t.Logf("rollback: %v", err)
	}
}
