// Package inventory 定义 Agent 侧资产快照模型，字段对齐 api/events/v1/asset-snapshot.schema.json。
package inventory

import "time"

// AssetType 区分 AI BOM 资产种类。
type AssetType string

const (
	AssetAgent         AssetType = "agent"
	AssetSkill         AssetType = "skill"
	AssetMCPServer     AssetType = "mcp_server"
	AssetMCPTool       AssetType = "mcp_tool"
	AssetPlugin        AssetType = "plugin"
	AssetPrompt        AssetType = "prompt"
	AssetModelEndpoint AssetType = "model_endpoint"
	AssetHook          AssetType = "hook"
)

// PermissionState 描述采集时对该来源的访问权限状态。
//
// 资产条目只表达“存在证据”：产品未安装、来源不存在时不产生条目，也不计为
// 覆盖缺口。PermissionNotFound 仅用于产品配置/清单明确声明存在、但磁盘上
// 缺失的来源（例如 profile 选中的 bundle、显式配置的 CLI 路径），不得用于
// 表达“产品未安装”。
type PermissionState string

const (
	PermissionObserved    PermissionState = "observed"
	PermissionDenied      PermissionState = "permission_denied"
	PermissionNotFound    PermissionState = "not_found"
	PermissionUnsupported PermissionState = "unsupported"
)

// Asset 是产品无关的资产条目。敏感凭证值（token、API key、header/env 值）绝不进入此处。
type Asset struct {
	AssetID         string          `json:"asset_id"`
	AssetType       AssetType       `json:"asset_type"`
	Version         string          `json:"version,omitempty"`
	ContentHash     string          `json:"content_hash,omitempty"`
	ContentState    string          `json:"content_state,omitempty"`
	SourceScope     string          `json:"source_scope"`
	SourcePath      string          `json:"source_path,omitempty"`
	SourceKey       string          `json:"source_key"`
	SourceHash      string          `json:"source_hash,omitempty"`
	PermissionState PermissionState `json:"permission_state"`
	Confidence      float64         `json:"confidence,omitempty"`
	AgentProduct    string          `json:"agent_product"`
	ProductVersion  string          `json:"product_version,omitempty"`
	AdapterVersion  string          `json:"adapter_version,omitempty"`
	Relationships   []Relationship  `json:"relationships,omitempty"`
	Metadata        map[string]any  `json:"metadata,omitempty"`
	ObservedAt      time.Time       `json:"observed_at"`
}

// Relationship 表示资产间的有向关系。
type Relationship struct {
	SrcAssetID string `json:"src_asset_id"`
	DstAssetID string `json:"dst_asset_id"`
	Relation   string `json:"relation"`
	Version    string `json:"version,omitempty"`
}

// ScopeOutcome 描述一次范围扫描的结果性质。空值表示旧版本 Agent 未上报，
// 消费方按 Complete 解释。
type ScopeOutcome string

const (
	ScopeOutcomeComplete      ScopeOutcome = "complete"
	ScopeOutcomePartial       ScopeOutcome = "partial"
	ScopeOutcomeUnsupported   ScopeOutcome = "unsupported"
	ScopeOutcomeNotApplicable ScopeOutcome = "not_applicable"
)

// ScopeResult 是一次扫描中某个根目录（用户主目录或项目目录）的结果。
// 即使该范围没有资产也会上报，用于区分“检查过且为空”和“没有检查”。
type ScopeResult struct {
	ScopeKey   string       `json:"scope_key"`
	Kind       string       `json:"kind"`
	Path       string       `json:"path"`
	Complete   bool         `json:"complete"`
	AssetCount int          `json:"asset_count"`
	Reason     string       `json:"reason,omitempty"`
	Outcome    ScopeOutcome `json:"outcome,omitempty"`
}

// Snapshot 是一次发现扫描的结果。AgentProduct 标识产出该快照的产品；
// 每个产品单独构建并上报，complete 与去重都按产品隔离。
type Snapshot struct {
	ScanID       string        `json:"scan_id"`
	SourceScope  string        `json:"source_scope"`
	AgentProduct string        `json:"agent_product,omitempty"`
	Complete     bool          `json:"complete"`
	Assets       []Asset       `json:"items"`
	Scopes       []ScopeResult `json:"scopes,omitempty"`
	ObservedAt   time.Time     `json:"observed_at"`
}
