package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/UzJu/Axivow/backend/internal/runtime"
	"github.com/jackc/pgx/v5"
)

// BindUninstallDispatch pins the installation before the signed frame can leave.
// A retry can target that same installation only. This does not mark delivery.
func (s *Store) BindUninstallDispatch(ctx context.Context, org, action, endpoint, installation string) (bool, error) {
	tag, err := s.pool.Exec(ctx, `
UPDATE control_actions c SET uninstall_installation_id = $4
WHERE c.organization_id = $1 AND c.id = $2 AND c.target_type = 'endpoint' AND c.target_id = $3
 AND c.type = 'uninstall' AND c.status IN ('approved','authorized') AND c.approval_grant_id IS NOT NULL
 AND (c.uninstall_installation_id IS NULL OR c.uninstall_installation_id = $4)
 AND EXISTS (SELECT 1 FROM agent_installations a WHERE a.organization_id = $1 AND a.endpoint_id::text = $3
 AND a.installation_id = $4 AND a.token_hash IS NOT NULL)`, org, action, endpoint, installation)
	return tag.RowsAffected() == 1, err
}

func (s *Store) UninstallDispatchMatches(ctx context.Context, org, action, installation string) (bool, error) {
	var bound bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM control_actions
WHERE organization_id = $1 AND id = $2 AND type = 'uninstall' AND uninstall_installation_id = $3)`, org, action, installation).Scan(&bound)
	return bound, err
}

const uninstallTargetSQL = `SELECT c.id::text, c.target_id, c.uninstall_installation_id, e.os, c.delivered_at, c.state_version
FROM control_actions c JOIN endpoints e ON e.id::text = c.target_id AND e.organization_id = c.organization_id
WHERE c.organization_id = $1 AND c.id::text = $2 AND c.target_id = $3 AND c.type = 'uninstall'
 AND c.target_type = 'endpoint' AND c.delivered_at IS NOT NULL AND c.uninstall_installation_id IS NOT NULL`

func scanUninstallTarget(row pgx.Row) (runtime.UninstallVerificationTarget, error) {
	var t runtime.UninstallVerificationTarget
	err := row.Scan(&t.ActionID, &t.EndpointID, &t.InstallationID, &t.OS, &t.DeliveredAt, &t.StateVersion)
	if errors.Is(err, pgx.ErrNoRows) {
		return t, runtime.ErrNotFound
	}
	return t, err
}

func (s *Store) GetUninstallVerificationTarget(ctx context.Context, org, action, endpoint string) (runtime.UninstallVerificationTarget, error) {
	return scanUninstallTarget(s.pool.QueryRow(ctx, uninstallTargetSQL, org, action, endpoint))
}

// Called after locking the action. A competing result changes state_version,
// so the evidence must be collected against a fresh target before retrying.
func verifyUninstallTx(ctx context.Context, tx pgx.Tx, org, action, endpoint string, data []byte) error {
	var v runtime.UninstallVerification
	if json.Unmarshal(data, &v) != nil || !v.ValidAt(time.Now()) {
		return runtime.ErrInvalidActionTransition
	}
	target, err := scanUninstallTarget(tx.QueryRow(ctx, uninstallTargetSQL+` FOR UPDATE OF e`, org, action, endpoint))
	if err != nil {
		return err
	}
	if v.ActionID != target.ActionID || v.EndpointID != target.EndpointID || v.InstallationID != target.InstallationID || v.OS != target.OS ||
		!v.DeliveredAt.Equal(target.DeliveredAt) || v.StateVersion != target.StateVersion {
		return runtime.ErrActionStateConflict
	}
	tag, err := tx.Exec(ctx, `UPDATE agent_installations SET token_hash = NULL
WHERE organization_id = $1 AND endpoint_id::text = $2 AND installation_id = $3`, org, endpoint, target.InstallationID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return runtime.ErrActionStateConflict
	}
	// A concurrent or replacement installation is outside the observation.
	_, err = tx.Exec(ctx, `UPDATE endpoints SET status = 'uninstalled'
WHERE organization_id = $1 AND id::text = $2 AND status <> 'revoked'
AND NOT EXISTS (SELECT 1 FROM agent_installations WHERE organization_id = $1 AND endpoint_id::text = $2 AND token_hash IS NOT NULL)`, org, endpoint)
	return err
}
