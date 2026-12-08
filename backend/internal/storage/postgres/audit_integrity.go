package postgres

import (
	"context"
	"fmt"
)

// auditOrgsLooseScan enumerates the distinct organization ids present in
// audit_events with one index probe per organization. audit_events is hash
// partitioned and append-only, so a plain SELECT DISTINCT organization_id reads
// every index entry of every partition; the integrity worker runs every few
// minutes and must not grow with ledger size. The recursive CTE walks the
// (organization_id, seq) index in organization order and asks each partition
// for the next greater id, which is a bounded index seek instead of a scan.
//
// It is a CTE prefix: callers append a SELECT over event_orgs.
const auditOrgsLooseScan = `WITH RECURSIVE event_orgs(organization_id) AS (
    (SELECT organization_id FROM audit_events ORDER BY organization_id LIMIT 1)
    UNION ALL
    SELECT (
        SELECT organization_id FROM audit_events
        WHERE organization_id > event_orgs.organization_id
        ORDER BY organization_id
        LIMIT 1
    )
    FROM event_orgs
    WHERE event_orgs.organization_id IS NOT NULL
)`

// ListAuditOrganizations returns every organization with an audit chain.
// audit_chain_heads is created on the first append; audit_events is included so
// an organization whose head row is missing (for example after a partial
// restore) is still verified instead of being silently skipped. Organizations
// without any audit data have nothing to verify and are not returned.
func (s *Store) ListAuditOrganizations(ctx context.Context) ([]string, error) {
	rows, err := s.pool.Query(ctx, auditOrgsLooseScan+`
SELECT organization_id::text FROM (
    SELECT organization_id FROM audit_chain_heads
    UNION
    SELECT organization_id FROM event_orgs WHERE organization_id IS NOT NULL
) orgs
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
