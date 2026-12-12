package inventory

import (
	"context"
	"time"
)

// MCPToolFilter narrows the per-tool MCP catalogue. Query matches the server,
// tool, scope or source key. Server/Tool/Scope are exact matches. Product and
// endpoint filters match through endpoint observations.
type MCPToolFilter struct {
	Query            string
	Server           string
	Tool             string
	Scope            string
	AgentProduct     string
	EndpointID       string
	EndpointHostname string
}

// MCPToolHashVariant is one distinct hash observed for a server/tool/scope
// across endpoints. More than one variant means endpoints disagree (drift).
type MCPToolHashVariant struct {
	Hash          string `json:"hash"`
	EndpointCount int64  `json:"endpoint_count"`
	// Endpoints is bounded so a large fleet cannot bloat one row.
	Endpoints []string `json:"endpoints"`
}

// MCPToolSummary is one MCP tool aggregated across endpoints. Hash is the
// effective identity hash (content hash preferred, source hash as fallback)
// from the newest observation. PreviousHash is the previous distinct hash
// recorded for the same server/tool/scope, when one exists.
type MCPToolSummary struct {
	// AssetID belongs to the newest observation; it can be used with the asset
	// detail API to inspect the full version history and observations.
	AssetID   string `json:"asset_id"`
	Server    string `json:"server"`
	Tool      string `json:"tool"`
	Scope     string `json:"scope"`
	SourceKey string `json:"source_key"`
	// Hash is content_hash when present, otherwise source_hash.
	Hash         string `json:"hash"`
	ContentHash  string `json:"content_hash"`
	SourceHash   string `json:"source_hash"`
	PreviousHash string `json:"previous_hash"`
	HashVersion  string `json:"hash_version"`
	// Truncated means the Agent recorded the description only partially.
	Truncated bool `json:"truncated"`
	// Deferred means the tool listing was deferred rather than collected.
	Deferred    bool       `json:"is_deferred"`
	ChangedAt   *time.Time `json:"changed_at"`
	FirstSeenAt time.Time  `json:"first_seen_at"`
	LastSeenAt  time.Time  `json:"last_seen_at"`

	EndpointCount int64    `json:"endpoint_count"`
	ProductCount  int64    `json:"product_count"`
	Products      []string `json:"products"`

	HashVariants []MCPToolHashVariant `json:"hash_variants"`
	// Drift is true when endpoints currently report more than one hash.
	Drift bool `json:"drift"`
	// Changed is true when the newest hash differs from a previous version.
	Changed bool `json:"changed"`

	// ApprovalStatus is the hash-level approval state of these hashes:
	// approved, unapproved, drift or unknown. Empty means the reporting port did
	// not evaluate approval (legacy callers) and must not be read as approved.
	ApprovalStatus string `json:"approval_status"`
	// ApprovedHash is the active approved hash for the asset, when one exists.
	// For drift it is the hash that was approved before the current definition.
	ApprovedHash     string `json:"approved_hash"`
	ApprovedHashKind string `json:"approved_hash_kind"`
}

// MCPToolStore is the reporting port for per-tool MCP assets. It is separate
// from AssetStore so existing stores and fakes do not grow reporting concerns.
type MCPToolStore interface {
	ListMCPTools(ctx context.Context, orgID string, filter MCPToolFilter, limit, offset int) ([]MCPToolSummary, int64, error)
}
