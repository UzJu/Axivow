// Package assessment 负责 Skill 静态/AI/沙箱检测任务编排与发现管理。
package assessment

import (
	"context"
	"errors"
	"time"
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
type Run struct {
	ID             string     `json:"id"`
	OrganizationID string     `json:"-"`
	AssetVersionID string     `json:"asset_version_id"`
	RequestHash    string     `json:"request_hash"`
	State          RunState   `json:"state"`
	Detectors      []string   `json:"detectors"`
	Provider       string     `json:"provider"`
	Model          string     `json:"model"`
	CreatedAt      time.Time  `json:"created_at"`
	CompletedAt    *time.Time `json:"completed_at"`
}

// Finding is a detection result with exact content hash and file/line evidence.
type Finding struct {
	ID              string       `json:"id"`
	OrganizationID  string       `json:"-"`
	AssessmentRunID string       `json:"assessment_run_id"`
	AssetID         string       `json:"asset_id"`
	AssetVersionID  *string      `json:"asset_version_id"`
	ContentHash     string       `json:"content_hash"`
	Category        string       `json:"category"`
	Severity        Severity     `json:"severity"`
	Confidence      float64      `json:"confidence"`
	Detector        string       `json:"detector"`
	DetectorVersion string       `json:"detector_version"`
	File            string       `json:"file"`
	Line            *int         `json:"line"`
	EvidenceHash    string       `json:"evidence_hash"`
	Trigger         string       `json:"trigger"`
	Impact          string       `json:"impact"`
	Recommendation  string       `json:"recommendation"`
	State           FindingState `json:"state"`
	AssigneeID      *string      `json:"assignee_id"`
	Comment         string       `json:"comment"`
	DueDate         *time.Time   `json:"due_date"`
	CreatedAt       time.Time    `json:"created_at"`
	UpdatedAt       time.Time    `json:"updated_at"`
}

// FindingFilter narrows the finding listing.
type FindingFilter struct {
	AssetID  string
	Severity Severity
	State    FindingState
}

// FindingPatch carries finding triage mutations.
type FindingPatch struct {
	State      *FindingState
	AssigneeID *string
	Comment    *string
	DueDate    *time.Time
}

// ErrNotFound is returned when a run or finding does not exist in scope.
var ErrNotFound = errors.New("assessment: not found")

// Store is the persistence port for assessment runs and findings.
type Store interface {
	CreateRun(ctx context.Context, orgID, assetVersionID, requestHash string, detectors []string) (Run, error)
	GetRun(ctx context.Context, orgID, runID string) (Run, error)
	ListRuns(ctx context.Context, orgID, cursor string, limit int) ([]Run, string, error)
	ListFindings(ctx context.Context, orgID, cursor string, limit int, filter FindingFilter) ([]Finding, string, error)
	GetFinding(ctx context.Context, orgID, findingID string) (Finding, error)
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
