// Package runtime 负责 Session/Trace 分析、事件摄入与控制响应动作。
package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"time"
)

// ErrNotFound is returned when a session or action does not exist in scope.
var ErrNotFound = errors.New("runtime: not found")

// ErrInvalidCursor 表示分页游标无法解析：格式非法，或引用的行已不存在。
var ErrInvalidCursor = errors.New("runtime: invalid cursor")

// SessionStatus is the lifecycle state of an agent session.
type SessionStatus string

const (
	SessionActive  SessionStatus = "active"
	SessionResumed SessionStatus = "resumed"
	SessionEnded   SessionStatus = "ended"
	SessionStale   SessionStatus = "stale"
)

// Session is an agent session keyed by the installation-scoped composite
// (endpoint_id, os_user_id, agent_instance_id, product, native_session_id).
type Session struct {
	ID              string        `json:"id"`
	OrganizationID  string        `json:"-"`
	EndpointID      string        `json:"endpoint_id"`
	OSUserID        string        `json:"os_user_id"`
	AgentInstanceID string        `json:"agent_instance_id"`
	AgentProduct    string        `json:"agent_product"`
	Surface         string        `json:"surface,omitempty"`
	NativeSessionID string        `json:"native_session_id"`
	SessionIDSource string        `json:"session_id_source"`
	Status          SessionStatus `json:"status"`
	Cwd             string        `json:"cwd"`
	TranscriptPath  string        `json:"transcript_path"`
	ParentSessionID *string       `json:"parent_session_id"`
	StartedAt       time.Time     `json:"started_at"`
	EndedAt         *time.Time    `json:"ended_at"`
	LastEventAt     *time.Time    `json:"last_event_at"`
	// RiskScore is derived from contextual judgments: the highest malicious or
	// suspicious risk score observed in this session, or 0 when none exists.
	RiskScore int `json:"risk_score"`
	// Title is a query-time projection of the first prompt event, not a stored
	// column: it follows the event retention window instead of outliving it.
	Title string `json:"title,omitempty"`
	// FirstPromptAt is when the first prompt event was observed.
	FirstPromptAt *time.Time `json:"first_prompt_at,omitempty"`
}

// SessionTitle is the first-prompt projection attached to a session listing.
type SessionTitle struct {
	Text     string    `json:"title"`
	PromptAt time.Time `json:"first_prompt_at"`
}

// SessionTree is the terminal -> OS user -> agent instance -> session view.
// It is assembled server-side so the console does not group a truncated
// session page on the client.
type SessionTree struct {
	Endpoints      []SessionTreeEndpoint `json:"endpoints"`
	TotalEndpoints int                   `json:"total_endpoints"`
	TotalSessions  int                   `json:"total_sessions"`
	ActiveSessions int                   `json:"active_sessions"`
	RiskCount      int                   `json:"risk_count"`
	BlockedCount   int                   `json:"blocked_count"`
	// CoverageGapCount 是组织内终端覆盖缺口之和，不随 endpoint 分页变化。
	CoverageGapCount int       `json:"coverage_gap_count"`
	GeneratedAt      time.Time `json:"generated_at"`
}

type SessionTreeEndpoint struct {
	EndpointID string `json:"endpoint_id"`
	Hostname   string `json:"hostname"`
	// EndpointOwner is the organization-recorded device owner. Nil means the
	// endpoint has no registered owner.
	EndpointOwner    *EndpointOwner    `json:"endpoint_owner"`
	Status           string            `json:"status"`
	OS               string            `json:"os"`
	AgentVersion     string            `json:"agent_version"`
	LastSeenAt       *time.Time        `json:"last_seen_at"`
	Users            []SessionTreeUser `json:"users"`
	SessionCount     int               `json:"session_count"`
	ActiveCount      int               `json:"active_count"`
	RiskCount        int               `json:"risk_count"`
	BlockedCount     int               `json:"blocked_count"`
	CoverageGapCount int               `json:"coverage_gap_count"`
}

type SessionTreeUser struct {
	OSUserID     string             `json:"os_user_id"`
	Agents       []SessionTreeAgent `json:"agents"`
	SessionCount int                `json:"session_count"`
	ActiveCount  int                `json:"active_count"`
}

type SessionTreeAgent struct {
	AgentProduct    string    `json:"agent_product"`
	AgentInstanceID string    `json:"agent_instance_id"`
	Surface         string    `json:"surface,omitempty"`
	Sessions        []Session `json:"sessions"`
	SessionCount    int       `json:"session_count"`
	ActiveCount     int       `json:"active_count"`
	RiskCount       int       `json:"risk_count"`
	BlockedCount    int       `json:"blocked_count"`
}

// SessionRun is one run boundary within a session (initial start, resume,
// fork, compact, ...). It is derived from adapter-reported run ids.
type SessionRun struct {
	ID          string     `json:"id"`
	RunID       string     `json:"run_id"`
	Status      string     `json:"status"`
	StartedAt   time.Time  `json:"started_at"`
	EndedAt     *time.Time `json:"ended_at,omitempty"`
	ParentRunID string     `json:"parent_run_id,omitempty"`
	Reason      string     `json:"reason,omitempty"`
}

// ActionStatus is the lifecycle state of a control action.
type ActionStatus string

const (
	ActionRequested    ActionStatus = "requested"
	ActionAuthorized   ActionStatus = "authorized"
	ActionSent         ActionStatus = "sent"
	ActionAcknowledged ActionStatus = "acknowledged"
	ActionExecuting    ActionStatus = "executing"
	ActionSucceeded    ActionStatus = "succeeded"
	ActionFailed       ActionStatus = "failed"
	ActionUnsupported  ActionStatus = "unsupported"
	ActionRecovered    ActionStatus = "recovered"
	// ActionRolledBack is an agent-reported upgrade that restored the previous
	// version. It is a terminal outcome, distinct from failure.
	ActionRolledBack ActionStatus = "rolled_back"
	// ActionExpired is an agent-reported upgrade offer the agent did not apply
	// before its deadline.
	ActionExpired ActionStatus = "expired"
)

// Action is a control action (kill switch, recover, uninstall).
type Action struct {
	ID             string       `json:"id"`
	OrganizationID string       `json:"-"`
	Type           string       `json:"type"`
	TargetType     string       `json:"target_type"`
	TargetID       string       `json:"target_id"`
	Status         ActionStatus `json:"status"`
	Reason         string       `json:"reason"`
	IdempotencyKey string       `json:"idempotency_key"`
	// ApprovalGrantID records the organization-scoped approval that authorized
	// a local uninstall; empty for actions that need no approval.
	ApprovalGrantID string `json:"approval_grant_id,omitempty"`
	// Parameters are scrubbed, action-specific values bound into the signed
	// command (for example source_path and content_hash).
	Parameters  map[string]string `json:"parameters,omitempty"`
	CreatedAt   time.Time         `json:"created_at"`
	CompletedAt *time.Time        `json:"completed_at"`
	// IntentHash binds the immutable intent (target + parameters).
	IntentHash string `json:"intent_hash,omitempty"`
	// ExpiresAt is the deadline after which the action may not be dispatched.
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
	// RequiredCapability is the endpoint capability gate checked before
	// delivery.
	RequiredCapability string `json:"required_capability,omitempty"`
	// DeliveredAt records when the command was actually sent to the Agent; it
	// is delivery evidence, not effect evidence.
	DeliveredAt *time.Time `json:"delivered_at,omitempty"`
	// ResultEvidence is the Agent-reported result payload. It is evidence for
	// the reported outcome, not independent verification.
	ResultEvidence map[string]any `json:"result_evidence,omitempty"`
	// ParentBatchID links an expanded per-endpoint child action to its
	// organization-level batch.
	ParentBatchID string `json:"parent_batch_id,omitempty"`
	// StateVersion is incremented on every applied transition and is used as
	// an optimistic concurrency guard by callers.
	StateVersion int64 `json:"state_version"`
	// CreatedByActorType/CreatedByActorID record the initiating principal.
	CreatedByActorType string    `json:"created_by_actor_type,omitempty"`
	CreatedByActorID   string    `json:"created_by_actor_id,omitempty"`
	UpdatedAt          time.Time `json:"updated_at"`
}

// SessionFilter narrows the session listing.
type SessionFilter struct {
	EndpointID      string
	AgentProduct    string
	Status          SessionStatus
	OSUserID        string
	AgentInstanceID string
	// OrderRecent 按 COALESCE(last_event_at, started_at) DESC, id DESC 排序，
	// 游标为上一页最后一个会话 id；为 false 时保持 id ASC 游标语义。
	OrderRecent bool
}

// Event 是待摄入的运行时事件（幂等键 installation_id + event_id）。
type Event struct {
	InstallationID      string
	EndpointID          string
	EventID             string
	Sequence            int64
	AgentProduct        string
	ProductVersion      string
	AdapterVersion      string
	Surface             string
	NativeEventName     string
	NativeSchemaVersion string
	NormalizedJSON      []byte
	NativePayload       []byte
	ObservedAt          time.Time
	// Session correlation. An empty NativeSessionID leaves the event
	// unassigned to a session.
	NativeSessionID string
	NativeAgentID   string
	NativeToolID    string
	OSUserID        string
	AgentInstanceID string
	SessionIDSource string
	// SessionRunID is the adapter-generated run id for this session; empty
	// when the source did not provide one.
	SessionRunID string
	// FieldCoverage 是逐字段可观察性声明的 JSON 数组
	// （[{"field_path","state","reason"}]）；nil 表示来源未上报。
	FieldCoverage []byte
	// Asset linkage. The Agent may report AssetID only when it resolved the
	// event to exactly one discovered asset; the Backend validates organization
	// membership and may resolve the link from endpoint observations instead.
	AssetID        string
	AssetVersionID string
	// AssetLinkSource is set by the Backend after resolution; values are
	// AssetLinkSourceAgent/Backend/Ambiguous/None.
	AssetLinkSource string
}

// Asset link sources recorded on runtime events and alerts. Empty means the row
// predates asset linkage (or resolution was skipped) and must be read as
// unknown, never as "this asset had no runtime evidence".
const (
	AssetLinkSourceAgent     = "agent"
	AssetLinkSourceBackend   = "backend"
	AssetLinkSourceAmbiguous = "ambiguous"
	AssetLinkSourceNone      = "none"
)

// StoredEvent is a persisted runtime event returned for trace views.
type StoredEvent struct {
	EventID string `json:"event_id"`
	// StorageID 是 runtime_events 主键，只用于稳定排序与游标，不对外序列化，
	// 也不冒充原生 event_id。
	StorageID           string          `json:"-"`
	Sequence            int64           `json:"sequence"`
	AgentProduct        string          `json:"agent_product"`
	ProductVersion      string          `json:"product_version,omitempty"`
	AdapterVersion      string          `json:"adapter_version,omitempty"`
	Surface             string          `json:"surface"`
	NativeEventName     string          `json:"native_event_name"`
	NativeSchemaVersion string          `json:"native_schema_version,omitempty"`
	Normalized          json.RawMessage `json:"normalized_fields,omitempty"`
	NativePayload       json.RawMessage `json:"native_payload,omitempty"`
	ObservedAt          time.Time       `json:"observed_at"`
	SessionRunID        string          `json:"session_run_id,omitempty"`
	NativeToolID        string          `json:"native_tool_id,omitempty"`
	NativeAgentID       string          `json:"native_agent_id,omitempty"`
	// FieldCoverage 是逐字段可观察性声明；缺失不等于"已检查"。
	FieldCoverage json.RawMessage `json:"field_coverage,omitempty"`
	// AssetID/AssetVersionID/AssetLinkSource expose the stored linkage; empty
	// AssetID means unknown, not "no asset".
	AssetID         string `json:"asset_id,omitempty"`
	AssetVersionID  string `json:"asset_version_id,omitempty"`
	AssetLinkSource string `json:"asset_link_source,omitempty"`
}

// Decision is a persisted policy decision returned for trace views.
type Decision struct {
	EventID         string    `json:"event_id"`
	PolicyID        string    `json:"policy_id,omitempty"`
	PolicyVersion   string    `json:"policy_version,omitempty"`
	RuleID          string    `json:"rule_id,omitempty"`
	Action          string    `json:"action"`
	ControlPoint    string    `json:"control_point,omitempty"`
	Reason          string    `json:"reason,omitempty"`
	ExecutionStatus string    `json:"execution_status,omitempty"`
	ObservedAt      time.Time `json:"observed_at"`
}

// Store is the persistence port for runtime sessions and control actions.
type Store interface {
	ListSessions(ctx context.Context, orgID, cursor string, limit int, filter SessionFilter) ([]Session, string, error)
	GetAgentSession(ctx context.Context, orgID, sessionID string) (Session, error)
	// SessionTree returns the grouped terminal/user/instance/session view.
	// perInstanceLimit caps the sessions returned per agent instance while
	// counts still cover every session in scope.
	SessionTree(ctx context.Context, orgID string, perInstanceLimit int) (SessionTree, error)

	// IngestEvents 幂等写入运行时事件（并落地 Session），返回实际新写入的数量。
	IngestEvents(ctx context.Context, orgID string, events []Event) (int, error)
	// SessionEvents 返回某 Session 的事件时间线，按观察时间升序。
	SessionEvents(ctx context.Context, orgID, sessionID string) ([]StoredEvent, error)
	// SessionEvent 返回单条事件，用于按需加载正文。
	SessionEvent(ctx context.Context, orgID, sessionID, eventID string) (StoredEvent, error)
	// SessionEventsAfter 返回游标之后的增量事件。
	SessionEventsAfter(ctx context.Context, orgID, sessionID string, afterObservedAt time.Time, afterSequence int64, limit int) ([]StoredEvent, error)
	// SessionEventsAfterCursor 使用 (observed_at, sequence, id) 稳定全序读取
	// 增量；afterID 为空时按前两列继续（兼容旧游标）。
	SessionEventsAfterCursor(ctx context.Context, orgID, sessionID string, afterObservedAt time.Time, afterSequence int64, afterID string, limit int) ([]StoredEvent, error)
	// SessionCursorAnchorExists 验证游标锚点仍在保留期内。锚点被清理后调用方
	// 必须让客户端完整重查，而不是把它当成“没有新事件”。
	SessionCursorAnchorExists(ctx context.Context, orgID, sessionID string, afterObservedAt time.Time, afterSequence int64, afterID string) (bool, error)
	// SessionTitles 返回当前页会话的首条 prompt 摘要（查询时投影，不落库）。
	SessionTitles(ctx context.Context, orgID string, sessionIDs []string) (map[string]SessionTitle, error)
	// EndpointEvents 返回某端点最近的事件，可按原生事件名过滤（最新在前）。
	EndpointEvents(ctx context.Context, orgID, endpointID, nativeEventName string, limit int) ([]StoredEvent, error)
	// SessionRuns 返回某 Session 的 run 边界（启动/恢复/fork 等）。
	SessionRuns(ctx context.Context, orgID, sessionID string) ([]SessionRun, error)
	// SessionDecisions 返回某 Session 关联的策略决定。
	SessionDecisions(ctx context.Context, orgID, sessionID string) ([]Decision, error)
	// ListSensitiveEvents 返回带 `_axivow_dlp` 元数据的运行时事件（最新在前）。
	ListSensitiveEvents(ctx context.Context, orgID string, filter SensitiveEventFilter) (SensitiveEventPage, error)
	// SummarizeSensitiveEvents 按终端聚合敏感事件命中，口径与列表筛选一致。
	SummarizeSensitiveEvents(ctx context.Context, orgID string, filter SensitiveEventFilter) (SensitiveEventSummary, error)
	// GetSensitiveEvent 返回单个敏感事件，用于权限受控的原文揭示。
	GetSensitiveEvent(ctx context.Context, orgID, eventID string) (SensitiveEvent, error)

	// ListAlerts 返回按 last_seen 倒序的告警列表（org 作用域 + offset 分页）。
	ListAlerts(ctx context.Context, orgID string, filter AlertFilter) (AlertPage, error)
	// GetAlert 返回单个告警；不存在或跨组织时返回 ErrNotFound。
	GetAlert(ctx context.Context, orgID, alertID string) (Alert, error)
	// UpsertAlert 写入告警：同组织活动 dedup_key 已存在时累加 count 并更新
	// last_seen/证据，否则新建。用于事件摄入之外的显式写入路径。
	UpsertAlert(ctx context.Context, orgID string, alert Alert) (Alert, error)
	// TriageAlert 更新状态/负责人/说明。非法状态返回 ErrInvalidAlertPatch，
	// 造成活动 dedup 冲突返回 ErrAlertConflict，跨组织返回 ErrNotFound。
	TriageAlert(ctx context.Context, orgID, alertID string, triage AlertTriage) (Alert, error)

	CreateAction(ctx context.Context, orgID string, a Action) (Action, error)
	GetAction(ctx context.Context, orgID, actionID string) (Action, error)
	// ActionByIdempotencyKey returns the action stored under an idempotency key
	// in the organization, or ErrNotFound. Callers use it to distinguish a
	// duplicate submission from a retry after a terminal attempt.
	ActionByIdempotencyKey(ctx context.Context, orgID, key string) (Action, error)
	// ListActions 返回按 id 升序、应用 filter 条件后的 keyset 页；条件在
	// SQL 中生效，筛选后同样每页 limit 条（末页除外）。
	ListActions(ctx context.Context, orgID string, filter ActionListFilter) ([]Action, string, error)
	// UpdateActionStatus records an Agent/operator-reported status. It loads the
	// current state and only applies whitelisted transitions; it never performs
	// an unconditional UPDATE. Invalid transitions return
	// ErrInvalidActionTransition, stale expectations ErrActionStateConflict.
	UpdateActionStatus(ctx context.Context, orgID, actionID string, status ActionStatus, reason string) (Action, error)
	// TransitionAction applies a whitelisted state transition under a row lock,
	// appends an immutable ActionEvent and returns the updated action. Repeating
	// the current state (from == to) is an idempotent no-op.
	TransitionAction(ctx context.Context, orgID, actionID string, from, to ActionStatus, actorType, actorID, reason string, evidence map[string]any) (Action, error)
	// RecordActionEvidence merges Agent-reported progress evidence (for example
	// an upgrade stage) into result_evidence without changing the status.
	RecordActionEvidence(ctx context.Context, orgID, actionID string, evidence map[string]any) (Action, error)
	// ListActionEvents returns the action timeline ordered by seq ascending.
	ListActionEvents(ctx context.Context, orgID, actionID string) ([]ActionEvent, error)
	// PendingActionsForEndpoint returns actions queued for delivery to an endpoint.
	PendingActionsForEndpoint(ctx context.Context, orgID, endpointID string) ([]Action, error)
	// MarkActionDelivered marks a queued action as dispatched to the agent.
	MarkActionDelivered(ctx context.Context, orgID, actionID string) error
}
