package inventory

import (
	"context"
	"time"
)

// ModelEndpointUsage is one model identity aggregated across every terminal
// that reported it. Model identity is derived from the observed metadata
// (declared model + provider, endpoint address, or environment variable), so
// thousands of per-user or per-host observations collapse into one row.
type ModelEndpointUsage struct {
	// Key is the internal identity key; HTTP exposes an encoded form so it can
	// be used as a path segment.
	Key  string `json:"key"`
	Name string `json:"name"`
	// Kind is "model" (declared), "endpoint" (bare address/env evidence) or
	// "provider" (provider configuration without a declaration). Provider
	// configurations are never counted or labeled as models.
	Kind          string              `json:"kind"`
	Metadata      map[string]any      `json:"metadata,omitempty"`
	AssetCount    int64               `json:"asset_count"`
	EndpointCount int64               `json:"endpoint_count"`
	ApprovedCount int64               `json:"approved_count"`
	CoverageCount int64               `json:"coverage_count"`
	FirstSeenAt   *time.Time          `json:"first_seen_at,omitempty"`
	LastSeenAt    *time.Time          `json:"last_seen_at,omitempty"`
	Products      []ModelUsageProduct `json:"products"`
}

// ModelUsageProduct is one AI Agent product's share of a model's usage.
type ModelUsageProduct struct {
	AgentProduct  string `json:"agent_product"`
	EndpointCount int64  `json:"endpoint_count"`
	AssetCount    int64  `json:"asset_count"`
}

// ModelUsageSummary is the filtered overview shown above the model list. It is
// independent of cursor pagination.
type ModelUsageSummary struct {
	ModelCount    int64 `json:"model_count"`
	EndpointCount int64 `json:"endpoint_count"`
	ProductCount  int64 `json:"product_count"`
	PendingAssets int64 `json:"pending_assets"`
	CoverageCount int64 `json:"coverage_count"`
}

// ModelUsageFilter narrows model usage without loading every observation.
type ModelUsageFilter struct {
	// Query matches the model identity, asset name and endpoint hostname.
	Query        string
	AgentProduct string
	EndpointID   string
	Approved     *bool
}

// ModelEndpointObservation is one terminal's observation of a model, joined
// with the endpoint identity so drill-downs need no second inventory call.
type ModelEndpointObservation struct {
	EndpointID       string         `json:"endpoint_id"`
	EndpointHostname string         `json:"endpoint_hostname"`
	EndpointOS       string         `json:"endpoint_os"`
	EndpointStatus   string         `json:"endpoint_status"`
	AgentProduct     string         `json:"agent_product"`
	SourceScope      string         `json:"source_scope"`
	SourceKey        string         `json:"source_key"`
	SourcePath       string         `json:"source_path"`
	PermissionState  string         `json:"permission_state"`
	State            string         `json:"state"`
	Metadata         map[string]any `json:"metadata,omitempty"`
	FirstSeenAt      time.Time      `json:"first_seen_at"`
	LastSeenAt       time.Time      `json:"last_seen_at"`
}

// ModelUsageStore is implemented by the asset store. It is kept separate from
// AssetStore so callers that only aggregate usage do not depend on the whole
// asset persistence surface.
type ModelUsageStore interface {
	// ListModelUsage returns one page of model identities, most used first.
	// The caller passes the already validated offset and limit.
	ListModelUsage(ctx context.Context, orgID string, filter ModelUsageFilter, offset, limit int) ([]ModelEndpointUsage, error)
	ModelUsageSummary(ctx context.Context, orgID string, filter ModelUsageFilter) (ModelUsageSummary, error)
	// ListModelUsageObservations pages one model identity's terminal
	// observations, newest first, and returns the filtered total. query
	// matches the endpoint hostname.
	ListModelUsageObservations(ctx context.Context, orgID, groupKey, agentProduct, query string, offset, limit int) ([]ModelEndpointObservation, int64, error)
}
