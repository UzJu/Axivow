package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

const endpointSelect = `
SELECT id, organization_id, hostname, os, architecture, group_id, status,
       policy_version, spool_depth, last_heartbeat_at, last_seen_at, created_at, capabilities
FROM endpoints`

func scanEndpoint(row rowScanner) (inventory.Endpoint, error) {
	var e inventory.Endpoint
	var caps []byte
	err := row.Scan(
		&e.ID, &e.OrganizationID, &e.Hostname, &e.OS, &e.Architecture, &e.GroupID,
		&e.Status, &e.PolicyVersion, &e.SpoolDepth, &e.LastHeartbeatAt, &e.LastSeenAt, &e.CreatedAt, &caps,
	)
	if err == nil && len(caps) > 0 {
		_ = json.Unmarshal(caps, &e.Capabilities)
	}
	if e.Capabilities == nil {
		e.Capabilities = []inventory.Capability{}
	}
	return e, err
}

func (s *Store) ListEndpoints(ctx context.Context, orgID, cursor string, limit int, filter inventory.EndpointFilter) ([]inventory.Endpoint, string, error) {
	if limit <= 0 {
		limit = 50
	}
	q := endpointSelect + ` WHERE organization_id = $1`
	args := []any{orgID}
	if filter.Status != "" {
		args = append(args, string(filter.Status))
		q += fmt.Sprintf(` AND status = $%d`, len(args))
	}
	if filter.GroupID != "" {
		args = append(args, filter.GroupID)
		q += fmt.Sprintf(` AND group_id = $%d`, len(args))
	}
	if cursor != "" {
		args = append(args, cursor)
		q += fmt.Sprintf(` AND id > $%d`, len(args))
	}
	args = append(args, limit+1)
	q += fmt.Sprintf(` ORDER BY id ASC LIMIT $%d`, len(args))

	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()

	var endpoints []inventory.Endpoint
	for rows.Next() {
		e, err := scanEndpoint(rows)
		if err != nil {
			return nil, "", err
		}
		endpoints = append(endpoints, e)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}

	next := ""
	if len(endpoints) > limit {
		endpoints = endpoints[:limit]
		next = endpoints[limit-1].ID
	}
	return endpoints, next, nil
}

func (s *Store) GetEndpoint(ctx context.Context, orgID, endpointID string) (inventory.Endpoint, error) {
	e, err := scanEndpoint(s.pool.QueryRow(ctx,
		endpointSelect+` WHERE organization_id = $1 AND id = $2`, orgID, endpointID))
	if errors.Is(err, pgx.ErrNoRows) {
		return inventory.Endpoint{}, inventory.ErrNotFound
	}
	return e, err
}

func scanGroup(row rowScanner) (inventory.EndpointGroup, error) {
	var g inventory.EndpointGroup
	var labels []byte
	err := row.Scan(&g.ID, &g.OrganizationID, &g.Name, &labels, &g.CreatedAt)
	if err != nil {
		return g, err
	}
	if len(labels) > 0 {
		if err := json.Unmarshal(labels, &g.Labels); err != nil {
			return g, err
		}
	}
	return g, nil
}

func (s *Store) ListEndpointGroups(ctx context.Context, orgID, cursor string, limit int) ([]inventory.EndpointGroup, string, error) {
	if limit <= 0 {
		limit = 50
	}
	q := `SELECT id, organization_id, name, labels, created_at FROM endpoint_groups WHERE organization_id = $1`
	args := []any{orgID}
	if cursor != "" {
		args = append(args, cursor)
		q += fmt.Sprintf(` AND id > $%d`, len(args))
	}
	args = append(args, limit+1)
	q += fmt.Sprintf(` ORDER BY id ASC LIMIT $%d`, len(args))

	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()

	var groups []inventory.EndpointGroup
	for rows.Next() {
		g, err := scanGroup(rows)
		if err != nil {
			return nil, "", err
		}
		groups = append(groups, g)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}

	next := ""
	if len(groups) > limit {
		groups = groups[:limit]
		next = groups[limit-1].ID
	}
	return groups, next, nil
}

func (s *Store) GetEndpointGroup(ctx context.Context, orgID, groupID string) (inventory.EndpointGroup, error) {
	g, err := scanGroup(s.pool.QueryRow(ctx,
		`SELECT id, organization_id, name, labels, created_at FROM endpoint_groups WHERE organization_id = $1 AND id = $2`,
		orgID, groupID))
	if errors.Is(err, pgx.ErrNoRows) {
		return inventory.EndpointGroup{}, inventory.ErrNotFound
	}
	return g, err
}

func (s *Store) CreateEndpointGroup(ctx context.Context, orgID string, input inventory.EndpointGroupCreate) (inventory.EndpointGroup, error) {
	labels, err := json.Marshal(input.Labels)
	if err != nil {
		return inventory.EndpointGroup{}, err
	}
	var id string
	err = s.pool.QueryRow(ctx, `
INSERT INTO endpoint_groups (organization_id, name, labels) VALUES ($1, $2, $3)
RETURNING id`, orgID, input.Name, labels).Scan(&id)
	if err != nil {
		if isUniqueViolation(err) {
			return inventory.EndpointGroup{}, fmt.Errorf("设备组名已存在: %s", input.Name)
		}
		return inventory.EndpointGroup{}, err
	}
	return s.GetEndpointGroup(ctx, orgID, id)
}

func (s *Store) UpdateEndpointGroup(ctx context.Context, orgID, groupID string, input inventory.EndpointGroupCreate) (inventory.EndpointGroup, error) {
	labels, err := json.Marshal(input.Labels)
	if err != nil {
		return inventory.EndpointGroup{}, err
	}
	tag, err := s.pool.Exec(ctx, `
UPDATE endpoint_groups SET name = $1, labels = $2 WHERE organization_id = $3 AND id = $4`,
		input.Name, labels, orgID, groupID)
	if err != nil {
		if isUniqueViolation(err) {
			return inventory.EndpointGroup{}, fmt.Errorf("设备组名已存在: %s", input.Name)
		}
		return inventory.EndpointGroup{}, err
	}
	if tag.RowsAffected() == 0 {
		return inventory.EndpointGroup{}, inventory.ErrNotFound
	}
	return s.GetEndpointGroup(ctx, orgID, groupID)
}

// SetEndpointCapabilities stores the latest capability report from the agent.
func (s *Store) SetEndpointCapabilities(ctx context.Context, orgID, endpointID string, caps []inventory.Capability) error {
	data, err := json.Marshal(caps)
	if err != nil {
		return err
	}
	tag, err := s.pool.Exec(ctx,
		`UPDATE endpoints SET capabilities = $1 WHERE organization_id = $2 AND id = $3`,
		data, orgID, endpointID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return inventory.ErrNotFound
	}
	return nil
}
