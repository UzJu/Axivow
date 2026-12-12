package postgres

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

// observationCursor is the keyset position of the last row on a page. The list
// is ordered by last_seen_at DESC, id DESC; id breaks ties so rows sharing a
// timestamp still page deterministically. The composite ordering is backed by
// endpoint_asset_obs_org_asset_seen_idx (organization_id, asset_id,
// last_seen_at DESC, id DESC).
type observationCursor struct {
	LastSeenAt time.Time
	ID         string
}

func encodeObservationCursor(c observationCursor) string {
	raw := c.LastSeenAt.UTC().Format(time.RFC3339Nano) + "|" + c.ID
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

func decodeObservationCursor(token string) (observationCursor, error) {
	decoded, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		return observationCursor{}, inventory.ErrInvalidCursor
	}
	parts := strings.SplitN(string(decoded), "|", 2)
	if len(parts) != 2 {
		return observationCursor{}, inventory.ErrInvalidCursor
	}
	lastSeen, err := time.Parse(time.RFC3339Nano, parts[0])
	if err != nil || !isUUIDText(parts[1]) {
		return observationCursor{}, inventory.ErrInvalidCursor
	}
	return observationCursor{LastSeenAt: lastSeen, ID: parts[1]}, nil
}

// isUUIDText accepts the canonical 8-4-4-4-12 form only. The value is passed to
// a uuid parameter, so rejecting malformed input here keeps a bad cursor a 400
// instead of a database error.
func isUUIDText(value string) bool {
	if len(value) != 36 {
		return false
	}
	for i := 0; i < len(value); i++ {
		c := value[i]
		switch i {
		case 8, 13, 18, 23:
			if c != '-' {
				return false
			}
		default:
			if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
				return false
			}
		}
	}
	return true
}

func observationFilterConditions(q string, args *[]any, filter inventory.AssetObservationFilter) string {
	if filter.State != "" {
		*args = append(*args, filter.State)
		q += fmt.Sprintf(` AND o.state = $%d`, len(*args))
	}
	if filter.AgentProduct != "" {
		*args = append(*args, filter.AgentProduct)
		q += fmt.Sprintf(` AND o.agent_product = $%d`, len(*args))
	}
	if filter.Query != "" {
		*args = append(*args, "%"+filter.Query+"%")
		pattern := len(*args)
		q += fmt.Sprintf(` AND (e.hostname ILIKE $%d OR o.source_path ILIKE $%d)`, pattern, pattern)
	}
	return q
}

const observationSelect = `
SELECT o.id, o.organization_id, o.endpoint_id, o.asset_id, o.asset_version_id,
       o.agent_product, o.source_scope, o.source_key, o.source_path,
       o.permission_state, o.state, o.metadata, o.first_seen_at, o.last_seen_at,
       COALESCE(e.hostname, ''), COALESCE(e.owner_name, ''), COALESCE(e.owner_account, '')
FROM endpoint_asset_observations o
LEFT JOIN endpoints e ON e.id = o.endpoint_id AND e.organization_id = o.organization_id
WHERE o.organization_id = $1 AND o.asset_id = $2`

func scanObservation(row rowScanner) (inventory.EndpointAssetObservation, error) {
	var o inventory.EndpointAssetObservation
	var metadata []byte
	var ownerName, ownerAccount string
	err := row.Scan(&o.ID, &o.OrganizationID, &o.EndpointID, &o.AssetID, &o.AssetVersionID,
		&o.AgentProduct, &o.SourceScope, &o.SourceKey, &o.SourcePath,
		&o.PermissionState, &o.State, &metadata, &o.FirstSeenAt, &o.LastSeenAt,
		&o.EndpointHostname, &ownerName, &ownerAccount)
	if err != nil {
		return inventory.EndpointAssetObservation{}, err
	}
	o.EndpointOwner = inventory.NewEndpointOwner(ownerName, ownerAccount)
	if len(metadata) > 0 {
		_ = json.Unmarshal(metadata, &o.Metadata)
	}
	return o, nil
}

func (s *Store) ListAssetObservations(ctx context.Context, orgID, assetID, cursor string, limit int, filter inventory.AssetObservationFilter) ([]inventory.EndpointAssetObservation, string, error) {
	if limit <= 0 {
		limit = 50
	}
	args := []any{orgID, assetID}
	q := observationSelect
	q = observationFilterConditions(q, &args, filter)
	if cursor != "" {
		position, err := decodeObservationCursor(cursor)
		if err != nil {
			return nil, "", err
		}
		args = append(args, position.LastSeenAt, position.ID)
		q += fmt.Sprintf(` AND (o.last_seen_at, o.id) < ($%d, $%d)`, len(args)-1, len(args))
	}
	args = append(args, limit+1)
	q += fmt.Sprintf(` ORDER BY o.last_seen_at DESC, o.id DESC LIMIT $%d`, len(args))

	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()

	var out []inventory.EndpointAssetObservation
	for rows.Next() {
		o, err := scanObservation(rows)
		if err != nil {
			return nil, "", err
		}
		out = append(out, o)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}
	next := ""
	if len(out) > limit {
		out = out[:limit]
		last := out[limit-1]
		next = encodeObservationCursor(observationCursor{LastSeenAt: last.LastSeenAt, ID: last.ID})
	}
	return out, next, nil
}

func (s *Store) CountAssetObservations(ctx context.Context, orgID, assetID string, filter inventory.AssetObservationFilter) (int, error) {
	args := []any{orgID, assetID}
	q := `SELECT COUNT(*)
FROM endpoint_asset_observations o
LEFT JOIN endpoints e ON e.id = o.endpoint_id AND e.organization_id = o.organization_id
WHERE o.organization_id = $1 AND o.asset_id = $2`
	q = observationFilterConditions(q, &args, filter)
	var total int
	if err := s.pool.QueryRow(ctx, q, args...).Scan(&total); err != nil {
		return 0, err
	}
	return total, nil
}

func (s *Store) GetAssetObservations(ctx context.Context, orgID, assetID string) ([]inventory.EndpointAssetObservation, error) {
	rows, err := s.pool.Query(ctx, `
SELECT o.id, o.organization_id, o.endpoint_id, o.asset_id, o.asset_version_id, o.agent_product, o.source_scope, o.source_key, o.source_path, o.permission_state, o.state, o.metadata, o.first_seen_at, o.last_seen_at, COALESCE(e.hostname, ''), COALESCE(e.owner_name, ''), COALESCE(e.owner_account, '')
FROM endpoint_asset_observations o
LEFT JOIN endpoints e ON e.id = o.endpoint_id AND e.organization_id = o.organization_id
WHERE o.organization_id = $1 AND o.asset_id = $2`, orgID, assetID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []inventory.EndpointAssetObservation
	for rows.Next() {
		var o inventory.EndpointAssetObservation
		var metadata []byte
		var ownerName, ownerAccount string
		if err := rows.Scan(&o.ID, &o.OrganizationID, &o.EndpointID, &o.AssetID, &o.AssetVersionID, &o.AgentProduct, &o.SourceScope, &o.SourceKey, &o.SourcePath, &o.PermissionState, &o.State, &metadata, &o.FirstSeenAt, &o.LastSeenAt, &o.EndpointHostname, &ownerName, &ownerAccount); err != nil {
			return nil, err
		}
		o.EndpointOwner = inventory.NewEndpointOwner(ownerName, ownerAccount)
		if len(metadata) > 0 {
			_ = json.Unmarshal(metadata, &o.Metadata)
		}
		out = append(out, o)
	}
	return out, rows.Err()
}
