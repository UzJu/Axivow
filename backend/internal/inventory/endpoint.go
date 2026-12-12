package inventory

import (
	"context"
	"errors"
	"time"
)

// ErrNotFound is returned when an endpoint or group does not exist in scope.
var (
	ErrNotFound                  = errors.New("inventory: not found")
	ErrEnrollmentTokenConsumed   = errors.New("inventory: enrollment token already consumed")
	ErrEnrollmentTokenExpired    = errors.New("inventory: enrollment token expired")
	ErrEnrollmentTokenOSMismatch = errors.New("inventory: enrollment token bound to another OS")
	// ErrEndpointNotDeletable 表示端点仍在册：必须先撤销或卸载，才能永久
	// 删除记录及其派生数据，避免一次误操作使在线 Agent 失联并清除证据。
	ErrEndpointNotDeletable = errors.New("inventory: endpoint must be revoked or uninstalled before deletion")
)

// EndpointStatus is the lifecycle state of an enrolled endpoint.
type EndpointStatus string

const (
	EndpointRegistered     EndpointStatus = "registered"
	EndpointOnline         EndpointStatus = "online"
	EndpointOffline        EndpointStatus = "offline"
	EndpointDegraded       EndpointStatus = "degraded"
	EndpointUpgradePending EndpointStatus = "upgrade_pending"
	EndpointUpgrading      EndpointStatus = "upgrading"
	// EndpointUpgradeFailed marks an Agent-reported upgrade failure. The
	// endpoint stays enrolled and is retryable; it is not a security verdict.
	EndpointUpgradeFailed        EndpointStatus = "upgrade_failed"
	EndpointRollback             EndpointStatus = "rollback"
	EndpointRevoked              EndpointStatus = "revoked"
	EndpointUninstalling         EndpointStatus = "uninstalling"
	EndpointUninstallUnconfirmed EndpointStatus = "uninstall_unconfirmed"
	EndpointUninstallLost        EndpointStatus = "uninstall_lost"
	EndpointUninstalled          EndpointStatus = "uninstalled"
	// EndpointUninstallFailed marks an uninstall the Agent reported as failed.
	// The endpoint remains enrolled (token intact) so cleanup can be retried.
	EndpointUninstallFailed EndpointStatus = "uninstall_failed"
	// EndpointUninstallPartial marks an uninstall that removed only part of the
	// Axivow-owned components. It is never treated as uninstalled.
	EndpointUninstallPartial EndpointStatus = "uninstall_partial"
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

// EndpointOwner is the employee name and optional account recorded on a
// terminal. It is organization metadata only; it is not an Axivow login.
type EndpointOwner struct {
	Name    string `json:"name"`
	Account string `json:"account"`
}

// NewEndpointOwner returns nil when no owner is recorded so read-model rows
// carry null instead of an empty object.
func NewEndpointOwner(name, account string) *EndpointOwner {
	if name == "" && account == "" {
		return nil
	}
	return &EndpointOwner{Name: name, Account: account}
}

// DepartmentRef is the department decoration attached to an endpoint row.
type DepartmentRef struct {
	ID   string               `json:"id"`
	Name string               `json:"name"`
	Path []DepartmentPathNode `json:"path"`
}

// EndpointUpgrade is the endpoint's latest platform-initiated upgrade action,
// including the progress stage the Agent reported. It stays attached after a
// terminal outcome so the console can show the last attempt and its failure
// reason until a newer upgrade action exists. Status is the control-action
// lifecycle state (requested/dispatched/succeeded/failed/...); Stage/Outcome
// are Agent-reported and may lag behind Status.
type EndpointUpgrade struct {
	ActionID      string     `json:"action_id"`
	TargetVersion string     `json:"target_version"`
	Status        string     `json:"status"`
	Stage         string     `json:"stage,omitempty"`
	Outcome       string     `json:"outcome,omitempty"`
	Reason        string     `json:"reason,omitempty"`
	UpdatedAt     *time.Time `json:"updated_at,omitempty"`
}

// Endpoint is the device inventory domain object.
type Endpoint struct {
	ID             string         `json:"id"`
	OrganizationID string         `json:"-"`
	Hostname       string         `json:"hostname"`
	OS             string         `json:"os"`
	Architecture   string         `json:"architecture"`
	GroupID        *string        `json:"group_id"`
	Status         EndpointStatus `json:"status"`
	InstallationID string         `json:"installation_id"`
	AgentVersion   string         `json:"agent_version"`
	// TargetAgentVersion is the target version of this endpoint's current
	// non-terminal upgrade plan target or its latest platform-initiated upgrade
	// action. Empty when neither exists; it is never inferred from the running
	// version.
	TargetAgentVersion string `json:"target_agent_version"`
	// Upgrade describes the latest platform-initiated upgrade action and the
	// Agent-reported progress stage. Nil means the endpoint never had one.
	Upgrade         *EndpointUpgrade `json:"upgrade,omitempty"`
	PolicyVersion   string           `json:"policy_version"`
	LastHeartbeatAt *time.Time       `json:"last_heartbeat_at"`
	LastSeenAt      *time.Time       `json:"last_seen_at"`
	SpoolDepth      int64            `json:"spool_depth"`
	// Capabilities is the endpoint-reported capability matrix. It is omitted
	// from list rows unless the caller explicitly requests it; detail responses
	// carry it when the endpoint has reported any capability.
	Capabilities []Capability `json:"capabilities,omitempty"`
	// Department is filled by the HTTP layer from group_id; nil means the
	// endpoint is unassigned (group_id is null) or the referenced department is
	// not visible in the current organization.
	Department *DepartmentRef `json:"department"`
	Owner      *EndpointOwner `json:"owner"`
	CreatedAt  time.Time      `json:"created_at"`
}

// EndpointHeartbeat 是 Agent 心跳上报的观测字段。策略版本和 spool 深度
// 由 Agent 自行上报，服务端只负责落库，不据此推断安全状态。
type EndpointHeartbeat struct {
	InstallationID string
	TokenHash      string
	Status         EndpointStatus
	AgentVersion   string
	PolicyVersion  string
	SpoolDepth     int64
	// Hostname 是 Agent 上报的当前设备名称；空值表示未上报，保留原值。
	Hostname string
}

// EndpointFilter narrows the endpoint listing.
type EndpointFilter struct {
	Status  EndpointStatus
	GroupID string
	// Query matches the hostname, or an asset name/path/product observed on
	// the endpoint, so console search keeps working after paging moves to the
	// server.
	Query string
	OS    string
	// AgentProduct matches endpoints with at least one observation from the
	// product.
	AgentProduct string
	// DepartmentID narrows to endpoints assigned to one department. When
	// IncludeDescendants is true the department's whole subtree matches.
	DepartmentID       string
	IncludeDescendants bool
	// Unassigned matches endpoints with no department (group_id IS NULL). It is
	// mutually exclusive with DepartmentID.
	Unassigned bool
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

// EnrollmentToken is a one-time enrollment credential. Only the SHA-256 hash
// is persisted; the raw code is shown once at creation.
type EnrollmentToken struct {
	ID             string
	OrganizationID string
	TokenHash      string
	OS             string
	DeviceGroupID  *string
	ExpiresAt      time.Time
	MaxUses        int
	UseCount       int
	ConsumedAt     *time.Time
	CreatedBy      string
	RevokedAt      *time.Time
	CreatedAt      time.Time
}

// AgentRelease is a signed, versioned per-OS agent artifact manifest. YAML
// tags match release-index.yaml produced by the release pipeline.
type AgentRelease struct {
	Version    string `yaml:"version" json:"version"`
	OS         string `yaml:"os" json:"os"`
	Arch       string `yaml:"arch" json:"arch"`
	Artifact   string `yaml:"artifact" json:"artifact"`
	FileSHA256 string `yaml:"file_sha256" json:"file_sha256"`
	// FileSignature is a detached base64 signature over the artifact bytes
	// (RSA/ECDSA SHA-256), verified by the installer with a pinned public key.
	FileSignature   string `yaml:"file_signature,omitempty" json:"file_signature,omitempty"`
	SigningIdentity string `yaml:"signing_identity" json:"signing_identity"`
	MinAgentVersion string `yaml:"min_agent_version" json:"min_agent_version"`
	// MinSourceVersion is the oldest installed Agent version allowed to
	// upgrade directly to this release. Empty means no constraint. Entries for
	// the same Version across OS/arch must declare the same value.
	MinSourceVersion string `yaml:"min_source_version,omitempty" json:"min_source_version,omitempty"`
	ModsBundleSHA256 string `yaml:"mods_bundle_sha256" json:"mods_bundle_sha256"`
	ReleaseNotes     string `yaml:"release_notes" json:"release_notes"`
}

// AgentInstallation 是安装实例的归属信息。认证由绑定到安装的随机 Bearer
// 令牌完成；只存储令牌的 SHA-256。
type AgentInstallation struct {
	InstallationID string
	OrganizationID string
	EndpointID     string
	AgentVersion   string
}

// AgentEnrollment carries the fields needed to atomically consume an
// enrollment code and create an endpoint plus its installation.
type AgentEnrollment struct {
	Hostname       string
	OS             string
	Architecture   string
	AgentVersion   string
	InstallationID string
	TokenHash      string
}

// Store is the persistence port for endpoint inventory. Like the identity
// store, every method is explicitly organization-scoped.
type Store interface {
	ListEndpoints(ctx context.Context, orgID, cursor string, limit int, filter EndpointFilter) ([]Endpoint, string, error)
	// CountEndpoints counts endpoints matching the same filters as ListEndpoints.
	CountEndpoints(ctx context.Context, orgID string, filter EndpointFilter) (int, error)
	GetEndpoint(ctx context.Context, orgID, endpointID string) (Endpoint, error)
	CreateEndpoint(ctx context.Context, orgID string, e Endpoint) (Endpoint, error)
	// EnrollAgent consumes the enrollment code and creates the endpoint and
	// installation in one transaction. Only the token hash is persisted.
	EnrollAgent(ctx context.Context, orgID, codeHash string, in AgentEnrollment) (Endpoint, error)
	GetAgentInstallation(ctx context.Context, installationID string) (AgentInstallation, error)
	// GetAgentInstallationByToken binds a presented Bearer token hash to a live
	// endpoint. Revoked or uninstalled endpoints are not returned.
	GetAgentInstallationByToken(ctx context.Context, tokenHash string) (AgentInstallation, error)
	TouchEndpoint(ctx context.Context, orgID, endpointID string, status EndpointStatus, agentVersion string) error
	// RecordHeartbeat 记录一次心跳：更新状态、last_heartbeat_at/last_seen_at，
	// 并落库 Agent 上报的 policy_version 与 spool_depth。
	RecordHeartbeat(ctx context.Context, orgID, endpointID string, hb EndpointHeartbeat) error
	// MarkStaleEndpointsOffline 把指定组织内超过 threshold 未心跳的 online
	// 端点置为 offline，保留 last_seen_at，并返回受影响的行数。
	MarkStaleEndpointsOffline(ctx context.Context, orgID string, threshold time.Duration) (int64, error)
	// SetEndpointStatus 更新端点生命周期状态。撤销（revoked）或卸载
	// （uninstalled）会同时把该端点的非终态升级 target 收敛为 skipped，
	// 端点不可能再回报结果，计划不能被它永久阻塞。
	SetEndpointStatus(ctx context.Context, orgID, endpointID string, status EndpointStatus) error
	// DeleteEndpoint 永久删除已撤销或已卸载的端点；其他状态返回
	// ErrEndpointNotDeletable。外键关联的安装实例、资产、会话、运行时
	// 事件和发布目标由数据库级联清理；审计与响应动作历史保留。
	DeleteEndpoint(ctx context.Context, orgID, endpointID string) error
	SetEndpointCapabilities(ctx context.Context, orgID, endpointID string, caps []Capability) error

	ListEndpointGroups(ctx context.Context, orgID, cursor string, limit int) ([]EndpointGroup, string, error)
	GetEndpointGroup(ctx context.Context, orgID, groupID string) (EndpointGroup, error)
	CreateEndpointGroup(ctx context.Context, orgID string, input EndpointGroupCreate) (EndpointGroup, error)
	UpdateEndpointGroup(ctx context.Context, orgID, groupID string, input EndpointGroupCreate) (EndpointGroup, error)

	// Enrollment tokens: only the SHA-256 hash is stored.
	CreateEnrollmentToken(ctx context.Context, orgID, tokenHash, os string, groupID *string, expiresAt time.Time, createdBy string) (string, error)
	ConsumeEnrollmentToken(ctx context.Context, orgID, tokenHash string) (EnrollmentToken, error)

	CreateRollout(ctx context.Context, orgID string, r AgentRollout, waves []RolloutWave, targets []RolloutTargetDraft) (AgentRollout, error)
	GetRollout(ctx context.Context, orgID, rolloutID string) (AgentRollout, error)
	ListRollouts(ctx context.Context, orgID string, filter RolloutFilter) ([]AgentRollout, string, error)
	ListRolloutWaves(ctx context.Context, orgID, rolloutID string) ([]RolloutWave, error)
	ListRolloutTargets(ctx context.Context, orgID, rolloutID string, filter RolloutTargetFilter) ([]RolloutTarget, string, error)
	GetRolloutTarget(ctx context.Context, orgID, rolloutID, endpointID string) (RolloutTarget, error)
	ApplyRolloutTransition(ctx context.Context, orgID string, t RolloutTransition) error
	ListGroupEndpoints(ctx context.Context, orgID string, groupIDs []string) ([]Endpoint, error)
	ActiveRolloutEndpointIDs(ctx context.Context, orgID string) (map[string]string, error)
}

// EndpointSummaryStore is optionally implemented by stores that can list
// console endpoint rows without loading the capability matrix. The HTTP list
// handler uses it to keep the list response small; stores that do not
// implement it fall back to ListEndpoints and drop the matrix before
// serialization.
type EndpointSummaryStore interface {
	ListEndpointSummaries(ctx context.Context, orgID, cursor string, limit int, filter EndpointFilter) ([]Endpoint, string, error)
}

// EndpointOwnerLookup is optionally implemented by stores that can resolve
// registered owners for a bounded set of endpoint ids in one query. Read
// models that only carry an endpoint id (for example runtime alerts) use it to
// decorate rows without loading full endpoint records. Unknown or malformed
// ids are omitted from the result, never treated as errors.
type EndpointOwnerLookup interface {
	EndpointOwners(ctx context.Context, orgID string, endpointIDs []string) (map[string]EndpointOwner, error)
}

// EndpointEgressReadiness counts the organization's live endpoints by whether
// they can receive the spec.runtime.egress section. The delivery layer withholds
// egress from every endpoint whose policy:egress:v1 state is not supported, so
// the console must be able to answer "why is a published policy not delivered".
// Revoked and uninstalling/uninstalled endpoints are excluded: they no longer
// receive policy.
type EndpointEgressReadiness struct {
	Total     int `json:"total"`
	Supported int `json:"supported"`
	// PendingReview covers reported states that are not yet a verified
	// capability (unknown, pending_review, planned) and endpoints that never
	// reported the capability at all.
	PendingReview int `json:"pending_review"`
	Unsupported   int `json:"unsupported"`
}

// EndpointEgressReadinessStore is optionally implemented by stores that can
// aggregate the egress capability without loading every endpoint. Callers
// type-assert and omit the summary when it is unavailable.
type EndpointEgressReadinessStore interface {
	CountEndpointEgressReadiness(ctx context.Context, orgID string) (EndpointEgressReadiness, error)
}
