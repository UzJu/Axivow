package inventory

import (
	"context"
	"time"
)

// DiscoveryScope is the outcome of scanning one root for one AI product. It is
// reported even when the scope produced no assets.
//
// Outcome is the agent-reported scope outcome (complete, partial, unsupported,
// not_applicable). The empty string means the agent did not report one, so
// consumers treat it as complete for backward compatibility.
type DiscoveryScope struct {
	AgentProduct string    `json:"agent_product"`
	ScopeKey     string    `json:"scope_key"`
	Kind         string    `json:"kind"`
	Path         string    `json:"path"`
	Complete     bool      `json:"complete"`
	Outcome      string    `json:"outcome,omitempty"`
	AssetCount   int64     `json:"asset_count"`
	Reason       string    `json:"reason"`
	ObservedAt   time.Time `json:"observed_at"`
}

// DiscoveryScopeStore persists scan-scope reports. It is separate from
// AssetStore so existing stores and fakes do not grow this concern.
type DiscoveryScopeStore interface {
	ReplaceDiscoveryScopes(ctx context.Context, orgID, endpointID, agentProduct string, scopes []DiscoveryScope, complete bool) error
	ListDiscoveryScopes(ctx context.Context, orgID, endpointID string) ([]DiscoveryScope, error)
}
