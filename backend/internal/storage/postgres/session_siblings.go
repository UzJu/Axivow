package postgres

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// SessionSiblings returns every internal session that shares the requested
// session's (organization, endpoint, agent product, native session id).
// Hook and Mods bridges report the same native session under different
// os_user_id/agent_instance_id values, so they land in separate agent_sessions
// rows; the console must read them as one conversation.
//
// The lookup never crosses organizations and never returns synthetic sessions
// (Backend-constructed scopes are not endpoint evidence). A session without a
// native id, or a synthetic one, resolves to itself.
func (s *Store) SessionSiblings(ctx context.Context, orgID, sessionID string) ([]runtime.Session, error) {
	var endpointID, product, nativeSessionID, source string
	err := s.pool.QueryRow(ctx, `
SELECT endpoint_id, agent_product, COALESCE(native_session_id, ''), session_id_source
FROM agent_sessions
WHERE organization_id = $1 AND id = $2`, orgID, sessionID).Scan(&endpointID, &product, &nativeSessionID, &source)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, runtime.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if nativeSessionID == "" || source == "synthetic" {
		primary, err := s.GetAgentSession(ctx, orgID, sessionID)
		if err != nil {
			return nil, err
		}
		return []runtime.Session{primary}, nil
	}

	// 风险分用带索引的 LATERAL 探测，而不是每个会话对 runtime_judgments 做
	// 相关 MAX 子查询；部分索引按 (session_id, risk_score DESC) 排序，
	// LIMIT 1 即为最高分。
	rows, err := s.pool.Query(ctx, `
SELECT s.id, s.organization_id, s.endpoint_id, s.os_user_id, s.agent_instance_id, s.agent_product,
       s.native_session_id, s.session_id_source, s.status, s.cwd, s.transcript_path, s.parent_session_id,
       s.started_at, s.ended_at, s.last_event_at,
       COALESCE(risk.risk_score, 0)
FROM agent_sessions s
LEFT JOIN LATERAL (
    SELECT j.risk_score
    FROM runtime_judgments j
    WHERE j.organization_id = s.organization_id
      AND j.session_id = s.id::text
      AND j.verdict IN ('malicious','suspicious')
    ORDER BY j.risk_score DESC
    LIMIT 1
) risk ON TRUE
WHERE s.organization_id = $1 AND s.endpoint_id = $2 AND s.agent_product = $3
  AND s.native_session_id = $4 AND s.session_id_source <> 'synthetic'
ORDER BY s.started_at ASC, s.id ASC`, orgID, endpointID, product, nativeSessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]runtime.Session, 0, 2)
	for rows.Next() {
		session, err := scanSession(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, session)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}
