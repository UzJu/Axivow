package postgres

import (
	"context"
	"log/slog"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/UzJu/Axivow/backend/internal/runtime/judgment"
)

// updateSessionRiskScore projects a malicious/suspicious judgment onto the
// session read model. agent_sessions.risk_score keeps the highest score ever
// seen, matching the former read-side runtime_judgments LATERAL probe used by
// the session list and detail views.
//
// session_id is stored as text and may carry a product-native session id; only
// a canonical UUID that can match an agent_sessions row is applied. Invalid or
// unknown ids are skipped without error and never interpreted as another
// tenant's session.
func updateSessionRiskScore(ctx context.Context, db judgmentExecer, orgID, sessionID string, verdict judgment.Verdict, riskScore int) error {
	if verdict != judgment.VerdictMalicious && verdict != judgment.VerdictSuspicious {
		return nil
	}
	var id pgtype.UUID
	if err := id.Scan(strings.TrimSpace(sessionID)); err != nil || !id.Valid {
		return nil
	}
	_, err := db.Exec(ctx, `
UPDATE agent_sessions
SET risk_score = GREATEST(risk_score, $3)
WHERE organization_id = $1 AND id = $2`, orgID, id, riskScore)
	return err
}

// updateSessionRiskScoreTx isolates the projection with a savepoint so a failed
// derived write cannot abort the judgment transaction. Like the high-risk memory
// marker, the projection is derived data: failures are logged, not returned.
func updateSessionRiskScoreTx(ctx context.Context, tx pgx.Tx, j judgment.Judgment) {
	if _, err := tx.Exec(ctx, "SAVEPOINT session_risk_score"); err != nil {
		slog.Warn("创建会话风险分保存点失败", "event_id", j.EventID, "error", err)
		return
	}
	if err := updateSessionRiskScore(ctx, tx, j.OrganizationID, j.SessionID, j.Verdict, j.RiskScore); err != nil {
		if _, rbErr := tx.Exec(ctx, "ROLLBACK TO SAVEPOINT session_risk_score"); rbErr != nil {
			slog.Warn("回滚会话风险分保存点失败", "event_id", j.EventID, "error", rbErr)
		}
		slog.Warn("更新会话风险分失败", "event_id", j.EventID, "error", err)
		return
	}
	if _, err := tx.Exec(ctx, "RELEASE SAVEPOINT session_risk_score"); err != nil {
		slog.Warn("释放会话风险分保存点失败", "event_id", j.EventID, "error", err)
	}
}
