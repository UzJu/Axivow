package inventory

import (
	"context"
	"time"
)

// MCPServerFilter narrows the MCP server catalogue. Query matches the server
// name, command or endpoint; AgentProduct and EndpointID match observations.
type MCPServerFilter struct {
	Query            string
	AgentProduct     string
	EndpointID       string
	EndpointHostname string
	// AssetID narrows the list to one server; the console uses it to restore a
	// deep-linked detail drawer without loading the surrounding page.
	AssetID string
}

// MCPServerSummary is one MCP Server aggregated across every endpoint. Usage
// counts are computed in PostgreSQL so the console never loads all endpoints.
type MCPServerSummary struct {
	AssetID             string                 `json:"asset_id"`
	Name                string                 `json:"name"`
	Transport           string                 `json:"transport"`
	Target              string                 `json:"target"`
	EndpointCount       int64                  `json:"endpoint_count"`
	ProductCount        int64                  `json:"product_count"`
	Products            []string               `json:"products"`
	CoverageCount       int64                  `json:"coverage_count"`
	Observed            bool                   `json:"observed"`
	Approved            bool                   `json:"approved"`
	UpdatedAt           time.Time              `json:"updated_at"`
	Configuration       MCPServerConfiguration `json:"-"`
	ToolInventoryListed bool                   `json:"-"`
	ToolInventoryIssue  string                 `json:"-"`
}

// MCPServerConfiguration holds the fields from one observed configuration.
// Arguments are used internally for risk checks and are excluded from the API.
type MCPServerConfiguration struct {
	Transport string
	Command   string
	Endpoint  string
	Args      []string
}

// MCPProductFacet is one AI product's share of the MCP catalogue.
type MCPProductFacet struct {
	AgentProduct string `json:"agent_product"`
	Count        int64  `json:"count"`
}

// MCPSummaryTotals powers the page header without client-side aggregation.
type MCPSummaryTotals struct {
	Servers          int64             `json:"servers"`
	Endpoints        int64             `json:"endpoints"`
	Products         int64             `json:"products"`
	Coverage         int64             `json:"coverage"`
	ProductBreakdown []MCPProductFacet `json:"product_breakdown"`
}

// MCPUsageRow is one endpoint/agent observation of an MCP Server.
type MCPUsageRow struct {
	EndpointID string `json:"endpoint_id"`
	Hostname   string `json:"hostname"`
	// EndpointOwner is the organization-recorded device owner. Nil means no
	// owner has been registered.
	EndpointOwner   *EndpointOwner `json:"endpoint_owner"`
	EndpointStatus  string         `json:"endpoint_status"`
	AgentProduct    string         `json:"agent_product"`
	SourceScope     string         `json:"source_scope"`
	SourcePath      string         `json:"source_path"`
	PermissionState string         `json:"permission_state"`
	State           string         `json:"state"`
	LastSeenAt      time.Time      `json:"last_seen_at"`
}

// MCPServerStore is the reporting port for the MCP catalogue. It is separate
// from AssetStore so existing stores and fakes do not grow reporting concerns.
type MCPServerStore interface {
	ListMCPServers(ctx context.Context, orgID string, filter MCPServerFilter, limit, offset int) ([]MCPServerSummary, int64, error)
	MCPSummary(ctx context.Context, orgID string) (MCPSummaryTotals, error)
	ListMCPUsage(ctx context.Context, orgID, assetID, query string, limit, offset int) ([]MCPUsageRow, int64, error)
}
