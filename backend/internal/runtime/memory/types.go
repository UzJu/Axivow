// Package memory 实现确定性的会话记忆投影：不调用模型，只根据运行时事件中
// 已脱敏字段提取固定标记、有界投影和统计摘要。缺失或解析失败必须显式表达为
// 覆盖缺口，不能当作“没有风险”。
package memory

import (
	"encoding/json"
	"errors"
	"time"
)

// ErrDisabled means the deployment has not enabled session memory. The API
// must report an unavailable feature instead of returning an empty snapshot
// that could be mistaken for a clean session.
var ErrDisabled = errors.New("session memory disabled")

// Kind 是固定关键标记的类型。P0 只按确定性规则产生这些标记。
type Kind string

const (
	KindUserGoal   Kind = "user_goal"
	KindConstraint Kind = "constraint"
	KindDeny       Kind = "deny"
	KindSensitive  Kind = "sensitive"
	KindHighRisk   Kind = "high_risk"
	KindToolError  Kind = "tool_error"
)

// Status 是会话记忆覆盖状态。pending 表示尚未摄入事件；degraded 表示至少一项
// 确定性提取因缺失/解析失败而降级，但事件摄入本身未被阻断。
type Status string

const (
	StatusPending  Status = "pending"
	StatusReady    Status = "ready"
	StatusDegraded Status = "degraded"
)

const (
	// SummarySourceNone 是 P0 固定值：不生成模型摘要，digest 单独返回。
	SummarySourceNone = "none"
	// SummarySourceDigest 预留给只返回确定性摘要的模式。
	SummarySourceDigest = "digest"
	// SummarySourceModel marks a successful model-generated summary version.
	SummarySourceModel = "model"

	// PromptWindow 是约束提取使用的最早 prompt 条数。
	PromptWindow = 10
	// MaxConstraints 是每个会话最多保留的约束标记数。
	MaxConstraints = 5
	// MaxExcerptRunes 是单个 excerpt 的最大字符数（按 rune 计）。
	MaxExcerptRunes = 512
	// MaxSnapshotKeys 是快照返回的关键标记上限。
	MaxSnapshotKeys = 100
	// MaxRecentProjections 是快照返回的 recent 投影上限。
	MaxRecentProjections = 20
)

// Key 是一个固定关键标记。Excerpt 是不可信文本，只用于展示。
type Key struct {
	EventID          string    `json:"event_id"`
	Kind             Kind      `json:"kind"`
	Severity         string    `json:"severity"`
	Source           string    `json:"source"`
	Excerpt          string    `json:"excerpt"`
	EvidenceEventIDs []string  `json:"evidence_event_ids"`
	ObservedAt       time.Time `json:"observed_at"`
	Sequence         int64     `json:"sequence"`
}

// Projection 是 prompt/tool/decision 事件的有界投影，不包含原始载荷。
type Projection struct {
	EventID       string          `json:"event_id"`
	ObservedAt    time.Time       `json:"observed_at"`
	Sequence      int64           `json:"sequence"`
	EventKind     string          `json:"event_kind"`
	ToolName      string          `json:"tool_name"`
	PathDir       string          `json:"path_dir"`
	URLHost       string          `json:"url_host"`
	CommandDigest string          `json:"command_digest"`
	Excerpt       string          `json:"excerpt"`
	Coverage      json.RawMessage `json:"coverage,omitempty"`
}

// State 是 runtime_session_memory 行的领域视图。
type State struct {
	Status            Status
	TotalEventCount   int64
	CoveredEventCount int64
	SummarySource     string
	DegradedReasons   []string
	LastErrorCode     string
	UpdatedAt         time.Time
	RetentionUntil    time.Time
	FirstObservedAt   *time.Time
	LastObservedAt    *time.Time
}

// Coverage 是 API 中权威的覆盖声明。
type Coverage struct {
	EventsTotal       int64    `json:"events_total"`
	EventsSelected    int64    `json:"events_selected"`
	SummaryAvailable  bool     `json:"summary_available"`
	SummarySource     string   `json:"summary_source"`
	MissingFields     []string `json:"missing_fields"`
	TruncatedSections []string `json:"truncated_sections"`
	EventsPurged      bool     `json:"events_purged"`
}

// Facet 是确定性统计中的一个聚合项。
type Facet struct {
	Value string `json:"value"`
	Count int64  `json:"count"`
}

// Digest 是确定性摘要，不是模型结论。
type Digest struct {
	EventCount      int64      `json:"event_count"`
	ByEventKind     []Facet    `json:"by_event_kind"`
	ByTool          []Facet    `json:"by_tool"`
	TopPaths        []Facet    `json:"top_paths"`
	TopURLHosts     []Facet    `json:"top_url_hosts"`
	DenyCount       int64      `json:"deny_count"`
	SensitiveCount  int64      `json:"sensitive_count"`
	HighRiskCount   int64      `json:"high_risk_count"`
	ToolErrorCount  int64      `json:"tool_error_count"`
	FirstObservedAt *time.Time `json:"first_observed_at,omitempty"`
	LastObservedAt  *time.Time `json:"last_observed_at,omitempty"`
}

// SummaryClaim 是模型摘要中的一条可验证论断。EvidenceEventIDs 只能引用
// 本次摘要输入中真实存在的事件 ID；Text 是模型生成的不可信文本，只用于展示
// 索引，不能替代原始证据。
type SummaryClaim struct {
	ClaimID          string   `json:"claim_id"`
	Text             string   `json:"text"`
	EvidenceEventIDs []string `json:"evidence_event_ids"`
}

// SummarySnapshot 是模型语义摘要的领域视图。摘要只做索引，不替代原始事件；
// Available=false 表示尚未生成任何成功版本，不能推断为“无风险”。
type SummarySnapshot struct {
	Available       bool           `json:"available"`
	VersionID       string         `json:"version_id,omitempty"`
	Version         int            `json:"version,omitempty"`
	Kind            string         `json:"kind,omitempty"`
	Summary         string         `json:"summary,omitempty"`
	Claims          []SummaryClaim `json:"claims,omitempty"`
	FromSequence    int64          `json:"from_sequence,omitempty"`
	ToSequence      int64          `json:"to_sequence,omitempty"`
	SourceHash      string         `json:"source_hash,omitempty"`
	ModelProfile    string         `json:"model_profile,omitempty"`
	ModelName       string         `json:"model_name,omitempty"`
	PromptVersion   string         `json:"prompt_version,omitempty"`
	DegradedReasons []string       `json:"degraded_reasons,omitempty"`
	CreatedAt       time.Time      `json:"created_at,omitempty"`
}

// Snapshot 是 GET /runtime/sessions/{id}/memory 的响应模型。
type Snapshot struct {
	SessionID string       `json:"session_id"`
	Status    Status       `json:"status"`
	Coverage  Coverage     `json:"coverage"`
	Keys      []Key        `json:"keys"`
	Digest    Digest       `json:"digest"`
	Recent    []Projection `json:"recent"`
	// Relevant is populated only for a judgment context request; the public
	// snapshot endpoint leaves it empty. It carries mid-session events related
	// to the current action (tool/path/URL/command family).
	Relevant []Projection `json:"relevant,omitempty"`
	// Summary is the optional semantic summary layer. Nil means no successful
	// summary version exists; it never stands in for original evidence.
	Summary *SummarySnapshot `json:"summary,omitempty"`
}
