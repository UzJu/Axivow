package postgres

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/approval"
	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// 注意：本文件是 PostgreSQL 集成测试，依赖 00070 迁移和共享测试库
// axivow_test。运行会 DROP 并重建 public schema，必须与并行任务串行执行。
// 本任务只编译，不执行。

const (
	approvalTestOrg      = "00000000-0000-4000-8000-0000000000d1"
	approvalTestOtherOrg = "00000000-0000-4000-8000-0000000000d2"
)

func createApprovalRequest(t *testing.T, svc approval.Service, orgID, user, hash string, required int) approval.Request {
	t.Helper()
	req, err := svc.CreateRequest(context.Background(), orgID, user, approval.CreateInput{
		Action:            "runtime:kill_session",
		TargetType:        "session",
		TargetID:          "11111111-1111-4111-8111-111111111111",
		ParamsHash:        hash,
		IntentHash:        "intent-" + hash,
		RequiredApprovals: required,
		Reason:            "测试审批",
		ExpiresIn:         time.Hour,
	})
	if err != nil {
		t.Fatalf("CreateRequest: %v", err)
	}
	return req
}

func TestApprovalLifecycle(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	bootstrapOrg(ctx, t, store, approvalTestOrg, "org-approval", "admin")
	svc := approval.NewService(store)

	req := createApprovalRequest(t, svc, approvalTestOrg, "user-a", "hash-lifecycle", 1)
	if req.Status != approval.StatusPending {
		t.Fatalf("status = %s，期望 pending", req.Status)
	}
	if _, _, err := svc.Approve(ctx, approvalTestOrg, req.ID, "user-a", identity.RoleSecurityAdmin, "自批", approval.DefaultGrantTTL); !errors.Is(err, approval.ErrSelfApproval) {
		t.Fatalf("自审批 err = %v，期望 ErrSelfApproval", err)
	}
	approved, grant, err := svc.Approve(ctx, approvalTestOrg, req.ID, "user-b", identity.RoleSecurityAdmin, "同意", approval.DefaultGrantTTL)
	if err != nil {
		t.Fatalf("Approve: %v", err)
	}
	if approved.Status != approval.StatusApproved || len(approved.Grants) != 1 {
		t.Fatalf("approved = %#v", approved)
	}
	again, sameGrant, err := svc.Approve(ctx, approvalTestOrg, req.ID, "user-b", identity.RoleSecurityAdmin, "再次同意", approval.DefaultGrantTTL)
	if err != nil {
		t.Fatalf("重复审批: %v", err)
	}
	if again.Status != approval.StatusApproved || sameGrant.ID != grant.ID || len(again.Grants) != 1 {
		t.Fatalf("重复审批未幂等: %#v / %#v", again, sameGrant)
	}
	if _, err := svc.ConsumeGrant(ctx, approvalTestOrg, grant.ID, "hash-lifecycle"); err != nil {
		t.Fatalf("ConsumeGrant: %v", err)
	}
	if _, err := svc.ConsumeGrant(ctx, approvalTestOrg, grant.ID, "hash-lifecycle"); !errors.Is(err, approval.ErrGrantConsumed) {
		t.Fatalf("重复消费 err = %v，期望 ErrGrantConsumed", err)
	}
	if _, err := svc.RevokeGrant(ctx, approvalTestOrg, grant.ID, "user-c", identity.RoleSecurityAdmin, "撤销"); !errors.Is(err, approval.ErrGrantConsumed) {
		t.Fatalf("消费后撤销 err = %v，期望 ErrGrantConsumed", err)
	}
}

func TestApprovalTwoPersonAndRevoke(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	bootstrapOrg(ctx, t, store, approvalTestOrg, "org-approval-2", "admin")
	svc := approval.NewService(store)

	req := createApprovalRequest(t, svc, approvalTestOrg, "user-a", "hash-two", 2)
	first, _, err := svc.Approve(ctx, approvalTestOrg, req.ID, "user-b", identity.RoleSecurityAdmin, "第一票", approval.DefaultGrantTTL)
	if err != nil {
		t.Fatalf("第一票: %v", err)
	}
	if first.Status != approval.StatusPending {
		t.Fatalf("第一票后 status = %s，期望 pending", first.Status)
	}
	second, grant, err := svc.Approve(ctx, approvalTestOrg, req.ID, "user-c", identity.RoleSecurityAdmin, "第二票", approval.DefaultGrantTTL)
	if err != nil {
		t.Fatalf("第二票: %v", err)
	}
	if second.Status != approval.StatusApproved {
		t.Fatalf("第二票后 status = %s，期望 approved", second.Status)
	}
	if len(second.Grants) != 2 {
		t.Fatalf("grant 数量 = %d，期望 2", len(second.Grants))
	}
	for _, g := range second.Grants {
		if _, err := svc.RevokeGrant(ctx, approvalTestOrg, g.ID, "user-d", identity.RoleSecurityAdmin, "撤销"); err != nil {
			t.Fatalf("RevokeGrant(%s): %v", g.ID, err)
		}
	}
	got, err := svc.GetRequest(ctx, approvalTestOrg, req.ID)
	if err != nil {
		t.Fatalf("GetRequest: %v", err)
	}
	if got.Status != approval.StatusRevoked {
		t.Fatalf("撤销全部有效 grant 后 status = %s，期望 revoked", got.Status)
	}
	if _, err := svc.ConsumeGrant(ctx, approvalTestOrg, grant.ID, "hash-two"); !errors.Is(err, approval.ErrGrantRevoked) {
		t.Fatalf("撤销后消费 err = %v，期望 ErrGrantRevoked", err)
	}
}

func TestApprovalParamsMismatchAndOrganizationScope(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	bootstrapOrg(ctx, t, store, approvalTestOrg, "org-approval-3", "admin")
	bootstrapOrg(ctx, t, store, approvalTestOtherOrg, "org-approval-other", "admin-other")
	svc := approval.NewService(store)

	req := createApprovalRequest(t, svc, approvalTestOrg, "user-a", "hash-scope", 1)
	_, grant, err := svc.Approve(ctx, approvalTestOrg, req.ID, "user-b", identity.RoleSecurityAdmin, "同意", approval.DefaultGrantTTL)
	if err != nil {
		t.Fatalf("Approve: %v", err)
	}
	if _, err := svc.ConsumeGrant(ctx, approvalTestOrg, grant.ID, "different-hash"); !errors.Is(err, approval.ErrParamsMismatch) {
		t.Fatalf("参数不匹配 err = %v，期望 ErrParamsMismatch", err)
	}
	if _, err := svc.GetRequest(ctx, approvalTestOtherOrg, req.ID); !errors.Is(err, approval.ErrNotFound) {
		t.Fatalf("跨组织 GetRequest err = %v，期望 ErrNotFound", err)
	}
	if _, err := svc.GetRequest(ctx, approvalTestOrg, "not-a-uuid"); !errors.Is(err, approval.ErrNotFound) {
		t.Fatalf("非法 ID err = %v，期望 ErrNotFound", err)
	}
	if _, err := svc.ValidateGrant(ctx, approvalTestOtherOrg, grant.ID, "hash-scope"); !errors.Is(err, approval.ErrNotFound) {
		t.Fatalf("跨组织 ValidateGrant err = %v，期望 ErrNotFound", err)
	}
}

func TestApprovalDuplicatePending(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	bootstrapOrg(ctx, t, store, approvalTestOrg, "org-approval-dup", "admin")
	svc := approval.NewService(store)

	createApprovalRequest(t, svc, approvalTestOrg, "user-a", "hash-dup", 1)
	if _, err := svc.CreateRequest(ctx, approvalTestOrg, "user-a", approval.CreateInput{
		Action: "runtime:kill_session", TargetType: "session", TargetID: "other",
		ParamsHash: "hash-dup", Reason: "重复", ExpiresIn: time.Hour,
	}); !errors.Is(err, approval.ErrDuplicatePending) {
		t.Fatalf("重复 pending err = %v，期望 ErrDuplicatePending", err)
	}
}

// createApprovalLinkedAction creates a pending_approval action bound to the
// given request, mirroring what ActionService.createPendingApproval persists.
func createApprovalLinkedAction(t *testing.T, store *Store, orgID, requestID, key string) runtime.Action {
	t.Helper()
	action, err := store.CreateAction(context.Background(), orgID, runtime.Action{
		Type:              "kill_switch",
		TargetType:        "session",
		TargetID:          "11111111-1111-4111-8111-111111111111",
		Status:            runtime.ActionPendingApproval,
		Reason:            "测试审批动作",
		IdempotencyKey:    key,
		ApprovalRequestID: requestID,
	})
	if err != nil {
		t.Fatalf("CreateAction(%s): %v", key, err)
	}
	return action
}

func TestApproveRequestActivatesLinkedAction(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	bootstrapOrg(ctx, t, store, approvalTestOrg, "org-approval-activate", "admin")
	svc := approval.NewService(store)

	req := createApprovalRequest(t, svc, approvalTestOrg, "user-a", "hash-activate", 1)
	action := createApprovalLinkedAction(t, store, approvalTestOrg, req.ID, "approval-activate-1")

	_, grant, err := svc.Approve(ctx, approvalTestOrg, req.ID, "user-b", identity.RoleSecurityAdmin, "同意执行", approval.DefaultGrantTTL)
	if err != nil {
		t.Fatalf("Approve: %v", err)
	}
	activated, err := store.GetAction(ctx, approvalTestOrg, action.ID)
	if err != nil {
		t.Fatalf("GetAction: %v", err)
	}
	if activated.Status != runtime.ActionApproved {
		t.Fatalf("审批通过后 action status = %s，期望 approved", activated.Status)
	}
	if activated.ApprovalGrantID != grant.ID {
		t.Fatalf("approval_grant_id = %q，期望最终 grant %q", activated.ApprovalGrantID, grant.ID)
	}
	if activated.StateVersion != action.StateVersion+1 {
		t.Fatalf("state_version = %d，期望 %d", activated.StateVersion, action.StateVersion+1)
	}
	events, err := store.ListActionEvents(ctx, approvalTestOrg, action.ID)
	if err != nil {
		t.Fatalf("ListActionEvents: %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("事件数量 = %d，期望 1", len(events))
	}
	event := events[0]
	if event.EventType != runtime.ActionEventStatusTransition ||
		event.FromStatus != runtime.ActionPendingApproval || event.ToStatus != runtime.ActionApproved {
		t.Fatalf("事件 = %#v，期望 pending_approval -> approved", event)
	}
	if event.ActorType != "user" || event.ActorID != "user-b" || event.Reason != "approval_granted" {
		t.Fatalf("事件 actor/reason = %s/%s/%s", event.ActorType, event.ActorID, event.Reason)
	}
	if event.Payload["grant_id"] != grant.ID || event.Payload["request_id"] != req.ID {
		t.Fatalf("事件 payload = %#v，期望绑定 grant/request", event.Payload)
	}
}

func TestApproveRequestActivatesActionOnlyAtThreshold(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	bootstrapOrg(ctx, t, store, approvalTestOrg, "org-approval-threshold", "admin")
	svc := approval.NewService(store)

	req := createApprovalRequest(t, svc, approvalTestOrg, "user-a", "hash-threshold", 2)
	action := createApprovalLinkedAction(t, store, approvalTestOrg, req.ID, "approval-threshold-1")

	if _, _, err := svc.Approve(ctx, approvalTestOrg, req.ID, "user-b", identity.RoleSecurityAdmin, "第一票", approval.DefaultGrantTTL); err != nil {
		t.Fatalf("第一票: %v", err)
	}
	afterFirst, err := store.GetAction(ctx, approvalTestOrg, action.ID)
	if err != nil {
		t.Fatalf("GetAction: %v", err)
	}
	if afterFirst.Status != runtime.ActionPendingApproval {
		t.Fatalf("未达到 required_approvals 时 status = %s，期望 pending_approval", afterFirst.Status)
	}
	if afterFirst.ApprovalGrantID != "" {
		t.Fatalf("未达到阈值时不得写入 grant，got %q", afterFirst.ApprovalGrantID)
	}
	if events, err := store.ListActionEvents(ctx, approvalTestOrg, action.ID); err != nil || len(events) != 0 {
		t.Fatalf("未达到阈值时不应产生事件，events = %v, err = %v", events, err)
	}

	_, finalGrant, err := svc.Approve(ctx, approvalTestOrg, req.ID, "user-c", identity.RoleSecurityAdmin, "第二票", approval.DefaultGrantTTL)
	if err != nil {
		t.Fatalf("第二票: %v", err)
	}
	afterSecond, err := store.GetAction(ctx, approvalTestOrg, action.ID)
	if err != nil {
		t.Fatalf("GetAction: %v", err)
	}
	if afterSecond.Status != runtime.ActionApproved || afterSecond.ApprovalGrantID != finalGrant.ID {
		t.Fatalf("达到阈值后 status/grant = %s/%q，期望 approved/%q", afterSecond.Status, afterSecond.ApprovalGrantID, finalGrant.ID)
	}
}

func TestApproveRequestWithoutLinkedActionSucceeds(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	bootstrapOrg(ctx, t, store, approvalTestOrg, "org-approval-standalone", "admin")
	svc := approval.NewService(store)

	req := createApprovalRequest(t, svc, approvalTestOrg, "user-a", "hash-standalone", 1)
	if _, _, err := svc.Approve(ctx, approvalTestOrg, req.ID, "user-b", identity.RoleSecurityAdmin, "独立审批", approval.DefaultGrantTTL); err != nil {
		t.Fatalf("无关联 action 的审批必须成功: %v", err)
	}
}
