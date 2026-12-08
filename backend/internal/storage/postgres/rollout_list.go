package postgres

import (
	"context"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

// enrichRolloutList attaches the list-only read model (per-status counts,
// waves with per-wave counts, resolved group names) with bounded batch
// queries. The console renders progress straight from the list response and
// must not issue a detail request per visible row.
func (s *Store) enrichRolloutList(ctx context.Context, orgID string, rollouts []inventory.AgentRollout) error {
	if len(rollouts) == 0 {
		return nil
	}
	ids := make([]string, len(rollouts))
	groupIDs := make([]string, 0, len(rollouts))
	seenGroups := make(map[string]struct{}, len(rollouts))
	for i, r := range rollouts {
		ids[i] = r.ID
		for _, groupID := range r.Scope.GroupIDs {
			if !isUUIDText(groupID) {
				continue
			}
			if _, ok := seenGroups[groupID]; ok {
				continue
			}
			seenGroups[groupID] = struct{}{}
			groupIDs = append(groupIDs, groupID)
		}
	}

	counts, err := s.rolloutListTargetCounts(ctx, orgID, ids)
	if err != nil {
		return err
	}
	waves, err := s.rolloutListWaves(ctx, orgID, ids)
	if err != nil {
		return err
	}
	groups, err := s.rolloutGroupNames(ctx, orgID, groupIDs)
	if err != nil {
		return err
	}

	for i := range rollouts {
		rollouts[i].TargetCounts = counts[rollouts[i].ID]
		if rollouts[i].TargetCounts == nil {
			rollouts[i].TargetCounts = map[string]int{}
		}
		rollouts[i].Waves = waves[rollouts[i].ID]
		var names []string
		for _, groupID := range rollouts[i].Scope.GroupIDs {
			if name, ok := groups[groupID]; ok {
				names = append(names, name)
			}
		}
		rollouts[i].GroupNames = names
	}
	return nil
}

func (s *Store) rolloutListTargetCounts(ctx context.Context, orgID string, rolloutIDs []string) (map[string]map[string]int, error) {
	rows, err := s.pool.Query(ctx, `
SELECT t.rollout_id::text, t.status, count(*)
FROM agent_rollout_targets t
JOIN agent_rollouts r ON r.id = t.rollout_id
WHERE r.organization_id = $1 AND t.rollout_id = ANY($2::uuid[])
GROUP BY t.rollout_id, t.status`, orgID, rolloutIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]map[string]int, len(rolloutIDs))
	for rows.Next() {
		var rolloutID, status string
		var count int
		if err := rows.Scan(&rolloutID, &status, &count); err != nil {
			return nil, err
		}
		if out[rolloutID] == nil {
			out[rolloutID] = map[string]int{}
		}
		out[rolloutID][status] = count
	}
	return out, rows.Err()
}

func (s *Store) rolloutListWaves(ctx context.Context, orgID string, rolloutIDs []string) (map[string][]inventory.RolloutWave, error) {
	rows, err := s.pool.Query(ctx, `
SELECT w.rollout_id::text, w.id, w.seq, w.percent, w.status, w.started_at, w.completed_at,
       count(t.id),
       count(t.id) FILTER (WHERE t.status = 'verified'),
       count(t.id) FILTER (WHERE t.status = 'failed')
FROM agent_rollout_waves w
JOIN agent_rollouts r ON r.id = w.rollout_id
LEFT JOIN agent_rollout_targets t ON t.wave_id = w.id
WHERE r.organization_id = $1 AND w.rollout_id = ANY($2::uuid[])
GROUP BY w.rollout_id, w.id, w.seq, w.percent, w.status, w.started_at, w.completed_at
ORDER BY w.rollout_id, w.seq`, orgID, rolloutIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string][]inventory.RolloutWave, len(rolloutIDs))
	for rows.Next() {
		var wave inventory.RolloutWave
		var status string
		if err := rows.Scan(&wave.RolloutID, &wave.ID, &wave.Seq, &wave.Percent, &status,
			&wave.StartedAt, &wave.CompletedAt, &wave.TargetCount, &wave.VerifiedCount, &wave.FailedCount); err != nil {
			return nil, err
		}
		wave.Status = inventory.WaveStatus(status)
		out[wave.RolloutID] = append(out[wave.RolloutID], wave)
	}
	return out, rows.Err()
}

func (s *Store) rolloutGroupNames(ctx context.Context, orgID string, groupIDs []string) (map[string]string, error) {
	if len(groupIDs) == 0 {
		return map[string]string{}, nil
	}
	rows, err := s.pool.Query(ctx, `
SELECT id::text, name FROM endpoint_groups
WHERE organization_id = $1 AND id = ANY($2::uuid[])`, orgID, groupIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]string, len(groupIDs))
	for rows.Next() {
		var id, name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, err
		}
		out[id] = name
	}
	return out, rows.Err()
}
