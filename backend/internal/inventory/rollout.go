package inventory

import (
	"errors"
	"time"
)

// 升级计划（rollout）领域对象。状态集合与
// 内部设计文档第 5、8 节
// 一致；传输层不得另起别名或做语义不同的映射。
var (
	// ErrRolloutConflict 表示目标端点已属于另一个非终态 target。
	ErrRolloutConflict = errors.New("inventory: endpoint already has an active rollout target")
	// ErrRolloutStateConflict 表示条件状态迁移的期望状态与数据库不一致。
	ErrRolloutStateConflict = errors.New("inventory: rollout state conflict")
)

type RolloutStatus string

const (
	RolloutActive     RolloutStatus = "active"
	RolloutPaused     RolloutStatus = "paused"
	RolloutCompleted  RolloutStatus = "completed"
	RolloutAborted    RolloutStatus = "aborted"
	RolloutRolledBack RolloutStatus = "rolled_back"
)

type WaveStatus string

const (
	WavePending   WaveStatus = "pending"
	WaveActive    WaveStatus = "active"
	WavePaused    WaveStatus = "paused"
	WaveCompleted WaveStatus = "completed"
	WaveFailed    WaveStatus = "failed"
)

type RolloutTargetStatus string

const (
	RolloutTargetPending      RolloutTargetStatus = "pending"
	RolloutTargetOffered      RolloutTargetStatus = "offered"
	RolloutTargetAcknowledged RolloutTargetStatus = "acknowledged"
	RolloutTargetDownloading  RolloutTargetStatus = "downloading"
	RolloutTargetApplying     RolloutTargetStatus = "applying"
	RolloutTargetRestarted    RolloutTargetStatus = "restarted"
	RolloutTargetVerified     RolloutTargetStatus = "verified"
	RolloutTargetFailed       RolloutTargetStatus = "failed"
	RolloutTargetRolledBack   RolloutTargetStatus = "rolled_back"
	RolloutTargetSkipped      RolloutTargetStatus = "skipped"
)

// RolloutTargetTerminal reports whether the target reached a final state and
// no longer occupies its endpoint.
func RolloutTargetTerminal(status RolloutTargetStatus) bool {
	switch status {
	case RolloutTargetVerified, RolloutTargetFailed, RolloutTargetRolledBack, RolloutTargetSkipped:
		return true
	default:
		return false
	}
}

// 升级计划范围类型。group 是设备组；labels 按设备组标签匹配；percent 用
// target_version 与 endpoint_id 的稳定哈希选择部分端点。endpoints 是仅内部
// 回滚计划使用的类型，携带创建时已解析的端点 ID 快照；创建 API 必须显式
// 拒绝它，避免控制器绕过组范围直接指定端点。
const (
	ScopeTypeGroup     = "group"
	ScopeTypeLabels    = "labels"
	ScopeTypePercent   = "percent"
	ScopeTypeEndpoints = "endpoints"
)

// RolloutScope is the endpoint selection snapshot taken at creation time.
// P1 supports "group"; P3 adds "labels" and "percent"; rollback plans use
// the internal "endpoints" type. Scope is immutable after creation.
type RolloutScope struct {
	Type        string            `json:"type"`
	GroupIDs    []string          `json:"group_ids,omitempty"`
	Match       map[string]string `json:"match,omitempty"`
	Percent     int               `json:"percent,omitempty"`
	EndpointIDs []string          `json:"endpoint_ids,omitempty"` // 仅回滚内部使用
}

type AgentRollout struct {
	ID               string        `json:"id"`
	OrganizationID   string        `json:"-"`
	TargetVersion    string        `json:"target_version"`
	RollbackVersion  string        `json:"rollback_version,omitempty"`
	Status           RolloutStatus `json:"status"`
	Scope            RolloutScope  `json:"scope"`
	FailureThreshold float64       `json:"failure_threshold"`
	AutoAdvance      bool          `json:"auto_advance"`
	WindowStart      *time.Time    `json:"window_start,omitempty"`
	WindowEnd        *time.Time    `json:"window_end,omitempty"`
	PauseReason      string        `json:"pause_reason,omitempty"`
	CreatedBy        string        `json:"created_by,omitempty"`
	CreatedAt        time.Time     `json:"created_at"`
	StartedAt        *time.Time    `json:"started_at,omitempty"`
	CompletedAt      *time.Time    `json:"completed_at,omitempty"`
	// Rollback 标记这是一个反向计划：目标版本低于端点当前版本，offer 必须以
	// rollback=true 下发，Agent 的降级策略才允许应用。
	Rollback bool `json:"rollback"`
	// ParentRolloutID 是生成反向计划的源计划；源计划状态不被隐式改写。
	ParentRolloutID string `json:"parent_rollout_id,omitempty"`
	// 以下字段只由列表查询填充，供控制台直接渲染进度与范围，
	// 不再逐行请求详情。创建与动作响应不返回这些字段。
	TargetCounts map[string]int `json:"target_counts,omitempty"`
	Waves        []RolloutWave  `json:"waves,omitempty"`
	GroupNames   []string       `json:"group_names,omitempty"`
}

type RolloutWave struct {
	ID          string     `json:"id"`
	RolloutID   string     `json:"rollout_id"`
	Seq         int        `json:"seq"`
	Percent     float64    `json:"percent"`
	Status      WaveStatus `json:"status"`
	StartedAt   *time.Time `json:"started_at,omitempty"`
	CompletedAt *time.Time `json:"completed_at,omitempty"`
	// 批次级 target 汇总，由详情与列表查询按实际 target 计算；
	// 不是持久化列，创建时的波次规格不携带。
	TargetCount   int `json:"target_count"`
	VerifiedCount int `json:"verified_count"`
	FailedCount   int `json:"failed_count"`
}

type RolloutTarget struct {
	ID          string              `json:"id"`
	RolloutID   string              `json:"rollout_id"`
	WaveID      string              `json:"wave_id"`
	EndpointID  string              `json:"endpoint_id"`
	Hostname    string              `json:"hostname,omitempty"`
	OS          string              `json:"os"`
	Arch        string              `json:"arch"`
	FromVersion string              `json:"from_version"`
	Status      RolloutTargetStatus `json:"status"`
	Stage       string              `json:"stage,omitempty"`
	ErrorCode   string              `json:"error_code,omitempty"`
	ErrorDetail string              `json:"error_detail,omitempty"`
	ActionID    string              `json:"action_id,omitempty"`
	OfferedAt   *time.Time          `json:"offered_at,omitempty"`
	RestartedAt *time.Time          `json:"restarted_at,omitempty"`
	VerifiedAt  *time.Time          `json:"verified_at,omitempty"`
	UpdatedAt   time.Time           `json:"updated_at"`
}

// RolloutTargetDraft is the creation-time target; WaveSeq is resolved to a
// wave ID inside the creating transaction.
type RolloutTargetDraft struct {
	WaveSeq     int
	EndpointID  string
	OS          string
	Arch        string
	FromVersion string
}

type RolloutFilter struct {
	Status        string
	TargetVersion string
	Cursor        string
	Limit         int
}

type RolloutTargetFilter struct {
	Status string
	OS     string
	WaveID string
	Cursor string
	Limit  int
}

// RolloutTransition is an atomic state change across the rollout, one or more
// waves and one or more targets. Every row is updated compare-and-set on its
// From status; a stale expectation returns ErrRolloutStateConflict.
type RolloutTransition struct {
	RolloutID   string
	From        RolloutStatus
	To          RolloutStatus
	PauseReason string
	StartedAt   *time.Time
	CompletedAt *time.Time
	// RequireStartedAtNil 为 true 时 rollout 的 CAS 额外要求 started_at 仍为空，
	// 防止暂停未启动计划与并发自动启动交错后留下 paused 计划下的 active 波次。
	RequireStartedAtNil bool
	Waves               []WaveTransition
	Targets             []TargetTransition
}

type WaveTransition struct {
	WaveID      string
	From        WaveStatus
	To          WaveStatus
	StartedAt   *time.Time
	CompletedAt *time.Time
}

type TargetTransition struct {
	TargetID    string
	From        RolloutTargetStatus
	To          RolloutTargetStatus
	Stage       string
	ErrorCode   string
	ErrorDetail string
	RestartedAt *time.Time
	VerifiedAt  *time.Time
}
