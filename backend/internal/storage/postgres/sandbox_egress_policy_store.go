package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/UzJu/Axivow/backend/internal/sandbox/protocol"
)

const egressPolicyColumns = `id, organization_id, name, rules, created_at, updated_at`

func (s *Store) CreateEgressPolicy(ctx context.Context, p protocol.EgressPolicy) (protocol.EgressPolicy, error) {
	rules, err := json.Marshal(p.Rules)
	if err != nil {
		return protocol.EgressPolicy{}, fmt.Errorf("egress rules: %w", err)
	}
	row := s.pool.QueryRow(ctx, `INSERT INTO sandbox.egress_policies (organization_id, name, rules)
        VALUES ($1,$2,$3::jsonb) RETURNING `+egressPolicyColumns, p.OrganizationID, p.Name, rules)
	return scanEgressPolicy(row)
}

func (s *Store) GetEgressPolicy(ctx context.Context, orgID, id string) (protocol.EgressPolicy, error) {
	row := s.pool.QueryRow(ctx, `SELECT `+egressPolicyColumns+`
        FROM sandbox.egress_policies WHERE organization_id=$1 AND id=$2`, orgID, id)
	p, err := scanEgressPolicy(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return protocol.EgressPolicy{}, protocol.ErrEgressPolicyNotFound
	}
	return p, err
}

func (s *Store) ListEgressPolicies(ctx context.Context, orgID string) ([]protocol.EgressPolicy, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+egressPolicyColumns+`
        FROM sandbox.egress_policies WHERE organization_id=$1 ORDER BY updated_at DESC`, orgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []protocol.EgressPolicy
	for rows.Next() {
		p, err := scanEgressPolicy(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) UpdateEgressPolicy(ctx context.Context, p protocol.EgressPolicy) (protocol.EgressPolicy, error) {
	rules, err := json.Marshal(p.Rules)
	if err != nil {
		return protocol.EgressPolicy{}, fmt.Errorf("egress rules: %w", err)
	}
	row := s.pool.QueryRow(ctx, `UPDATE sandbox.egress_policies SET name=$3, rules=$4::jsonb, updated_at=now()
        WHERE organization_id=$1 AND id=$2 RETURNING `+egressPolicyColumns,
		p.OrganizationID, p.ID, p.Name, rules)
	out, err := scanEgressPolicy(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return protocol.EgressPolicy{}, protocol.ErrEgressPolicyNotFound
	}
	return out, err
}

func (s *Store) DeleteEgressPolicy(ctx context.Context, orgID, id string) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM sandbox.egress_policies WHERE organization_id=$1 AND id=$2`, orgID, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return protocol.ErrEgressPolicyNotFound
	}
	return nil
}

func scanEgressPolicy(row pgx.Row) (protocol.EgressPolicy, error) {
	var p protocol.EgressPolicy
	var rules []byte
	if err := row.Scan(&p.ID, &p.OrganizationID, &p.Name, &rules, &p.CreatedAt, &p.UpdatedAt); err != nil {
		return protocol.EgressPolicy{}, err
	}
	p.Rules = []protocol.EgressRule{}
	_ = json.Unmarshal(rules, &p.Rules)
	return p, nil
}
