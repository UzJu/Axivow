package postgres

import (
	"context"
	"encoding/json"

	"github.com/jackc/pgx/v5"

	"github.com/UzJu/Axivow/backend/internal/assessment"
	"github.com/UzJu/Axivow/backend/internal/sandbox"
)

func upsertSandboxObservation(ctx context.Context, tx pgx.Tx, task assessment.SandboxTask, obs sandbox.Observation) error {
	coverage, err := json.Marshal(obs.Coverage)
	if err != nil {
		return err
	}
	evidence, err := json.Marshal(obs.Evidence)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
INSERT INTO sandbox_runs
  (organization_id, assessment_run_id, content_hash, policy_revision, attempt, state, activation,
   scenario_id, scenario_revision, harness_product, harness_version, image_digest,
   model_profile, model, termination_reason, coverage, evidence, evidence_hash,
   duration_ms, model_requests, input_tokens, output_tokens, exit_code, log_summary)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24)
ON CONFLICT (assessment_run_id, policy_revision, attempt) DO UPDATE SET
  state=EXCLUDED.state, activation=EXCLUDED.activation, scenario_id=EXCLUDED.scenario_id,
  scenario_revision=EXCLUDED.scenario_revision, harness_product=EXCLUDED.harness_product,
  harness_version=EXCLUDED.harness_version, image_digest=EXCLUDED.image_digest,
  model_profile=EXCLUDED.model_profile, model=EXCLUDED.model,
  termination_reason=EXCLUDED.termination_reason, coverage=EXCLUDED.coverage,
  evidence=EXCLUDED.evidence, evidence_hash=EXCLUDED.evidence_hash,
  duration_ms=EXCLUDED.duration_ms, model_requests=EXCLUDED.model_requests,
  input_tokens=EXCLUDED.input_tokens, output_tokens=EXCLUDED.output_tokens,
  exit_code=EXCLUDED.exit_code, log_summary=EXCLUDED.log_summary, created_at=now()`,
		task.OrganizationID, task.AssessmentRunID, task.ContentHash, task.PolicyRevision, task.Attempt,
		obs.State, obs.Activation, obs.ScenarioID, obs.ScenarioRevision, obs.HarnessProduct,
		obs.HarnessVersion, obs.ImageDigest, obs.ModelProfile, obs.Model, obs.TerminationReason,
		coverage, evidence, obs.EvidenceHash, obs.DurationMS,
		obs.Usage.Requests, obs.Usage.InputTokens, obs.Usage.OutputTokens, obs.ExitCode, obs.LogSummary); err != nil {
		return err
	}
	return nil
}
