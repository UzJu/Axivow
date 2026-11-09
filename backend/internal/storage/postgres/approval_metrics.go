package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/UzJu/Axivow/backend/internal/approval"
)

// ApprovalMetrics aggregates approval bottleneck metrics for one organization.
//
// All queries filter organization_id; the caller is responsible for passing the
// authenticated organization. Two grouped queries use GROUPING SETS so the
// overall percentiles are computed by PostgreSQL over the same window as the
// per-role groups (averaging group percentiles would be mathematically wrong).
//
// Pending requests are counted regardless of the window because an old pending
// request is exactly the bottleneck the metric must expose. Decided counts,
// latency and ratios are limited to requests created inside [since, now].
func (s *Store) ApprovalMetrics(ctx context.Context, orgID string, query approval.MetricsQuery) (approval.MetricsAggregate, error) {
	if orgID == "" {
		return approval.MetricsAggregate{}, errors.New("审批指标缺少组织")
	}
	now := query.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}
	since := query.Since
	if since.IsZero() {
		since = now.Add(-approval.DefaultMetricsWindow)
	}
	if since.After(now) {
		return approval.MetricsAggregate{}, fmt.Errorf("%w: since 晚于 now", approval.ErrInvalidInput)
	}

	result := approval.MetricsAggregate{Groups: []approval.MetricsRoleAggregate{}}
	groupIndex := map[string]int{}
	group := func(role string) *approval.MetricsRoleAggregate {
		if index, ok := groupIndex[role]; ok {
			return &result.Groups[index]
		}
		result.Groups = append(result.Groups, approval.MetricsRoleAggregate{ApproverRole: role})
		groupIndex[role] = len(result.Groups) - 1
		return &result.Groups[len(result.Groups)-1]
	}

	// Pending: current, unexpired pending requests, independent of since.
	rows, err := s.pool.Query(ctx, `
SELECT approver_role, count(*)::int, min(created_at)
FROM approval_requests
WHERE organization_id = $1 AND status = 'pending' AND expires_at > $2 AND created_at <= $2
GROUP BY GROUPING SETS ((approver_role), ())
ORDER BY approver_role NULLS LAST`, orgID, now)
	if err != nil {
		return approval.MetricsAggregate{}, fmt.Errorf("查询待审批指标: %w", err)
	}
	for rows.Next() {
		var role *string
		var count int
		var oldest *time.Time
		if err := rows.Scan(&role, &count, &oldest); err != nil {
			rows.Close()
			return approval.MetricsAggregate{}, err
		}
		target := &result.Overall
		if role != nil {
			target = group(*role)
		}
		target.Pending = count
		if oldest != nil {
			value := oldest.UTC()
			target.OldestPendingAt = &value
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return approval.MetricsAggregate{}, err
	}
	rows.Close()

	// Decided window: exact percentiles for the whole window and for each role.
	rows, err = s.pool.Query(ctx, `
SELECT approver_role,
       count(*) FILTER (WHERE status = 'approved')::int,
       count(*) FILTER (WHERE status = 'denied')::int,
       count(*) FILTER (WHERE status = 'revoked')::int,
       count(*) FILTER (WHERE status = 'expired' OR (status = 'pending' AND expires_at <= $3))::int,
       count(decided_at)::int,
       (percentile_cont(0.5) WITHIN GROUP (ORDER BY EXTRACT(EPOCH FROM (decided_at - created_at))))::float8,
       (percentile_cont(0.95) WITHIN GROUP (ORDER BY EXTRACT(EPOCH FROM (decided_at - created_at))))::float8
FROM approval_requests
WHERE organization_id = $1 AND created_at >= $2 AND created_at <= $3
GROUP BY GROUPING SETS ((approver_role), ())
ORDER BY approver_role NULLS LAST`, orgID, since, now)
	if err != nil {
		return approval.MetricsAggregate{}, fmt.Errorf("查询审批决定指标: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var role *string
		var approved, denied, revoked, expired, latencySamples int
		var p50, p95 *float64
		if err := rows.Scan(&role, &approved, &denied, &revoked, &expired,
			&latencySamples, &p50, &p95); err != nil {
			return approval.MetricsAggregate{}, err
		}
		target := &result.Overall
		if role != nil {
			target = group(*role)
		}
		target.Approved = approved
		target.Denied = denied
		target.Revoked = revoked
		target.Expired = expired
		target.LatencySamples = latencySamples
		target.LatencyP50Seconds = p50
		target.LatencyP95Seconds = p95
	}
	if err := rows.Err(); err != nil {
		return approval.MetricsAggregate{}, err
	}
	return result, nil
}
