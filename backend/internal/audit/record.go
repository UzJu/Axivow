// Package audit 负责可追溯的管理操作与安全事件审计。
package audit

import "time"

// Record is a scrubbed audit entry. It never contains passwords, cookies,
// tokens or raw Skill content; diffs are sanitized by the caller.
type Record struct {
	ID         string
	OrgID      string
	ActorID    string
	ActorType  string // "user" | "agent"
	Action     string
	TargetType string
	TargetID   string
	RequestID  string
	Result     string
	Diff       map[string]any
	CreatedAt  time.Time
}
