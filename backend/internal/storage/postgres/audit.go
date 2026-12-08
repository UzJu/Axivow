package postgres

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/UzJu/Axivow/backend/internal/audit"
)

func (s *Store) AppendAudit(ctx context.Context, orgID string, rec audit.Record) error {
	var diff []byte
	if rec.Diff != nil {
		b, err := json.Marshal(rec.Diff)
		if err != nil {
			return err
		}
		diff = b
	}
	_, err := s.pool.Exec(ctx, `
INSERT INTO audit_records
  (organization_id, actor_id, actor_type, action, target_type, target_id, request_id, result, diff)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
		orgID, rec.ActorID, rec.ActorType, rec.Action, rec.TargetType, rec.TargetID,
		rec.RequestID, rec.Result, diff)
	return err
}

// auditSelect joins the operator's current display identity. actor_id is text
// (agents are not platform users), so the id is compared as text.
const auditSelect = `
SELECT a.id, a.organization_id, a.actor_id, a.actor_type,
       COALESCE(u.display_name, ''), COALESCE(u.username, ''),
       a.action, a.target_type, a.target_id, a.request_id, a.result, a.diff, a.created_at
FROM audit_records a
LEFT JOIN users u ON u.organization_id = a.organization_id AND u.id::text = a.actor_id`

func (s *Store) ListAuditRecords(ctx context.Context, orgID string, filter audit.Filter) ([]audit.Record, string, error) {
	limit := filter.Limit
	if limit <= 0 {
		limit = 50
	}
	conds := []string{"a.organization_id = $1"}
	args := []any{orgID}

	if filter.ActorID != "" {
		args = append(args, filter.ActorID)
		conds = append(conds, fmt.Sprintf("a.actor_id = $%d", len(args)))
	}
	if filter.Action != "" {
		args = append(args, filter.Action)
		n := len(args)
		conds = append(conds, fmt.Sprintf(
			"(a.action = $%d OR left(a.action, length($%d) + 1) = $%d || '.')", n, n, n))
	}
	if filter.TargetType != "" {
		args = append(args, filter.TargetType)
		conds = append(conds, fmt.Sprintf("a.target_type = $%d", len(args)))
	}
	switch filter.Outcome {
	case audit.OutcomeSuccess:
		conds = append(conds, "a.result = 'success'")
	case audit.OutcomeRequested:
		conds = append(conds, "a.result = 'requested'")
	case audit.OutcomeUnavailable:
		conds = append(conds, "a.result = 'no_sample'")
	case audit.OutcomeFailed:
		conds = append(conds, "a.result NOT IN ('success', 'requested', 'no_sample')")
	}
	if filter.Since != nil {
		args = append(args, *filter.Since)
		conds = append(conds, fmt.Sprintf("a.created_at >= $%d", len(args)))
	}
	if filter.Until != nil {
		args = append(args, *filter.Until)
		conds = append(conds, fmt.Sprintf("a.created_at < $%d", len(args)))
	}
	if filter.Cursor != "" {
		createdAt, id, err := decodeAuditCursor(filter.Cursor)
		if err != nil {
			return nil, "", err
		}
		args = append(args, createdAt, id)
		conds = append(conds, fmt.Sprintf("(a.created_at, a.id) < ($%d::timestamptz, $%d::uuid)", len(args)-1, len(args)))
	}

	args = append(args, limit+1)
	q := auditSelect + `
WHERE ` + strings.Join(conds, " AND ") + fmt.Sprintf(`
ORDER BY a.created_at DESC, a.id DESC
LIMIT $%d`, len(args))

	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	var out []audit.Record
	for rows.Next() {
		var r audit.Record
		var diff []byte
		if err := rows.Scan(&r.ID, &r.OrgID, &r.ActorID, &r.ActorType, &r.ActorName, &r.ActorUsername,
			&r.Action, &r.TargetType, &r.TargetID, &r.RequestID, &r.Result, &diff, &r.CreatedAt); err != nil {
			return nil, "", err
		}
		if len(diff) > 0 {
			_ = json.Unmarshal(diff, &r.Diff)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}
	next := ""
	if len(out) > limit {
		out = out[:limit]
		last := out[limit-1]
		next = encodeAuditCursor(last.CreatedAt, last.ID)
	}
	return out, next, nil
}

func (s *Store) SummarizeAudit(ctx context.Context, orgID string, since, until *time.Time) (audit.Summary, error) {
	summary := audit.Summary{
		Actors: []audit.ActorSummary{},
		Outcomes: map[string]int{
			audit.OutcomeSuccess:     0,
			audit.OutcomeRequested:   0,
			audit.OutcomeUnavailable: 0,
			audit.OutcomeFailed:      0,
		},
	}
	conds := []string{"a.organization_id = $1"}
	args := []any{orgID}
	if since != nil {
		args = append(args, *since)
		conds = append(conds, fmt.Sprintf("a.created_at >= $%d", len(args)))
	}
	if until != nil {
		args = append(args, *until)
		conds = append(conds, fmt.Sprintf("a.created_at < $%d", len(args)))
	}
	where := strings.Join(conds, " AND ")

	// One scan produces both grouping sets: per-actor totals for the "who acted"
	// panel and per-result totals for the outcome mix. The previous shape ran
	// two separate scans of the same range (one of them again joining users),
	// doubling the time-window work on the audit page.
	rows, err := s.pool.Query(ctx, `
SELECT GROUPING(a.actor_id) AS result_group,
       a.actor_id, COALESCE(u.display_name, ''), COALESCE(u.username, ''),
       a.result, COUNT(*)
FROM audit_records a
LEFT JOIN users u ON u.organization_id = a.organization_id AND u.id::text = a.actor_id
WHERE `+where+`
GROUP BY GROUPING SETS ((a.actor_id, u.display_name, u.username), (a.result))
ORDER BY GROUPING(a.actor_id), COUNT(*) DESC, a.actor_id ASC`, args...)
	if err != nil {
		return audit.Summary{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var resultGroup int
		var actorID, result *string
		var actorName, actorUsername string
		var count int
		if err := rows.Scan(&resultGroup, &actorID, &actorName, &actorUsername, &result, &count); err != nil {
			return audit.Summary{}, err
		}
		if resultGroup == 1 {
			if result != nil {
				summary.Outcomes[audit.OutcomeForResult(*result)] += count
			}
			continue
		}
		actor := audit.ActorSummary{
			ActorName:     actorName,
			ActorUsername: actorUsername,
			Count:         count,
		}
		if actorID != nil {
			actor.ActorID = *actorID
		}
		summary.Actors = append(summary.Actors, actor)
		summary.Total += actor.Count
	}
	if err := rows.Err(); err != nil {
		return audit.Summary{}, err
	}
	return summary, nil
}

func encodeAuditCursor(createdAt time.Time, id string) string {
	raw := createdAt.UTC().Format(time.RFC3339Nano) + "|" + id
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

func decodeAuditCursor(cursor string) (time.Time, string, error) {
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return time.Time{}, "", audit.ErrInvalidCursor
	}
	ts, id, ok := strings.Cut(string(raw), "|")
	if !ok || id == "" {
		return time.Time{}, "", audit.ErrInvalidCursor
	}
	createdAt, err := time.Parse(time.RFC3339Nano, ts)
	if err != nil {
		return time.Time{}, "", audit.ErrInvalidCursor
	}
	var parsed pgtype.UUID
	if err := parsed.Scan(id); err != nil {
		return time.Time{}, "", audit.ErrInvalidCursor
	}
	return createdAt, id, nil
}
