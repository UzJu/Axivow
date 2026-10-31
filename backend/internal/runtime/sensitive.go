package runtime

import "time"

// SensitiveEvent 是带有 `_axivow_dlp` 脱敏元数据的运行时事件摘要。
// 元数据缺失或损坏时不丢弃事件行，只是 categories 为空并保持 scrubbed/applied=false。
type SensitiveEvent struct {
	EventID         string    `json:"event_id"`
	EndpointID      string    `json:"endpoint_id"`
	Hostname        string    `json:"hostname"`
	AgentProduct    string    `json:"agent_product"`
	SessionID       string    `json:"session_id"`
	NativeEventName string    `json:"native_event_name"`
	Categories      []string  `json:"categories"`
	Scrubbed        bool      `json:"scrubbed"`
	Applied         bool      `json:"applied"`
	ObservedAt      time.Time `json:"observed_at"`
}

// SensitiveEventFilter 过滤敏感事件列表。Category 匹配 `_axivow_dlp.categories`
// 中的任一分类。
type SensitiveEventFilter struct {
	EndpointID string
	Category   string
	Limit      int
}
