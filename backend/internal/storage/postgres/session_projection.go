package postgres

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// sessionFirstPrompt is the earliest prompt-bearing event of one session within
// the current ingest batch.
type sessionFirstPrompt struct {
	prompt     string
	observedAt time.Time
	sequence   int64
}

// projectSessionMeta materializes session-level read fields at ingest time: the
// earliest DLP-scrubbed prompt (the listing title source) and its observation
// time. Pages then read agent_sessions directly; runtime_events stays the
// append-only evidence log for Trace/Detection.
//
// Events may arrive out of order across batches, so an update only wins when the
// session has no stored prompt yet or this event was observed earlier than the
// stored one. Within one batch the earliest (observed_at, sequence) wins,
// mirroring the former read-side DISTINCT ON (session_id) ... ORDER BY
// observed_at, sequence projection.
func projectSessionMeta(ctx context.Context, tx pgx.Tx, in ingestProjectionInput) error {
	if len(in.events) == 0 || len(in.sessionIDByEvent) == 0 {
		return nil
	}

	earliest := make(map[string]sessionFirstPrompt)
	for _, e := range in.events {
		sessionID := in.sessionIDByEvent[eventKey(e.InstallationID, e.EventID)]
		if sessionID == "" {
			continue
		}
		prompt, ok := normalizedPrompt(e.NormalizedJSON)
		if !ok {
			continue
		}
		current, seen := earliest[sessionID]
		if !seen || e.ObservedAt.Before(current.observedAt) ||
			(e.ObservedAt.Equal(current.observedAt) && e.Sequence < current.sequence) {
			earliest[sessionID] = sessionFirstPrompt{
				prompt:     prompt,
				observedAt: e.ObservedAt,
				sequence:   e.Sequence,
			}
		}
	}
	if len(earliest) == 0 {
		return nil
	}

	ids := make([]pgtype.UUID, 0, len(earliest))
	prompts := make([]string, 0, len(earliest))
	observedAt := make([]time.Time, 0, len(earliest))
	for sessionID, first := range earliest {
		var id pgtype.UUID
		if err := id.Scan(sessionID); err != nil || !id.Valid {
			// Session ids come from ensureSession and are always canonical
			// UUIDs; an unexpected value can never match a row and is skipped
			// without failing the batch, like the former text comparison.
			continue
		}
		ids = append(ids, id)
		prompts = append(prompts, first.prompt)
		observedAt = append(observedAt, first.observedAt)
	}
	if len(ids) == 0 {
		return nil
	}

	// One statement per batch. The GREATEST-style guard keeps the earliest
	// observed prompt: a late-arriving older event still wins, while replaying
	// a newer prompt cannot replace an already materialized title.
	if _, err := tx.Exec(ctx, `
UPDATE agent_sessions AS s
SET first_prompt = v.prompt,
    first_prompt_at = v.observed_at
FROM unnest($2::uuid[], $3::text[], $4::timestamptz[]) AS v(id, prompt, observed_at)
WHERE s.organization_id = $1
  AND s.id = v.id
  AND (s.first_prompt_at IS NULL OR s.first_prompt_at > v.observed_at)`,
		in.orgID, ids, prompts, observedAt); err != nil {
		return fmt.Errorf("投影会话首条 prompt: %w", err)
	}
	return nil
}

// normalizedPrompt extracts the already DLP-scrubbed prompt from the normalized
// event fields. A missing, empty or non-string prompt carries no title. NUL
// bytes are stripped because PostgreSQL text cannot store them.
//
// Most runtime events (tool calls, results, probes) carry no prompt key, so a
// byte-level prefilter avoids unmarshalling them on the ingest hot path. The
// quoted key cannot match "prompt_chars" or "prompt_id".
func normalizedPrompt(raw []byte) (string, bool) {
	if len(raw) == 0 || !bytes.Contains(raw, []byte(`"prompt"`)) {
		return "", false
	}
	var fields struct {
		Prompt string `json:"prompt"`
	}
	if err := json.Unmarshal(raw, &fields); err != nil {
		return "", false
	}
	prompt := strings.ReplaceAll(fields.Prompt, "\x00", "")
	if prompt == "" {
		return "", false
	}
	return prompt, true
}
