package postgres

import (
	"context"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

// 终端与部门的归属写操作。与 departments.go 的部门树 CRUD 分开放置，
// 保持单文件职责聚焦；两者共用 isForeignKeyViolation 等包内辅助函数。

func (s *Store) departmentExists(ctx context.Context, orgID, departmentID string) (bool, error) {
	var exists bool
	err := s.pool.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM endpoint_groups WHERE organization_id = $1 AND id = $2)`,
		orgID, departmentID).Scan(&exists)
	return exists, err
}

// AssignEndpointDepartment sets or clears one endpoint's department. A missing
// endpoint is ErrNotFound; a missing department is ErrDepartmentNotFound.
func (s *Store) AssignEndpointDepartment(ctx context.Context, orgID, endpointID string, departmentID *string) error {
	if departmentID != nil {
		exists, err := s.departmentExists(ctx, orgID, *departmentID)
		if err != nil {
			return err
		}
		if !exists {
			return inventory.ErrDepartmentNotFound
		}
	}
	tag, err := s.pool.Exec(ctx, `
UPDATE endpoints SET group_id = $3
WHERE organization_id = $1 AND id = $2`, orgID, endpointID, departmentID)
	if err != nil {
		if isForeignKeyViolation(err) {
			return inventory.ErrDepartmentNotFound
		}
		return err
	}
	if tag.RowsAffected() == 0 {
		return inventory.ErrNotFound
	}
	return nil
}

// BulkAssignEndpointDepartment updates endpoints one by one. Successful rows
// stay applied when other rows fail; failures are returned per endpoint.
func (s *Store) BulkAssignEndpointDepartment(ctx context.Context, orgID string, endpointIDs []string, departmentID *string) (int, []inventory.AssignmentFailure, error) {
	if len(endpointIDs) > 200 {
		return 0, nil, inventory.ErrTooManyEndpoints
	}
	if departmentID != nil {
		exists, err := s.departmentExists(ctx, orgID, *departmentID)
		if err != nil {
			return 0, nil, err
		}
		if !exists {
			return 0, nil, inventory.ErrDepartmentNotFound
		}
	}
	updated := 0
	failed := make([]inventory.AssignmentFailure, 0)
	for _, endpointID := range endpointIDs {
		tag, err := s.pool.Exec(ctx, `
UPDATE endpoints SET group_id = $3
WHERE organization_id = $1 AND id = $2`, orgID, endpointID, departmentID)
		if err != nil {
			if isForeignKeyViolation(err) {
				return updated, failed, inventory.ErrDepartmentNotFound
			}
			return updated, failed, err
		}
		if tag.RowsAffected() == 0 {
			failed = append(failed, inventory.AssignmentFailure{
				EndpointID: endpointID,
				Code:       "endpoint_not_found",
				Message:    "终端不存在或已不属于当前组织",
			})
			continue
		}
		updated++
	}
	return updated, failed, nil
}

// AssignEndpointOwner sets or clears one endpoint's owner fields.
func (s *Store) AssignEndpointOwner(ctx context.Context, orgID, endpointID string, owner inventory.EndpointOwner) error {
	tag, err := s.pool.Exec(ctx, `
UPDATE endpoints SET owner_name = $3, owner_account = $4
WHERE organization_id = $1 AND id = $2`, orgID, endpointID, owner.Name, owner.Account)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return inventory.ErrNotFound
	}
	return nil
}

// BulkAssignEndpointOwner sets the same owner on each endpoint. Partial
// failures are returned without rolling back the successful rows.
func (s *Store) BulkAssignEndpointOwner(ctx context.Context, orgID string, endpointIDs []string, owner inventory.EndpointOwner) (int, []inventory.AssignmentFailure, error) {
	if len(endpointIDs) > 200 {
		return 0, nil, inventory.ErrTooManyEndpoints
	}
	updated := 0
	failed := make([]inventory.AssignmentFailure, 0)
	for _, endpointID := range endpointIDs {
		tag, err := s.pool.Exec(ctx, `
UPDATE endpoints SET owner_name = $3, owner_account = $4
WHERE organization_id = $1 AND id = $2`, orgID, endpointID, owner.Name, owner.Account)
		if err != nil {
			return updated, failed, err
		}
		if tag.RowsAffected() == 0 {
			failed = append(failed, inventory.AssignmentFailure{
				EndpointID: endpointID,
				Code:       "endpoint_not_found",
				Message:    "终端不存在或已不属于当前组织",
			})
			continue
		}
		updated++
	}
	return updated, failed, nil
}
