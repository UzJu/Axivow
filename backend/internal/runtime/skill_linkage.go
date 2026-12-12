package runtime

import (
	"context"
	"time"
)

// AlertSkillLinkageNote is the boundary the console must show next to any
// alert-to-Skill linkage. A Skill being invoked in the same session is
// correlation evidence, never proof that the Skill caused the alert.
const AlertSkillLinkageNote = "同会话出现同名 Skill 调用只表示该 Skill 在该会话中被调用，不代表该 Skill 导致了本告警；需结合证据事件、策略决定和 Skill 内容判断。"

// SkillRuntimeInvocation is one session that invoked an installed Skill. Rows
// are aggregated per session and only cover endpoints where the Skill asset is
// currently observed (state = 'observed').
type SkillRuntimeInvocation struct {
	// SessionID is the Backend-internal agent_sessions id.
	SessionID        string `json:"session_id"`
	EndpointID       string `json:"endpoint_id"`
	EndpointHostname string `json:"endpoint_hostname"`
	// EndpointOwner is the organization-recorded device owner. Nil means no
	// owner has been registered.
	EndpointOwner   *EndpointOwner `json:"endpoint_owner"`
	AgentProduct    string         `json:"agent_product"`
	NativeSessionID string         `json:"native_session_id"`
	SessionStatus   string         `json:"session_status"`
	LastInvokedAt   time.Time      `json:"last_invoked_at"`
	// ToolUseID is the native tool-use id of the most recent invocation.
	ToolUseID string `json:"tool_use_id,omitempty"`
	// InvocationCount counts occurrences whose structured outcome is loaded.
	// Failed/attempted attempts are reported separately; they never count as a
	// Skill load and never establish alert linkage.
	InvocationCount int64 `json:"invocation_count"`
	FailedCount     int64 `json:"failed_count"`
	AttemptedCount  int64 `json:"attempted_count"`
	// AlertCount counts every runtime alert correlated to this session
	// (internal session id, or native session id + endpoint fallback).
	AlertCount int64 `json:"alert_count"`
}

// SkillRuntimeInvocationPage is the offset-paginated invocation list.
type SkillRuntimeInvocationPage struct {
	Items  []SkillRuntimeInvocation `json:"items"`
	Total  int                      `json:"total"`
	Limit  int                      `json:"limit"`
	Offset int                      `json:"offset"`
}

// SkillAssetCandidate is one observed Skill asset that matched an invocation
// name on the same endpoint.
type SkillAssetCandidate struct {
	AssetID      string `json:"asset_id"`
	Name         string `json:"name"`
	Version      string `json:"version,omitempty"`
	SourcePath   string `json:"source_path,omitempty"`
	AgentProduct string `json:"agent_product,omitempty"`
}

// AlertRelatedSkill is one confirmed asset-to-invocation match. When several
// same-name assets are observed on the endpoint, Ambiguous is true and
// Candidates lists all of them; the response never silently picks one.
type AlertRelatedSkill struct {
	AssetID          string `json:"asset_id"`
	Name             string `json:"name"`
	Version          string `json:"version,omitempty"`
	SourcePath       string `json:"source_path,omitempty"`
	AgentProduct     string `json:"agent_product,omitempty"`
	EndpointID       string `json:"endpoint_id"`
	EndpointHostname string `json:"endpoint_hostname"`
	// EndpointOwner is the organization-recorded device owner. Nil means no
	// owner has been registered.
	EndpointOwner *EndpointOwner `json:"endpoint_owner"`
	// SessionID is the internal agent_sessions id resolved from the alert.
	SessionID       string    `json:"session_id,omitempty"`
	NativeSessionID string    `json:"native_session_id,omitempty"`
	InvocationCount int64     `json:"invocation_count"`
	LastInvokedAt   time.Time `json:"last_invoked_at"`
	AlertCount      int64     `json:"alert_count"`
	// Evidence states the exact match basis, for example
	// "tool_input.skill=update-config" plus the observed installation path.
	Evidence   []string              `json:"evidence"`
	Ambiguous  bool                  `json:"ambiguous"`
	Candidates []SkillAssetCandidate `json:"candidates,omitempty"`
}

// UnmatchedSkillName is a Skill name invoked in the alert's session that could
// not be tied to an observed asset on the same endpoint.
type UnmatchedSkillName struct {
	Name             string    `json:"name"`
	InvocationCount  int64     `json:"invocation_count"`
	LastInvokedAt    time.Time `json:"last_invoked_at"`
	EndpointID       string    `json:"endpoint_id,omitempty"`
	EndpointHostname string    `json:"endpoint_hostname,omitempty"`
	// EndpointOwner is the organization-recorded device owner. Nil means no
	// owner has been registered.
	EndpointOwner *EndpointOwner `json:"endpoint_owner"`
	Reason        string         `json:"reason"`
}

// AlertRelatedSkills is the alert-to-Skill linkage projection. Matched contains
// only assets confirmed on the alert's endpoint; Unmatched lists invocation
// names that could not be confirmed.
type AlertRelatedSkills struct {
	AlertID   string               `json:"alert_id"`
	SessionID string               `json:"session_id,omitempty"`
	Matched   []AlertRelatedSkill  `json:"matched"`
	Unmatched []UnmatchedSkillName `json:"unmatched"`
	Basis     []string             `json:"basis"`
	Note      string               `json:"note"`
}

// SkillLinkageStore is the persistence port for Evidence-based Skill linkage.
// It is kept separate from Store so callers do not grow the runtime port for
// every read model.
type SkillLinkageStore interface {
	// ListSkillRuntimeInvocations aggregates Skill tool calls per session for
	// one Skill asset, restricted to endpoints where the asset is observed.
	ListSkillRuntimeInvocations(ctx context.Context, orgID, assetID string, limit, offset int) (SkillRuntimeInvocationPage, error)
	// ListAlertRelatedSkills resolves the alert's session, reads the Skill names
	// invoked in it, and matches them against observed Skill assets on the same
	// endpoint. Missing alert returns ErrNotFound.
	ListAlertRelatedSkills(ctx context.Context, orgID, alertID string, limit int) (AlertRelatedSkills, error)
}
