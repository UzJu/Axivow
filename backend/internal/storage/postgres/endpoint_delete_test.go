package postgres

import (
	"context"
	"errors"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

func TestDeleteEndpointRejectsActiveEndpoint(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000001"
	bootstrapOrg(ctx, t, store, orgID, "org-a", "admin")
	endpointID := enrollTargetVersionEndpoint(t, store, orgID, "host-active", "tok-delete-1")

	if err := store.DeleteEndpoint(ctx, orgID, endpointID); !errors.Is(err, inventory.ErrEndpointNotDeletable) {
		t.Fatalf("活跃端点删除应返回 ErrEndpointNotDeletable，got %v", err)
	}
	if _, err := store.GetEndpoint(ctx, orgID, endpointID); err != nil {
		t.Fatalf("拒绝删除后端点应保留: %v", err)
	}
	if err := store.DeleteEndpoint(ctx, orgID, "00000000-0000-4000-8000-0000000000ff"); !errors.Is(err, inventory.ErrNotFound) {
		t.Fatalf("不存在的端点应返回 ErrNotFound，got %v", err)
	}
}

func TestDeleteEndpointCascadesDerivedRows(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000001"
	bootstrapOrg(ctx, t, store, orgID, "org-a", "admin")
	endpointID := enrollTargetVersionEndpoint(t, store, orgID, "host-revoked", "tok-delete-2")

	var actionID string
	if err := store.pool.QueryRow(ctx, `
INSERT INTO control_actions (organization_id, type, target_type, target_id, status, idempotency_key)
VALUES ($1, 'scan', 'endpoint', $2, 'requested', 'delete-cascade-1')
RETURNING id`, orgID, endpointID).Scan(&actionID); err != nil {
		t.Fatalf("插入 control_action: %v", err)
	}
	if _, err := store.pool.Exec(ctx, `
INSERT INTO control_action_events (organization_id, action_id, seq, event_type)
VALUES ($1, $2, 1, 'requested')`, orgID, actionID); err != nil {
		t.Fatalf("插入 control_action_event: %v", err)
	}
	if err := store.SetEndpointStatus(ctx, orgID, endpointID, inventory.EndpointRevoked); err != nil {
		t.Fatalf("SetEndpointStatus: %v", err)
	}
	if err := store.DeleteEndpoint(ctx, orgID, endpointID); err != nil {
		t.Fatalf("DeleteEndpoint: %v", err)
	}
	if _, err := store.GetEndpoint(ctx, orgID, endpointID); !errors.Is(err, inventory.ErrNotFound) {
		t.Fatalf("删除后端点应不存在，got %v", err)
	}
	var n int
	if err := store.pool.QueryRow(ctx,
		`SELECT COUNT(*) FROM agent_installations WHERE endpoint_id = $1`, endpointID).Scan(&n); err != nil {
		t.Fatalf("统计 agent_installations: %v", err)
	}
	if n != 0 {
		t.Fatalf("agent_installations 应随端点删除，剩余 %d 行", n)
	}
	// 动作历史是 append-only 且外键为 RESTRICT，必须保留，不能随端点清除。
	if err := store.pool.QueryRow(ctx,
		`SELECT COUNT(*) FROM control_actions WHERE target_type = 'endpoint' AND target_id = $1`, endpointID).Scan(&n); err != nil {
		t.Fatalf("统计 control_actions: %v", err)
	}
	if n != 1 {
		t.Fatalf("control_actions 操作历史应保留，got %d 行", n)
	}
	if err := store.pool.QueryRow(ctx,
		`SELECT COUNT(*) FROM control_action_events WHERE action_id = $1`, actionID).Scan(&n); err != nil {
		t.Fatalf("统计 control_action_events: %v", err)
	}
	if n != 1 {
		t.Fatalf("control_action_events 应保留，got %d 行", n)
	}
}
