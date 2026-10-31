package runtime

import "time"

// SensitiveDetection 是一次字段级命中。field 是事件内的字段路径，count 是该字段
// 中同一分类的命中次数；值本身已在端点上不可逆脱敏，不会上报到这里。
type SensitiveDetection struct {
	Category string `json:"category"`
	Field    string `json:"field"`
	Count    int    `json:"count"`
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
	EventID         string               `json:"event_id"`
	EndpointID      string               `json:"endpoint_id"`
	Hostname        string               `json:"hostname"`
	AgentProduct    string               `json:"agent_product"`
	SessionID       string               `json:"session_id"`
	NativeEventName string               `json:"native_event_name"`
	Categories      []string             `json:"categories"`
	Detections      []SensitiveDetection `json:"detections"`
	Excerpts        []SensitiveExcerpt   `json:"excerpts"`
	Scrubbed        bool                 `json:"scrubbed"`
	Applied         bool                 `json:"applied"`
	ObservedAt      time.Time            `json:"observed_at"`
}

// SensitiveEventFilter 过滤敏感事件列表。Category 匹配 `_axivow_dlp.categories`
// 中的任一分类。
type SensitiveEventFilter struct {
	EndpointID string
	Category   string
	Event      string
	Action     string // applied=true/false；空表示全部
	Search     string // 主机名、会话 ID、原生事件名
	From       *time.Time
	To         *time.Time
	Limit      int
	Offset     int
}

// SensitiveFacet 是筛选结果内的一个聚合项，用于控制台顶部指标与筛选项，
// 不是全组织的历史累计值。
type SensitiveFacet struct {
	Value string `json:"value"`
	Count int    `json:"count"`
}

// SensitiveEventFacets 聚合当前筛选结果中的分类与动作分布。
type SensitiveEventFacets struct {
	Categories []SensitiveFacet `json:"categories"`
	Actions    []SensitiveFacet `json:"actions"`
}

// SensitiveEventPage 是分页结果；Total 是过滤后的总数，不受 Limit 影响。
type SensitiveEventPage struct {
	Items  []SensitiveEvent     `json:"items"`
	Total  int                  `json:"total"`
	Limit  int                  `json:"limit"`
	Offset int                  `json:"offset"`
	Facets SensitiveEventFacets `json:"facets"`
}
