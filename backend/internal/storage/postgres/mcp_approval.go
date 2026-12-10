package postgres

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

var _ inventory.RuntimeToolStore = (*Store)(nil)

// Bounds for metadata copied from endpoint observations into
// runtime_tool_definitions. Hashes are identity values: an over-long hash is
// dropped instead of truncated so two different hashes can never collide.
const (
	mcpToolHashMaxLen  = 128
	mcpToolNameMaxLen  = 256
	mcpToolScopeMaxLen = 256
)

type runtimeToolHashRow struct {
	AssetID         string
	Server          string
	Tool            string
	Scope           string
	ContentHash     string
	SourceHash      string
	DescriptionHash string
	SchemaHash      string
	FirstSeenAt     time.Time
	LastSeenAt      time.Time
}

const runtimeToolDefinitionColumns = `asset_id::text, server, tool, scope, content_hash, source_hash,
       description_hash, schema_hash, first_seen_at, last_seen_at,
       approved_hash, approved_hash_kind, drift_status`

const runtimeToolDefinitionUpsert = `
INSERT INTO runtime_tool_definitions (
    organization_id, asset_id, server, tool, scope, content_hash, source_hash,
    description_hash, schema_hash, first_seen_at, last_seen_at,
    approved_hash, approved_hash_kind, drift_status)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)
ON CONFLICT (organization_id, asset_id, server, tool, scope) DO UPDATE SET
    content_hash = EXCLUDED.content_hash,
    source_hash = EXCLUDED.source_hash,
    description_hash = EXCLUDED.description_hash,
    schema_hash = EXCLUDED.schema_hash,
    first_seen_at = LEAST(runtime_tool_definitions.first_seen_at, EXCLUDED.first_seen_at),
    last_seen_at = GREATEST(runtime_tool_definitions.last_seen_at, EXCLUDED.last_seen_at),
    approved_hash = EXCLUDED.approved_hash,
    approved_hash_kind = EXCLUDED.approved_hash_kind,
    drift_status = EXCLUDED.drift_status,
    updated_at = now()`

// RefreshRuntimeToolDefinitions re-derives the runtime tool definition rows
// from current MCP tool observations and recalculates approval/drift status.
// The refresh is idempotent and only stores hashes and bounded metadata; tool
// descriptions and input schemas are never read into the Backend.
func (s *Store) RefreshRuntimeToolDefinitions(ctx context.Context, orgID string) (int64, error) {
	rows, err := s.listRuntimeToolObservationHashes(ctx, orgID)
	if err != nil {
		return 0, err
	}
	if len(rows) == 0 {
		return 0, nil
	}
	assetIDs := make([]string, 0, len(rows))
	seen := make(map[string]struct{}, len(rows))
	for _, row := range rows {
		if _, ok := seen[row.AssetID]; ok {
			continue
		}
		seen[row.AssetID] = struct{}{}
		assetIDs = append(assetIDs, row.AssetID)
	}
	approvals, err := s.loadApprovedHashes(ctx, orgID, assetIDs)
	if err != nil {
		return 0, err
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)

	batch := &pgx.Batch{}
	queued := 0
	for _, row := range rows {
		if row.Tool == "" {
			// Without a tool name the row cannot be approved or matched; the
			// coverage gap is reported by the MCP risk rules instead.
			continue
		}
		status, approvedHash, approvedKind := inventory.ClassifyMCPToolDefinition(
			row.ContentHash, row.SourceHash, approvals[row.AssetID])
		batch.Queue(runtimeToolDefinitionUpsert,
			orgID, row.AssetID,
			truncateMCPMetadata(row.Server, mcpToolNameMaxLen),
			truncateMCPMetadata(row.Tool, mcpToolNameMaxLen),
			truncateMCPMetadata(row.Scope, mcpToolScopeMaxLen),
			row.ContentHash, row.SourceHash, row.DescriptionHash, row.SchemaHash,
			row.FirstSeenAt, row.LastSeenAt,
			approvedHash, approvedKind, status)
		queued++
	}
	if queued == 0 {
		return 0, nil
	}
	results := tx.SendBatch(ctx, batch)
	for i := 0; i < queued; i++ {
		if _, err := results.Exec(); err != nil {
			_ = results.Close()
			return 0, err
		}
	}
	if err := results.Close(); err != nil {
		return 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return int64(queued), nil
}

// listRuntimeToolObservationHashes aggregates current observations per
// (asset, server, tool, scope), preferring the newest version hash. The shape
// mirrors ListMCPTools so the approval view and the catalogue agree.
func (s *Store) listRuntimeToolObservationHashes(ctx context.Context, orgID string) ([]runtimeToolHashRow, error) {
	const q = `
WITH current_obs AS (
  SELECT o.id AS obs_id,
         o.asset_id::text AS asset_id,
         COALESCE(NULLIF(o.metadata->>'server', ''), '') AS server,
         COALESCE(NULLIF(o.metadata->>'tool', ''), '') AS tool,
         COALESCE(NULLIF(o.metadata->>'scope', ''), NULLIF(o.source_scope, ''), '') AS scope,
         COALESCE(v.content_hash, '') AS content_hash,
         COALESCE(v.source_hash, '') AS source_hash,
         COALESCE(NULLIF(o.metadata->>'hash', ''), '') AS description_hash,
         COALESCE(NULLIF(o.metadata->>'schema_hash', ''), '') AS schema_hash,
         o.first_seen_at, o.last_seen_at
  FROM endpoint_asset_observations o
  JOIN assets a ON a.id = o.asset_id AND a.organization_id = o.organization_id
  LEFT JOIN asset_versions v ON v.id = o.asset_version_id AND v.organization_id = o.organization_id
  WHERE o.organization_id = $1 AND a.asset_type = 'mcp_tool'
    AND o.state = 'observed'
    AND (o.permission_state = 'observed' OR o.permission_state = '')
)
SELECT asset_id, server, tool, scope,
       COALESCE((array_agg(content_hash ORDER BY last_seen_at DESC, obs_id DESC)
                 FILTER (WHERE content_hash <> ''))[1], '') AS content_hash,
       COALESCE((array_agg(source_hash ORDER BY last_seen_at DESC, obs_id DESC)
                 FILTER (WHERE source_hash <> ''))[1], '') AS source_hash,
       COALESCE((array_agg(description_hash ORDER BY last_seen_at DESC, obs_id DESC)
                 FILTER (WHERE description_hash <> ''))[1], '') AS description_hash,
       COALESCE((array_agg(schema_hash ORDER BY last_seen_at DESC, obs_id DESC)
                 FILTER (WHERE schema_hash <> ''))[1], '') AS schema_hash,
       min(first_seen_at) AS first_seen_at,
       max(last_seen_at) AS last_seen_at
FROM current_obs
GROUP BY asset_id, server, tool, scope
ORDER BY asset_id, server, tool, scope`
	rows, err := s.pool.Query(ctx, q, orgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]runtimeToolHashRow, 0)
	for rows.Next() {
		var row runtimeToolHashRow
		if err := rows.Scan(&row.AssetID, &row.Server, &row.Tool, &row.Scope,
			&row.ContentHash, &row.SourceHash, &row.DescriptionHash, &row.SchemaHash,
			&row.FirstSeenAt, &row.LastSeenAt); err != nil {
			return nil, err
		}
		row.ContentHash = boundedMCPHash(row.ContentHash)
		row.SourceHash = boundedMCPHash(row.SourceHash)
		row.DescriptionHash = boundedMCPHash(row.DescriptionHash)
		row.SchemaHash = boundedMCPHash(row.SchemaHash)
		out = append(out, row)
	}
	return out, rows.Err()
}

// ListRuntimeToolDefinitions pages the derived definition snapshot. The caller
// normally refreshes first so statuses match the latest observations.
func (s *Store) ListRuntimeToolDefinitions(ctx context.Context, orgID string, filter inventory.RuntimeToolFilter, limit, offset int) ([]inventory.RuntimeToolDefinition, int64, error) {
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	if offset < 0 {
		offset = 0
	}
	args := []any{orgID}
	where := ` WHERE organization_id = $1`
	if filter.Server != "" {
		args = append(args, filter.Server)
		where += fmt.Sprintf(` AND server = $%d`, len(args))
	}
	if filter.Tool != "" {
		args = append(args, filter.Tool)
		where += fmt.Sprintf(` AND tool = $%d`, len(args))
	}
	if filter.Scope != "" {
		args = append(args, filter.Scope)
		where += fmt.Sprintf(` AND scope = $%d`, len(args))
	}
	if filter.Status != "" {
		if !inventory.ValidMCPToolApprovalStatus(filter.Status) {
			return nil, 0, inventory.ErrInvalidFilter
		}
		args = append(args, filter.Status)
		where += fmt.Sprintf(` AND drift_status = $%d`, len(args))
	}
	args = append(args, limit, offset)
	q := fmt.Sprintf(`SELECT %s, count(*) OVER() AS total
FROM runtime_tool_definitions%s
ORDER BY server ASC, tool ASC, scope ASC, asset_id ASC
LIMIT $%d OFFSET $%d`, runtimeToolDefinitionColumns, where, len(args)-1, len(args))

	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := make([]inventory.RuntimeToolDefinition, 0)
	var total int64
	for rows.Next() {
		var item inventory.RuntimeToolDefinition
		if err := rows.Scan(&item.AssetID, &item.Server, &item.Tool, &item.Scope,
			&item.ContentHash, &item.SourceHash, &item.DescriptionHash, &item.SchemaHash,
			&item.FirstSeenAt, &item.LastSeenAt,
			&item.ApprovedHash, &item.ApprovedHashKind, &item.DriftStatus, &total); err != nil {
			return nil, 0, err
		}
		out = append(out, item)
	}
	return out, total, rows.Err()
}

// ApproveAssetHash approves one exact hash for an MCP tool asset. Approving the
// same hash again is idempotent; a different hash needs its own approval.
func (s *Store) ApproveAssetHash(ctx context.Context, orgID, assetID, hashKind, hash, note, actorID string) (inventory.AssetHashApproval, error) {
	assetID, hashKind, hash, note, err := normalizeHashApproval(assetID, hashKind, hash, note)
	if err != nil {
		return inventory.AssetHashApproval{}, err
	}
	if err := s.requireMCPToolAsset(ctx, orgID, assetID); err != nil {
		return inventory.AssetHashApproval{}, err
	}
	var approval inventory.AssetHashApproval
	err = s.pool.QueryRow(ctx, `
INSERT INTO asset_hash_approvals (
    organization_id, asset_id, hash_kind, hash, status, approved_by, approved_at, note)
VALUES ($1, $2, $3, $4, 'approved', $5, now(), $6)
ON CONFLICT (organization_id, asset_id, hash_kind, hash) DO UPDATE SET
    status = 'approved',
    approved_by = EXCLUDED.approved_by,
    approved_at = now(),
    note = EXCLUDED.note,
    updated_at = now()
RETURNING asset_id::text, hash_kind, hash, status, approved_by, approved_at, note, created_at, updated_at`,
		orgID, assetID, hashKind, hash, actorID, note).Scan(
		&approval.AssetID, &approval.HashKind, &approval.Hash, &approval.Status,
		&approval.ApprovedBy, &approval.ApprovedAt, &approval.Note,
		&approval.CreatedAt, &approval.UpdatedAt)
	if err != nil {
		return inventory.AssetHashApproval{}, err
	}
	return approval, nil
}

// RevokeAssetHash withdraws one approval. Revoking an unknown approval returns
// inventory.ErrNotFound instead of silently reporting success.
func (s *Store) RevokeAssetHash(ctx context.Context, orgID, assetID, hashKind, hash, actorID string) (inventory.AssetHashApproval, error) {
	assetID, hashKind, hash, _, err := normalizeHashApproval(assetID, hashKind, hash, "")
	if err != nil {
		return inventory.AssetHashApproval{}, err
	}
	var approval inventory.AssetHashApproval
	err = s.pool.QueryRow(ctx, `
UPDATE asset_hash_approvals
SET status = 'revoked', approved_by = $5, updated_at = now()
WHERE organization_id = $1 AND asset_id = $2 AND hash_kind = $3 AND hash = $4
RETURNING asset_id::text, hash_kind, hash, status, approved_by, approved_at, note, created_at, updated_at`,
		orgID, assetID, hashKind, hash, actorID).Scan(
		&approval.AssetID, &approval.HashKind, &approval.Hash, &approval.Status,
		&approval.ApprovedBy, &approval.ApprovedAt, &approval.Note,
		&approval.CreatedAt, &approval.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return inventory.AssetHashApproval{}, inventory.ErrNotFound
	}
	if err != nil {
		return inventory.AssetHashApproval{}, err
	}
	return approval, nil
}

// loadApprovedHashes returns active approvals grouped by asset id. It is shared
// by the MCP tool catalogue, the risk assessment and the runtime definition
// refresh so all three views classify hashes identically.
func (s *Store) loadApprovedHashes(ctx context.Context, orgID string, assetIDs []string) (map[string][]inventory.AssetHashApproval, error) {
	out := make(map[string][]inventory.AssetHashApproval, len(assetIDs))
	ids := make([]string, 0, len(assetIDs))
	seen := make(map[string]struct{}, len(assetIDs))
	for _, id := range assetIDs {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := s.pool.Query(ctx, `
SELECT asset_id::text, hash_kind, hash, status, approved_by, approved_at, note, created_at, updated_at
FROM asset_hash_approvals
WHERE organization_id = $1 AND status = 'approved' AND asset_id = ANY($2::uuid[])
ORDER BY asset_id ASC, approved_at DESC NULLS LAST, updated_at DESC`, orgID, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var approval inventory.AssetHashApproval
		if err := rows.Scan(&approval.AssetID, &approval.HashKind, &approval.Hash,
			&approval.Status, &approval.ApprovedBy, &approval.ApprovedAt, &approval.Note,
			&approval.CreatedAt, &approval.UpdatedAt); err != nil {
			return nil, err
		}
		out[approval.AssetID] = append(out[approval.AssetID], approval)
	}
	return out, rows.Err()
}

func (s *Store) requireMCPToolAsset(ctx context.Context, orgID, assetID string) error {
	var exists bool
	if err := s.pool.QueryRow(ctx, `
SELECT EXISTS(SELECT 1 FROM assets WHERE organization_id = $1 AND id = $2 AND asset_type = 'mcp_tool')`,
		orgID, assetID).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return inventory.ErrNotFound
	}
	return nil
}

// normalizeHashApproval validates and bounds one approval request. The asset id
// is checked against the canonical UUID form so a malformed value is a 404/400
// instead of a database error.
func normalizeHashApproval(assetID, hashKind, hash, note string) (string, string, string, string, error) {
	assetID = strings.TrimSpace(assetID)
	hashKind = strings.TrimSpace(hashKind)
	hash = strings.TrimSpace(hash)
	note = truncateMCPMetadata(note, inventory.MaxMCPApprovalNoteLength)
	if !isUUIDText(assetID) {
		return "", "", "", "", inventory.ErrNotFound
	}
	if !inventory.ValidMCPHashKind(hashKind) || hash == "" || len(hash) > mcpToolHashMaxLen {
		return "", "", "", "", fmt.Errorf("%w: hash_kind 需要为 content 或 source，hash 为 1-%d 个字符",
			inventory.ErrInvalidHashApproval, mcpToolHashMaxLen)
	}
	return assetID, hashKind, hash, note, nil
}

func boundedMCPHash(hash string) string {
	hash = strings.TrimSpace(hash)
	if len(hash) > mcpToolHashMaxLen {
		// Dropping an over-long value is safer than truncating a hash: a
		// truncated identity could collide with another definition.
		return ""
	}
	return hash
}

func truncateMCPMetadata(value string, max int) string {
	value = strings.TrimSpace(value)
	if max <= 0 {
		return ""
	}
	runes := []rune(value)
	if len(runes) > max {
		return string(runes[:max])
	}
	return value
}
