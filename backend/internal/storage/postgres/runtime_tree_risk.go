package postgres

import (
	"context"
)

type agentRisk struct {
	Risk    int
	Blocked int
}

// agentRiskCounts aggregates policy decisions per agent instance. Decisions
// carry no session id, so they are joined through the triggering event.
//
// The action filter is part of WHERE so the partial index
// policy_decisions_org_risk_event_idx (organization_id, event_id, WHERE action
// IN (...)) can serve the scan; the FILTER clauses below only split the same
// risk rows into total/blocked buckets.
func (s *Store) agentRiskCounts(ctx context.Context, orgID string) (map[string]agentRisk, error) {
	rows, err := s.pool.Query(ctx, `
SELECT sess.endpoint_id, sess.agent_product, sess.agent_instance_id,
       COUNT(*) FILTER (WHERE d.action IN ('denied','would_block','redacted','would_redact')),
       COUNT(*) FILTER (WHERE d.action = 'denied')
FROM policy_decisions d
JOIN runtime_events e
  ON e.organization_id = d.organization_id AND e.event_id = d.event_id
JOIN agent_sessions sess ON sess.id = e.session_id
WHERE d.organization_id = $1
  AND d.action IN ('denied','would_block','redacted','would_redact')
GROUP BY sess.endpoint_id, sess.agent_product, sess.agent_instance_id`, orgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]agentRisk{}
	for rows.Next() {
		var endpointID, product, instance string
		var risk, blocked int
		if err := rows.Scan(&endpointID, &product, &instance, &risk, &blocked); err != nil {
			return nil, err
		}
		out[endpointID+"\x00"+product+"\x00"+instance] = agentRisk{Risk: risk, Blocked: blocked}
	}
	return out, rows.Err()
}

// coverageGapCounts counts AxivowCoverageGap events per endpoint. These events
// are endpoint-scoped and may carry no session.
func (s *Store) coverageGapCounts(ctx context.Context, orgID string) (map[string]int, error) {
	rows, err := s.pool.Query(ctx, `
SELECT endpoint_id, COUNT(*)
FROM runtime_events
WHERE organization_id = $1 AND native_event_name = 'AxivowCoverageGap'
GROUP BY endpoint_id`, orgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var endpointID string
		var count int
		if err := rows.Scan(&endpointID, &count); err != nil {
			return nil, err
		}
		out[endpointID] = count
	}
	return out, rows.Err()
}
