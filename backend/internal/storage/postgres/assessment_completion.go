package postgres

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/UzJu/Axivow/backend/internal/assessment"
)

// CompleteAssessment fences expired attempts and commits findings + final state
// in one transaction. A recovered attempt can never duplicate old findings.
func (s *Store) CompleteAssessment(ctx context.Context, run assessment.Run, findings []assessment.Finding, state assessment.RunState, details map[string]any) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var current int
	var currentState string
	if err := tx.QueryRow(ctx, `SELECT attempt,state FROM assessment_runs WHERE id=$1 AND organization_id=$2 FOR UPDATE`, run.ID, run.OrganizationID).Scan(&current, &currentState); err != nil {
		return err
	}
	if currentState == "cancelled" {
		return nil
	}
	if current != run.Attempt || (currentState != "static_running" && currentState != "ai_running" && currentState != "sandbox_running") {
		return errors.New("assessment attempt no longer owns execution")
	}
	if _, err := tx.Exec(ctx, `DELETE FROM findings WHERE assessment_run_id=$1 AND organization_id=$2`, run.ID, run.OrganizationID); err != nil {
		return err
	}
	for _, f := range findings {
		if err := insertFindingTx(ctx, tx, run, f); err != nil {
			return err
		}
	}
	encoded, err := json.Marshal(details)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE assessment_runs SET state=$1,execution_details=$2,completed_at=now() WHERE id=$3 AND organization_id=$4`, state, encoded, run.ID, run.OrganizationID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// insertFindingTx 校验租户归属后插入一条 finding。CompleteAssessment 与
// CompleteFastStage 共用同一条 INSERT，避免两处语句漂移。
func insertFindingTx(ctx context.Context, tx pgx.Tx, run assessment.Run, f assessment.Finding) error {
	if f.OrganizationID != run.OrganizationID || f.AssessmentRunID != run.ID {
		return errors.New("assessment finding scope mismatch")
	}
	trace, err := findingTraceJSON(f.Trace)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO findings(organization_id,assessment_run_id,asset_id,asset_version_id,content_hash,category,severity,confidence,detector,detector_version,file,line,rule_id,quote,column_start,column_end,context,evidence_redacted,evidence_hash,trigger,impact,recommendation,state,trace) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24)`, f.OrganizationID, run.ID, f.AssetID, f.AssetVersionID, f.ContentHash, f.Category, f.Severity, f.Confidence, f.Detector, f.DetectorVersion, f.File, f.Line, f.RuleID, f.Quote, f.ColumnStart, f.ColumnEnd, f.Context, f.EvidenceRedacted, f.EvidenceHash, f.Trigger, f.Impact, f.Recommendation, f.State, trace)
	return err
}
