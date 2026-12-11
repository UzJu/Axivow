package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

// rowQuerier is satisfied by both the pool and a transaction, so enrollment
// consumption can run inside the caller's transaction.
type rowQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func (s *Store) CreateEndpoint(ctx context.Context, orgID string, e inventory.Endpoint) (inventory.Endpoint, error) {
	var out inventory.Endpoint
	err := s.pool.QueryRow(ctx, `
INSERT INTO endpoints (organization_id, hostname, os, architecture, group_id, status)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING id, organization_id, hostname, os, architecture, group_id, status,
          policy_version, spool_depth, last_heartbeat_at, last_seen_at, created_at`,
		orgID, e.Hostname, e.OS, e.Architecture, e.GroupID, string(e.Status),
	).Scan(
		&out.ID, &out.OrganizationID, &out.Hostname, &out.OS, &out.Architecture, &out.GroupID,
		&out.Status, &out.PolicyVersion, &out.SpoolDepth, &out.LastHeartbeatAt, &out.LastSeenAt, &out.CreatedAt,
	)
	if err != nil {
		return inventory.Endpoint{}, err
	}
	out.Capabilities = []inventory.Capability{}
	return out, nil
}

// EnrollAgent atomically consumes a single-use enrollment code and creates the
// endpoint plus its installation. Only the SHA-256 of the Agent token is
// written; the raw token never reaches the database.
func (s *Store) EnrollAgent(ctx context.Context, orgID, codeHash string, in inventory.AgentEnrollment) (inventory.Endpoint, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return inventory.Endpoint{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	tok, err := consumeEnrollmentToken(ctx, tx, orgID, codeHash, in.OS)
	if err != nil {
		return inventory.Endpoint{}, err
	}

	var out inventory.Endpoint
	var existingEndpointID string
	lookupErr := tx.QueryRow(ctx, `
SELECT endpoint_id FROM agent_installations
WHERE organization_id = $1 AND installation_id = $2`, orgID, in.InstallationID).Scan(&existingEndpointID)
	switch {
	case lookupErr == nil:
		// 重装复用同一台设备：更新 endpoint 信息并换发新的设备令牌，
		// 不新增设备记录。凭证携带部门时覆盖归属；组织级凭证保留原部门。
		err = tx.QueryRow(ctx, `
UPDATE endpoints
SET hostname = $1, os = $2, architecture = $3, status = $4, last_seen_at = now(),
    group_id = COALESCE($7::uuid, group_id)
WHERE organization_id = $5 AND id = $6
RETURNING id, organization_id, hostname, os, architecture, group_id, status,
          policy_version, spool_depth, last_heartbeat_at, last_seen_at, created_at`,
			in.Hostname, in.OS, in.Architecture, string(inventory.EndpointRegistered),
			orgID, existingEndpointID, tok.DeviceGroupID,
		).Scan(
			&out.ID, &out.OrganizationID, &out.Hostname, &out.OS, &out.Architecture, &out.GroupID,
			&out.Status, &out.PolicyVersion, &out.SpoolDepth, &out.LastHeartbeatAt, &out.LastSeenAt, &out.CreatedAt,
		)
		if err != nil {
			return inventory.Endpoint{}, err
		}
		if _, err := tx.Exec(ctx, `
UPDATE agent_installations
SET agent_version = $1, token_hash = $2, last_seen_at = now()
WHERE organization_id = $3 AND installation_id = $4`,
			in.AgentVersion, in.TokenHash, orgID, in.InstallationID); err != nil {
			return inventory.Endpoint{}, err
		}
	case errors.Is(lookupErr, pgx.ErrNoRows):
		err = tx.QueryRow(ctx, `
INSERT INTO endpoints (organization_id, hostname, os, architecture, group_id, status)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING id, organization_id, hostname, os, architecture, group_id, status,
          policy_version, spool_depth, last_heartbeat_at, last_seen_at, created_at`,
			orgID, in.Hostname, in.OS, in.Architecture, tok.DeviceGroupID, string(inventory.EndpointRegistered),
		).Scan(
			&out.ID, &out.OrganizationID, &out.Hostname, &out.OS, &out.Architecture, &out.GroupID,
			&out.Status, &out.PolicyVersion, &out.SpoolDepth, &out.LastHeartbeatAt, &out.LastSeenAt, &out.CreatedAt,
		)
		if err != nil {
			return inventory.Endpoint{}, err
		}

		if _, err := tx.Exec(ctx, `
INSERT INTO agent_installations (organization_id, endpoint_id, installation_id, agent_version, token_hash)
VALUES ($1, $2, $3, $4, $5)`,
			orgID, out.ID, in.InstallationID, in.AgentVersion, in.TokenHash,
		); err != nil {
			return inventory.Endpoint{}, err
		}
	default:
		return inventory.Endpoint{}, lookupErr
	}

	if err := tx.Commit(ctx); err != nil {
		return inventory.Endpoint{}, err
	}
	out.Capabilities = []inventory.Capability{}
	return out, nil
}

// SetEndpointStatus updates the endpoint lifecycle state. Revoking or
// uninstalling an endpoint also clears its installation token hashes so the
// Bearer token stops authenticating immediately.
func (s *Store) SetEndpointStatus(ctx context.Context, orgID, endpointID string, status inventory.EndpointStatus) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	tag, err := tx.Exec(ctx,
		`UPDATE endpoints SET status = $1 WHERE organization_id = $2 AND id = $3`,
		string(status), orgID, endpointID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return inventory.ErrNotFound
	}
	if status == inventory.EndpointRevoked || status == inventory.EndpointUninstalled {
		if _, err := tx.Exec(ctx, `
UPDATE agent_installations SET token_hash = NULL
WHERE organization_id = $1 AND endpoint_id = $2`,
			orgID, endpointID); err != nil {
			return err
		}
		if err := skipRolloutTargetsOfLostEndpoint(ctx, tx, endpointID, status); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// skipRolloutTargetsOfLostEndpoint 在端点撤销/卸载的同一事务里收敛它的非终态
// 升级 target。端点此后无法认证、不会再回报结果，留任 pending/offered 或已开始
// 执行的状态会让当前波永远无法结束（Promote 报 unfinished targets），并在部分
// 唯一索引上长期占用端点。error_code 保留终止原因，终态 target 不动。
func skipRolloutTargetsOfLostEndpoint(ctx context.Context, tx pgx.Tx, endpointID string, status inventory.EndpointStatus) error {
	code, detail := "endpoint_revoked", "端点已撤销，未完成的升级目标不再执行"
	if status == inventory.EndpointUninstalled {
		code, detail = "endpoint_uninstalled", "端点已卸载，未完成的升级目标不再执行"
	}
	_, err := tx.Exec(ctx, `
UPDATE agent_rollout_targets
SET status = 'skipped', error_code = $2, error_detail = $3, updated_at = now()
WHERE endpoint_id = $1
  AND status NOT IN ('verified', 'failed', 'rolled_back', 'skipped')`,
		endpointID, code, detail)
	return err
}

func (s *Store) GetAgentInstallation(ctx context.Context, installationID string) (inventory.AgentInstallation, error) {
	var a inventory.AgentInstallation
	err := s.pool.QueryRow(ctx, `
SELECT organization_id, endpoint_id, agent_version
FROM agent_installations WHERE installation_id = $1`, installationID).Scan(&a.OrganizationID, &a.EndpointID, &a.AgentVersion)
	if errors.Is(err, pgx.ErrNoRows) {
		return inventory.AgentInstallation{}, inventory.ErrNotFound
	}
	a.InstallationID = installationID
	return a, err
}

func (s *Store) TouchEndpoint(ctx context.Context, orgID, endpointID string, status inventory.EndpointStatus, agentVersion string) error {
	if _, err := s.pool.Exec(ctx, `
UPDATE endpoints SET status = $1, last_heartbeat_at = now(), last_seen_at = now()
WHERE organization_id = $2 AND id = $3`,
		string(status), orgID, endpointID); err != nil {
		return err
	}
	if agentVersion != "" {
		_, err := s.pool.Exec(ctx, `
UPDATE agent_installations SET agent_version = $1, last_seen_at = now() WHERE endpoint_id = $2`,
			agentVersion, endpointID)
		return err
	}
	return nil
}

func (s *Store) CreateEnrollmentToken(ctx context.Context, orgID, tokenHash, os string, groupID *string, expiresAt time.Time, createdBy string) (string, error) {
	var id string
	err := s.pool.QueryRow(ctx, `
INSERT INTO enrollment_tokens (organization_id, token_hash, os, device_group_id, expires_at, max_uses, created_by)
VALUES ($1, $2, $3, $4, $5, 1, $6)
RETURNING id`,
		orgID, tokenHash, os, groupID, expiresAt, createdBy).Scan(&id)
	return id, err
}

// ConsumeEnrollmentToken atomically consumes a single-use token. The
// single-row UPDATE is atomic, so concurrent consumers cannot both succeed.
func (s *Store) ConsumeEnrollmentToken(ctx context.Context, orgID, tokenHash string) (inventory.EnrollmentToken, error) {
	return consumeEnrollmentToken(ctx, s.pool, orgID, tokenHash, "")
}

// consumeEnrollmentToken atomically consumes a single-use token. A non-empty
// enrolling OS must match a token bound to an OS; tokens created without an OS
// stay platform-agnostic.
func consumeEnrollmentToken(ctx context.Context, q rowQuerier, orgID, tokenHash, osName string) (inventory.EnrollmentToken, error) {
	var tok inventory.EnrollmentToken
	err := q.QueryRow(ctx, `
UPDATE enrollment_tokens
SET use_count = use_count + 1, consumed_at = now(), last_used_at = now()
WHERE token_hash = $1 AND organization_id = $2
  AND ($3 = '' OR os = '' OR os = $3)
  AND revoked_at IS NULL AND expires_at > now()
  AND (max_uses = 0 OR use_count < max_uses)
RETURNING id, organization_id, token_hash, os, device_group_id, expires_at,
          max_uses, use_count, consumed_at, created_by, revoked_at, created_at`,
		tokenHash, orgID, osName,
	).Scan(
		&tok.ID, &tok.OrganizationID, &tok.TokenHash, &tok.OS, &tok.DeviceGroupID, &tok.ExpiresAt,
		&tok.MaxUses, &tok.UseCount, &tok.ConsumedAt, &tok.CreatedBy, &tok.RevokedAt, &tok.CreatedAt,
	)
	if err == nil {
		return tok, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return inventory.EnrollmentToken{}, err
	}

	// Classify the failure reason.
	var tokenOS string
	var expiresAt time.Time
	var useCount, maxUses int
	var revokedAt *time.Time
	err = q.QueryRow(ctx, `
SELECT os, expires_at, use_count, max_uses, revoked_at
FROM enrollment_tokens WHERE token_hash = $1 AND organization_id = $2`,
		tokenHash, orgID).Scan(&tokenOS, &expiresAt, &useCount, &maxUses, &revokedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return inventory.EnrollmentToken{}, inventory.ErrNotFound
	}
	if err != nil {
		return inventory.EnrollmentToken{}, err
	}
	if revokedAt != nil {
		return inventory.EnrollmentToken{}, inventory.ErrNotFound
	}
	if time.Now().After(expiresAt) {
		return inventory.EnrollmentToken{}, inventory.ErrEnrollmentTokenExpired
	}
	if (maxUses == 0 || useCount < maxUses) && osName != "" && tokenOS != "" && tokenOS != osName {
		return inventory.EnrollmentToken{}, inventory.ErrEnrollmentTokenOSMismatch
	}
	return inventory.EnrollmentToken{}, inventory.ErrEnrollmentTokenConsumed
}

// GetAgentInstallationByToken binds a presented Bearer token's SHA-256 hash to
// a live endpoint. Revoked or uninstalled endpoints are rejected, so clearing
// token_hash on revoke invalidates the token immediately.
func (s *Store) GetAgentInstallationByToken(ctx context.Context, tokenHash string) (inventory.AgentInstallation, error) {
	var a inventory.AgentInstallation
	err := s.pool.QueryRow(ctx, `
SELECT a.organization_id, a.endpoint_id, a.installation_id, a.agent_version
FROM agent_installations a
JOIN endpoints e ON e.id = a.endpoint_id AND e.organization_id = a.organization_id
WHERE a.token_hash = $1 AND e.status NOT IN ('revoked', 'uninstalled')`, tokenHash,
	).Scan(&a.OrganizationID, &a.EndpointID, &a.InstallationID, &a.AgentVersion)
	if errors.Is(err, pgx.ErrNoRows) {
		return inventory.AgentInstallation{}, inventory.ErrNotFound
	}
	return a, err
}
