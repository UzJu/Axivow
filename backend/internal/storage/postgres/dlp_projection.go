package postgres

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// dlpMetaKey 是 Agent 在 normalized_fields 中携带的脱敏元数据键。键存在
// （即使值为 null 或结构损坏）即表示该事件属于敏感信息读模型。
const dlpMetaKey = "_axivow_dlp"

// 读侧动作分类，由 `_axivow_dlp.applied` 预计算。旧读路径
// `normalized_fields->'_axivow_dlp'->>'applied' = 'true'` 表示 applied，
// 其余（false、缺失、null、任意其他值）表示 detected。
const (
	dlpActionApplied  = "applied"
	dlpActionDetected = "detected"
)

// dlpProjectionRow 是写入 runtime_dlp_events 的一行。字段与读侧
// （sensitive_events.go / sensitive_events_query.go）一一对应。
type dlpProjectionRow struct {
	eventID          string
	installationID   string
	endpointID       string
	sessionID        string
	agentProduct     string
	nativeEventName  string
	observedAt       time.Time
	action           string
	categories       []string
	normalizedFields []byte
	nativePayload    []byte
	assetID          string
	assetVersionID   string
}

// projectDlpEvents 在摄入事务内维护敏感信息页的专用读模型：只投影带
// `_axivow_dlp` 元数据的事件，原始 runtime_events 行保持不变。
//
// 幂等语义：同一 (installation_id, event_id) 重复上报或与回填行重叠时
// ON CONFLICT DO NOTHING 保留既有投影行，与原始事件表的去重语义一致。
func projectDlpEvents(ctx context.Context, tx pgx.Tx, in ingestProjectionInput) error {
	rows := make([]dlpProjectionRow, 0, len(in.events))
	for _, e := range in.events {
		row, ok := dlpProjectionRowFor(e, in.sessionIDByEvent)
		if !ok {
			continue
		}
		rows = append(rows, row)
	}
	for start := 0; start < len(rows); start += eventInsertChunkSize {
		end := start + eventInsertChunkSize
		if end > len(rows) {
			end = len(rows)
		}
		if err := insertDlpEventsBatch(ctx, tx, in.orgID, rows[start:end]); err != nil {
			return err
		}
	}
	return nil
}

// dlpProjectionRowFor 提取事件中读侧需要的字段；事件没有 `_axivow_dlp` 键时
// 返回 false（不应投影）。判定语义与迁移回填的 jsonb_exists 一致。
func dlpProjectionRowFor(e runtime.Event, sessionIDByEvent map[string]string) (dlpProjectionRow, bool) {
	action, categories, ok := dlpMetaFromNormalized(e.NormalizedJSON)
	if !ok {
		return dlpProjectionRow{}, false
	}
	row := dlpProjectionRow{
		eventID:          e.EventID,
		installationID:   e.InstallationID,
		endpointID:       e.EndpointID,
		sessionID:        sessionIDByEvent[eventKey(e.InstallationID, e.EventID)],
		agentProduct:     e.AgentProduct,
		nativeEventName:  e.NativeEventName,
		observedAt:       e.ObservedAt,
		action:           action,
		categories:       categories,
		normalizedFields: e.NormalizedJSON,
		nativePayload:    e.NativePayload,
		assetID:          e.AssetID,
		assetVersionID:   e.AssetVersionID,
	}
	if row.categories == nil {
		row.categories = []string{}
	}
	return row, true
}

// dlpMetaFromNormalized 从 normalized_fields 中提取动作分类与类别数组。
// 键存在即属于读模型；元数据结构损坏（非对象、非数组）只降级为
// detected + 空类别，不丢弃事件行——与旧读路径的容错语义一致。
func dlpMetaFromNormalized(normalized []byte) (string, []string, bool) {
	if len(normalized) == 0 {
		return "", nil, false
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(normalized, &fields); err != nil {
		// 顶层不是对象：jsonb_exists 只可能在顶层数组包含该字符串元素时命中。
		// 与回填语句的 jsonb_exists 判定保持一致，同样不丢弃该行。
		var items []any
		if json.Unmarshal(normalized, &items) == nil {
			for _, item := range items {
				if text, ok := item.(string); ok && text == dlpMetaKey {
					return dlpActionDetected, []string{}, true
				}
			}
		}
		return "", nil, false
	}
	raw, ok := fields[dlpMetaKey]
	if !ok {
		return "", nil, false
	}
	var meta map[string]json.RawMessage
	if err := json.Unmarshal(raw, &meta); err != nil {
		return dlpActionDetected, []string{}, true
	}
	action := dlpActionDetected
	if applied, ok := meta["applied"]; ok && dlpAppliedIsTrue(applied) {
		action = dlpActionApplied
	}
	return action, dlpCategoryTexts(meta["categories"]), true
}

// dlpAppliedIsTrue 复刻 jsonb `->> 'applied'` 的文本比较语义：JSON 布尔 true
// 与字符串 "true" 都等价于 "true"，其他取值（false、null、数字等）都不是。
func dlpAppliedIsTrue(raw json.RawMessage) bool {
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		return false
	}
	switch v := value.(type) {
	case bool:
		return v
	case string:
		return v == "true"
	}
	return false
}

// dlpCategoryTexts 把 `_axivow_dlp.categories` 展开为文本数组。非数组返回空
// 数组；数组保留重复项（旧 facets 逐元素计数）；字符串原样保留，其他标量按
// jsonb_array_elements_text 的文本形式展开，JSON null 跳过（无法写入 text[]）。
func dlpCategoryTexts(raw json.RawMessage) []string {
	if len(raw) == 0 {
		return []string{}
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var items []any
	if err := dec.Decode(&items); err != nil {
		return []string{}
	}
	out := make([]string, 0, len(items))
	for _, item := range items {
		switch v := item.(type) {
		case string:
			out = append(out, v)
		case nil:
			// JSON null 在 jsonb_array_elements_text 中为 SQL NULL，跳过。
		case json.Number:
			out = append(out, v.String())
		default:
			if encoded, err := json.Marshal(v); err == nil {
				out = append(out, string(encoded))
			}
		}
	}
	return out
}

// insertDlpEventsBatch 用一条多行 INSERT 写入一个分块。无目标列的
// ON CONFLICT DO NOTHING 同时覆盖主键 (organization_id, event_id) 与
// (installation_id, event_id) 唯一约束。
func insertDlpEventsBatch(ctx context.Context, tx pgx.Tx, orgID string, rows []dlpProjectionRow) error {
	args := make([]any, 0, len(rows)*14)
	values := make([]string, 0, len(rows))
	for i, row := range rows {
		base := i*14 + 1
		values = append(values, fmt.Sprintf(
			"($%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d)",
			base, base+1, base+2, base+3, base+4, base+5, base+6, base+7,
			base+8, base+9, base+10, base+11, base+12, base+13))
		args = append(args, orgID, row.eventID, row.installationID,
			nullableID(row.endpointID), nullableID(row.sessionID),
			row.agentProduct, row.nativeEventName, row.observedAt,
			row.action, row.categories, row.normalizedFields, row.nativePayload,
			nullableID(row.assetID), nullableID(row.assetVersionID))
	}
	query := `INSERT INTO runtime_dlp_events
  (organization_id, event_id, installation_id, endpoint_id, session_id,
   agent_product, native_event_name, observed_at, action, categories,
   normalized_fields, native_payload_json, asset_id, asset_version_id)
VALUES ` + strings.Join(values, ",") + `
ON CONFLICT DO NOTHING`
	_, err := tx.Exec(ctx, query, args...)
	return err
}
