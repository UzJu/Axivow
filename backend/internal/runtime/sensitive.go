package runtime

import (
	"encoding/json"
	"time"
)

// SensitiveSpan 是命中在字段原文中的位置，使用 0-based rune 偏移、end 不含。
// 它属于脱敏元数据（不携带原文），可随列表与详情返回。
type SensitiveSpan struct {
	Start int `json:"start"`
	End   int `json:"end"`
}

// SensitiveDetection 是一次字段级命中。field 是事件内的字段路径，count 是该字段
// 中同一分类的命中次数；值本身已在端点上脱敏。
type SensitiveDetection struct {
	Category string `json:"category"`
	Field    string `json:"field"`
	Count    int    `json:"count"`
	// Spans 是命中在字段原文中的位置；旧 Agent 不上报时为空数组。
	Spans []SensitiveSpan `json:"spans"`
	// Original 是 Agent 在策略启用 captureOriginal 时上报的原文样本（截断）。
	// 它绝不随列表 API 返回；只能通过有权限的 reveal 接口读取。
	Original string `json:"-"`
	// Truncated 表示 Original 因长度上限被截断。
	Truncated bool `json:"-"`
}

// SensitiveExcerpt 是脱敏后的内容片段，只用于让控制台看清命中的是什么位置、
// 周围是什么上下文；占位符之外的原文在端点上已被替换。
type SensitiveExcerpt struct {
	Field string `json:"field"`
	Text  string `json:"text"`
}

// SensitiveEvent 是带有 `_axivow_dlp` 脱敏元数据的运行时事件摘要。
// 元数据缺失或损坏时不丢弃事件行，只是 categories/detections 为空并保持
// scrubbed/applied=false。
type SensitiveEvent struct {
	EventID    string `json:"event_id"`
	EndpointID string `json:"endpoint_id"`
	Hostname   string `json:"hostname"`
	// EndpointOwner is the organization-recorded device owner, joined from the
	// endpoint inventory. Nil means no owner has been registered.
	EndpointOwner   *EndpointOwner `json:"endpoint_owner"`
	AgentProduct    string         `json:"agent_product"`
	SessionID       string         `json:"session_id"`
	// UserID 是关联会话上报的操作系统用户 ID；无会话或未上报时为空。
	UserID          string               `json:"user_id"`
	NativeEventName string               `json:"native_event_name"`
	Categories      []string             `json:"categories"`
	Detections      []SensitiveDetection `json:"detections"`
	Excerpts        []SensitiveExcerpt   `json:"excerpts"`
	Scrubbed        bool                 `json:"scrubbed"`
	Applied         bool                 `json:"applied"`
	ObservedAt      time.Time            `json:"observed_at"`
	// Read-only asset linkage projection. AssetID empty means unknown; the
	// tool fields only expose the tool name and the Skill name, never other
	// tool_input content.
	AssetID        string `json:"asset_id"`
	AssetVersionID string `json:"asset_version_id"`
	ToolName       string `json:"tool_name"`
	ToolInputSkill string `json:"tool_input_skill"`
}

// SensitiveEventFilter 过滤敏感事件列表。Category 匹配 `_axivow_dlp.categories`
// 中的任一分类。
type SensitiveEventFilter struct {
	EndpointID   string
	AgentProduct string // 精确匹配 runtime_dlp_events.agent_product
	Category     string
	Event        string
	Action       string // applied=true/false；空表示全部
	Search       string // 主机名、OS 用户 ID、会话 ID、原生事件名
	From         *time.Time
	To           *time.Time
	Limit        int
	Offset       int
	// EndpointLimit / EndpointOffset 仅用于终端汇总接口的分页；列表分页继续
	// 使用 Limit / Offset。
	EndpointLimit  int
	EndpointOffset int
}

// SensitiveFacet 是筛选结果内的一个聚合项，用于控制台顶部指标与筛选项，
// 不是全组织的历史累计值。
type SensitiveFacet struct {
	Value string `json:"value"`
	Count int    `json:"count"`
}

// SensitiveEventFacets 聚合当前筛选结果中的分类、动作与原生事件分布。
type SensitiveEventFacets struct {
	Categories []SensitiveFacet `json:"categories"`
	Actions    []SensitiveFacet `json:"actions"`
	Events     []SensitiveFacet `json:"events"`
}

// SensitiveEventPage 是分页结果；Total 是过滤后的总数，不受 Limit 影响。
type SensitiveEventPage struct {
	Items  []SensitiveEvent     `json:"items"`
	Total  int                  `json:"total"`
	Limit  int                  `json:"limit"`
	Offset int                  `json:"offset"`
	Facets SensitiveEventFacets `json:"facets"`
}

// sensitiveNormalizedFields 是敏感投影时从 normalized_fields 中移除的正文
// 字段。text_delta 是 Agent 上报的助手正文分片；DSH 的 output/tool_result
// 与 Claude 的 prompt/tool_input/tool_response 是同一语义的不同别名，必须
// 同等保护，否则新产品正文会绕过 runtime:read_sensitive 边界。
var sensitiveNormalizedFields = []string{
	"prompt", "tool_input", "tool_response", "text_delta",
	"output", "tool_result",
}

// ProjectEvents returns events with sensitive fields removed when sensitive=false.
// sensitive=true 时保留 prompt/tool_input/tool_response，但无论哪种模式都会
// 移除 `_axivow_dlp.detections[].original`：命中原文样本只能通过权限受控的
// reveal 接口读取，不得随通用事件 API 泄露。不修改入参底层数据。
func ProjectEvents(events []StoredEvent, sensitive bool) []StoredEvent {
	out := make([]StoredEvent, len(events))
	copy(out, events)
	for i := range out {
		if !sensitive {
			out[i].NativePayload = nil
			out[i].Normalized = projectNormalizedFields(out[i].Normalized)
		}
		out[i].Normalized = stripCapturedOriginals(out[i].Normalized)
	}
	return out
}

func projectNormalizedFields(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return raw
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		// 无法解析时不能把原值透传：保守返回空投影。事件身份、run、工具状态
		// 等非正文证据在独立列中，不受影响。
		return json.RawMessage(`{}`)
	}
	projected := make(map[string]json.RawMessage, len(fields))
	for key, value := range fields {
		projected[key] = value
	}
	for _, key := range sensitiveNormalizedFields {
		delete(projected, key)
	}
	out, err := json.Marshal(projected)
	if err != nil {
		return raw
	}
	return out
}

// stripCapturedOriginals 移除 DLP 命中原文样本。解析失败时移除整个
// `_axivow_dlp` 元数据，宁可丢失分类信息也不泄露原文。
func stripCapturedOriginals(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return raw
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return raw
	}
	dlpRaw, ok := fields["_axivow_dlp"]
	if !ok {
		return raw
	}
	meta := map[string]json.RawMessage{}
	if err := json.Unmarshal(dlpRaw, &meta); err != nil {
		delete(fields, "_axivow_dlp")
		return marshalOrNil(fields)
	}
	if detRaw, ok := meta["detections"]; ok {
		var detections []map[string]json.RawMessage
		if err := json.Unmarshal(detRaw, &detections); err != nil {
			delete(fields, "_axivow_dlp")
			return marshalOrNil(fields)
		}
		for _, detection := range detections {
			delete(detection, "original")
			delete(detection, "truncated")
		}
		clean, err := json.Marshal(detections)
		if err != nil {
			delete(fields, "_axivow_dlp")
			return marshalOrNil(fields)
		}
		meta["detections"] = clean
	}
	cleanMeta, err := json.Marshal(meta)
	if err != nil {
		delete(fields, "_axivow_dlp")
		return marshalOrNil(fields)
	}
	fields["_axivow_dlp"] = cleanMeta
	return marshalOrNil(fields)
}

func marshalOrNil(fields map[string]json.RawMessage) json.RawMessage {
	out, err := json.Marshal(fields)
	if err != nil {
		return nil
	}
	return out
}
