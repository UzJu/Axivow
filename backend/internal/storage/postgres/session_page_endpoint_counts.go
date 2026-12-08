package postgres

import (
	"context"
	"fmt"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// summarizeEndpointCounts groups the filtered session snapshot by endpoint.
// It reuses the summary's WHERE clause, arguments and snapshot subquery so the
// per-terminal groups cannot drift from the total counts.
func (s *Store) summarizeEndpointCounts(
	ctx context.Context,
	clause string,
	args []any,
	snapshot string,
	asOfArg int,
) ([]runtime.SessionEndpointCount, error) {
	query := fmt.Sprintf(`
SELECT s.endpoint_id::text,
       COUNT(*),
       COUNT(*) FILTER (WHERE s.status IN ('active','resumed')),
       COUNT(*) FILTER (WHERE s.status = 'ended'),
       COUNT(*) FILTER (WHERE EXISTS (
           SELECT 1 FROM agent_sessions rsib
           JOIN runtime_events re
             ON re.organization_id = rsib.organization_id AND re.session_id = rsib.id
           JOIN policy_decisions d
             ON d.organization_id = re.organization_id AND d.event_id = re.event_id
           WHERE %s
             AND d.observed_at <= $%d
             AND d.action IN ('denied','would_block','redacted','would_redact')
       )),
       COUNT(*) FILTER (WHERE EXISTS (
           SELECT 1 FROM agent_sessions gsib
           JOIN runtime_events ge
             ON ge.organization_id = gsib.organization_id AND ge.session_id = gsib.id
           WHERE %s
             AND ge.native_event_name = 'AxivowCoverageGap'
             AND ge.observed_at <= $%d
       ))
FROM agent_sessions s
LEFT JOIN endpoints e ON e.id = s.endpoint_id AND e.organization_id = s.organization_id
%s
WHERE %s
GROUP BY s.endpoint_id
ORDER BY COUNT(*) DESC, s.endpoint_id`,
		sessionSiblingScopeSQL("rsib", "s"), asOfArg,
		sessionSiblingScopeSQL("gsib", "s"), asOfArg,
		snapshot, clause)
	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("统计终端会话分组: %w", err)
	}
	defer rows.Close()
	counts := make([]runtime.SessionEndpointCount, 0)
	for rows.Next() {
		var count runtime.SessionEndpointCount
		if err := rows.Scan(
			&count.EndpointID, &count.ApproxTotal, &count.ApproxActive,
			&count.ApproxEnded, &count.ApproxRisky, &count.ApproxCoverageGaps,
		); err != nil {
			return nil, fmt.Errorf("读取终端会话分组: %w", err)
		}
		counts = append(counts, count)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("读取终端会话分组: %w", err)
	}
	return counts, nil
}
