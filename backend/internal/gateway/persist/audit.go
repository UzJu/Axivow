package persist

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// AuditLogs removes expired gateway audit rows. Reads and writes of audit
// records stay in the admin store; this adapter only owns retention so the
// hourly purge runs through the same organization-scoped store contract as
// the other gateway tables.
type AuditLogs struct {
	pool *pgxpool.Pool
	org  orgScope
}

func NewAuditLogs(pool *pgxpool.Pool) *AuditLogs { return &AuditLogs{pool: pool} }

// SetOrganizationID binds the store to one organization. Every purge is
// filtered on it; without a binding the store refuses to run.
func (p *AuditLogs) SetOrganizationID(id string) { p.org.Set(id) }

// Purge deletes gateway_audit rows older than before for the bound
// organization. event_id is globally unique, so the batched subselect cannot
// match another organization's row. Deletion runs in bounded batches; the
// caller (Backend API) repeats the job hourly. Returns rows deleted.
func (p *AuditLogs) Purge(ctx context.Context, before time.Time) (int64, error) {
	orgID, err := p.org.required()
	if err != nil {
		return 0, err
	}
	const batchSize = 2000
	// Cap the work per run so one invocation cannot drown the database after a
	// long outage; the next hourly run continues where this one stopped.
	const maxBatches = 50
	var total int64
	for i := 0; i < maxBatches; i++ {
		tag, err := p.pool.Exec(ctx, `
DELETE FROM gateway_audit
WHERE organization_id = $1 AND event_id IN (
    SELECT event_id FROM gateway_audit
    WHERE organization_id = $1 AND occurred_at < $2 ORDER BY occurred_at LIMIT $3
)`, orgID, before, batchSize)
		if err != nil {
			return total, err
		}
		n := tag.RowsAffected()
		total += n
		if n < batchSize {
			break
		}
	}
	return total, nil
}
