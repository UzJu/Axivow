package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// maxSessionTitleBatch bounds one title projection query. Large trees are
// split into batches so the parameter array stays bounded.
const maxSessionTitleBatch = 500

// SessionTitles reads the stored AI title when one exists and otherwise falls
// back to the materialized first-prompt projection from agent_sessions. The
// earliest prompt and its observation time are fixed at ingest time
// (projectSessionMeta) and backfilled by migration, so a listing request no
// longer aggregates runtime_events. The stored prompt is the DLP-scrubbed
// normalized field written by the Agent; native payloads are never consulted,
// and the fallback text is still derived by runtime.SummarizePrompt.
//
// Session ids bind as uuid[] so the lookup uses the primary key; ids that are
// not canonical UUIDs can never match and are skipped.
func (s *Store) SessionTitles(ctx context.Context, orgID string, sessionIDs []string) (map[string]runtime.SessionTitle, error) {
	out := make(map[string]runtime.SessionTitle, len(sessionIDs))
	for start := 0; start < len(sessionIDs); start += maxSessionTitleBatch {
		end := start + maxSessionTitleBatch
		if end > len(sessionIDs) {
			end = len(sessionIDs)
		}
		if err := s.sessionTitlesBatch(ctx, orgID, sessionIDs[start:end], out); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// sessionTitleUUIDs converts session ids to uuid parameters. The query binds
// them as uuid[] so it can use the session primary key; ids that are not
// canonical UUIDs can never match a uuid column, so they are skipped,
// preserving the previous text-comparison semantics (no match, no error).
func sessionTitleUUIDs(sessionIDs []string) []pgtype.UUID {
	uuids := make([]pgtype.UUID, 0, len(sessionIDs))
	for _, id := range sessionIDs {
		var u pgtype.UUID
		if err := u.Scan(id); err != nil || !u.Valid {
			continue
		}
		uuids = append(uuids, u)
	}
	return uuids
}

func (s *Store) sessionTitlesBatch(ctx context.Context, orgID string, sessionIDs []string, out map[string]runtime.SessionTitle) error {
	if len(sessionIDs) == 0 {
		return nil
	}
	uuids := sessionTitleUUIDs(sessionIDs)
	if len(uuids) == 0 {
		return nil
	}
	// first_prompt_at is set together with first_prompt by the ingest projection
	// and the migration backfill; requiring both keeps the returned PromptAt
	// meaningful and lets prompt-less sessions skip the result set entirely.
	// When Hook and Mods split one native session across rows, the earliest
	// prompt (and any title generated from it) from a sibling supplies the
	// listing row.
	rows, err := s.pool.Query(ctx, fmt.Sprintf(`
SELECT s.id::text,
       COALESCE(NULLIF(s.title, ''), NULLIF(sib.title, ''), ''),
       COALESCE(NULLIF(s.first_prompt, ''), sib.first_prompt, ''),
       COALESCE(s.first_prompt_at, sib.first_prompt_at)
FROM agent_sessions s
LEFT JOIN LATERAL (
    SELECT g.first_prompt, g.first_prompt_at, g.title
    FROM agent_sessions g
    WHERE g.id <> s.id
      AND COALESCE(g.first_prompt, '') <> ''
      AND g.first_prompt_at IS NOT NULL
      AND %s
    ORDER BY g.first_prompt_at ASC, g.id ASC
    LIMIT 1
) sib ON TRUE
WHERE s.organization_id = $1
  AND s.id = ANY($2::uuid[])
  AND COALESCE(NULLIF(s.first_prompt, ''), sib.first_prompt, '') <> ''
  AND COALESCE(s.first_prompt_at, sib.first_prompt_at) IS NOT NULL`,
		sessionSiblingScopeSQL("g", "s")), orgID, uuids)
	if err != nil {
		return fmt.Errorf("查询会话标题: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var sessionID, title, prompt string
		var observedAt time.Time
		if err := rows.Scan(&sessionID, &title, &prompt, &observedAt); err != nil {
			return fmt.Errorf("读取会话标题行: %w", err)
		}
		if title == "" {
			title = runtime.SummarizePrompt(prompt)
		}
		if title == "" {
			continue
		}
		out[sessionID] = runtime.SessionTitle{Text: title, PromptAt: observedAt}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("遍历会话标题: %w", err)
	}
	return nil
}
