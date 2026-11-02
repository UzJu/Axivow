// Package audit 负责可追溯的管理操作与安全事件审计。
package audit

import "time"

// Record is a scrubbed audit entry. It never contains passwords, cookies,
// tokens or raw Skill content; diffs are sanitized by the caller.
type Record struct {
	ID            string         `json:"id"`
	OrgID         string         `json:"-"`
	ActorID       string         `json:"actor_id"`
	ActorType     string         `json:"actor_type"`
	ActorName     string         `json:"actor_name,omitempty"`
	ActorUsername string         `json:"actor_username,omitempty"`
	Action        string         `json:"action"`
	TargetType    string         `json:"target_type"`
	TargetID      string         `json:"target_id"`
	RequestID     string         `json:"request_id"`
	Result        string         `json:"result"`
	Diff          map[string]any `json:"diff"`
	CreatedAt     time.Time      `json:"created_at"`
}
