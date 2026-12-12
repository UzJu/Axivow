package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

const (
	sensitiveEventDefaultLimit = 20
	sensitiveEventMaxLimit     = 100
	maxSensitiveExcerpts       = 4
	maxSensitiveExcerptRunes   = 420
	// maxSensitiveSpans 限制单条检测保留的偏移数，避免异常上报放大读模型。
	maxSensitiveSpans = 20
)

// ListSensitiveEvents 分页查询带 `_axivow_dlp` 元数据的运行时事件。
//
// 页面只读摄入时维护的专用读模型 runtime_dlp_events（见 dlp_projection.go）：
// 先执行一次 facets 聚合（同时给出 Total，因为动作分组恰好覆盖全部匹配行），
// 再按 (observed_at DESC, event_id DESC) 取当前页。两步共享同一组过滤条件，
// 并命中读模型索引 runtime_dlp_events_read_idx，不再扫描原始 runtime_events。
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

	page := runtime.SensitiveEventPage{
		Items:  []runtime.SensitiveEvent{},
		Limit:  limit,
		Offset: offset,
		Facets: emptySensitiveFacets(),
	}
	q := newSensitiveEventQuery(orgID, filter)
	if q.noMatch {
		return page, nil
	}

	facets, total, err := s.sensitiveFacets(ctx, q)
	if err != nil {
		// 保持 facets 的 best-effort 语义：聚合失败只让 facets 为空，
		// Total 与列表仍要可用。
		facets = emptySensitiveFacets()
		countSQL, countArgs := sensitiveEventCountSQL(q)
		if err := s.pool.QueryRow(ctx, countSQL, countArgs...).Scan(&total); err != nil {
			return runtime.SensitiveEventPage{}, err
		}
	}
	page.Total = total
	page.Facets = facets

	query, args := sensitiveEventListSQL(q, limit, offset)
	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return runtime.SensitiveEventPage{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var e runtime.SensitiveEvent
		var fields []byte
		var ownerName, ownerAccount string
		if err := rows.Scan(&e.EventID, &e.EndpointID, &e.Hostname, &ownerName, &ownerAccount, &e.AgentProduct,
			&e.SessionID, &e.UserID, &e.NativeEventName, &fields, &e.ObservedAt,
			&e.AssetID, &e.AssetVersionID, &e.ToolName, &e.ToolInputSkill); err != nil {
			return runtime.SensitiveEventPage{}, err
		}
		e.EndpointOwner = runtime.NewEndpointOwner(ownerName, ownerAccount)
		parseSensitiveEvent(fields, &e)
		page.Items = append(page.Items, e)
	}
	if err := rows.Err(); err != nil {
		return runtime.SensitiveEventPage{}, err
	}
	return page, nil
}

// GetSensitiveEvent 返回单个敏感事件（组织作用域）。读取与列表相同的读模型
// runtime_dlp_events；Original 只用于 reveal 接口，未配置或未上报时为空。
func (s *Store) GetSensitiveEvent(ctx context.Context, orgID, eventID string) (runtime.SensitiveEvent, error) {
	var e runtime.SensitiveEvent
	var fields []byte
	var ownerName, ownerAccount string
	err := s.pool.QueryRow(ctx, `
SELECT e.event_id, COALESCE(e.endpoint_id::text,''), COALESCE(en.hostname,''),
       COALESCE(en.owner_name,''), COALESCE(en.owner_account,''), e.agent_product,
       COALESCE(s.native_session_id,''), COALESCE(s.os_user_id,''), e.native_event_name,
       e.normalized_fields, e.observed_at,
       COALESCE(e.asset_id::text, ''), COALESCE(e.asset_version_id::text, ''),
       COALESCE(e.normalized_fields->>'tool_name', ''),
       COALESCE(e.normalized_fields->'tool_input'->>'skill', '')
FROM runtime_dlp_events e
LEFT JOIN endpoints en ON en.id = e.endpoint_id
LEFT JOIN agent_sessions s ON s.id = e.session_id
WHERE e.organization_id = $1 AND e.event_id = $2`, orgID, eventID).Scan(
		&e.EventID, &e.EndpointID, &e.Hostname, &ownerName, &ownerAccount, &e.AgentProduct,
		&e.SessionID, &e.UserID, &e.NativeEventName, &fields, &e.ObservedAt,
		&e.AssetID, &e.AssetVersionID, &e.ToolName, &e.ToolInputSkill)
	if errors.Is(err, pgx.ErrNoRows) {
		return runtime.SensitiveEvent{}, runtime.ErrNotFound
	}
	if err != nil {
		return runtime.SensitiveEvent{}, err
	}
	e.EndpointOwner = runtime.NewEndpointOwner(ownerName, ownerAccount)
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
						Spans:     sensitiveSpans(rec["spans"]),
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

// sensitiveSpans 解析 Agent 上报的命中偏移。只接受整数、start>=0 且
// end>start 的项，最多保留 maxSensitiveSpans 个；缺失或损坏时返回空数组，
// 不影响检测与事件本身。
func sensitiveSpans(raw any) []runtime.SensitiveSpan {
	spans := []runtime.SensitiveSpan{}
	items, ok := raw.([]any)
	if !ok {
		return spans
	}
	for _, item := range items {
		if len(spans) >= maxSensitiveSpans {
			break
		}
		rec, ok := item.(map[string]any)
		if !ok {
			continue
		}
		start, okStart := sensitiveJSONInt(rec["start"])
		end, okEnd := sensitiveJSONInt(rec["end"])
		if !okStart || !okEnd || start < 0 || end <= start {
			continue
		}
		spans = append(spans, runtime.SensitiveSpan{Start: start, End: end})
	}
	return spans
}

// sensitiveJSONInt 只接受 JSON 整数，拒绝小数与非数字类型。
func sensitiveJSONInt(value any) (int, bool) {
	number, ok := value.(float64)
	if !ok {
		return 0, false
	}
	integer := int(number)
	if float64(integer) != number {
		return 0, false
	}
	return integer, true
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
