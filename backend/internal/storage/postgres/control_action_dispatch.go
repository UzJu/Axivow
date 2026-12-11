package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// ResolveActionTarget resolves an endpoint/session/agent target to its owning
// endpoint. All lookups are organization-scoped; missing or cross-organization
// targets return runtime.ErrNotFound.
func (s *Store) ResolveActionTarget(ctx context.Context, orgID, targetType, targetID string) (runtime.ActionTarget, error) {
	switch targetType {
	case runtime.TargetTypeEndpoint:
		var id string
		err := s.pool.QueryRow(ctx, `
SELECT id::text FROM endpoints WHERE organization_id = $1 AND id::text = $2`, orgID, targetID).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			return runtime.ActionTarget{}, runtime.ErrNotFound
		}
		if err != nil {
			return runtime.ActionTarget{}, err
		}
		return runtime.ActionTarget{TargetType: runtime.TargetTypeEndpoint, TargetID: id, EndpointID: id}, nil
	case runtime.TargetTypeSession:
		session, err := s.GetAgentSession(ctx, orgID, targetID)
		if err != nil {
			return runtime.ActionTarget{}, err
		}
		return runtime.ActionTarget{
			TargetType:      runtime.TargetTypeSession,
			TargetID:        session.ID,
			EndpointID:      session.EndpointID,
			AgentProduct:    session.AgentProduct,
			NativeSessionID: session.NativeSessionID,
		}, nil
	case runtime.TargetTypeAgent:
		var installationID, endpointID string
		err := s.pool.QueryRow(ctx, `
SELECT installation_id, endpoint_id::text
FROM agent_installations
WHERE organization_id = $1 AND installation_id = $2
LIMIT 1`, orgID, targetID).Scan(&installationID, &endpointID)
		if err == nil {
			return runtime.ActionTarget{
				TargetType:     runtime.TargetTypeAgent,
				TargetID:       targetID,
				EndpointID:     endpointID,
				InstallationID: installationID,
			}, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return runtime.ActionTarget{}, err
		}
		// The caller may target a product-native agent instance instead of an
		// installation id. Resolve its endpoint from the most recent session and
		// attach the endpoint's current installation for authorization.
		var product string
		err = s.pool.QueryRow(ctx, `
SELECT endpoint_id::text, agent_product
FROM agent_sessions
WHERE organization_id = $1 AND agent_instance_id = $2
ORDER BY last_event_at DESC NULLS LAST, id DESC
LIMIT 1`, orgID, targetID).Scan(&endpointID, &product)
		if errors.Is(err, pgx.ErrNoRows) {
			return runtime.ActionTarget{}, runtime.ErrNotFound
		}
		if err != nil {
			return runtime.ActionTarget{}, err
		}
		resolved := runtime.ActionTarget{
			TargetType:   runtime.TargetTypeAgent,
			TargetID:     targetID,
			EndpointID:   endpointID,
			AgentProduct: product,
		}
		// An endpoint without a live installation can still be the target of an
		// agent process action; authorization then falls back to the supplied id.
		if err := s.pool.QueryRow(ctx, `
SELECT installation_id FROM agent_installations
WHERE organization_id = $1 AND endpoint_id::text = $2
ORDER BY created_at DESC LIMIT 1`, orgID, endpointID).Scan(&resolved.InstallationID); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return runtime.ActionTarget{}, err
		}
		return resolved, nil
	default:
		return runtime.ActionTarget{}, runtime.ErrNotFound
	}
}

// ListActionTargets expands endpoint_group/device_group membership into the
// organization's endpoints. Both target types refer to the same device group
// table; an unknown group returns runtime.ErrNotFound and an empty group returns
// an empty slice (the service rejects it explicitly).
func (s *Store) ListActionTargets(ctx context.Context, orgID, targetType, targetID string) ([]runtime.ActionTarget, error) {
	if targetType != runtime.TargetTypeEndpointGroup && targetType != runtime.TargetTypeDeviceGroup {
		return nil, runtime.ErrNotFound
	}
	var exists bool
	if err := s.pool.QueryRow(ctx, `
SELECT EXISTS (SELECT 1 FROM endpoint_groups WHERE organization_id = $1 AND id::text = $2)`,
		orgID, targetID).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		return nil, runtime.ErrNotFound
	}
	rows, err := s.pool.Query(ctx, `
SELECT e.id::text
FROM endpoint_groups g
JOIN endpoints e ON e.group_id = g.id
WHERE g.organization_id = $1 AND g.id::text = $2
ORDER BY e.id`, orgID, targetID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	targets := make([]runtime.ActionTarget, 0, 8)
	for rows.Next() {
		var endpointID string
		if err := rows.Scan(&endpointID); err != nil {
			return nil, err
		}
		targets = append(targets, runtime.ActionTarget{
			TargetType: runtime.TargetTypeEndpoint,
			TargetID:   endpointID,
			EndpointID: endpointID,
		})
	}
	return targets, rows.Err()
}

// CreateActionBatch writes the parent batch and every child action in one
// transaction. Children carry parent_batch_id and get their own idempotency
// key and state timeline. A duplicate child key aborts the
// whole transaction so a retried batch can never create a second batch row or
// a partial set of children.
func (s *Store) CreateActionBatch(ctx context.Context, orgID string, batch runtime.ActionBatch, actions []runtime.Action) (runtime.ActionBatch, []runtime.Action, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return runtime.ActionBatch{}, nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if err := tx.QueryRow(ctx, `
INSERT INTO control_action_batches
  (organization_id, action_type, target_type, target_count, status, created_by)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING id::text, created_at`,
		orgID, batch.ActionType, batch.TargetType, batch.TargetCount, batch.Status, batch.CreatedBy,
	).Scan(&batch.ID, &batch.CreatedAt); err != nil {
		return runtime.ActionBatch{}, nil, err
	}
	batch.OrganizationID = orgID

	ids := make([]string, 0, len(actions))
	for _, action := range actions {
		var id string
		err := tx.QueryRow(ctx, `
INSERT INTO control_actions
  (organization_id, type, target_type, target_id, status, reason, idempotency_key, parameters,
   intent_hash, expires_at, required_capability,
   created_by_actor_type, created_by_actor_id, parent_batch_id)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)
RETURNING id::text`,
			orgID, action.Type, action.TargetType, action.TargetID,
			string(runtime.CanonicalActionStatus(action.Status)), action.Reason,
			action.IdempotencyKey, actionParameters(action.Parameters), action.IntentHash,
			action.ExpiresAt, action.RequiredCapability, action.CreatedByActorType,
			action.CreatedByActorID, batch.ID,
		).Scan(&id)
		if err != nil {
			if isUniqueViolation(err) {
				return runtime.ActionBatch{}, nil, fmt.Errorf("重复的幂等键: %s", action.IdempotencyKey)
			}
			return runtime.ActionBatch{}, nil, err
		}
		if err := s.appendActionCreateAuditTx(ctx, tx, orgID, actionCreateAudit{
			ActionType:         action.Type,
			TargetType:         action.TargetType,
			TargetID:           action.TargetID,
			ActionID:           id,
			Status:             string(runtime.CanonicalActionStatus(action.Status)),
			Reason:             action.Reason,
			RequiredCapability: action.RequiredCapability,
			IntentHash:         action.IntentHash,
			ActorType:          action.CreatedByActorType,
			ActorID:            action.CreatedByActorID,
		}); err != nil {
			return runtime.ActionBatch{}, nil, err
		}
		ids = append(ids, id)
	}
	if err := tx.Commit(ctx); err != nil {
		return runtime.ActionBatch{}, nil, err
	}

	created := make([]runtime.Action, 0, len(ids))
	for _, id := range ids {
		action, err := s.GetAction(ctx, orgID, id)
		if err != nil {
			return runtime.ActionBatch{}, nil, err
		}
		created = append(created, action)
	}
	return batch, created, nil
}

// MarkActionDelivered performs a compare-and-set from a dispatchable state to
// dispatched. Legacy rows already in "sent"/"dispatched" or any terminal state
// are left untouched (idempotent no-op).
func (s *Store) MarkActionDelivered(ctx context.Context, orgID, actionID string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var targetType, targetID, status string
	var stateVersion int64
	err = tx.QueryRow(ctx, `
SELECT target_type, target_id, status, state_version
FROM control_actions
WHERE organization_id = $1 AND id = $2
FOR UPDATE`, orgID, actionID).Scan(&targetType, &targetID, &status, &stateVersion)
	if errors.Is(err, pgx.ErrNoRows) {
		return runtime.ErrNotFound
	}
	if err != nil {
		return err
	}
	if status != string(runtime.ActionRequested) && status != string(runtime.ActionApproved) &&
		status != string(runtime.ActionAuthorized) {
		// Already dispatched/terminal: delivery marking is idempotent.
		return tx.Commit(ctx)
	}
	newVersion := stateVersion + 1
	if _, err := tx.Exec(ctx, `
UPDATE control_actions
SET status = 'dispatched',
    delivered_at = COALESCE(delivered_at, now()),
    state_version = $3,
    updated_at = now()
WHERE organization_id = $1 AND id = $2
  AND status IN ('requested', 'approved', 'authorized')`, orgID, actionID, newVersion); err != nil {
		return err
	}
	var seq int64
	if err := tx.QueryRow(ctx, `
SELECT COALESCE(MAX(seq), 0) + 1 FROM control_action_events WHERE action_id = $1`, actionID).Scan(&seq); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
INSERT INTO control_action_events
  (organization_id, action_id, seq, event_type, from_status, to_status, actor_type, actor_id, reason, payload)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`,
		orgID, actionID, seq, runtime.ActionEventStatusTransition, status,
		string(runtime.ActionDispatched), "system", "", "delivered", "{}"); err != nil {
		return err
	}
	if err := s.appendActionTransitionAuditTx(ctx, tx, orgID, actionTransitionAudit{
		TargetType: targetType, TargetID: targetID, ActionID: actionID,
		Source: "system", ActorType: "system", Reason: "delivered",
		FromStatus: status, ToStatus: string(runtime.ActionDispatched), StateVersion: newVersion,
	}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// actionParameters serializes scrubbed command parameters. Nil is stored as an
// empty object so every action row has a stable shape.
func actionParameters(values map[string]string) []byte {
	if len(values) == 0 {
		return []byte("{}")
	}
	data, err := json.Marshal(values)
	if err != nil {
		return []byte("{}")
	}
	return data
}
