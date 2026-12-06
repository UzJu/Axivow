package postgres

import (
	"context"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

func (s *Store) ReplaceDiscoveryScopes(ctx context.Context, orgID, endpointID, agentProduct string, scopes []inventory.DiscoveryScope, complete bool) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	keys := make([]string, 0, len(scopes))
	for _, scope := range scopes {
		if scope.ScopeKey == "" {
			continue
		}
		keys = append(keys, scope.ScopeKey)
		if _, err := tx.Exec(ctx, `
INSERT INTO endpoint_discovery_scopes
  (organization_id, endpoint_id, agent_product, scope_key, kind, path, complete, outcome, asset_count, reason, observed_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, now())
ON CONFLICT (endpoint_id, agent_product, scope_key) DO UPDATE
  SET organization_id = EXCLUDED.organization_id,
      kind = EXCLUDED.kind,
      path = EXCLUDED.path,
      complete = EXCLUDED.complete,
      outcome = EXCLUDED.outcome,
      asset_count = EXCLUDED.asset_count,
      reason = EXCLUDED.reason,
      observed_at = now()`,
			orgID, endpointID, agentProduct, scope.ScopeKey, scope.Kind, scope.Path,
			scope.Complete, scope.Outcome, scope.AssetCount, scope.Reason); err != nil {
			return err
		}
	}
	// A complete report retires scopes that disappeared from this product's
	// scan (for example a deleted project directory).
	if complete {
		if _, err := tx.Exec(ctx, `
DELETE FROM endpoint_discovery_scopes
WHERE organization_id = $1 AND endpoint_id = $2 AND agent_product = $3
  AND NOT (scope_key = ANY($4::text[]))`,
			orgID, endpointID, agentProduct, keys); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func (s *Store) ListDiscoveryScopes(ctx context.Context, orgID, endpointID string) ([]inventory.DiscoveryScope, error) {
	rows, err := s.pool.Query(ctx, `
SELECT agent_product, scope_key, kind, path, complete, outcome, asset_count, reason, observed_at
FROM endpoint_discovery_scopes
WHERE organization_id = $1 AND endpoint_id = $2
ORDER BY kind ASC, path ASC, agent_product ASC`, orgID, endpointID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []inventory.DiscoveryScope
	for rows.Next() {
		var scope inventory.DiscoveryScope
		if err := rows.Scan(&scope.AgentProduct, &scope.ScopeKey, &scope.Kind, &scope.Path,
			&scope.Complete, &scope.Outcome, &scope.AssetCount, &scope.Reason, &scope.ObservedAt); err != nil {
			return nil, err
		}
		out = append(out, scope)
	}
	return out, rows.Err()
}
