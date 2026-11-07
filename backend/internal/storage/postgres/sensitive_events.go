package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

const (
	sensitiveEventDefaultLimit = 20
	sensitiveEventMaxLimit     = 100
	maxSensitiveExcerpts       = 4
	maxSensitiveExcerptRunes   = 420
)

// ListSensitiveEvents 分页查询带 `_axivow_dlp` 元数据的运行时事件。
func (s *Store) ListSensitiveEvents(ctx context.Context, orgID string, filter runtime.SensitiveEventFilter) (runtime.SensitiveEventPage, error) {
	limit := filter.Limit
	if limit <= 0 {
		limit = sensitiveEventDefaultLimit
	}
	if limit > sensitiveEventMaxLimit {
		limit = sensitiveEventMaxLimit
	}
	offset := filter.Offset
	if offset < 0 {
		offset = 0
	}

	where := []string{"e.organization_id = $1", "e.normalized_fields ? '_axivow_dlp'"}
	args := []any{orgID}
	add := func(condition string, value any) {
		args = append(args, value)
		where = append(where, fmt.Sprintf(condition, len(args)))
	}
	if filter.EndpointID != "" {
		add("e.endpoint_id::text = $%d", filter.EndpointID)
	}
	if filter.Category != "" {
		add("e.normalized_fields->'_axivow_dlp'->'categories' ? ($%d::text)", filter.Category)
	}
	if filter.Event != "" {
		add("e.native_event_name = $%d", filter.Event)
	}
	switch filter.Action {
	case "applied":
		where = append(where, "e.normalized_fields->'_axivow_dlp'->>'applied' = 'true'")
	case "detected":
		where = append(where, "(e.normalized_fields->'_axivow_dlp'->>'applied' IS NULL OR e.normalized_fields->'_axivow_dlp'->>'applied' = 'false')")
	}
	if filter.Search != "" {
		add("(en.hostname ILIKE $%d OR COALESCE(s.native_session_id,'') ILIKE $%d OR e.native_event_name ILIKE $%d)", "%"+filter.Search+"%")
	}
	if filter.From != nil {
		add("e.observed_at >= $%d", *filter.From)
	}
	if filter.To != nil {
		add("e.observed_at <= $%d", *filter.To)
	}

	joins := ` FROM runtime_events e
LEFT JOIN endpoints en ON en.id = e.endpoint_id
LEFT JOIN agent_sessions s ON s.id = e.session_id`
	whereSQL := " WHERE " + strings.Join(where, " AND ")

	var total int
	if err := s.pool.QueryRow(ctx, "SELECT count(*)"+joins+whereSQL, args...).Scan(&total); err != nil {
		return runtime.SensitiveEventPage{}, err
	}
	facets := s.sensitiveFacets(ctx, joins, whereSQL, args)

	query := `SELECT e.event_id, COALESCE(e.endpoint_id::text,''), COALESCE(en.hostname,''), e.agent_product,
       COALESCE(s.native_session_id,''), e.native_event_name,
       e.normalized_fields, e.observed_at,
       COALESCE(e.asset_id::text, ''), COALESCE(e.asset_version_id::text, ''),
       COALESCE(e.normalized_fields->>'tool_name', ''),
       COALESCE(e.normalized_fields->'tool_input'->>'skill', '')` + joins + whereSQL +
		fmt.Sprintf(" ORDER BY e.observed_at DESC, e.event_id DESC LIMIT $%d OFFSET $%d", len(args)+1, len(args)+2)
	args = append(args, limit, offset)

	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return runtime.SensitiveEventPage{}, err
	}
	defer rows.Close()

	page := runtime.SensitiveEventPage{
		Items:  []runtime.SensitiveEvent{},
		Total:  total,
		Limit:  limit,
		Offset: offset,
		Facets: facets,
	}
	for rows.Next() {
		var e runtime.SensitiveEvent
		var fields []byte
		if err := rows.Scan(&e.EventID, &e.EndpointID, &e.Hostname, &e.AgentProduct,
			&e.SessionID, &e.NativeEventName, &fields, &e.ObservedAt,
			&e.AssetID, &e.AssetVersionID, &e.ToolName, &e.ToolInputSkill); err != nil {
			return runtime.SensitiveEventPage{}, err
		}
		parseSensitiveEvent(fields, &e)
		page.Items = append(page.Items, e)
	}
	if err := rows.Err(); err != nil {
		return runtime.SensitiveEventPage{}, err
	}
	return page, nil
}

// GetSensitiveEvent 返回单个敏感事件（组织作用域）。原文样本只用于 reveal
// 接口；未配置或未上报时 Original 为空。
func (s *Store) GetSensitiveEvent(ctx context.Context, orgID, eventID string) (runtime.SensitiveEvent, error) {
	var e runtime.SensitiveEvent
	var fields []byte
	err := s.pool.QueryRow(ctx, `
SELECT e.event_id, COALESCE(e.endpoint_id::text,''), COALESCE(en.hostname,''), e.agent_product,
       COALESCE(s.native_session_id,''), e.native_event_name,
       e.normalized_fields, e.observed_at,
       COALESCE(e.asset_id::text, ''), COALESCE(e.asset_version_id::text, ''),
       COALESCE(e.normalized_fields->>'tool_name', ''),
       COALESCE(e.normalized_fields->'tool_input'->>'skill', '')
FROM runtime_events e
LEFT JOIN endpoints en ON en.id = e.endpoint_id
LEFT JOIN agent_sessions s ON s.id = e.session_id
WHERE e.organization_id = $1 AND e.event_id::text = $2
  AND e.normalized_fields ? '_axivow_dlp'`, orgID, eventID).Scan(
		&e.EventID, &e.EndpointID, &e.Hostname, &e.AgentProduct,
		&e.SessionID, &e.NativeEventName, &fields, &e.ObservedAt,
		&e.AssetID, &e.AssetVersionID, &e.ToolName, &e.ToolInputSkill)
	if errors.Is(err, pgx.ErrNoRows) || isInvalidUUID(err) {
		return runtime.SensitiveEvent{}, runtime.ErrNotFound
	}
	if err != nil {
		return runtime.SensitiveEvent{}, err
	}
	parseSensitiveEvent(fields, &e)
	return e, nil
}

// parseSensitiveEvent 从 normalized_fields 的 `_axivow_dlp` 元数据填充事件；
// 元数据损坏时保留事件行，只把分类与命中详情置空。
func parseSensitiveEvent(fields []byte, e *runtime.SensitiveEvent) {
	e.Categories = []string{}
	e.Detections = []runtime.SensitiveDetection{}
	e.Excerpts = []runtime.SensitiveExcerpt{}

	var normalized map[string]any
	_ = json.Unmarshal(fields, &normalized)
	if raw, ok := normalized["_axivow_dlp"]; ok {
		if meta, ok := raw.(map[string]any); ok {
			if cats, ok := meta["categories"].([]any); ok {
				for _, c := range cats {
					if text, ok := c.(string); ok && text != "" {
						e.Categories = append(e.Categories, text)
					}
				}
			}
			if items, ok := meta["detections"].([]any); ok {
				for _, item := range items {
					rec, _ := item.(map[string]any)
					category, _ := rec["category"].(string)
					field, _ := rec["field"].(string)
					count, _ := rec["count"].(float64)
					if category == "" {
						continue
					}
					original, _ := rec["original"].(string)
					truncated, _ := rec["truncated"].(bool)
					e.Detections = append(e.Detections, runtime.SensitiveDetection{
						Category:  category,
						Field:     field,
						Count:     int(count),
						Original:  original,
						Truncated: truncated,
					})
				}
			}
			e.Scrubbed, _ = meta["scrubbed"].(bool)
			e.Applied, _ = meta["applied"].(bool)
		}
	}
	e.Excerpts = sensitiveExcerpts(normalized, e.Detections)
}

// sensitiveFacets 聚合当前筛选结果中的分类和动作分布。聚合失败时返回空结果，
// 不影响主列表可用性。
func (s *Store) sensitiveFacets(ctx context.Context, joins, whereSQL string, args []any) runtime.SensitiveEventFacets {
	facets := runtime.SensitiveEventFacets{
		Categories: []runtime.SensitiveFacet{},
		Actions:    []runtime.SensitiveFacet{},
	}
	categorySQL := `SELECT cat.category, count(*)` + joins +
		` CROSS JOIN LATERAL jsonb_array_elements_text(e.normalized_fields->'_axivow_dlp'->'categories') AS cat(category)` +
		whereSQL + ` GROUP BY cat.category ORDER BY count(*) DESC, cat.category`
	rows, err := s.pool.Query(ctx, categorySQL, args...)
	if err == nil {
		for rows.Next() {
			var item runtime.SensitiveFacet
			if rows.Scan(&item.Value, &item.Count) == nil {
				facets.Categories = append(facets.Categories, item)
			}
		}
		rows.Close()
	}
	actionSQL := `SELECT CASE WHEN e.normalized_fields->'_axivow_dlp'->>'applied' = 'true' THEN 'applied' ELSE 'detected' END AS action, count(*)` +
		joins + whereSQL + ` GROUP BY action ORDER BY count(*) DESC`
	rows, err = s.pool.Query(ctx, actionSQL, args...)
	if err == nil {
		for rows.Next() {
			var item runtime.SensitiveFacet
			if rows.Scan(&item.Value, &item.Count) == nil {
				facets.Actions = append(facets.Actions, item)
			}
		}
		rows.Close()
	}
	return facets
}

// sensitiveExcerpts 提取脱敏后的内容片段。优先按 detections 的字段路径定位，
// 旧事件没有 detections 时回退扫描包含脱敏占位符的字符串。
func sensitiveExcerpts(fields map[string]any, detections []runtime.SensitiveDetection) []runtime.SensitiveExcerpt {
	out := make([]runtime.SensitiveExcerpt, 0, maxSensitiveExcerpts)
	seen := map[string]bool{}
	add := func(field, text string) {
		if len(out) >= maxSensitiveExcerpts {
			return
		}
		key := field + "\x00" + text
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, runtime.SensitiveExcerpt{Field: field, Text: excerptText(text, maxSensitiveExcerptRunes)})
	}
	for _, d := range detections {
		if value, ok := lookupField(fields, d.Field); ok {
			add(d.Field, value)
		}
	}
	walkExcerpts(fields, "", add)
	return out
}

func walkExcerpts(value any, path string, add func(field, text string)) {
	switch v := value.(type) {
	case string:
		if strings.Contains(v, "[已脱敏:") {
			add(path, v)
		}
	case map[string]any:
		for key, child := range v {
			if key == "_axivow_dlp" {
				continue
			}
			next := key
			if path != "" {
				next = path + "." + key
			}
			walkExcerpts(child, next, add)
		}
	case []any:
		for _, child := range v {
			walkExcerpts(child, path, add)
		}
	}
}

func lookupField(fields map[string]any, path string) (string, bool) {
	if path == "" {
		return "", false
	}
	var current any = fields
	for _, part := range strings.Split(path, ".") {
		next, ok := current.(map[string]any)
		if !ok {
			return "", false
		}
		current, ok = next[part]
		if !ok {
			return "", false
		}
	}
	switch value := current.(type) {
	case string:
		return value, true
	case nil:
		return "", false
	default:
		raw, err := json.Marshal(value)
		if err != nil {
			return "", false
		}
		return string(raw), true
	}
}

// excerptText 保留占位符附近的上下文，避免把整段 Prompt 搬进列表抽屉。
func excerptText(text string, limit int) string {
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	start := 0
	if idx := strings.Index(text, "[已脱敏:"); idx >= 0 {
		start = len([]rune(text[:idx])) - limit/3
		if start < 0 {
			start = 0
		}
	}
	end := start + limit
	if end > len(runes) {
		end = len(runes)
		start = end - limit
		if start < 0 {
			start = 0
		}
	}
	out := string(runes[start:end])
	if start > 0 {
		out = "…" + out
	}
	if end < len(runes) {
		out += "…"
	}
	return out
}
