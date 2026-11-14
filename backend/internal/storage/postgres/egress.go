package postgres

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

const maxEgressKeysPerQuery = 500

// UpsertModelEgress stores the latest state for each (endpoint, product,
// address) row. Rows with an older snapshot_seq than the stored one are
// ignored so a reordered or retried report cannot roll state backwards.
func (s *Store) UpsertModelEgress(ctx context.Context, orgID string, rows []inventory.ModelEgressRecord) error {
	if len(rows) == 0 {
		return nil
	}
	for _, row := range rows {
		enforcement := row.Enforcement
		if len(enforcement) == 0 {
			enforcement = json.RawMessage(`[]`)
		}
		observed := row.Observed
		if len(observed) == 0 {
			observed = json.RawMessage(`{}`)
		}
		drift := row.Drift
		if drift == nil {
			drift = []string{}
		}
		if _, err := s.pool.Exec(ctx, `
INSERT INTO model_endpoint_egress (
    organization_id, endpoint_id, agent_product, address_key, host, port,
    policy_version, policy_revision, policy_source, delivery_state,
    expectation, effective_action, enforcement, observed, drift,
    snapshot_seq, observed_at
) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17)
ON CONFLICT (organization_id, endpoint_id, agent_product, address_key)
DO UPDATE SET
    host = EXCLUDED.host,
    port = EXCLUDED.port,
    policy_version = EXCLUDED.policy_version,
    policy_revision = EXCLUDED.policy_revision,
    policy_source = EXCLUDED.policy_source,
    delivery_state = EXCLUDED.delivery_state,
    expectation = EXCLUDED.expectation,
    effective_action = EXCLUDED.effective_action,
    enforcement = EXCLUDED.enforcement,
    observed = EXCLUDED.observed,
    drift = EXCLUDED.drift,
    snapshot_seq = EXCLUDED.snapshot_seq,
    observed_at = EXCLUDED.observed_at
WHERE model_endpoint_egress.snapshot_seq <= EXCLUDED.snapshot_seq`,
			orgID, row.EndpointID, row.AgentProduct, row.AddressKey, row.Host, row.Port,
			row.PolicyVersion, row.PolicyRevision, row.PolicySource, row.DeliveryState,
			row.Expectation, row.EffectiveAction, enforcement, observed, drift,
			row.SnapshotSeq, row.ObservedAt,
		); err != nil {
			return fmt.Errorf("保存模型地址出口状态: %w", err)
		}
	}
	return nil
}

// SummarizeModelEgress counts rows by expected action and enforcement
// evidence. "Blocked" requires an applied or partial layer; everything else
// expected to block is reported as unenforced, never as protected.
func (s *Store) SummarizeModelEgress(ctx context.Context, orgID string) (inventory.ModelEgressSummary, error) {
	var out inventory.ModelEgressSummary
	err := s.pool.QueryRow(ctx, `
SELECT
  count(*) FILTER (WHERE expectation = 'block'
      AND EXISTS (SELECT 1 FROM jsonb_array_elements(enforcement) e
                  WHERE e->>'state' IN ('applied','partial'))),
  count(*) FILTER (WHERE expectation = 'allow'),
  count(*) FILTER (WHERE expectation = 'observe'),
  count(*) FILTER (WHERE expectation = 'block'
      AND NOT EXISTS (SELECT 1 FROM jsonb_array_elements(enforcement) e
                      WHERE e->>'state' IN ('applied','partial'))),
  count(*) FILTER (WHERE delivery_state = 'withheld')
FROM model_endpoint_egress WHERE organization_id = $1`, orgID).
		Scan(&out.Blocked, &out.Allowed, &out.ObserveOnly, &out.Unenforced, &out.Withheld)
	if err != nil {
		return out, fmt.Errorf("汇总模型地址出口状态: %w", err)
	}
	rows, err := s.pool.Query(ctx, `
SELECT e->>'layer',
       count(*) FILTER (WHERE e->>'state' = 'applied'),
       count(*) FILTER (WHERE e->>'state' = 'partial'),
       count(*) FILTER (WHERE e->>'state' = 'failed'),
       count(*) FILTER (WHERE e->>'state' = 'unsupported')
FROM model_endpoint_egress, jsonb_array_elements(enforcement) e
WHERE organization_id = $1
GROUP BY 1 ORDER BY 1`, orgID)
	if err != nil {
		return out, fmt.Errorf("汇总模型地址出口层状态: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var layer inventory.ModelEgressLayerSummary
		if err := rows.Scan(&layer.Layer, &layer.Applied, &layer.Partial, &layer.Failed, &layer.Unsupported); err != nil {
			return out, err
		}
		out.ByLayer = append(out.ByLayer, layer)
	}
	return out, rows.Err()
}
func (s *Store) ListModelEgressByKeys(ctx context.Context, orgID string, keys []string) ([]inventory.ModelEgressRecord, error) {
	if len(keys) == 0 {
		return nil, nil
	}
	if len(keys) > maxEgressKeysPerQuery {
		keys = keys[:maxEgressKeysPerQuery]
	}
	rows, err := s.pool.Query(ctx, `
SELECT endpoint_id, agent_product, address_key, host, port,
       policy_version, policy_revision, policy_source, delivery_state,
       expectation, effective_action, enforcement, observed, drift,
       snapshot_seq, observed_at
FROM model_endpoint_egress
WHERE organization_id = $1 AND address_key = ANY($2)`, orgID, keys)
	if err != nil {
		return nil, fmt.Errorf("查询模型地址出口状态: %w", err)
	}
	defer rows.Close()
	out := make([]inventory.ModelEgressRecord, 0, len(keys))
	for rows.Next() {
		var rec inventory.ModelEgressRecord
		if err := rows.Scan(
			&rec.EndpointID, &rec.AgentProduct, &rec.AddressKey, &rec.Host, &rec.Port,
			&rec.PolicyVersion, &rec.PolicyRevision, &rec.PolicySource, &rec.DeliveryState,
			&rec.Expectation, &rec.EffectiveAction, &rec.Enforcement, &rec.Observed, &rec.Drift,
			&rec.SnapshotSeq, &rec.ObservedAt,
		); err != nil {
			return nil, fmt.Errorf("读取模型地址出口状态: %w", err)
		}
		out = append(out, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}
