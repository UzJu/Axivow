package postgres

import (
	"context"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/approval"
)

// 注意：本文件是 PostgreSQL 集成测试，依赖 00070 迁移和共享测试库
// axivow_test。运行会 DROP 并重建 public schema，必须与并行任务串行执行。
// 本任务只编译，不执行。

func insertApprovalMetricRow(t *testing.T, store *Store, orgID, role, status string,
	createdAt, decidedAt *time.Time, expiresAt time.Time) {
	t.Helper()
	var decided any
	if decidedAt != nil {
		decided = *decidedAt
	}
	_, err := store.Pool().Exec(context.Background(), `
INSERT INTO approval_requests
  (organization_id, action_type, target_type, target_id, params_hash, intent_hash,
   requested_by, required_approvals, approver_role, status, reason, expires_at,
   decided_at, created_at)
VALUES ($1, 'runtime:kill_session', 'session', '11111111-1111-4111-8111-111111111111',
        $2, '', 'requester', 1, $3, $4, '', $5, $6, $7)`,
		orgID, "hash-"+status, role, status, expiresAt, decided, createdAt)
	if err != nil {
		t.Fatalf("插入审批指标样本: %v", err)
	}
}

func TestApprovalMetricsAggregatesWindowAndOrganization(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	now := time.Date(2026, 11, 5, 12, 0, 0, 0, time.UTC)
	bootstrapOrg(ctx, t, store, approvalTestOrg, "org-approval-metrics", "admin")
	bootstrapOrg(ctx, t, store, approvalTestOtherOrg, "org-approval-metrics-other", "admin")

	twoHoursAgo := now.Add(-2 * time.Hour)
	threeHoursAgo := now.Add(-3 * time.Hour)
	fourHoursAgo := now.Add(-4 * time.Hour)

	// Current pending request: counted regardless of created_at.
	insertApprovalMetricRow(t, store, approvalTestOrg, "security_admin", "pending",
		&twoHoursAgo, nil, now.Add(time.Hour))
	// Decided in-window requests: one approved after 1h, one denied after 1h.
	insertApprovalMetricRow(t, store, approvalTestOrg, "security_admin", "approved",
		&fourHoursAgo, &threeHoursAgo, now.Add(time.Hour))
	insertApprovalMetricRow(t, store, approvalTestOrg, "security_admin", "denied",
		&threeHoursAgo, &twoHoursAgo, now.Add(time.Hour))
	// Outside the window: must not affect decided counts.
	oldCreated := now.Add(-72 * time.Hour)
	oldDecided := now.Add(-71 * time.Hour)
	insertApprovalMetricRow(t, store, approvalTestOrg, "security_admin", "approved",
		&oldCreated, &oldDecided, now.Add(time.Hour))
	// Another organization: must never leak into the aggregate.
	recentCreated := now.Add(-time.Hour)
	recentDecided := now.Add(-30 * time.Minute)
	insertApprovalMetricRow(t, store, approvalTestOtherOrg, "security_admin", "approved",
		&recentCreated, &recentDecided, now.Add(time.Hour))

	aggregate, err := store.ApprovalMetrics(ctx, approvalTestOrg, approval.MetricsQuery{
		Since: now.Add(-24 * time.Hour), Now: now,
	})
	if err != nil {
		t.Fatalf("ApprovalMetrics: %v", err)
	}
	overall := aggregate.Overall
	if overall.Pending != 1 {
		t.Fatalf("pending = %d，期望 1", overall.Pending)
	}
	if overall.OldestPendingAt == nil || !overall.OldestPendingAt.Equal(twoHoursAgo) {
		t.Fatalf("oldest pending = %v，期望 %v", overall.OldestPendingAt, twoHoursAgo)
	}
	if overall.Approved != 1 || overall.Denied != 1 || overall.Revoked != 0 || overall.Expired != 0 {
		t.Fatalf("状态计数 = %+v", overall)
	}
	if overall.LatencySamples != 2 {
		t.Fatalf("latency samples = %d，期望 2", overall.LatencySamples)
	}
	if overall.LatencyP50Seconds == nil || *overall.LatencyP50Seconds != 3600 {
		t.Fatalf("p50 = %v，期望 3600", overall.LatencyP50Seconds)
	}
	if overall.LatencyP95Seconds == nil || *overall.LatencyP95Seconds != 3600 {
		t.Fatalf("p95 = %v，期望 3600", overall.LatencyP95Seconds)
	}
	if len(aggregate.Groups) != 1 || aggregate.Groups[0].ApproverRole != "security_admin" {
		t.Fatalf("groups = %#v", aggregate.Groups)
	}

	report := approval.BuildMetricsReport(now.Add(-24*time.Hour), now, aggregate)
	if report.DeniedRatio == nil || *report.DeniedRatio != 0.5 {
		t.Fatalf("denied ratio = %v，期望 0.5", report.DeniedRatio)
	}
	if report.OldestPendingAgeSecs == nil || *report.OldestPendingAgeSecs != 7200 {
		t.Fatalf("oldest pending age = %v，期望 7200", report.OldestPendingAgeSecs)
	}
}

func TestApprovalMetricsEmptyOrganizationReturnsZero(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	now := time.Date(2026, 11, 5, 12, 0, 0, 0, time.UTC)
	bootstrapOrg(ctx, t, store, approvalTestOrg, "org-approval-metrics-empty", "admin")

	aggregate, err := store.ApprovalMetrics(ctx, approvalTestOrg, approval.MetricsQuery{
		Since: now.Add(-24 * time.Hour), Now: now,
	})
	if err != nil {
		t.Fatalf("ApprovalMetrics: %v", err)
	}
	if aggregate.Overall.Pending != 0 || aggregate.Overall.LatencySamples != 0 ||
		len(aggregate.Groups) != 0 {
		t.Fatalf("空数据 = %#v", aggregate)
	}
}
