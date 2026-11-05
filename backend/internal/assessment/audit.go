package assessment

import (
	"context"
	"log/slog"

	"github.com/UzJu/Axivow/backend/internal/audit"
)

// AuditActor identifies the principal recorded on background assessment audit
// entries. Workers and the sweeper use SystemAuditActor; upload-triggered auto
// runs record the Agent installation because the request has no browser
// principal.
type AuditActor struct {
	Type string
	ID   string
}

// SystemAuditActor is the actor for queue workers and backfill sweeps. It never
// impersonates a real user.
var SystemAuditActor = AuditActor{Type: "system", ID: "system"}

// AuditWriter is the narrow audit port consumed by assessment background
// paths. The implementation is the same store used for assessment data; nil
// disables audit writing for tests and read-only assemblies.
type AuditWriter interface {
	AppendAudit(ctx context.Context, orgID string, rec audit.Record) error
}

// writeAudit records one best-effort audit entry. Audit failures are logged and
// never fail the assessment or upload that produced them. Diffs only carry
// identifiers, versions and queue metadata; Skill content never enters audit.
func writeAudit(ctx context.Context, logger *slog.Logger, writer AuditWriter, orgID string, actor AuditActor, rec audit.Record) {
	if writer == nil {
		return
	}
	if logger == nil {
		logger = slog.Default()
	}
	rec.ActorType = actor.Type
	rec.ActorID = actor.ID
	if err := writer.AppendAudit(ctx, orgID, rec); err != nil {
		logger.Warn("写入评估审计失败", "action", rec.Action, "target", rec.TargetID, "error", err)
	}
}

// WriteAutoCreateAudit records assessment.create.auto after an automatic or
// backfill run was actually inserted. Reused idempotent runs are not audited as
// creation to keep the ledger free of duplicate noise.
func WriteAutoCreateAudit(ctx context.Context, logger *slog.Logger, writer AuditWriter, orgID string, actor AuditActor, runID, origin, policyRevision, reason string, detectors []string) {
	diff := map[string]any{
		"origin":          origin,
		"policy_revision": policyRevision,
		"detectors":       append([]string(nil), detectors...),
		"reason":          reason,
	}
	writeAudit(ctx, logger, writer, orgID, actor, audit.Record{
		Action:     "assessment.create.auto",
		TargetType: "assessment",
		TargetID:   runID,
		Result:     "success",
		Diff:       diff,
	})
}

// WriteSandboxEnqueueAudit records assessment.sandbox.enqueue when a sandbox
// task is created. The assessment run is the target because task IDs are not
// returned by the fast-stage transaction.
func WriteSandboxEnqueueAudit(ctx context.Context, logger *slog.Logger, writer AuditWriter, orgID string, actor AuditActor, runID, taskOrigin, triggerMode, policyRevision, reason string) {
	writeAudit(ctx, logger, writer, orgID, actor, audit.Record{
		Action:     "assessment.sandbox.enqueue",
		TargetType: "assessment",
		TargetID:   runID,
		Result:     "success",
		Diff: map[string]any{
			"origin":          taskOrigin,
			"trigger_mode":    triggerMode,
			"policy_revision": policyRevision,
			"reason":          reason,
		},
	})
}

// WriteSandboxCancelAudit records assessment.sandbox.cancel when a queued or
// leased task is withdrawn: the platform switch was turned off, the run was
// cancelled, or the run is no longer waiting for the sandbox.
func WriteSandboxCancelAudit(ctx context.Context, logger *slog.Logger, writer AuditWriter, orgID string, actor AuditActor, taskID, runID, reason string) {
	writeAudit(ctx, logger, writer, orgID, actor, audit.Record{
		Action:     "assessment.sandbox.cancel",
		TargetType: "sandbox_task",
		TargetID:   taskID,
		Result:     "success",
		Diff: map[string]any{
			"assessment_run_id": runID,
			"reason":            reason,
		},
	})
}
