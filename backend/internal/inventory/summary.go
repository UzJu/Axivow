package inventory

import "context"

// EndpointInventorySummary is the inventory a console list row needs, without
// per-endpoint process evidence. It is batched so the endpoint list does not
// issue one full inventory request per row.
type EndpointInventorySummary struct {
	EndpointID string           `json:"endpoint_id"`
	Assets     []EndpointAsset  `json:"assets"`
	Coverage   []EndpointAsset  `json:"coverage"`
	Scopes     []DiscoveryScope `json:"scopes"`
}

// OrgInventoryStats aggregates the AI BOM for one organization. Component
// counts use distinct assets; model stats follow the same identity and
// address-class rules as the endpoint inventory views.
type OrgInventoryStats struct {
	Endpoints      int            `json:"endpoints"`
	StatusCounts   map[string]int `json:"status_counts"`
	AgentProducts  []string       `json:"agent_products"`
	Unattributed   int            `json:"unattributed"`
	Components     map[string]int `json:"components"`
	ComponentTotal int            `json:"component_total"`
	ModelTotal     int            `json:"model_total"`
	ModelRelay     int            `json:"model_relay"`
	ModelClasses   map[string]int `json:"model_classes"`
}

// ProductSummary aggregates one AI product across the fleet for the AI BOM
// product view. RiskAssetIDs lists the assets that can carry risk evidence so
// the console can join the permission-gated risk read model; the list is
// capped and flagged when truncated.
type ProductSummary struct {
	AgentProduct  string         `json:"agent_product"`
	EndpointCount int            `json:"endpoint_count"`
	AssetCount    int            `json:"asset_count"`
	CoverageCount int            `json:"coverage_count"`
	Versions      []string       `json:"versions"`
	Components    map[string]int `json:"components"`
	// InstallSurfaces counts identified agent assets per reported surface
	// (cli/desktop/...), so the console can show installation locations
	// without loading every endpoint inventory.
	InstallSurfaces map[string]int `json:"install_surfaces"`
	// InstallUnreadable counts agent assets that could not be read
	// (permission_denied/unsupported coverage), distinguishing "no install"
	// from "install evidence unreadable".
	InstallUnreadable int            `json:"install_unreadable"`
	ModelTotal        int            `json:"model_total"`
	ModelRelay        int            `json:"model_relay"`
	ModelClasses      map[string]int `json:"model_classes"`
	RiskAssetIDs      []string       `json:"risk_asset_ids"`
	RiskIDsTruncated  bool           `json:"risk_ids_truncated"`
}

// InventorySummaryStore is the console aggregation surface. It is separate
// from Store and AssetStore so test fakes for the write paths stay small.
type InventorySummaryStore interface {
	EndpointInventorySummaries(ctx context.Context, orgID string, endpointIDs []string) ([]EndpointInventorySummary, error)
	OrgInventoryStats(ctx context.Context, orgID string) (OrgInventoryStats, error)
	ListProductSummaries(ctx context.Context, orgID, cursor string, limit int, query, endpointID string) ([]ProductSummary, string, error)
	CountProductSummaries(ctx context.Context, orgID, query, endpointID string) (int, error)
	ListUnattributedAssets(ctx context.Context, orgID, cursor string, limit int) ([]EndpointAsset, string, error)
}
