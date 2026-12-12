package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/UzJu/Axivow/backend/internal/runtime/detection"
)

// RecordDetectionPass appends one observability record per semantic detection
// pass. It stores only the coverage/truncation summary: no fact text, no event
// body, no model prompt or response. Raw runtime_events stay the authority.
func (s *Store) RecordDetectionPass(ctx context.Context, record detection.PassRecord) error {
	if record.OrganizationID == "" {
		return errors.New("检测 pass 记录缺少 organization_id")
	}
	coverage, err := json.Marshal(record.Coverage)
	if err != nil {
		return err
	}
	reasons := record.TruncationReasons
	if reasons == nil {
		reasons = []string{}
	}
	createdAt := record.CreatedAt
	if createdAt.IsZero() {
		createdAt = time.Now().UTC()
	}
	// session_id is nullable: a synchronous pass may run before the native
	// session is mapped to an internal agent_sessions row.
	_, err = s.pool.Exec(ctx, `
INSERT INTO runtime_detection_passes
  (organization_id, session_id, event_id, mode, window_index, window_total, status,
   error_code, coverage, truncation_reasons, context_overflow, input_tokens, output_tokens,
   latency_ms, context_hash, created_at)
VALUES ($1, NULLIF($2, '')::uuid, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16)`,
		record.OrganizationID, record.SessionID, record.EventID, record.Mode,
		record.WindowIndex, record.WindowTotal, record.Status, record.ErrorCode,
		coverage, reasons, record.ContextOverflow, record.InputTokens, record.OutputTokens,
		record.LatencyMS, record.ContextHash, createdAt)
	return err
}
