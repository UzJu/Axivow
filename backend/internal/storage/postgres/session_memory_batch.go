package postgres

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/UzJu/Axivow/backend/internal/runtime"
	"github.com/UzJu/Axivow/backend/internal/runtime/memory"
)

// recordSessionMemoryBatch writes all memory rows for one session with a single
// savepoint and bulk statements. The previous per-event savepoint approach was
// superlinear inside one ingestion transaction and dominated long-session
// ingestion.
func (s *Store) recordSessionMemoryBatch(ctx context.Context, tx pgx.Tx, orgID, sessionID string, events []runtime.Event, dataPolicy string) {
	if len(events) == 0 {
		return
	}
	if _, err := tx.Exec(ctx, "SAVEPOINT session_memory_batch"); err != nil {
		slog.Warn("创建会话记忆批保存点失败", "session_id", sessionID, "error", err)
		return
	}
	if err := s.writeSessionMemoryBatch(ctx, tx, orgID, sessionID, events, dataPolicy); err != nil {
		if _, rbErr := tx.Exec(ctx, "ROLLBACK TO SAVEPOINT session_memory_batch"); rbErr != nil {
			slog.Warn("回滚会话记忆批保存点失败", "session_id", sessionID, "error", rbErr)
		}
		s.markSessionMemoryFailure(ctx, tx, orgID, sessionID)
		slog.Warn("会话记忆批提取失败，已跳过且未阻断事件摄入", "session_id", sessionID, "error", err)
		return
	}
	if _, err := tx.Exec(ctx, "RELEASE SAVEPOINT session_memory_batch"); err != nil {
		slog.Warn("释放会话记忆批保存点失败", "session_id", sessionID, "error", err)
	}
}

func (s *Store) writeSessionMemoryBatch(ctx context.Context, tx pgx.Tx, orgID, sessionID string, events []runtime.Event, dataPolicy string) error {
	contentAllowed := strings.EqualFold(dataPolicy, "redacted_excerpt")
	var (
		existingTotal, existingCovered int64
		existingStatus, existingError  string
		existingReasons                []byte
		existingFirst, existingLast    *time.Time
	)
	hasState := true
	err := tx.QueryRow(ctx, `
SELECT status, total_event_count, covered_event_count, degraded_reasons,
       last_error_code, first_observed_at, last_observed_at
FROM runtime_session_memory
WHERE organization_id = $1 AND session_id = $2`, orgID, sessionID).Scan(
		&existingStatus, &existingTotal, &existingCovered, &existingReasons,
		&existingError, &existingFirst, &existingLast)
	if err != nil {
		if err != pgx.ErrNoRows {
			return err
		}
		hasState = false
	}

	first := events[0].ObservedAt
	last := events[0].ObservedAt
	eventTotal := int64(0)
	if !hasState {
		var dbFirst, dbLast *time.Time
		if err := tx.QueryRow(ctx, `
SELECT count(*), MIN(observed_at), MAX(observed_at)
FROM runtime_events
WHERE organization_id = $1 AND session_id = $2`, orgID, sessionID).Scan(&eventTotal, &dbFirst, &dbLast); err != nil {
			return err
		}
		if dbFirst != nil {
			first = *dbFirst
		}
		if dbLast != nil {
			last = *dbLast
		}
	}

	var extraction memory.ExtractionState
	if err := tx.QueryRow(ctx, `
SELECT
  (SELECT count(*) FROM runtime_session_memory_events
   WHERE organization_id = $1 AND session_id = $2 AND event_kind = 'prompt'),
  (SELECT count(*) FROM runtime_session_memory_keys
   WHERE organization_id = $1 AND session_id = $2 AND kind = 'user_goal'),
  (SELECT count(*) FROM runtime_session_memory_keys
   WHERE organization_id = $1 AND session_id = $2 AND kind = 'constraint')`,
		orgID, sessionID).Scan(&extraction.PromptEvents, &extraction.UserGoals, &extraction.Constraints); err != nil {
		return err
	}

	keys := make([]memory.Key, 0)
	projections := make([]memory.Projection, 0, len(events))
	facets := map[memoryFacetKey]int64{}
	reasons := map[string]struct{}{}
	if !contentAllowed {
		reasons["content_redacted_by_policy"] = struct{}{}
	}
	projectedCount := int64(0)
	newStatusDeferred := false
	for _, e := range events {
		if e.ObservedAt.Before(first) {
			first = e.ObservedAt
		}
		if e.ObservedAt.After(last) {
			last = e.ObservedAt
		}
		source := memory.SourceEvent{
			EventID:         e.EventID,
			AgentProduct:    e.AgentProduct,
			NativeEventName: e.NativeEventName,
			Normalized:      e.NormalizedJSON,
			ObservedAt:      e.ObservedAt,
			Sequence:        e.Sequence,
			FieldCoverage:   e.FieldCoverage,
		}
		classification := memory.Classify(source)
		if classification.ParseError && classification.EventKind != "" {
			reasons["normalized_fields_unparsable"] = struct{}{}
			newStatusDeferred = true
		}
		if classification.IsPrompt && strings.TrimSpace(classification.Prompt) == "" {
			reasons["prompt_text_unavailable"] = struct{}{}
			newStatusDeferred = true
		}
		for _, key := range memory.ExtractKeys(source, classification, extraction) {
			if !contentAllowed {
				key.Excerpt = ""
			}
			keys = append(keys, key)
			switch key.Kind {
			case memory.KindUserGoal:
				extraction.UserGoals++
			case memory.KindConstraint:
				extraction.Constraints++
			}
		}
		projection, projected := memory.ProjectEvent(source, classification)
		if !contentAllowed {
			projection.Excerpt = ""
			projection.PathDir = ""
			projection.URLHost = ""
			projection.CommandDigest = ""
		}
		if projected {
			projections = append(projections, projection)
			projectedCount++
			addMemoryFacet(facets, "event_kind", projection.EventKind)
			addMemoryFacet(facets, "tool", projection.ToolName)
			addMemoryFacet(facets, "path", projection.PathDir)
			addMemoryFacet(facets, "host", projection.URLHost)
		}
		if classification.IsPrompt {
			extraction.PromptEvents++
		}
	}

	if !hasState && eventTotal > int64(len(events)) {
		reasons["memory_started_mid_session"] = struct{}{}
		newStatusDeferred = true
	}
	existingReasonsSet := decodeReasons(existingReasons)
	for reason := range existingReasonsSet {
		reasons[reason] = struct{}{}
	}
	reasonList := make([]string, 0, len(reasons))
	for reason := range reasons {
		reasonList = append(reasonList, reason)
	}
	sort.Strings(reasonList)
	reasonsJSON, err := json.Marshal(reasonList)
	if err != nil {
		return err
	}

	total := existingTotal + int64(len(events))
	if !hasState {
		total = eventTotal
	}
	covered := existingCovered + projectedCount
	status := "ready"
	if existingStatus == "degraded" || newStatusDeferred {
		status = "degraded"
	}
	errorCode := existingError
	if newStatusDeferred && errorCode == "" {
		errorCode = reasonList[0]
	}
	if hasState {
		if existingFirst == nil || first.Before(*existingFirst) {
			existingFirst = &first
		}
		if existingLast == nil || last.After(*existingLast) {
			existingLast = &last
		}
	} else {
		existingFirst = &first
		existingLast = &last
	}

	if err := insertMemoryKeysBatch(ctx, tx, orgID, sessionID, keys); err != nil {
		return err
	}
	if err := insertMemoryProjectionsBatch(ctx, tx, orgID, sessionID, projections); err != nil {
		return err
	}
	if err := insertMemoryFacetsBatch(ctx, tx, orgID, sessionID, facets); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
INSERT INTO runtime_session_memory
  (organization_id, session_id, status, total_event_count, covered_event_count,
   summary_source, degraded_reasons, last_error_code, updated_at,
   first_observed_at, last_observed_at)
VALUES ($1, $2, $3, $4, $5, 'none', $6::jsonb, $7, now(), $8, $9)
ON CONFLICT (organization_id, session_id) DO UPDATE SET
  status = EXCLUDED.status,
  total_event_count = EXCLUDED.total_event_count,
  covered_event_count = EXCLUDED.covered_event_count,
  summary_source = 'none',
  degraded_reasons = EXCLUDED.degraded_reasons,
  last_error_code = EXCLUDED.last_error_code,
  updated_at = now(),
  first_observed_at = LEAST(
    COALESCE(runtime_session_memory.first_observed_at, EXCLUDED.first_observed_at),
    EXCLUDED.first_observed_at),
  last_observed_at = GREATEST(
    COALESCE(runtime_session_memory.last_observed_at, EXCLUDED.last_observed_at),
    EXCLUDED.last_observed_at),
  retention_until = GREATEST(runtime_session_memory.retention_until, now() + interval '90 days')`,
		orgID, sessionID, status, total, covered, string(reasonsJSON), errorCode,
		existingFirst, existingLast); err != nil {
		return err
	}
	return nil
}

type memoryFacetKey struct {
	Kind  string
	Value string
}

func addMemoryFacet(facets map[memoryFacetKey]int64, kind, value string) {
	if value == "" {
		return
	}
	facets[memoryFacetKey{Kind: kind, Value: value}]++
}

func decodeReasons(raw []byte) map[string]struct{} {
	out := map[string]struct{}{}
	if len(raw) > 0 {
		var list []string
		if err := json.Unmarshal(raw, &list); err == nil {
			for _, reason := range list {
				out[reason] = struct{}{}
			}
		}
	}
	return out
}

func insertMemoryKeysBatch(ctx context.Context, tx pgx.Tx, orgID, sessionID string, keys []memory.Key) error {
	const chunkSize = 500
	for start := 0; start < len(keys); start += chunkSize {
		end := start + chunkSize
		if end > len(keys) {
			end = len(keys)
		}
		args := make([]any, 0, (end-start)*10)
		values := make([]string, 0, end-start)
		for i, key := range keys[start:end] {
			evidence, err := json.Marshal(key.EvidenceEventIDs)
			if err != nil {
				return err
			}
			base := i*10 + 1
			values = append(values, fmt.Sprintf("($%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d::jsonb,$%d,$%d)",
				base, base+1, base+2, base+3, base+4, base+5, base+6, base+7, base+8, base+9))
			args = append(args, orgID, sessionID, key.EventID, string(key.Kind), key.Severity,
				key.Source, key.Excerpt, string(evidence), key.ObservedAt, key.Sequence)
		}
		query := `INSERT INTO runtime_session_memory_keys
  (organization_id, session_id, event_id, kind, severity, source, excerpt, evidence_event_ids, observed_at, sequence)
VALUES ` + strings.Join(values, ",") + `
ON CONFLICT (organization_id, session_id, event_id, kind) DO NOTHING`
		if _, err := tx.Exec(ctx, query, args...); err != nil {
			return err
		}
	}
	return nil
}

func insertMemoryProjectionsBatch(ctx context.Context, tx pgx.Tx, orgID, sessionID string, projections []memory.Projection) error {
	const chunkSize = 500
	for start := 0; start < len(projections); start += chunkSize {
		end := start + chunkSize
		if end > len(projections) {
			end = len(projections)
		}
		args := make([]any, 0, (end-start)*12)
		values := make([]string, 0, end-start)
		for i, projection := range projections[start:end] {
			var coverage any
			if len(projection.Coverage) > 0 {
				coverage = string(projection.Coverage)
			}
			base := i*12 + 1
			values = append(values, fmt.Sprintf("($%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,COALESCE($%d::jsonb,'[]'::jsonb))",
				base, base+1, base+2, base+3, base+4, base+5, base+6, base+7, base+8, base+9, base+10, base+11))
			args = append(args, orgID, sessionID, projection.EventID, projection.ObservedAt,
				projection.Sequence, projection.EventKind, projection.ToolName, projection.PathDir,
				projection.URLHost, projection.CommandDigest, projection.Excerpt, coverage)
		}
		query := `INSERT INTO runtime_session_memory_events
  (organization_id, session_id, event_id, observed_at, sequence, event_kind,
   tool_name, path_dir, url_host, command_digest, excerpt, coverage)
VALUES ` + strings.Join(values, ",") + `
ON CONFLICT (organization_id, session_id, event_id) DO NOTHING`
		if _, err := tx.Exec(ctx, query, args...); err != nil {
			return err
		}
	}
	return nil
}

func insertMemoryFacetsBatch(ctx context.Context, tx pgx.Tx, orgID, sessionID string, facets map[memoryFacetKey]int64) error {
	items := make([]memoryFacetKey, 0, len(facets))
	for key := range facets {
		items = append(items, key)
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].Kind != items[j].Kind {
			return items[i].Kind < items[j].Kind
		}
		return items[i].Value < items[j].Value
	})
	const chunkSize = 500
	for start := 0; start < len(items); start += chunkSize {
		end := start + chunkSize
		if end > len(items) {
			end = len(items)
		}
		args := make([]any, 0, (end-start)*5)
		values := make([]string, 0, end-start)
		for i, item := range items[start:end] {
			base := i*5 + 1
			values = append(values, fmt.Sprintf("($%d,$%d,$%d,$%d,$%d)", base, base+1, base+2, base+3, base+4))
			args = append(args, orgID, sessionID, item.Kind, item.Value, facets[item])
		}
		query := `INSERT INTO runtime_session_memory_facets
  (organization_id, session_id, facet_kind, facet_value, count)
VALUES ` + strings.Join(values, ",") + `
ON CONFLICT (organization_id, session_id, facet_kind, facet_value) DO UPDATE SET
  count = runtime_session_memory_facets.count + EXCLUDED.count`
		if _, err := tx.Exec(ctx, query, args...); err != nil {
			return err
		}
	}
	return nil
}
