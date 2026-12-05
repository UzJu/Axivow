package postgres

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

const maxEgressKeysPerQuery = 500

// egressInactiveStatuses 是已退场或正在退场的端点状态。这些终端可能留有
// 重新注册前的最后一份快照，不能再计入终端集合的投递与执行聚合。
const egressInactiveStatuses = `'revoked','uninstalling','uninstalled','uninstall_failed','uninstall_partial'`

// UpsertModelEgress stores the latest state for each (endpoint, product,
// address) row. Freshness follows the report's observed_at; snapshot_seq only
// breaks ties at the same timestamp. snapshot_seq restarts from 1 whenever the
// agent process restarts (including every upgrade), so using it alone would
// silently discard every report after an upgrade until the counter catches up.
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
WHERE EXCLUDED.observed_at > model_endpoint_egress.observed_at
   OR (EXCLUDED.observed_at = model_endpoint_egress.observed_at
       AND model_endpoint_egress.snapshot_seq <= EXCLUDED.snapshot_seq)`,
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
  count(*) FILTER (WHERE m.expectation = 'block'
      AND EXISTS (SELECT 1 FROM jsonb_array_elements(m.enforcement) e
                  WHERE e->>'state' IN ('applied','partial'))),
  count(*) FILTER (WHERE m.expectation = 'allow'),
  count(*) FILTER (WHERE m.expectation = 'observe'),
  count(*) FILTER (WHERE m.expectation = 'block'
      AND NOT EXISTS (SELECT 1 FROM jsonb_array_elements(m.enforcement) e
                      WHERE e->>'state' IN ('applied','partial'))),
  count(*) FILTER (WHERE m.delivery_state = 'withheld')
FROM model_endpoint_egress m
JOIN endpoints ep ON ep.id = m.endpoint_id AND ep.organization_id = m.organization_id
WHERE m.organization_id = $1
  AND ep.status NOT IN (`+egressInactiveStatuses+`)`, orgID).
		Scan(&out.Blocked, &out.Allowed, &out.ObserveOnly, &out.Unenforced, &out.Withheld)
	if err != nil {
		return out, fmt.Errorf("汇总模型地址出口状态: %w", err)
	}
	rows, err := s.pool.Query(ctx, `
SELECT l->>'layer',
       count(*) FILTER (WHERE l->>'state' = 'applied'),
       count(*) FILTER (WHERE l->>'state' = 'partial'),
       count(*) FILTER (WHERE l->>'state' = 'failed'),
       count(*) FILTER (WHERE l->>'state' = 'unsupported')
FROM model_endpoint_egress m
JOIN endpoints ep ON ep.id = m.endpoint_id AND ep.organization_id = m.organization_id
CROSS JOIN LATERAL jsonb_array_elements(m.enforcement) l
WHERE m.organization_id = $1
  AND ep.status NOT IN (`+egressInactiveStatuses+`)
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
	return s.queryModelEgress(ctx, orgID, `address_key = ANY($2)`, keys)
}

// egressAuthorityLatest selects each terminal's newest row for one authority.
// A terminal is (endpoint_id, agent_product); URL paths collapse to the newest
// report so aggregates and paging count terminals, not rows.
const egressAuthorityLatest = `WITH latest AS (
	SELECT DISTINCT ON (m.endpoint_id, m.agent_product)
		m.endpoint_id, m.agent_product, m.address_key, m.host, m.port,
		m.policy_version, m.policy_revision, m.policy_source, m.delivery_state,
		m.expectation, m.effective_action, m.enforcement, m.observed, m.drift,
		m.snapshot_seq, m.observed_at,
		EXISTS (
			SELECT 1 FROM jsonb_array_elements(m.enforcement) layer
			WHERE layer->>'state' IN ('applied', 'partial')
		) AS applied
	FROM model_endpoint_egress m
	JOIN endpoints e ON e.id = m.endpoint_id AND e.organization_id = m.organization_id
	WHERE m.organization_id = $1 AND m.host = $2 AND m.port = $3
		AND e.status NOT IN (` + egressInactiveStatuses + `)
	ORDER BY m.endpoint_id, m.agent_product, m.observed_at DESC, m.address_key
)`

// PageModelEgressByAuthority pages one authority's newest row per terminal
// and computes whole-authority aggregates, so a console never mistakes a page
// for the full terminal set.
func (s *Store) PageModelEgressByAuthority(ctx context.Context, orgID, host string, port, offset, limit int) ([]inventory.ModelEgressRecord, inventory.ModelEgressAuthorityAggregate, error) {
	var aggregate inventory.ModelEgressAuthorityAggregate
	rows, err := s.pool.Query(ctx, egressAuthorityLatest+`
SELECT endpoint_id, agent_product, address_key, host, port,
	policy_version, policy_revision, policy_source, delivery_state,
	expectation, effective_action, enforcement, observed, drift,
	snapshot_seq, observed_at
FROM latest
ORDER BY observed_at DESC, endpoint_id, agent_product
LIMIT $4 OFFSET $5`, orgID, host, port, limit, offset)
	if err != nil {
		return nil, aggregate, fmt.Errorf("查询模型地址终端证据: %w", err)
	}
	items := make([]inventory.ModelEgressRecord, 0, limit)
	for rows.Next() {
		var rec inventory.ModelEgressRecord
		if err := rows.Scan(
			&rec.EndpointID, &rec.AgentProduct, &rec.AddressKey, &rec.Host, &rec.Port,
			&rec.PolicyVersion, &rec.PolicyRevision, &rec.PolicySource, &rec.DeliveryState,
			&rec.Expectation, &rec.EffectiveAction, &rec.Enforcement, &rec.Observed, &rec.Drift,
			&rec.SnapshotSeq, &rec.ObservedAt,
		); err != nil {
			rows.Close()
			return nil, aggregate, fmt.Errorf("读取模型地址终端证据: %w", err)
		}
		items = append(items, rec)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, aggregate, err
	}
	rows.Close()

	countRows, err := s.pool.Query(ctx, egressAuthorityLatest+`
SELECT delivery_state,
	CASE
		WHEN delivery_state = 'withheld' THEN 'no_evidence'
		WHEN expectation = 'block' OR effective_action = 'block'
			THEN CASE WHEN applied THEN 'blocked' ELSE 'unenforced' END
		WHEN expectation = 'observe' THEN 'observe'
		WHEN expectation = 'allow' THEN 'allowed'
		ELSE 'no_evidence'
	END AS execution,
	count(*)
FROM latest
GROUP BY delivery_state, execution`, orgID, host, port)
	if err != nil {
		return nil, aggregate, fmt.Errorf("汇总模型地址终端证据: %w", err)
	}
	for countRows.Next() {
		var delivery, execution string
		var count int
		if err := countRows.Scan(&delivery, &execution, &count); err != nil {
			countRows.Close()
			return nil, aggregate, fmt.Errorf("读取模型地址终端汇总: %w", err)
		}
		aggregate.EndpointCount += count
		switch delivery {
		case "delivered":
			aggregate.Delivery.Delivered += count
		case "withheld":
			aggregate.Delivery.Withheld += count
		case "not_applicable":
			aggregate.Delivery.NotApplicable += count
		default:
			aggregate.Delivery.Unknown += count
		}
		switch execution {
		case "blocked":
			aggregate.Execution.Blocked += count
		case "unenforced":
			aggregate.Execution.Unenforced += count
		case "observe":
			aggregate.Execution.Observe += count
		case "allowed":
			aggregate.Execution.Allowed += count
		default:
			aggregate.Execution.NoEvidence += count
		}
	}
	if err := countRows.Err(); err != nil {
		countRows.Close()
		return nil, aggregate, err
	}
	countRows.Close()

	versionRows, err := s.pool.Query(ctx, egressAuthorityLatest+`
SELECT COALESCE(NULLIF(policy_version, ''), NULLIF(policy_revision, ''), '') AS version,
	count(*)
FROM latest
GROUP BY version
ORDER BY count(*) DESC, version`, orgID, host, port)
	if err != nil {
		return nil, aggregate, fmt.Errorf("汇总终端策略版本: %w", err)
	}
	for versionRows.Next() {
		var item inventory.ModelEgressVersionCount
		if err := versionRows.Scan(&item.Version, &item.Count); err != nil {
			versionRows.Close()
			return nil, aggregate, fmt.Errorf("读取终端策略版本: %w", err)
		}
		aggregate.PolicyVersions = append(aggregate.PolicyVersions, item)
	}
	if err := versionRows.Err(); err != nil {
		versionRows.Close()
		return nil, aggregate, err
	}
	versionRows.Close()

	if err := s.pool.QueryRow(ctx, `
SELECT count(*) FROM model_endpoint_egress m
JOIN endpoints e ON e.id = m.endpoint_id AND e.organization_id = m.organization_id
WHERE m.organization_id = $1 AND m.host = $2 AND m.port = $3
	AND e.status NOT IN (`+egressInactiveStatuses+`)`,
		orgID, host, port).Scan(&aggregate.RowCount); err != nil {
		return nil, aggregate, fmt.Errorf("统计模型地址证据行数: %w", err)
	}
	return items, aggregate, nil
}

func (s *Store) queryModelEgress(ctx context.Context, orgID, condition string, args ...any) ([]inventory.ModelEgressRecord, error) {
	queryArgs := append([]any{orgID}, args...)
	rows, err := s.pool.Query(ctx, `
SELECT endpoint_id, agent_product, address_key, host, port,
       policy_version, policy_revision, policy_source, delivery_state,
       expectation, effective_action, enforcement, observed, drift,
       snapshot_seq, observed_at
FROM model_endpoint_egress
WHERE organization_id = $1
  AND endpoint_id IN (
      SELECT id FROM endpoints
      WHERE organization_id = $1 AND status NOT IN (`+egressInactiveStatuses+`))
  AND `+condition+`
ORDER BY observed_at DESC, endpoint_id ASC`, queryArgs...)
	if err != nil {
		return nil, fmt.Errorf("查询模型地址出口状态: %w", err)
	}
	defer rows.Close()
	out := make([]inventory.ModelEgressRecord, 0, 16)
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
