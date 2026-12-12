package runtime

import "time"

// SensitiveEndpointGroup 是按终端聚合的敏感事件命中概况。
// 分类计数沿用事件分类数组的逐元素计数（重复分类计多次），与列表 facets 一致。
type SensitiveEndpointGroup struct {
	EndpointID string `json:"endpoint_id"`
	Hostname   string `json:"hostname"`
	// EndpointOwner is the organization-recorded device owner. Nil means no
	// owner has been registered.
	EndpointOwner *EndpointOwner   `json:"endpoint_owner"`
	AgentProducts []string         `json:"agent_products"`
	EventCount    int              `json:"event_count"`
	Categories    []SensitiveFacet `json:"categories"`
	FirstSeen     time.Time        `json:"first_seen"`
	LastSeen      time.Time        `json:"last_seen"`
}

// SensitiveEventSummary 是敏感事件页的终端维度汇总。
// 聚合口径与列表筛选完全一致；EndpointCount 不含未归属终端的事件。
type SensitiveEventSummary struct {
	Total           int                      `json:"total"`
	Categories      []SensitiveFacet         `json:"categories"`
	EndpointCount   int                      `json:"endpoint_count"`
	UnassignedCount int                      `json:"unassigned_count"`
	EndpointLimit   int                      `json:"endpoint_limit"`
	EndpointOffset  int                      `json:"endpoint_offset"`
	Endpoints       []SensitiveEndpointGroup `json:"endpoints"`
}
