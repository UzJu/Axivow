package inventory

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"
)

// MaxDepartmentDepth bounds the number of levels in the organization tree.
// A root department has depth 1.
const MaxDepartmentDepth = 8

// Department domain errors. HTTP handlers map these to the stable API error
// codes; storage adapters translate database constraint violations into them.
var (
	ErrDepartmentNameConflict           = errors.New("inventory: department name conflict")
	ErrDepartmentCycle                  = errors.New("inventory: department cycle")
	ErrDepartmentDepthExceeded          = errors.New("inventory: department depth exceeded")
	ErrDepartmentHasChildren            = errors.New("inventory: department has children")
	ErrDepartmentNoParent               = errors.New("inventory: department has no parent")
	ErrDepartmentDeleteStrategyRequired = errors.New("inventory: department delete strategy required")
	ErrDepartmentConflict               = errors.New("inventory: department conflict")
	ErrDepartmentNotFound               = errors.New("inventory: department not found")
	ErrTooManyEndpoints                 = errors.New("inventory: too many endpoints")
	ErrInvalidFilter                    = errors.New("inventory: invalid filter")
)

// DepartmentPathNode is one level of a department's path from the root.
type DepartmentPathNode struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Department is one node of the organization directory. The same underlying
// rows back the legacy endpoint_groups API; group_id keeps referencing these
// IDs so policy, rollout and enrollment scopes stay valid.
type Department struct {
	ID                  string               `json:"id"`
	OrganizationID      string               `json:"-"`
	ParentID            *string              `json:"parent_id"`
	Name                string               `json:"name"`
	Labels              map[string]string    `json:"labels"`
	Path                []DepartmentPathNode `json:"path"`
	DirectEndpointCount int                  `json:"direct_endpoint_count"`
	TotalEndpointCount  int                  `json:"total_endpoint_count"`
	CreatedAt           time.Time            `json:"created_at"`
	UpdatedAt           time.Time            `json:"updated_at"`
}

// DepartmentCreate carries a create request. ParentID nil creates a root.
type DepartmentCreate struct {
	Name     string
	ParentID *string
	Labels   map[string]string
}

// DepartmentUpdate carries a partial update. Name nil leaves the name
// unchanged; ParentIDSet reports whether ParentID was present (so an explicit
// null moves the node to the root); Labels nil leaves labels unchanged while a
// non-nil empty map clears them.
type DepartmentUpdate struct {
	Name        *string
	ParentID    *string
	ParentIDSet bool
	Labels      map[string]string
}

// DepartmentDeleteStrategy controls what happens to endpoints directly
// assigned to a department that is being deleted.
type DepartmentDeleteStrategy string

const (
	DepartmentReassignParent DepartmentDeleteStrategy = "reassign_parent"
	DepartmentUnassign       DepartmentDeleteStrategy = "unassign"
)

// Valid reports whether the strategy is one of the supported values.
func (s DepartmentDeleteStrategy) Valid() bool {
	return s == DepartmentReassignParent || s == DepartmentUnassign
}

// AssignmentFailure describes one endpoint that could not be updated in a bulk
// assignment. Successful rows are not rolled back.
type AssignmentFailure struct {
	EndpointID string `json:"endpoint_id"`
	Code       string `json:"code"`
	Message    string `json:"message"`
}

// DepartmentDeleteResult captures what a successful delete affected. It is
// returned to the HTTP layer for auditing.
type DepartmentDeleteResult struct {
	Department    Department               `json:"department"`
	AffectedCount int                      `json:"affected_count"`
	Strategy      DepartmentDeleteStrategy `json:"strategy"`
}

// DepartmentStore is the persistence port for the organization directory. It
// is intentionally separate from Store so existing fakes embedding Store keep
// compiling; HTTP handlers type-assert the inventory store to this interface.
type DepartmentStore interface {
	ListDepartments(ctx context.Context, orgID, query string) (items []Department, unassignedEndpointCount int, err error)
	GetDepartment(ctx context.Context, orgID, departmentID string) (Department, error)
	CreateDepartment(ctx context.Context, orgID string, in DepartmentCreate) (Department, error)
	UpdateDepartment(ctx context.Context, orgID, departmentID string, in DepartmentUpdate) (Department, error)
	DeleteDepartment(ctx context.Context, orgID, departmentID string, strategy DepartmentDeleteStrategy) (DepartmentDeleteResult, error)
	AssignEndpointDepartment(ctx context.Context, orgID, endpointID string, departmentID *string) error
	BulkAssignEndpointDepartment(ctx context.Context, orgID string, endpointIDs []string, departmentID *string) (int, []AssignmentFailure, error)
	AssignEndpointOwner(ctx context.Context, orgID, endpointID string, owner EndpointOwner) error
	BulkAssignEndpointOwner(ctx context.Context, orgID string, endpointIDs []string, owner EndpointOwner) (int, []AssignmentFailure, error)
}

// BuildDepartmentForest fills Path and TotalEndpointCount for the given flat
// rows and returns them in stable path order (siblings sorted by name, then
// ID). A missing parent or a cycle is an error; nodes are never silently
// dropped.
func BuildDepartmentForest(rows []Department) ([]Department, error) {
	nodes := make([]Department, len(rows))
	copy(nodes, rows)

	byID := make(map[string]*Department, len(nodes))
	ptrs := make([]*Department, len(nodes))
	for i := range nodes {
		n := &nodes[i]
		if n.ID == "" {
			return nil, errors.New("inventory: department node missing id")
		}
		if _, dup := byID[n.ID]; dup {
			return nil, fmt.Errorf("inventory: duplicate department id %q", n.ID)
		}
		if n.Labels == nil {
			n.Labels = map[string]string{}
		}
		byID[n.ID] = n
		ptrs[i] = n
	}

	children := make(map[string][]*Department, len(nodes))
	roots := make([]*Department, 0, len(nodes))
	for _, n := range ptrs {
		if n.ParentID == nil {
			roots = append(roots, n)
			continue
		}
		parent, ok := byID[*n.ParentID]
		if !ok {
			return nil, fmt.Errorf("inventory: department %q references missing parent %q", n.ID, *n.ParentID)
		}
		children[parent.ID] = append(children[parent.ID], n)
	}
	for id := range children {
		sortDepartments(children[id])
	}
	sortDepartments(roots)

	const (
		unvisited = 0
		visiting  = 1
		finished  = 2
	)
	state := make(map[string]int, len(nodes))

	var walk func(n *Department, path []DepartmentPathNode) (int, error)
	walk = func(n *Department, path []DepartmentPathNode) (int, error) {
		switch state[n.ID] {
		case visiting:
			return 0, fmt.Errorf("%w: %q", ErrDepartmentCycle, n.ID)
		case finished:
			return n.TotalEndpointCount, nil
		}
		state[n.ID] = visiting

		path = append(path, DepartmentPathNode{ID: n.ID, Name: n.Name})
		n.Path = append([]DepartmentPathNode(nil), path...)

		total := n.DirectEndpointCount
		for _, child := range children[n.ID] {
			childTotal, err := walk(child, path)
			if err != nil {
				return 0, err
			}
			total += childTotal
		}
		n.TotalEndpointCount = total
		state[n.ID] = finished
		return total, nil
	}

	out := make([]Department, 0, len(nodes))
	var collect func(n *Department) error
	collect = func(n *Department) error {
		if _, err := walk(n, nil); err != nil {
			return err
		}
		out = append(out, *n)
		for _, child := range children[n.ID] {
			if err := collect(child); err != nil {
				return err
			}
		}
		return nil
	}
	for _, root := range roots {
		if err := collect(root); err != nil {
			return nil, err
		}
	}
	// Nodes not reachable from a root can only be part of a cycle because
	// orphan parents were rejected above.
	for _, n := range ptrs {
		if state[n.ID] != finished {
			if _, err := walk(n, nil); err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

func sortDepartments(nodes []*Department) {
	sort.SliceStable(nodes, func(i, j int) bool {
		if nodes[i].Name != nodes[j].Name {
			return nodes[i].Name < nodes[j].Name
		}
		return nodes[i].ID < nodes[j].ID
	})
}
