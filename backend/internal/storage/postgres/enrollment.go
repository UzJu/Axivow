package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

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

func (s *Store) CreateAgentInstallation(ctx context.Context, orgID, endpointID, installationID, agentVersion, certSerial string) error {
	_, err := s.pool.Exec(ctx, `
INSERT INTO agent_installations (organization_id, endpoint_id, installation_id, agent_version, cert_serial)
VALUES ($1, $2, $3, $4, $5)`,
		orgID, endpointID, installationID, agentVersion, certSerial)
	return err
}

func (s *Store) SetEndpointStatus(ctx context.Context, orgID, endpointID string, status inventory.EndpointStatus) error {
	tag, err := s.pool.Exec(ctx,
		`UPDATE endpoints SET status = $1 WHERE organization_id = $2 AND id = $3`,
		string(status), orgID, endpointID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return inventory.ErrNotFound
	}
	return nil
}

func (s *Store) GetAgentInstallation(ctx context.Context, installationID string) (inventory.AgentInstallation, error) {
	var a inventory.AgentInstallation
	err := s.pool.QueryRow(ctx, `
SELECT organization_id, endpoint_id, agent_version
FROM agent_installations WHERE installation_id = $1`, installationID).Scan(&a.OrganizationID, &a.EndpointID, &a.AgentVersion)
	if errors.Is(err, pgx.ErrNoRows) {
		return inventory.AgentInstallation{}, inventory.ErrNotFound
	}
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
	var tok inventory.EnrollmentToken
	err := s.pool.QueryRow(ctx, `
UPDATE enrollment_tokens
SET use_count = use_count + 1, consumed_at = now()
WHERE token_hash = $1 AND organization_id = $2
  AND revoked_at IS NULL AND expires_at > now() AND use_count < max_uses
RETURNING id, organization_id, token_hash, os, device_group_id, expires_at,
          max_uses, use_count, consumed_at, created_by, revoked_at, created_at`,
		tokenHash, orgID,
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
	var expiresAt time.Time
	var useCount, maxUses int
	var revokedAt *time.Time
	err = s.pool.QueryRow(ctx, `
SELECT expires_at, use_count, max_uses, revoked_at
FROM enrollment_tokens WHERE token_hash = $1 AND organization_id = $2`,
		tokenHash, orgID).Scan(&expiresAt, &useCount, &maxUses, &revokedAt)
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
	return inventory.EnrollmentToken{}, inventory.ErrEnrollmentTokenConsumed
}

// GetAgentInstallationByCertificate binds a verified TLS certificate to a live endpoint.
func (s *Store) GetAgentInstallationByCertificate(ctx context.Context, serial string) (inventory.AgentInstallation, error) {
	var a inventory.AgentInstallation
	err := s.pool.QueryRow(ctx, `SELECT a.organization_id, a.endpoint_id, a.installation_id, a.agent_version, a.cert_serial
 FROM agent_installations a JOIN endpoints e ON e.id = a.endpoint_id AND e.organization_id = a.organization_id
 WHERE a.cert_serial = $1 AND e.status NOT IN ('revoked', 'uninstalled')`, serial).Scan(&a.OrganizationID, &a.EndpointID, &a.InstallationID, &a.AgentVersion, &a.CertSerial)
	if errors.Is(err, pgx.ErrNoRows) {
		return inventory.AgentInstallation{}, inventory.ErrNotFound
	}
	return a, err
}

// UpdateInstallationCertificate records a renewed client certificate serial so
// only the newest certificate authenticates the installation.
func (s *Store) UpdateInstallationCertificate(ctx context.Context, installationID, newSerial string) error {
	tag, err := s.pool.Exec(ctx,
		`UPDATE agent_installations SET cert_serial = $1 WHERE installation_id = $2`,
		newSerial, installationID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return inventory.ErrNotFound
	}
	return nil
}
