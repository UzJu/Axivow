package inventory

import (
	"context"
	"errors"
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
	// AssetTypeMCPTool is one tool exposed by an MCP server. Its observation
	// metadata carries server/tool/scope/hash_version/truncated/is_deferred;
	// the version hashes bind the tool identity and description.
	AssetTypeMCPTool AssetType = "mcp_tool"
	// AssetTypeUnknown keeps a forward-compatible report that this build does
	// not understand. It is never silently relabeled as an agent asset.
	AssetTypeUnknown AssetType = "unknown"
)

// Asset is the organization-level component definition.
type Asset struct {
	ID             string    `json:"id"`
	OrganizationID string    `json:"-"`
	AssetType      AssetType `json:"asset_type"`
	Name           string    `json:"name"`
	// AgentProduct is the AI product this asset belongs to (for example
	// claude-code or codex). Empty means the producer did not report a product;
	// it must not be treated as a shared/global asset.
	AgentProduct string `json:"agent_product"`
	// Description is the latest non-empty purpose description reported on the
	// asset's observations (for Skills, the SKILL.md front matter description).
	// Empty means nothing was collected; never infer one.
	Description string  `json:"description"`
	Observed    bool    `json:"observed"`
	Approved    bool    `json:"approved"`
	OwnerID     *string `json:"owner_id"`
	// ObservationEndpointCount counts distinct endpoints currently observing
	// the asset. It is not a usage count and does not sum observation rows.
	ObservationEndpointCount int        `json:"observation_endpoint_count"`
	LastObservedAt           *time.Time `json:"last_observed_at,omitempty"`
	CreatedAt                time.Time  `json:"created_at"`
	UpdatedAt                time.Time  `json:"updated_at"`
}

// AssetVersion is an immutable, content-addressed version of an asset.
type AssetVersion struct {
	ID             string `json:"id"`
	AssetID        string `json:"asset_id"`
	OrganizationID string `json:"-"`
	Version        string `json:"version"`
	ContentHash    string `json:"content_hash"`
	// SourceHash fingerprints the config/manifest that produced an asset with
	// no uploaded content (MCP, model endpoint, hook). Empty for content assets
	// whose identity comes from ContentHash.
	SourceHash       string     `json:"source_hash"`
	ContentAvailable bool       `json:"content_available"`
	ContentState     string     `json:"content_state"`
	ByteSize         int64      `json:"byte_size"`
	RetentionUntil   *time.Time `json:"retention_until"`
	CreatedAt        time.Time  `json:"created_at"`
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
	ID              string  `json:"-"`
	OrganizationID  string  `json:"-"`
	EndpointID      string  `json:"endpoint_id"`
	AssetID         string  `json:"asset_id"`
	AssetVersionID  *string `json:"asset_version_id"`
	AgentProduct    string  `json:"agent_product"`
	SourceScope     string  `json:"source_scope"`
	SourceKey       string  `json:"source_key"`
	SourcePath      string  `json:"source_path"`
	PermissionState string  `json:"permission_state"`
	State           string  `json:"state"`
	// Metadata carries scrubbed Agent evidence (install path, version,
	// transport, component counts). Never contains credential values.
	Metadata    map[string]any `json:"metadata,omitempty"`
	FirstSeenAt time.Time      `json:"first_seen_at"`
	LastSeenAt  time.Time      `json:"last_seen_at"`
	// EndpointHostname is joined from endpoints for investigator-facing views.
	// It is empty when the endpoint row was removed; callers must fall back to
	// EndpointID rather than treating the observation as unattributed.
	EndpointHostname string `json:"endpoint_hostname,omitempty"`
	// EndpointOwner is the organization-recorded device owner, joined from
	// endpoints. Nil means the endpoint has no registered owner.
	EndpointOwner *EndpointOwner `json:"endpoint_owner"`
	// AddressClass is set for model_endpoint observations only.
	AddressClass EndpointAddressClass `json:"address_class,omitempty"`
}

// EndpointAsset is one asset observation scoped to an endpoint, used by the
// endpoint detail view ("这台主机上有哪些东西").
type EndpointAsset struct {
	AssetID         string         `json:"asset_id"`
	AssetType       AssetType      `json:"asset_type"`
	Name            string         `json:"name"`
	AgentProduct    string         `json:"agent_product"`
	SourceScope     string         `json:"source_scope"`
	SourceKey       string         `json:"source_key"`
	SourcePath      string         `json:"source_path"`
	PermissionState string         `json:"permission_state"`
	State           string         `json:"state"`
	Metadata        map[string]any `json:"metadata,omitempty"`
	Version         string         `json:"version,omitempty"`
	ContentHash     string         `json:"content_hash,omitempty"`
	ObservedAt      time.Time      `json:"-"`
	// AddressClass is set for model_endpoint assets only; it classifies the
	// reported endpoint or base_url evidence.
	AddressClass EndpointAddressClass `json:"address_class,omitempty"`
	// ModelIdentity is set for model_endpoint assets only. A model declaration
	// and the provider configuration it references share one identity so
	// consumers can count the logical model once.
	ModelIdentity string `json:"model_identity,omitempty"`
}

// EndpointProduct summarizes one AI product's assets on an endpoint. It is
// aggregated from observed assets and coverage gaps; observations without an
// agent_product are excluded because their ownership is unknown.
type EndpointProduct struct {
	AgentProduct   string                        `json:"agent_product"`
	ProductVersion string                        `json:"product_version"`
	AdapterVersion string                        `json:"adapter_version"`
	AssetCount     int64                         `json:"asset_count"`
	CoverageCount  int64                         `json:"coverage_count"`
	Installations  []EndpointProductInstallation `json:"installations,omitempty"`
}

// EndpointProductInstallation is one currently observed physical distribution.
type EndpointProductInstallation struct {
	Surface     string `json:"surface"`
	Version     string `json:"version"`
	InstallPath string `json:"install_path"`
}

// AssetFilter narrows the asset listing. AgentProduct and EndpointID match via
// endpoint observations, so an asset is returned when any observation has the
// requested product/endpoint.
type AssetFilter struct {
	Query        string
	AssetType    AssetType
	Approved     *bool
	AgentProduct string
	EndpointID   string
}

// ErrInvalidCursor reports an unreadable pagination cursor supplied by a
// caller. Handlers translate it to 400 instead of passing it to the database.
var ErrInvalidCursor = errors.New("inventory: invalid cursor")

// AssetObservationFilter narrows one asset's observation list. Query matches
// the joined endpoint hostname and the observation's source path.
type AssetObservationFilter struct {
	Query        string
	State        string
	AgentProduct string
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
	// ListAssetObservations returns one page of observations for an asset,
	// ordered by last_seen_at DESC, id DESC. The cursor is opaque; an unreadable
	// cursor returns ErrInvalidCursor.
	ListAssetObservations(ctx context.Context, orgID, assetID, cursor string, limit int, filter AssetObservationFilter) ([]EndpointAssetObservation, string, error)
	// CountAssetObservations counts the observations matching filter, ignoring
	// pagination, so callers can show a total next to a truncated or paged list.
	CountAssetObservations(ctx context.Context, orgID, assetID string, filter AssetObservationFilter) (int, error)
	// CountAssets counts assets matching filter in the same way ListAssets
	// selects them, so paged lists can report a total.
	CountAssets(ctx context.Context, orgID string, filter AssetFilter) (int, error)
	// EndpointAssets returns the successfully identified assets for one
	// endpoint: state=observed and permission_state observed or empty. A
	// non-empty agentProduct narrows the result to one AI product.
	EndpointAssets(ctx context.Context, orgID, endpointID, agentProduct string) ([]EndpointAsset, error)
	// EndpointCoverage returns the current observations that are not a
	// successful identification (not_found/unsupported/permission_denied);
	// tombstoned history is deliberately excluded from the current view. A
	// non-empty agentProduct narrows the result to one AI product.
	EndpointCoverage(ctx context.Context, orgID, endpointID, agentProduct string) ([]EndpointAsset, error)
	// EndpointProducts aggregates per-product asset and coverage counts for one
	// endpoint, excluding observations without an agent_product.
	EndpointProducts(ctx context.Context, orgID, endpointID string) ([]EndpointProduct, error)
	// ObservedScopes returns the distinct source scopes with at least one
	// observed observation for one endpoint. A non-empty agentProduct narrows
	// the result to that product; empty keeps the legacy endpoint-wide behavior.
	ObservedScopes(ctx context.Context, orgID, endpointID, agentProduct string) ([]string, error)
	ApproveAsset(ctx context.Context, orgID, assetID string, approved bool, ownerID *string) (Asset, error)

	// UpsertAssetObservation idempotently records an observation and the asset
	// and version it references.
	UpsertAssetObservation(ctx context.Context, orgID string, asset Asset, version AssetVersion, obs EndpointAssetObservation) error
	// TombstoneAbsentObservations marks observations not in presentSourceKeys
	// as removed for a (endpoint, agent_product, source_scope) pair. An empty
	// agentProduct keeps the legacy endpoint-wide behavior for older agents.
	TombstoneAbsentObservations(ctx context.Context, orgID, endpointID, agentProduct, sourceScope string, presentSourceKeys []string) error
	// ApplyAssetSnapshot 在单个事务内写入一次资产快照的全部观测、墓碑，并
	// 只为触达的 (endpoint, product) 标记脏桶；汇总由异步投影器重算，本方法
	// 不得同步重算 rollup。
	ApplyAssetSnapshot(ctx context.Context, orgID, endpointID string, in AssetSnapshotWrite) error

	SkillContentExists(ctx context.Context, orgID, sha256 string) (bool, error)
	StoreSkillContent(ctx context.Context, orgID string, content SkillContent) error
	GetSkillContent(ctx context.Context, orgID, sha256 string) (SkillContent, error)
}

// AssetSnapshotObservation 是一次快照中单个资产的三件套：资产、版本身份与
// 端点观测。store 必须在同一事务内写入三者。
type AssetSnapshotObservation struct {
	Asset       Asset
	Version     AssetVersion
	Observation EndpointAssetObservation
}

// AssetSnapshotTombstone 把一次 complete 扫描中缺失的观测置为 removed。
type AssetSnapshotTombstone struct {
	AgentProduct      string
	SourceScope       string
	PresentSourceKeys []string
}

// AssetSnapshotWrite 是一次资产快照的完整写入输入。
type AssetSnapshotWrite struct {
	Observations []AssetSnapshotObservation
	Tombstones   []AssetSnapshotTombstone
	// Products 是本次快照触达的全部 agent_product（含空串的旧 Agent 语义），
	// 每个产品会被标记一次脏桶。
	Products []string
}

// InventoryRollupProjector 是异步投影器的最小端口，由 postgres.Store 实现。
type InventoryRollupProjector interface {
	// ProjectInventoryRollups 领取至多 limit 个脏桶并重算，返回本次投影数。
	ProjectInventoryRollups(ctx context.Context, limit int) (int, error)
}
