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
	NativeSessionID string        `json:"native_session_id"`
	SessionIDSource string        `json:"session_id_source"`
	Status          SessionStatus `json:"status"`
	Cwd             string        `json:"cwd"`
	TranscriptPath  string        `json:"transcript_path"`
	ParentSessionID *string       `json:"parent_session_id"`
	StartedAt       time.Time     `json:"started_at"`
	EndedAt         *time.Time    `json:"ended_at"`
	LastEventAt     *time.Time    `json:"last_event_at"`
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
	CreatedAt      time.Time    `json:"created_at"`
	CompletedAt    *time.Time   `json:"completed_at"`
}

// SessionFilter narrows the session listing.
type SessionFilter struct {
	EndpointID   string
	AgentProduct string
	Status       SessionStatus
}

// Event 是待摄入的运行时事件（幂等键 installation_id + event_id）。
type Event struct {
	InstallationID  string
	EndpointID      string
	EventID         string
	Sequence        int64
	AgentProduct    string
	Surface         string
	NativeEventName string
	NormalizedJSON  []byte
	NativePayload   []byte
	ObservedAt      time.Time
	// Session correlation. An empty NativeSessionID leaves the event
	// unassigned to a session.
	NativeSessionID string
	OSUserID        string
	AgentInstanceID string
	SessionIDSource string
	// SessionRunID is the adapter-generated run id for this session; empty
	// when the source did not provide one.
	SessionRunID string
	// NativeAgentID/NativeToolID preserve product-native identifiers used to
	// pair spans (for example Cursor subagent_id and tool_use_id). They are
	// optional: an empty value means the source did not expose one.
	NativeAgentID string
	NativeToolID  string
}

// StoredEvent is a persisted runtime event returned for trace views.
type StoredEvent struct {
	EventID         string          `json:"event_id"`
	Sequence        int64           `json:"sequence"`
	AgentProduct    string          `json:"agent_product"`
	Surface         string          `json:"surface"`
	NativeEventName string          `json:"native_event_name"`
	NativeAgentID   string          `json:"native_agent_id,omitempty"`
	NativeToolID    string          `json:"native_tool_id,omitempty"`
	Normalized      json.RawMessage `json:"normalized_fields,omitempty"`
	NativePayload   json.RawMessage `json:"native_payload,omitempty"`
	ObservedAt      time.Time       `json:"observed_at"`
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

	// IngestEvents 幂等写入运行时事件（并落地 Session），返回实际新写入的数量。
	IngestEvents(ctx context.Context, orgID string, events []Event) (int, error)
	// SessionEvents 返回某 Session 的事件时间线，按观察时间升序。
	SessionEvents(ctx context.Context, orgID, sessionID string) ([]StoredEvent, error)
	// EndpointEvents 返回某端点最近的事件，可按原生事件名过滤（最新在前）。
	EndpointEvents(ctx context.Context, orgID, endpointID, nativeEventName string, limit int) ([]StoredEvent, error)
	// SessionRuns 返回某 Session 的 run 边界（启动/恢复/fork 等）。
	SessionRuns(ctx context.Context, orgID, sessionID string) ([]SessionRun, error)
	// SessionDecisions 返回某 Session 关联的策略决定。
	SessionDecisions(ctx context.Context, orgID, sessionID string) ([]Decision, error)
	// ListSensitiveEvents 返回带 `_axivow_dlp` 元数据的运行时事件（最新在前）。
	ListSensitiveEvents(ctx context.Context, orgID string, filter SensitiveEventFilter) ([]SensitiveEvent, error)

	CreateAction(ctx context.Context, orgID string, a Action) (Action, error)
	GetAction(ctx context.Context, orgID, actionID string) (Action, error)
	ListActions(ctx context.Context, orgID, cursor string, limit int) ([]Action, string, error)
	UpdateActionStatus(ctx context.Context, orgID, actionID string, status ActionStatus, reason string) (Action, error)
	// PendingActionsForEndpoint returns actions queued for delivery to an endpoint.
	PendingActionsForEndpoint(ctx context.Context, orgID, endpointID string) ([]Action, error)
	// MarkActionDelivered marks a queued action as sent to the agent.
	MarkActionDelivered(ctx context.Context, orgID, actionID string) error
}
