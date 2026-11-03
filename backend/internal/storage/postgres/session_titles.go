package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// maxSessionTitleBatch bounds one title projection query. Large trees are
// split into batches so the parameter array stays bounded.
const maxSessionTitleBatch = 500

// SessionTitles projects the earliest prompt-bearing event for each session.
// Titles are never stored: when the event expires the title disappears with it.
// The prompt read here is the DLP-scrubbed normalized field written by the
// Agent; native payloads are never consulted.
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

func (s *Store) sessionTitlesBatch(ctx context.Context, orgID string, sessionIDs []string, out map[string]runtime.SessionTitle) error {
	if len(sessionIDs) == 0 {
		return nil
	}
	rows, err := s.pool.Query(ctx, `
SELECT DISTINCT ON (session_id)
       session_id::text, normalized_fields->>'prompt', observed_at
FROM runtime_events
WHERE organization_id = $1
  AND session_id::text = ANY($2::text[])
  AND COALESCE(normalized_fields->>'prompt', '') <> ''
ORDER BY session_id, observed_at ASC, sequence ASC`, orgID, sessionIDs)
	if err != nil {
		return fmt.Errorf("查询会话标题: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var sessionID, prompt string
		var observedAt time.Time
		if err := rows.Scan(&sessionID, &prompt, &observedAt); err != nil {
			return fmt.Errorf("读取会话标题行: %w", err)
		}
		title := runtime.SummarizePrompt(prompt)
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
