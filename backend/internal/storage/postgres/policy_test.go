package postgres

import (
	"context"
	"errors"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/policy"
	"github.com/UzJu/Axivow/backend/internal/runtime"
)

const samplePolicyYAML = `apiVersion: axivow/v1
kind: RuntimePolicy
metadata:
  name: redact-outbound-secrets
spec:
  mode: observe
`

func TestPolicyPublishAndRollback(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000001"
	bootstrapOrg(ctx, t, store, orgID, "org-a", "admin")

	pol, err := store.CreatePolicy(ctx, orgID, "redact-outbound-secrets", policy.CategoryRuntime)
	if err != nil {
		t.Fatalf("CreatePolicy: %v", err)
	}
	if pol.Status != policy.StatusDraft {
		t.Fatalf("初始状态 = %q，期望 draft", pol.Status)
	}
	if pol.Category != policy.CategoryRuntime {
		t.Fatalf("默认分类 = %q，期望 runtime", pol.Category)
	}
	byCategory, err := store.GetPolicyByCategory(ctx, orgID, policy.CategoryRuntime)
	if err != nil {
		t.Fatalf("GetPolicyByCategory: %v", err)
	}
	if byCategory.ID != pol.ID {
		t.Fatalf("按分类查询返回 %s，期望 %s", byCategory.ID, pol.ID)
	}
	if _, err := store.GetPolicyByCategory(ctx, orgID, policy.CategorySensitiveData); !errors.Is(err, policy.ErrNotFound) {
		t.Fatalf("不存在的分类应返回 ErrNotFound，实际 %v", err)
	}

	rev, err := store.UpsertRevision(ctx, orgID, pol.ID, 1, samplePolicyYAML, "hash-1")
	if err != nil {
		t.Fatalf("UpsertRevision: %v", err)
	}
	if rev.Revision != 1 {
		t.Fatalf("revision = %d，期望 1", rev.Revision)
	}

	published, err := store.PublishRevision(ctx, orgID, pol.ID, 1, policy.ModeObserve)
	if err != nil {
		t.Fatalf("PublishRevision: %v", err)
	}
	if published.Status != policy.StatusObservePublished || published.Mode != policy.ModeObserve {
		t.Fatalf("发布后状态 = %q / 模式 = %q", published.Status, published.Mode)
	}

	rollback, err := store.Rollback(ctx, orgID, pol.ID, 1)
	if err != nil {
		t.Fatalf("Rollback: %v", err)
	}
	if rollback.Revision != 2 {
		t.Fatalf("回滚生成 revision = %d，期望 2", rollback.Revision)
	}
	if rollback.PolicyYAML != samplePolicyYAML {
		t.Fatal("回滚版本未复制目标版本的 YAML")
	}
}

func TestControlActionIdempotency(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000001"
	bootstrapOrg(ctx, t, store, orgID, "org-a", "admin")

	action := runtime.Action{
		Type:           "kill_switch",
		TargetType:     "endpoint",
		TargetID:       "00000000-0000-4000-8000-00000000000a",
		Status:         runtime.ActionRequested,
		Reason:         "test",
		IdempotencyKey: "key-1",
	}
	if _, err := store.CreateAction(ctx, orgID, action); err != nil {
		t.Fatalf("CreateAction: %v", err)
	}
	// A duplicate idempotency key must be refused.
	if _, err := store.CreateAction(ctx, orgID, action); err == nil {
		t.Fatal("重复幂等键应被拒绝")
	}

	actions, _, err := store.ListActions(ctx, orgID, "", 100)
	if err != nil {
		t.Fatalf("ListActions: %v", err)
	}
	if len(actions) != 1 {
		t.Fatalf("动作数 = %d，期望 1", len(actions))
	}
}
