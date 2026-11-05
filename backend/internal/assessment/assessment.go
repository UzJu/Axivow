// Package assessment 负责 Skill 静态/AI/沙箱检测任务编排与发现管理。
package assessment

import (
	"context"
	"errors"
	"time"

	"github.com/UzJu/Axivow/backend/internal/assessment/astscan"
)

// RunState is the lifecycle state of an assessment run.
type RunState string

const (
	RunQueued         RunState = "queued"
	RunStaticRunning  RunState = "static_running"
	RunAIRunning      RunState = "ai_running"
	RunSandboxPending RunState = "sandbox_pending"
	RunSandboxRunning RunState = "sandbox_running"
	RunCompleted      RunState = "completed"
	RunPartial        RunState = "partial"
	RunInconclusive   RunState = "inconclusive"
	RunFailed         RunState = "failed"
	RunCancelled      RunState = "cancelled"
)

// Severity orders findings.
type Severity string

const (
	SeverityCritical Severity = "critical"
	SeverityHigh     Severity = "high"
	SeverityMedium   Severity = "medium"
	SeverityLow      Severity = "low"
	SeverityInfo     Severity = "info"
)

// FindingState is the triage lifecycle of a finding.
type FindingState string

const (
	FindingOpen                 FindingState = "open"
	FindingTriaged              FindingState = "triaged"
	FindingRemediationRequested FindingState = "remediation_requested"
	FindingAcceptedRisk         FindingState = "accepted_risk"
	FindingFalsePositive        FindingState = "false_positive"
	FindingResolved             FindingState = "resolved"
)

// Run is an idempotent assessment task against a Skill version.
type RequestConfig struct {
	ModelDigest    string `json:"model_digest,omitempty"`
	ModelRevision  string `json:"model_revision,omitempty"`
	ModelProfile   string `json:"model_profile,omitempty"`
	PromptRevision string `json:"prompt_revision,omitempty"`
	// SandboxPolicyRevision 在提交/自动入队时绑定，沙箱 Worker 直接使用，
	// 不让 Worker 依赖部署配置。
	SandboxPolicyRevision string `json:"sandbox_policy_revision,omitempty"`
}

type Run struct {
	RequestConfig RequestConfig `json:"request_config"`

	Attempt          int            `json:"attempt"`
	ExecutionDetails map[string]any `json:"execution_details,omitempty"`
	ID               string         `json:"id"`
	OrganizationID   string         `json:"-"`
	AssetVersionID   string         `json:"asset_version_id"`
	RequestHash      string         `json:"request_hash"`
	State            RunState       `json:"state"`
	Detectors        []string       `json:"detectors"`
	Provider         string         `json:"provider"`
	Model            string         `json:"model"`
	Origin           string         `json:"origin"`
	PolicyRevision   string         `json:"policy_revision"`
	CreatedAt        time.Time      `json:"created_at"`
	CompletedAt      *time.Time     `json:"completed_at"`
}

// TraceNode 是 finding 数据流图节点，只含类型、位置、标签与严重度，不含源码原文。
type TraceNode struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"` // source/assignment/function/import/sink
	File     string `json:"file"`
	Line     int    `json:"line"`
	Column   int    `json:"column,omitempty"`
	Label    string `json:"label,omitempty"`
	Severity string `json:"severity,omitempty"`
}

// TraceEdge 表示数据流图中两个节点之间的方向与边类型。
type TraceEdge struct {
	Source string `json:"source"`
	Target string `json:"target"`
	Kind   string `json:"kind"`
}

// FindingTrace 是绑定内容哈希的有界图。Origin 区分 AST 数据流（ast）与由
// finding 证据字段合成的判定链路（evidence）；无 trace 的 finding 返回空图。
type FindingTrace struct {
	ContentHash string      `json:"content_hash,omitempty"`
	Origin      string      `json:"origin,omitempty"`
	Truncated   bool        `json:"truncated"`
	Nodes       []TraceNode `json:"nodes"`
	Edges       []TraceEdge `json:"edges"`
}

// newFindingTrace 把 astscan 的 trace 绑定到 finding 的内容哈希。
func newFindingTrace(contentHash string, tr astscan.Trace) FindingTrace {
	out := FindingTrace{ContentHash: contentHash, Origin: TraceOriginAST, Truncated: tr.Truncated,
		Nodes: make([]TraceNode, 0, len(tr.Nodes)), Edges: make([]TraceEdge, 0, len(tr.Edges))}
	for _, n := range tr.Nodes {
		label := n.Label
		if n.Kind == "source" {
			// 来源类型转为用户可读文案；未知类型保留原值。
			if kindLabel := astSourceLabel(n.Label); kindLabel != "" {
				label = kindLabel
			}
		}
		out.Nodes = append(out.Nodes, TraceNode{
			ID: n.ID, Kind: n.Kind, File: n.File, Line: n.Line,
			Column: n.Column, Label: label, Severity: n.Severity,
		})
	}
	for _, e := range tr.Edges {
		out.Edges = append(out.Edges, TraceEdge{Source: e.Source, Target: e.Target, Kind: e.Kind})
	}
	return out
}

// Finding is a detection result with exact content hash and file/line evidence.
type Finding struct {
	ID              string   `json:"id"`
	OrganizationID  string   `json:"-"`
	AssessmentRunID string   `json:"assessment_run_id"`
	AssetID         string   `json:"asset_id"`
	AssetVersionID  *string  `json:"asset_version_id"`
	ContentHash     string   `json:"content_hash"`
	Category        string   `json:"category"`
	Severity        Severity `json:"severity"`
	Confidence      float64  `json:"confidence"`
	Detector        string   `json:"detector"`
	DetectorVersion string   `json:"detector_version"`
	File            string   `json:"file"`
	Line            *int     `json:"line"`
	RuleID          string   `json:"rule_id"`
	Quote           string   `json:"quote"`
	ColumnStart     *int     `json:"column_start"`
	ColumnEnd       *int     `json:"column_end"`
	// Context 记录命中所在的示例/文档上下文（code_fence、blockquote、docs_file）。
	// 空值表示普通正文或无法判断；仅文本指令类 finding 会写入该字段并降级严重度。
	Context          string `json:"context"`
	EvidenceRedacted bool   `json:"evidence_redacted"`
	EvidenceHash     string `json:"evidence_hash"`
	Trigger          string `json:"trigger"`
	Impact           string `json:"impact"`
	Recommendation   string `json:"recommendation"`
	// Trace 是有界数据流图；列表查询不加载，仅 GET /findings/{id}/trace 返回。
	Trace      FindingTrace `json:"-"`
	State      FindingState `json:"state"`
	AssigneeID *string      `json:"assignee_id"`
	Comment    string       `json:"comment"`
	DueDate    *time.Time   `json:"due_date"`
	CreatedAt  time.Time    `json:"created_at"`
	UpdatedAt  time.Time    `json:"updated_at"`
}

// FindingFilter narrows the finding listing.
type FindingFilter struct {
	AssessmentRunID string
	AssetID         string
	// EndpointID narrows findings to assets currently observed on that endpoint.
	EndpointID string
	Severity   Severity
	State      FindingState
}

// FindingPatch carries finding triage mutations.
type FindingPatch struct {
	ActorID    string
	ActorName  string
	State      *FindingState
	AssigneeID *string
	Comment    *string
	DueDate    *time.Time
}

// ErrNotFound is returned when a run or finding does not exist in scope.
var ErrInvalidPatch = errors.New("assessment: invalid disposition")

var ErrNotFound = errors.New("assessment: not found")

// Store is the persistence port for assessment runs and findings.
type Store interface {
	CreateRun(ctx context.Context, orgID, assetVersionID, requestHash string, detectors []string, config ...RequestConfig) (Run, error)
	// CreateRunWithMeta 创建人工提交的 run 并绑定快速阶段策略修订版本，
	// 使自动回填去重能识别人工已评估的版本。
	CreateRunWithMeta(ctx context.Context, orgID, assetVersionID, requestHash, policyRevision string, detectors []string, config RequestConfig) (Run, error)
	GetRun(ctx context.Context, orgID, runID string) (Run, error)
	ListRuns(ctx context.Context, orgID, cursor string, limit int) ([]Run, string, error)
	ListFindings(ctx context.Context, orgID, cursor string, limit int, filter FindingFilter) ([]Finding, string, error)
	GetFinding(ctx context.Context, orgID, findingID string) (Finding, error)
	// GetFindingTrace 按组织范围读取 finding 的数据流图；无 trace 时返回空图。
	GetFindingTrace(ctx context.Context, orgID, findingID string) (FindingTrace, error)
	UpdateFinding(ctx context.Context, orgID, findingID string, patch FindingPatch) (Finding, error)
}

// WorkerStore is the port the asynchronous assessment worker consumes.
// Every method is organization-scoped; ClaimNextRun returns the run's
// organization so subsequent calls can scope correctly.
type WorkerStore interface {
	// ClaimNextRun atomically claims the oldest queued run (SKIP LOCKED) and
	// moves it to static_running. Returns ErrNotFound when none is queued.
	ClaimNextRun(ctx context.Context) (Run, error)
	// AssetVersionRef returns the asset id, content hash and byte size for a
	// version, used to load the immutable Skill archive.
	AssetVersionRef(ctx context.Context, orgID, assetVersionID string) (assetID, contentHash string, byteSize int64, err error)
	// SkillArchiveByHash returns the stored archive bytes for a content hash.
	SkillArchiveByHash(ctx context.Context, orgID, contentHash string) ([]byte, error)
	// InsertFindings persists findings for a run in one transaction.
	InsertFindings(ctx context.Context, runID string, findings []Finding) error
	// UpdateRunState stores the terminal run state (and completion time).
	UpdateRunState(ctx context.Context, runID string, state RunState) error
}

// FastStageStore commits the fast stage (static/AI) results and, when the run
// requests a sandbox stage, enqueues the sandbox task in the same transaction.
// Implementations must keep the run in sandbox_pending without a completion
// time until the sandbox stage finishes.
type FastStageStore interface {
	// CompleteFastStage 返回是否真正创建了 sandbox_tasks 行，供调用方只在
	// 实际入队时写审计。
	CompleteFastStage(ctx context.Context, run Run, findings []Finding, state RunState, details map[string]any, task *SandboxTaskSpec) (bool, error)
}
