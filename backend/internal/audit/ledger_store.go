package audit

import (
	"context"
	"time"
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
	ApprovalID string
	ChainID    string
	Outcome    string
	Since      *time.Time
	Until      *time.Time
	FromSeq    int64
	ToSeq      int64
}

// ExportJob records one bounded synchronous export. audit_export_jobs has no
// dedicated record-count column, so the count is stored next to the filter in
// the filter jsonb envelope.
type ExportJob struct {
	Status         string
	Format         string
	Filter         map[string]any
	RequestedBy    string
	ArtifactPath   string
	ArtifactSHA256 string
	Error          string
	RecordCount    int64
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
