package postgres

import (
	"context"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

// EndpointOwners resolves registered owners for a bounded set of endpoint ids.
// Read models that only carry an endpoint id (runtime alerts) use it to
// decorate rows without loading full endpoint records. Malformed ids are
// skipped and unknown ids are simply absent from the result so callers can
// decorate best-effort projections from untrusted evidence.
func (s *Store) EndpointOwners(ctx context.Context, orgID string, endpointIDs []string) (map[string]inventory.EndpointOwner, error) {
	ids := make([]string, 0, len(endpointIDs))
	seen := make(map[string]struct{}, len(endpointIDs))
	for _, id := range endpointIDs {
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		var parsed pgtype.UUID
		if err := parsed.Scan(id); err != nil {
			continue
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	owners := make(map[string]inventory.EndpointOwner, len(ids))
	if len(ids) == 0 {
		return owners, nil
	}
	rows, err := s.pool.Query(ctx, `
SELECT id::text, owner_name, owner_account
FROM endpoints
WHERE organization_id = $1 AND id = ANY($2::uuid[]) AND owner_name <> ''`, orgID, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, name, account string
		if err := rows.Scan(&id, &name, &account); err != nil {
			return nil, err
		}
		owners[id] = inventory.EndpointOwner{Name: name, Account: account}
	}
	return owners, rows.Err()
}
