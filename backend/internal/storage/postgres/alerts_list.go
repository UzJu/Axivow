package postgres

import (
	"context"
	"fmt"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// alertToolControlPoints are the control points that pair with a tool call, so
// a tool return may exist even when the alert never read it. They mirror the
// console's execution-review rule.
var alertToolControlPoints = []string{
	"PreToolUse", "PermissionRequest", "PostToolUse", "PostToolUseFailure",
}

// alertPreExecutionControlPoints can block a tool call before it runs; a
// denied decision there means no tool return can exist to review.
var alertPreExecutionControlPoints = []string{"PreToolUse", "PermissionRequest"}

// ListAlerts returns one organization-scoped page ordered by last_seen
// (newest first). The COUNT and the page query share the same WHERE fragment;
// filters that depend on the attached judgment add alertJudgmentLateral to the
// count query as well.
func (s *Store) ListAlerts(ctx context.Context, orgID string, filter runtime.AlertFilter) (runtime.AlertPage, error) {
	limit := filter.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	offset := filter.Offset
	if offset < 0 {
		offset = 0
	}

	where, args, needsJudgment := alertListWhere(orgID, filter)

	page := runtime.AlertPage{Items: []runtime.Alert{}, Limit: limit, Offset: offset}
	countFrom := ` FROM runtime_alerts`
	if needsJudgment {
		countFrom += alertJudgmentLateral
	}
	if err := s.pool.QueryRow(ctx, `SELECT count(*)`+countFrom+where, args...).Scan(&page.Total); err != nil {
		return runtime.AlertPage{}, err
	}

	args = append(args, limit, offset)
	rows, err := s.pool.Query(ctx, alertSelect+where+
		fmt.Sprintf(` ORDER BY last_seen DESC, id DESC LIMIT $%d OFFSET $%d`, len(args)-1, len(args)), args...)
	if err != nil {
		return runtime.AlertPage{}, err
	}
	defer rows.Close()
	for rows.Next() {
		a, err := scanAlert(rows)
		if err != nil {
			return runtime.AlertPage{}, err
		}
		page.Items = append(page.Items, a)
	}
	if err := rows.Err(); err != nil {
		return runtime.AlertPage{}, err
	}
	return page, nil
}

// alertListWhere builds the shared WHERE fragment and its arguments. It also
// reports whether a filter references the attached judgment columns, in which
// case the count query must join alertJudgmentLateral too.
func alertListWhere(orgID string, filter runtime.AlertFilter) (string, []any, bool) {
	where := ` WHERE organization_id = $1`
	args := []any{orgID}
	needsJudgment := false
	if filter.Status != "" {
		args = append(args, string(filter.Status))
		where += fmt.Sprintf(` AND status = $%d`, len(args))
	}
	if filter.Severity != "" {
		args = append(args, filter.Severity)
		where += fmt.Sprintf(` AND severity = $%d`, len(args))
	}
	if filter.ProtectionID != "" {
		args = append(args, filter.ProtectionID)
		where += fmt.Sprintf(` AND protection_id = $%d`, len(args))
	}
	if filter.EndpointID != "" {
		args = append(args, filter.EndpointID)
		where += fmt.Sprintf(` AND scope->>'endpoint_id' = $%d`, len(args))
	}
	if filter.SessionID != "" {
		args = append(args, filter.SessionID)
		// Callers may pass either the adapter-native session id or the Backend's
		// internal agent_sessions id; both must reach the same alert.
		where += fmt.Sprintf(` AND (scope->>'session_id' = $%d OR scope->>'runtime_session_id' = $%d)`, len(args), len(args))
	}
	if filter.ExperimentID != "" {
		args = append(args, filter.ExperimentID)
		where += fmt.Sprintf(` AND experiment_id = $%d`, len(args))
	}
	if filter.Arm != "" {
		args = append(args, filter.Arm)
		where += fmt.Sprintf(` AND arm = $%d`, len(args))
	}
	if filter.AgentProduct != "" {
		args = append(args, filter.AgentProduct)
		where += fmt.Sprintf(` AND scope->>'agent_product' = $%d`, len(args))
	}
	if filter.AgentInstanceID != "" {
		args = append(args, filter.AgentInstanceID)
		where += fmt.Sprintf(` AND scope->>'agent_instance_id' = $%d`, len(args))
	}
	if !filter.From.IsZero() {
		args = append(args, filter.From)
		where += fmt.Sprintf(` AND last_seen >= $%d`, len(args))
	}
	if !filter.To.IsZero() {
		args = append(args, filter.To)
		where += fmt.Sprintf(` AND last_seen <= $%d`, len(args))
	}
	for _, quick := range filter.Quick {
		switch quick {
		case runtime.AlertQuickOpen:
			where += ` AND status = 'open'`
		case runtime.AlertQuickMalicious:
			// The lateral join aliased j exposes the attached judgment; the
			// count query joins it too when this filter is present.
			where += ` AND j.judgment_status = 'succeeded' AND j.judgment_verdict = 'malicious'`
			needsJudgment = true
		case runtime.AlertQuickExecutionPending:
			args = append(args, alertToolControlPoints)
			toolPoints := fmt.Sprintf("$%d", len(args))
			args = append(args, alertPreExecutionControlPoints)
			preExecutionPoints := fmt.Sprintf("$%d", len(args))
			// Mirrors the console's execution-review rule: a tool control point
			// whose action was not blocked before the tool call may still have an
			// unread tool result.
			where += ` AND control_point = ANY(` + toolPoints + `)` +
				` AND NOT (decision_action = 'denied' AND control_point = ANY(` + preExecutionPoints + `))`
		}
	}
	if filter.Query != "" {
		// Case-insensitive substring search. The pattern is bound as one
		// parameter and reused; user input is never concatenated into SQL.
		args = append(args, "%"+filter.Query+"%")
		pattern := fmt.Sprintf("$%d", len(args))
		where += ` AND (id::text ILIKE ` + pattern +
			` OR dedup_key ILIKE ` + pattern +
			` OR detection_name ILIKE ` + pattern +
			` OR latest_detection_name ILIKE ` + pattern +
			` OR reason ILIKE ` + pattern +
			` OR COALESCE(scope->>'endpoint_id', '') ILIKE ` + pattern +
			` OR COALESCE(scope->>'session_id', '') ILIKE ` + pattern +
			` OR COALESCE(scope->>'runtime_session_id', '') ILIKE ` + pattern +
			` OR COALESCE(scope->>'agent_product', '') ILIKE ` + pattern + `)`
	}
	return where, args, needsJudgment
}
