package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/UzJu/Axivow/backend/internal/audit"
	"github.com/UzJu/Axivow/backend/internal/runtime"
	"github.com/jackc/pgx/v5"
)

// BindUninstallDispatch pins the authenticated stream identity before send.
// Retries cannot replace either the installation or the credential.
func (s *Store) BindUninstallDispatch(ctx context.Context, org, action, endpoint, installation, tokenHash string) (bool, error) {
	if tokenHash == "" {
		return false, nil
	}
	tag, err := s.pool.Exec(ctx, `
UPDATE control_actions c SET uninstall_installation_id = $4, uninstall_token_hash = $5
WHERE c.organization_id = $1 AND c.id = $2 AND c.target_type = 'endpoint' AND c.target_id = $3
 AND c.type = 'uninstall' AND c.status IN ('approved','authorized') AND c.approval_grant_id IS NOT NULL
 AND (c.uninstall_installation_id IS NULL OR c.uninstall_installation_id = $4)
 AND (c.uninstall_token_hash IS NULL OR c.uninstall_token_hash = $5)
 AND EXISTS (SELECT 1 FROM agent_installations a WHERE a.organization_id = $1 AND a.endpoint_id::text = $3
 AND a.installation_id = $4 AND a.token_hash = $5)`, org, action, endpoint, installation, tokenHash)
	return tag.RowsAffected() == 1, err
}

func (s *Store) UninstallDispatchMatches(ctx context.Context, org, action, installation, tokenHash string) (bool, error) {
	var bound bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM control_actions
WHERE organization_id = $1 AND id = $2 AND type = 'uninstall' AND uninstall_installation_id = $3
AND (uninstall_token_hash IS NULL OR uninstall_token_hash = $4))`, org, action, installation, tokenHash).Scan(&bound)
	return bound, err
}

const uninstallTargetSQL = `SELECT c.id::text, c.target_id, c.uninstall_installation_id, e.os, c.delivered_at, c.state_version,
 c.status, COALESCE(c.uninstall_token_hash, ''), a.last_heartbeat_at,
 CASE WHEN c.uninstall_token_hash IS NULL OR a.installation_id IS NULL THEN 'unavailable'
      WHEN a.token_hash IS NULL THEN 'revoked'
      WHEN a.token_hash = c.uninstall_token_hash THEN 'active'
      ELSE 'replaced' END
FROM control_actions c JOIN endpoints e ON e.id::text = c.target_id AND e.organization_id = c.organization_id
LEFT JOIN agent_installations a ON a.installation_id = c.uninstall_installation_id
 AND a.organization_id = c.organization_id AND a.endpoint_id = e.id
WHERE c.organization_id = $1 AND c.id::text = $2 AND c.target_id = $3 AND c.type = 'uninstall'
 AND c.target_type = 'endpoint' AND c.delivered_at IS NOT NULL AND c.uninstall_installation_id IS NOT NULL`

type uninstallDispatch struct {
	runtime.UninstallReportTarget
	status    string
	tokenHash string
}

func scanUninstallTarget(row pgx.Row) (uninstallDispatch, error) {
	var t uninstallDispatch
	err := row.Scan(&t.ActionID, &t.EndpointID, &t.InstallationID, &t.OS, &t.DeliveredAt, &t.StateVersion,
		&t.status, &t.tokenHash, &t.LastHeartbeatAt, &t.CredentialState)
	if errors.Is(err, pgx.ErrNoRows) {
		return t, runtime.ErrNotFound
	}
	return t, err
}

func (s *Store) GetUninstallVerificationTarget(ctx context.Context, org, action, endpoint string) (runtime.UninstallReportTarget, error) {
	dispatch, err := scanUninstallTarget(s.pool.QueryRow(ctx, uninstallTargetSQL, org, action, endpoint))
	return dispatch.UninstallReportTarget, err
}

func (s *Store) RecordUninstallOperatorReport(ctx context.Context, org, actor, action, endpoint string, report runtime.UninstallVerification) error {
	if actor == "" || report.ActionID != action || report.EndpointID != endpoint {
		return runtime.ErrInvalidActionTransition
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	target, err := scanUninstallTarget(tx.QueryRow(ctx, uninstallTargetSQL+` FOR UPDATE OF c`, org, action, endpoint))
	if err != nil {
		return err
	}
	if report.InstallationID != target.InstallationID || report.OS != target.OS || !report.DeliveredAt.Equal(target.DeliveredAt) {
		return runtime.ErrActionStateConflict
	}
	payload := map[string]any{"source": "operator_report", "installation_id": target.InstallationID, "report": report}
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	// An identical retry after a lost response is read-only, even if the action
	// has advanced in the meantime. A different stale observation is rejected.
	var alreadyRecorded bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM control_action_events WHERE organization_id = $1 AND action_id = $2
 AND event_type = $3 AND actor_type = 'user' AND actor_id = $4 AND payload = $5::jsonb)`,
		org, action, runtime.UninstallOperatorReportEvent, actor, string(raw)).Scan(&alreadyRecorded); err != nil {
		return err
	}
	if alreadyRecorded {
		return nil
	}
	if report.StateVersion != target.StateVersion || !report.ValidAt(time.Now()) {
		return runtime.ErrActionStateConflict
	}
	if err := s.appendUninstallOperatorEvent(ctx, tx, org, actor, target, runtime.UninstallOperatorReportEvent,
		"endpoint.uninstall_operator_report", "recorded", payload, raw); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Store) RevokeUninstallCredential(ctx context.Context, org, actor, action, endpoint, installation string) (string, error) {
	if actor == "" || installation == "" {
		return "", runtime.ErrInvalidActionTransition
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)
	target, err := scanUninstallTarget(tx.QueryRow(ctx, uninstallTargetSQL+` FOR UPDATE OF c`, org, action, endpoint))
	if err != nil {
		return "", err
	}
	if installation != target.InstallationID || target.tokenHash == "" {
		return "", runtime.ErrActionStateConflict
	}
	// Compare-and-set on the actual token pins revocation even if another
	// installation is attached or this installation's credential is replaced.
	tag, err := tx.Exec(ctx, `UPDATE agent_installations SET token_hash = NULL
WHERE organization_id = $1 AND endpoint_id::text = $2 AND installation_id = $3 AND token_hash = $4`,
		org, endpoint, installation, target.tokenHash)
	if err != nil {
		return "", err
	}
	if tag.RowsAffected() == 0 {
		var revoked bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM agent_installations WHERE organization_id = $1
   AND endpoint_id::text = $2 AND installation_id = $3 AND token_hash IS NULL)`, org, endpoint, installation).Scan(&revoked); err != nil {
			return "", err
		}
		if revoked {
			return "already_revoked", nil
		}
		return "", runtime.ErrActionStateConflict
	}
	payload := map[string]any{"source": "operator_credential_revocation", "installation_id": installation}
	raw, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	if err := s.appendUninstallOperatorEvent(ctx, tx, org, actor, target, runtime.UninstallCredentialRevokedEvent,
		"endpoint.uninstall_credential_revoke", "revoked", payload, raw); err != nil {
		return "", err
	}
	if err := tx.Commit(ctx); err != nil {
		return "", err
	}
	return "revoked", nil
}

// Callers lock the action row. The timeline and security ledger commit together.
func (s *Store) appendUninstallOperatorEvent(ctx context.Context, tx pgx.Tx, org, actor string, target uninstallDispatch,
	eventType, auditAction, outcome string, payload map[string]any, raw []byte) error {
	if _, err := tx.Exec(ctx, `INSERT INTO control_action_events (organization_id, action_id, seq, event_type,
  from_status, to_status, actor_type, actor_id, reason, payload)
 SELECT $1, $2, COALESCE(MAX(seq),0)+1, $3, $4, $4, 'user', $5, $6, $7::jsonb
 FROM control_action_events WHERE action_id = $2`,
		org, target.ActionID, eventType, target.status, actor, outcome, string(raw)); err != nil {
		return err
	}
	return s.appendSecurityAuditTx(ctx, tx, org, audit.Entry{Source: audit.SourceHTTP, ActorType: "user", ActorID: actor,
		Action: auditAction, ActionVersion: controlActionAuditVersion, TargetType: "endpoint", TargetID: target.EndpointID,
		CommandID: target.ActionID, Outcome: outcome}, payload, map[string]struct{}{"source": {}, "installation_id": {}, "report": {}})
}
