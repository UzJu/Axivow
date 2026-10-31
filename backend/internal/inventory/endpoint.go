package inventory

import (
	"context"
	"errors"
	"time"
)

// ErrNotFound is returned when an endpoint or group does not exist in scope.
var ErrNotFound = errors.New("inventory: not found")

// EndpointStatus is the lifecycle state of an enrolled endpoint.
type EndpointStatus string

const (
	EndpointRegistered     EndpointStatus = "registered"
	EndpointOnline         EndpointStatus = "online"
	EndpointOffline        EndpointStatus = "offline"
	EndpointDegraded       EndpointStatus = "degraded"
	EndpointUpgradePending EndpointStatus = "upgrade_pending"
	EndpointUpgrading      EndpointStatus = "upgrading"
	EndpointRollback       EndpointStatus = "rollback"
	EndpointRevoked        EndpointStatus = "revoked"
	EndpointUninstalling   EndpointStatus = "uninstalling"
	EndpointUninstalled    EndpointStatus = "uninstalled"
)

// Capability is an endpoint-reported observable/controllable capability.
type Capability struct {
	AgentProduct   string   `json:"agent_product"`
	ProductVersion string   `json:"product_version"`
	AdapterVersion string   `json:"adapter_version"`
	Surface        string   `json:"surface"`
	Capability     string   `json:"capability"`
	State          string   `json:"state"`
	Actions        []string `json:"actions"`
	Reason         string   `json:"reason"`
}

// Endpoint is the device inventory domain object.
type Endpoint struct {
	ID              string         `json:"id"`
	OrganizationID  string         `json:"-"`
	Hostname        string         `json:"hostname"`
	OS              string         `json:"os"`
	Architecture    string         `json:"architecture"`
	GroupID         *string        `json:"group_id"`
	Status          EndpointStatus `json:"status"`
	InstallationID  string         `json:"installation_id"`
	AgentVersion    string         `json:"agent_version"`
	PolicyVersion   string         `json:"policy_version"`
	LastHeartbeatAt *time.Time     `json:"last_heartbeat_at"`
	LastSeenAt      *time.Time     `json:"last_seen_at"`
	SpoolDepth      int64          `json:"spool_depth"`
	Capabilities    []Capability   `json:"capabilities"`
	CreatedAt       time.Time      `json:"created_at"`
}

// EndpointFilter narrows the endpoint listing.
type EndpointFilter struct {
	Status  EndpointStatus
	GroupID string
}

// EndpointGroup is a device group. Groups are organization-scoped and
// referenced by policy assignment, upgrade rollout and enrollment.
type EndpointGroup struct {
	ID             string            `json:"id"`
	OrganizationID string            `json:"-"`
	Name           string            `json:"name"`
	Labels         map[string]string `json:"labels"`
	CreatedAt      time.Time         `json:"created_at"`
}

// EndpointGroupCreate carries group mutations (create and update).
type EndpointGroupCreate struct {
	Name   string
	Labels map[string]string
}

// Store is the persistence port for endpoint inventory. Like the identity
// store, every method is explicitly organization-scoped.
type Store interface {
	ListEndpoints(ctx context.Context, orgID, cursor string, limit int, filter EndpointFilter) ([]Endpoint, string, error)
	GetEndpoint(ctx context.Context, orgID, endpointID string) (Endpoint, error)

	ListEndpointGroups(ctx context.Context, orgID, cursor string, limit int) ([]EndpointGroup, string, error)
	GetEndpointGroup(ctx context.Context, orgID, groupID string) (EndpointGroup, error)
	CreateEndpointGroup(ctx context.Context, orgID string, input EndpointGroupCreate) (EndpointGroup, error)
	UpdateEndpointGroup(ctx context.Context, orgID, groupID string, input EndpointGroupCreate) (EndpointGroup, error)
}
