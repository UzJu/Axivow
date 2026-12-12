package audit

import (
	"context"
	"errors"
	"time"
)

// Domain errors shared by transport and storage so callers can map missing
// records and missing signers without importing the PostgreSQL adapter.
var (
	ErrExportJobNotFound   = errors.New("audit: 导出任务不存在")
	ErrLegalHoldNotFound   = errors.New("audit: 法律保留不存在")
	ErrCheckpointNotFound  = errors.New("audit: checkpoint 不存在")
	ErrSignerNotConfigured = errors.New("audit: 审计签名器未配置")
)

// ListFilter narrows a ledger listing. Seq bounds and Since are inclusive and
// Until is exclusive. Cursor is the seq of the last returned entry; the next
// page starts strictly after it.
type ListFilter struct {
	Cursor     string
	Limit      int
	Action     string
	TargetType string
	TargetID   string
	RequestID  string
	CommandID  string
	ChainID    string
	Outcome    string
	Since      *time.Time
	Until      *time.Time
	FromSeq    int64
	ToSeq      int64
}

// Export job states. Synchronous exports are recorded as completed; the
// asynchronous worker only claims pending/retry jobs and uses retry as the
// transient state between attempts.
const (
	ExportJobPending   = "pending"
	ExportJobRetry     = "retry"
	ExportJobRunning   = "running"
	ExportJobCompleted = "completed"
	ExportJobFailed    = "failed"
)

// ExportJob records one bounded export (synchronous or asynchronous).
// audit_export_jobs has no dedicated record-count column, so the count is
// stored next to the filter in the filter jsonb envelope.
type ExportJob struct {
	ID             string
	OrgID          string
	Status         string
	Format         string
	Filter         map[string]any
	RequestedBy    string
	ArtifactPath   string
	ArtifactSHA256 string
	// SignaturePath and Signature describe the detached Ed25519 signature over
	// ArtifactSHA256 (lowercase hex digest bytes). Empty means unsigned.
	SignaturePath string
	Signature     string
	KeyID         string
	Error         string
	RecordCount   int64
	Attempts      int
	CreatedAt     time.Time
	StartedAt     *time.Time
	CompletedAt   *time.Time
	NextAttemptAt *time.Time
	LeaseUntil    *time.Time
}

// LedgerStore is the persistence port for the append-only audit ledger read
// and export surfaces. Every method is scoped to one organization; callers
// must pass the authenticated organization, never a client-supplied scope.
type LedgerStore interface {
	// ListAuditEvents returns entries ordered by seq ascending together with
	// the next cursor ("" when the page is the last one).
	ListAuditEvents(ctx context.Context, orgID string, filter ListFilter) ([]Entry, string, error)
	// VerifyAuditChain checks the contiguous range [fromSeq, toSeq]; fromSeq
	// below 1 starts at the chain origin and toSeq <= 0 means the newest entry.
	VerifyAuditChain(ctx context.Context, orgID string, fromSeq, toSeq int64) (Verification, error)
	// AuditChainHead returns the organization's append cursor.
	AuditChainHead(ctx context.Context, orgID string) (ChainHead, error)
	// AppendAuditExportJob records a completed (or failed) export. It never
	// stores audit record content, only the filter envelope and artifact digest.
	AppendAuditExportJob(ctx context.Context, orgID string, job ExportJob) error
}

// LedgerAdminStore is the checkpoint, asynchronous export and legal-hold
// surface. It is separate from LedgerStore so read-only embeddings and test
// doubles only need the methods they use; handlers type-assert it.
type LedgerAdminStore interface {
	LedgerStore
	// CreateAuditCheckpoint anchors and signs the current head (seq, hash). It
	// is idempotent for an already anchored seq.
	CreateAuditCheckpoint(ctx context.Context, orgID string) (Checkpoint, error)
	ListAuditCheckpoints(ctx context.Context, orgID, cursor string, limit int) ([]Checkpoint, string, error)
	// VerifyAuditCheckpoint verifies the checkpoint signature with the pinned
	// deployment key and recomputes the stored entry hash at its seq.
	VerifyAuditCheckpoint(ctx context.Context, orgID string, seq int64) (CheckpointVerification, error)

	// CreateAuditExportJob inserts a pending asynchronous export job.
	CreateAuditExportJob(ctx context.Context, orgID string, job ExportJob) (ExportJob, error)
	GetAuditExportJob(ctx context.Context, orgID, jobID string) (ExportJob, error)

	CreateAuditLegalHold(ctx context.Context, orgID string, hold LegalHold) (LegalHold, error)
	ListAuditLegalHolds(ctx context.Context, orgID, cursor string, limit int) ([]LegalHold, string, error)
	// CountAuditLegalHolds returns the organization-wide hold count and how
	// many are still active, independent of the requested page.
	CountAuditLegalHolds(ctx context.Context, orgID string) (total, active int, err error)
	ReleaseAuditLegalHold(ctx context.Context, orgID, holdID, releasedBy string) (LegalHold, error)
}
