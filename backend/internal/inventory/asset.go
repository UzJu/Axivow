package inventory

import (
	"context"
	"time"
)

// AssetType discriminates asset kinds across the AI BOM.
type AssetType string

const (
	AssetTypeAgent         AssetType = "agent"
	AssetTypeSkill         AssetType = "skill"
	AssetTypeMCPServer     AssetType = "mcp_server"
	AssetTypePlugin        AssetType = "plugin"
	AssetTypePrompt        AssetType = "prompt"
	AssetTypeModelEndpoint AssetType = "model_endpoint"
	AssetTypeHook          AssetType = "hook"
	AssetTypeWorkspace     AssetType = "workspace"
)

// Asset is the organization-level component definition.
type Asset struct {
	ID             string    `json:"id"`
	OrganizationID string    `json:"-"`
	AssetType      AssetType `json:"asset_type"`
	Name           string    `json:"name"`
	Observed       bool      `json:"observed"`
	Approved       bool      `json:"approved"`
	OwnerID        *string   `json:"owner_id"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

// AssetVersion is an immutable, content-addressed version of an asset.
type AssetVersion struct {
	ID             string     `json:"id"`
	AssetID        string     `json:"asset_id"`
	OrganizationID string     `json:"-"`
	Version        string     `json:"version"`
	ContentHash    string     `json:"content_hash"`
	ContentState   string     `json:"content_state"`
	ByteSize       int64      `json:"byte_size"`
	RetentionUntil *time.Time `json:"retention_until"`
	CreatedAt      time.Time  `json:"created_at"`
}

// AssetRelationship links two assets with a typed relation.
type AssetRelationship struct {
	SrcAssetID string `json:"src_asset_id"`
	DstAssetID string `json:"dst_asset_id"`
	Relation   string `json:"relation"`
	Version    string `json:"version"`
}

// EndpointAssetObservation is one endpoint's observation of an asset within a
// source scope.
type EndpointAssetObservation struct {
	ID              string    `json:"-"`
	OrganizationID  string    `json:"-"`
	EndpointID      string    `json:"endpoint_id"`
	AssetID         string    `json:"asset_id"`
	AssetVersionID  *string   `json:"asset_version_id"`
	SourceScope     string    `json:"source_scope"`
	SourceKey       string    `json:"source_key"`
	SourcePath      string    `json:"source_path"`
	PermissionState string    `json:"permission_state"`
	State           string    `json:"state"`
	FirstSeenAt     time.Time `json:"first_seen_at"`
	LastSeenAt      time.Time `json:"last_seen_at"`
}

// AssetFilter narrows the asset listing.
type AssetFilter struct {
	AssetType AssetType
	Approved  *bool
}

// SkillContent is the immutable, content-addressed archive of a Skill.
type SkillContent struct {
	ID             string
	OrganizationID string
	SHA256         string
	AssetVersionID *string
	Archive        []byte
	Manifest       []byte
	ByteSize       int64
	RetentionUntil *time.Time
	CreatedAt      time.Time
}

// AssetApprovalPatch carries an approval mutation.
type AssetApprovalPatch struct {
	Approved bool
	OwnerID  *string
	Reason   string
}

// AssetStore is the persistence port for asset inventory and Skill content.
type AssetStore interface {
	ListAssets(ctx context.Context, orgID, cursor string, limit int, filter AssetFilter) ([]Asset, string, error)
	GetAsset(ctx context.Context, orgID, assetID string) (Asset, error)
	GetAssetVersions(ctx context.Context, orgID, assetID string) ([]AssetVersion, error)
	// FindAssetVersionByHash returns the newest version id for a content hash.
	FindAssetVersionByHash(ctx context.Context, orgID, contentHash string) (string, bool, error)
	GetAssetRelationships(ctx context.Context, orgID, assetID string) ([]AssetRelationship, error)
	GetAssetObservations(ctx context.Context, orgID, assetID string) ([]EndpointAssetObservation, error)
	ApproveAsset(ctx context.Context, orgID, assetID string, approved bool, ownerID *string) (Asset, error)

	// UpsertAssetObservation idempotently records an observation and the asset
	// and version it references.
	UpsertAssetObservation(ctx context.Context, orgID string, asset Asset, version AssetVersion, obs EndpointAssetObservation) error
	// TombstoneAbsentObservations marks observations not in presentSourceKeys
	// as removed for a (endpoint, source_scope) pair.
	TombstoneAbsentObservations(ctx context.Context, orgID, endpointID, sourceScope string, presentSourceKeys []string) error

	SkillContentExists(ctx context.Context, orgID, sha256 string) (bool, error)
	StoreSkillContent(ctx context.Context, orgID string, content SkillContent) error
	GetSkillContent(ctx context.Context, orgID, sha256 string) (SkillContent, error)
}
