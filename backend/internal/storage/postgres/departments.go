package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

const departmentSelect = `
SELECT g.id, g.organization_id, g.parent_id, g.name, g.labels, g.created_at, g.updated_at,
       COUNT(e.id)::int AS direct_endpoint_count
FROM endpoint_groups g
LEFT JOIN endpoints e ON e.organization_id = g.organization_id AND e.group_id = g.id
WHERE g.organization_id = $1`

// The store must satisfy the inventory department port used by the HTTP layer.
var _ inventory.DepartmentStore = (*Store)(nil)

func departmentLabelsJSON(labels map[string]string) ([]byte, error) {
	if labels == nil {
		labels = map[string]string{}
	}
	return json.Marshal(labels)
}

func scanDepartment(row rowScanner) (inventory.Department, error) {
	var d inventory.Department
	var labels []byte
	err := row.Scan(&d.ID, &d.OrganizationID, &d.ParentID, &d.Name, &labels,
		&d.CreatedAt, &d.UpdatedAt, &d.DirectEndpointCount)
	if err != nil {
		return d, err
	}
	if len(labels) > 0 {
		if err := json.Unmarshal(labels, &d.Labels); err != nil {
			return d, fmt.Errorf("解析部门标签: %w", err)
		}
	}
	if d.Labels == nil {
		d.Labels = map[string]string{}
	}
	return d, nil
}

// ListDepartments returns the whole organization directory in path order plus
// the count of endpoints with no department. q filters result nodes by name but
// never prunes ancestors: Path stays complete for every returned item.
func (s *Store) ListDepartments(ctx context.Context, orgID, query string) ([]inventory.Department, int, error) {
	rows, err := s.pool.Query(ctx, departmentSelect+` GROUP BY g.id ORDER BY g.id`, orgID)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	items := make([]inventory.Department, 0)
	for rows.Next() {
		d, err := scanDepartment(rows)
		if err != nil {
			return nil, 0, err
		}
		items = append(items, d)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}

	forest, err := inventory.BuildDepartmentForest(items)
	if err != nil {
		return nil, 0, err
	}

	var unassigned int
	if err := s.pool.QueryRow(ctx,
		`SELECT COUNT(*) FROM endpoints WHERE organization_id = $1 AND group_id IS NULL`,
		orgID).Scan(&unassigned); err != nil {
		return nil, 0, err
	}

	if q := strings.TrimSpace(query); q != "" {
		pattern := strings.ToLower(q)
		// Return matching nodes together with their ancestors so the console
		// can render the full path without a second lookup.
		keep := make(map[string]struct{})
		for _, d := range forest {
			if !strings.Contains(strings.ToLower(d.Name), pattern) {
				continue
			}
			for _, node := range d.Path {
				keep[node.ID] = struct{}{}
			}
		}
		filtered := make([]inventory.Department, 0, len(keep))
		for _, d := range forest {
			if _, ok := keep[d.ID]; ok {
				filtered = append(filtered, d)
			}
		}
		forest = filtered
	}
	return forest, unassigned, nil
}

// GetDepartment loads one department with its path and counts.
func (s *Store) GetDepartment(ctx context.Context, orgID, departmentID string) (inventory.Department, error) {
	var exists bool
	if err := s.pool.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM endpoint_groups WHERE organization_id = $1 AND id = $2)`,
		orgID, departmentID).Scan(&exists); err != nil {
		return inventory.Department{}, err
	}
	if !exists {
		return inventory.Department{}, inventory.ErrDepartmentNotFound
	}
	items, _, err := s.ListDepartments(ctx, orgID, "")
	if err != nil {
		return inventory.Department{}, err
	}
	for _, d := range items {
		if d.ID == departmentID {
			return d, nil
		}
	}
	return inventory.Department{}, inventory.ErrDepartmentNotFound
}

// departmentDepth returns the depth of a node (root = 1); 0 means it does not
// exist in the organization.
func (s *Store) departmentDepth(ctx context.Context, orgID, departmentID string) (int, error) {
	var depth int
	err := s.pool.QueryRow(ctx, `
WITH RECURSIVE chain AS (
    SELECT id, parent_id, 1 AS depth
    FROM endpoint_groups WHERE organization_id = $1 AND id = $2
    UNION ALL
    SELECT g.id, g.parent_id, c.depth + 1
    FROM endpoint_groups g
    JOIN chain c ON g.id = c.parent_id
    WHERE g.organization_id = $1 AND c.depth < 64
)
SELECT COALESCE(MAX(depth), 0) FROM chain`, orgID, departmentID).Scan(&depth)
	return depth, err
}

func departmentLabelsFromDB(raw []byte) (map[string]string, error) {
	if len(raw) == 0 {
		return map[string]string{}, nil
	}
	var labels map[string]string
	if err := json.Unmarshal(raw, &labels); err != nil {
		return nil, fmt.Errorf("解析部门标签: %w", err)
	}
	if labels == nil {
		labels = map[string]string{}
	}
	return labels, nil
}

// CreateDepartment inserts a node under an optional parent. The sibling-name
// unique index is the authority for conflicts.
func (s *Store) CreateDepartment(ctx context.Context, orgID string, in inventory.DepartmentCreate) (inventory.Department, error) {
	if in.ParentID != nil {
		depth, err := s.departmentDepth(ctx, orgID, *in.ParentID)
		if err != nil {
			return inventory.Department{}, err
		}
		if depth == 0 {
			return inventory.Department{}, inventory.ErrDepartmentNotFound
		}
		if depth+1 > inventory.MaxDepartmentDepth {
			return inventory.Department{}, inventory.ErrDepartmentDepthExceeded
		}
	}
	labels, err := departmentLabelsJSON(in.Labels)
	if err != nil {
		return inventory.Department{}, err
	}
	var id string
	err = s.pool.QueryRow(ctx, `
INSERT INTO endpoint_groups (organization_id, parent_id, name, labels)
VALUES ($1, $2, $3, $4)
RETURNING id`, orgID, in.ParentID, in.Name, labels).Scan(&id)
	if err != nil {
		if isUniqueViolation(err) {
			return inventory.Department{}, fmt.Errorf("%w: %s", inventory.ErrDepartmentNameConflict, in.Name)
		}
		if isForeignKeyViolation(err) {
			return inventory.Department{}, inventory.ErrDepartmentNotFound
		}
		return inventory.Department{}, err
	}
	return s.GetDepartment(ctx, orgID, id)
}

// UpdateDepartment renames and/or moves a node. Move validation rejects cycles
// and depth overflow; the name unique index is the authority for conflicts.
func (s *Store) UpdateDepartment(ctx context.Context, orgID, departmentID string, in inventory.DepartmentUpdate) (inventory.Department, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return inventory.Department{}, err
	}
	defer tx.Rollback(ctx)

	var old inventory.Department
	var rawLabels []byte
	// Lock the whole organization tree so two concurrent moves cannot each
	// validate against pre-move state and together create a cycle.
	if err := lockDepartmentTreeTx(ctx, tx, orgID); err != nil {
		return inventory.Department{}, err
	}
	err = tx.QueryRow(ctx, `
SELECT id, organization_id, parent_id, name, labels, created_at, updated_at
FROM endpoint_groups
WHERE organization_id = $1 AND id = $2`, orgID, departmentID).Scan(
		&old.ID, &old.OrganizationID, &old.ParentID, &old.Name, &rawLabels, &old.CreatedAt, &old.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return inventory.Department{}, inventory.ErrDepartmentNotFound
	}
	if err != nil {
		return inventory.Department{}, err
	}
	old.Labels, err = departmentLabelsFromDB(rawLabels)
	if err != nil {
		return inventory.Department{}, err
	}

	newName := old.Name
	if in.Name != nil {
		newName = *in.Name
	}
	newParent := old.ParentID
	if in.ParentIDSet {
		newParent = in.ParentID
	}
	newLabels := old.Labels
	if in.Labels != nil {
		newLabels = in.Labels
	}

	if newParent != nil {
		targetDepth, err := departmentDepthTx(ctx, tx, orgID, *newParent)
		if err != nil {
			return inventory.Department{}, err
		}
		if targetDepth == 0 {
			return inventory.Department{}, inventory.ErrDepartmentNotFound
		}
		inSubtree, err := departmentInSubtreeTx(ctx, tx, orgID, departmentID, *newParent)
		if err != nil {
			return inventory.Department{}, err
		}
		if inSubtree {
			return inventory.Department{}, inventory.ErrDepartmentCycle
		}
		height, err := departmentSubtreeHeightTx(ctx, tx, orgID, departmentID)
		if err != nil {
			return inventory.Department{}, err
		}
		if targetDepth+height > inventory.MaxDepartmentDepth {
			return inventory.Department{}, inventory.ErrDepartmentDepthExceeded
		}
	}

	labels, err := departmentLabelsJSON(newLabels)
	if err != nil {
		return inventory.Department{}, err
	}
	_, err = tx.Exec(ctx, `
UPDATE endpoint_groups
SET name = $1, parent_id = $2, labels = $3, updated_at = now()
WHERE organization_id = $4 AND id = $5`, newName, newParent, labels, orgID, departmentID)
	if err != nil {
		if isUniqueViolation(err) {
			return inventory.Department{}, fmt.Errorf("%w: %s", inventory.ErrDepartmentNameConflict, newName)
		}
		if isForeignKeyViolation(err) {
			return inventory.Department{}, inventory.ErrDepartmentNotFound
		}
		return inventory.Department{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return inventory.Department{}, err
	}
	return s.GetDepartment(ctx, orgID, departmentID)
}

// DeleteDepartment refuses to cascade: children must be handled first, and
// directly assigned endpoints require an explicit strategy.
func (s *Store) DeleteDepartment(ctx context.Context, orgID, departmentID string, strategy inventory.DepartmentDeleteStrategy) (inventory.DepartmentDeleteResult, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return inventory.DepartmentDeleteResult{}, err
	}
	defer tx.Rollback(ctx)

	var dept inventory.Department
	var rawLabels []byte
	if err := lockDepartmentTreeTx(ctx, tx, orgID); err != nil {
		return inventory.DepartmentDeleteResult{}, err
	}
	err = tx.QueryRow(ctx, `
SELECT id, organization_id, parent_id, name, labels, created_at, updated_at
FROM endpoint_groups
WHERE organization_id = $1 AND id = $2`, orgID, departmentID).Scan(
		&dept.ID, &dept.OrganizationID, &dept.ParentID, &dept.Name, &rawLabels, &dept.CreatedAt, &dept.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return inventory.DepartmentDeleteResult{}, inventory.ErrDepartmentNotFound
	}
	if err != nil {
		return inventory.DepartmentDeleteResult{}, err
	}
	dept.Labels, err = departmentLabelsFromDB(rawLabels)
	if err != nil {
		return inventory.DepartmentDeleteResult{}, err
	}
	if dept.Path, err = departmentPathTx(ctx, tx, orgID, departmentID); err != nil {
		return inventory.DepartmentDeleteResult{}, err
	}

	var children int
	if err := tx.QueryRow(ctx,
		`SELECT COUNT(*) FROM endpoint_groups WHERE organization_id = $1 AND parent_id = $2`,
		orgID, departmentID).Scan(&children); err != nil {
		return inventory.DepartmentDeleteResult{}, err
	}
	if children > 0 {
		return inventory.DepartmentDeleteResult{}, inventory.ErrDepartmentHasChildren
	}

	var affected int
	if err := tx.QueryRow(ctx,
		`SELECT COUNT(*) FROM endpoints WHERE organization_id = $1 AND group_id = $2`,
		orgID, departmentID).Scan(&affected); err != nil {
		return inventory.DepartmentDeleteResult{}, err
	}
	if affected > 0 {
		switch {
		case !strategy.Valid():
			return inventory.DepartmentDeleteResult{}, inventory.ErrDepartmentDeleteStrategyRequired
		case strategy == inventory.DepartmentReassignParent:
			if dept.ParentID == nil {
				return inventory.DepartmentDeleteResult{}, inventory.ErrDepartmentNoParent
			}
			if _, err := tx.Exec(ctx,
				`UPDATE endpoints SET group_id = $3 WHERE organization_id = $1 AND group_id = $2`,
				orgID, departmentID, dept.ParentID); err != nil {
				return inventory.DepartmentDeleteResult{}, err
			}
		default:
			if _, err := tx.Exec(ctx,
				`UPDATE endpoints SET group_id = NULL WHERE organization_id = $1 AND group_id = $2`,
				orgID, departmentID); err != nil {
				return inventory.DepartmentDeleteResult{}, err
			}
		}
	}

	if _, err := tx.Exec(ctx,
		`DELETE FROM endpoint_groups WHERE organization_id = $1 AND id = $2`,
		orgID, departmentID); err != nil {
		return inventory.DepartmentDeleteResult{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return inventory.DepartmentDeleteResult{}, err
	}

	return inventory.DepartmentDeleteResult{
		Department:    dept,
		AffectedCount: affected,
		Strategy:      strategy,
	}, nil
}

// lockDepartmentTreeTx locks every department row in the organization in a
// stable order. Move/delete validation then sees a consistent tree, and
// concurrent mutations serialize instead of racing cycle/depth checks.
func lockDepartmentTreeTx(ctx context.Context, tx pgx.Tx, orgID string) error {
	rows, err := tx.Query(ctx,
		`SELECT id FROM endpoint_groups WHERE organization_id = $1 ORDER BY id FOR UPDATE`, orgID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
	}
	return rows.Err()
}

func departmentDepthTx(ctx context.Context, tx pgx.Tx, orgID, departmentID string) (int, error) {
	var depth int
	err := tx.QueryRow(ctx, `
WITH RECURSIVE chain AS (
    SELECT id, parent_id, 1 AS depth
    FROM endpoint_groups WHERE organization_id = $1 AND id = $2
    UNION ALL
    SELECT g.id, g.parent_id, c.depth + 1
    FROM endpoint_groups g
    JOIN chain c ON g.id = c.parent_id
    WHERE g.organization_id = $1 AND c.depth < 64
)
SELECT COALESCE(MAX(depth), 0) FROM chain`, orgID, departmentID).Scan(&depth)
	return depth, err
}

// departmentInSubtreeTx reports whether target is root itself or a descendant
// of root.
func departmentInSubtreeTx(ctx context.Context, tx pgx.Tx, orgID, rootID, targetID string) (bool, error) {
	var found bool
	err := tx.QueryRow(ctx, `
WITH RECURSIVE sub AS (
    SELECT id FROM endpoint_groups WHERE organization_id = $1 AND id = $2
    UNION ALL
    SELECT g.id FROM endpoint_groups g
    JOIN sub ON g.parent_id = sub.id
    WHERE g.organization_id = $1
)
SELECT EXISTS (SELECT 1 FROM sub WHERE id = $3)`, orgID, rootID, targetID).Scan(&found)
	return found, err
}

// departmentSubtreeHeightTx returns the maximum depth inside the subtree
// rooted at departmentID, counting the root as 1.
func departmentSubtreeHeightTx(ctx context.Context, tx pgx.Tx, orgID, departmentID string) (int, error) {
	var height int
	err := tx.QueryRow(ctx, `
WITH RECURSIVE sub AS (
    SELECT id, 1 AS depth FROM endpoint_groups WHERE organization_id = $1 AND id = $2
    UNION ALL
    SELECT g.id, s.depth + 1 FROM endpoint_groups g
    JOIN sub s ON g.parent_id = s.id
    WHERE g.organization_id = $1 AND s.depth < 64
)
SELECT COALESCE(MAX(depth), 0) FROM sub`, orgID, departmentID).Scan(&height)
	return height, err
}

func departmentPathTx(ctx context.Context, tx pgx.Tx, orgID, departmentID string) ([]inventory.DepartmentPathNode, error) {
	rows, err := tx.Query(ctx, `
WITH RECURSIVE chain AS (
    SELECT id, parent_id, name, 1 AS depth
    FROM endpoint_groups WHERE organization_id = $1 AND id = $2
    UNION ALL
    SELECT g.id, g.parent_id, g.name, c.depth + 1
    FROM endpoint_groups g
    JOIN chain c ON g.id = c.parent_id
    WHERE g.organization_id = $1 AND c.depth < 64
)
SELECT id, name FROM chain ORDER BY depth DESC`, orgID, departmentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	path := make([]inventory.DepartmentPathNode, 0)
	for rows.Next() {
		var node inventory.DepartmentPathNode
		if err := rows.Scan(&node.ID, &node.Name); err != nil {
			return nil, err
		}
		path = append(path, node)
	}
	return path, rows.Err()
}

func isForeignKeyViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23503"
}
