package postgres

import (
	"context"
	"fmt"
)

// ListAuditOrganizations returns every organization with an audit chain.
// audit_chain_heads is created on the first append; audit_events is included so
// an organization whose head row is missing (for example after a partial
// restore) is still verified instead of being silently skipped. Organizations
// without any audit data have nothing to verify and are not returned.
func (s *Store) ListAuditOrganizations(ctx context.Context) ([]string, error) {
	rows, err := s.pool.Query(ctx, `
SELECT organization_id::text FROM audit_chain_heads
UNION
SELECT DISTINCT organization_id::text FROM audit_events
ORDER BY 1`)
	if err != nil {
		return nil, fmt.Errorf("查询审计组织列表: %w", err)
	}
	defer rows.Close()
	orgs := []string{}
	for rows.Next() {
		var orgID string
		if err := rows.Scan(&orgID); err != nil {
			return nil, err
		}
		orgs = append(orgs, orgID)
	}
	return orgs, rows.Err()
}
