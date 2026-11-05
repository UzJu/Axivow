// Package approval 实现运行时高风险动作的审批注册表：申请、授予、拒绝、撤销
// 与单次消费。审批只回答“谁批准了什么参数”，不代表动作已经执行；执行仍需
// 通过能力门禁和投递状态机。
package approval

import (
	"context"
	"time"
)

// Status 是审批请求状态机。状态只能按以下方向前进：
//
//	pending -> approved | denied | expired
//	approved -> revoked
//
// denied、expired、revoked 是终态，不能重新进入 pending。
type Status string

const (
	StatusPending  Status = "pending"
	StatusApproved Status = "approved"
	StatusDenied   Status = "denied"
	StatusExpired  Status = "expired"
	StatusRevoked  Status = "revoked"
)

// Valid reports whether s is a persisted request status.
func (s Status) Valid() bool {
	switch s {
	case StatusPending, StatusApproved, StatusDenied, StatusExpired, StatusRevoked:
		return true
	default:
		return false
	}
}

// Request 是审批申请。Action/Target/ParamsHash/IntentHash 在创建后不可修改；
// 目标或参数变化必须重新申请。
type Request struct {
	ID                string
	OrganizationID    string
	Action            string
	TargetType        string
	TargetID          string
	ParamsHash        string
	IntentHash        string
	RequestedBy       string
	RequiredApprovals int
	ApproverRole      string
	Status            Status
	Reason            string
	ExpiresAt         time.Time
	DecidedAt         *time.Time
	CreatedAt         time.Time
	// Grants 是该请求产生的审批记录。required_approvals > 1 时，每次批准
	// 写入一条；在请求整体 approved 之前这些记录不可被消费。
	Grants []Grant
}

// Grant 是审批通过后签发的短期凭证。它绑定 request_id 与 params_hash，
// 默认 15 分钟有效、单次消费；撤销或过期后不可用于执行。
type Grant struct {
	ID             string
	RequestID      string
	OrganizationID string
	ApprovedBy     string
	ParamsHash     string
	GrantedAt      time.Time
	ExpiresAt      time.Time
	ConsumedAt     *time.Time
	RevokedAt      *time.Time
	// Reason 在批准时保存审批理由，在撤销时保存撤销理由。数据库只有一列，
	// P3.1 审计账本会保留完整的审批/撤销事件。
	Reason string
}

// CreateInput 是创建审批申请的领域输入。调用方必须提供 params_hash；
// 服务端不再从 parameters 重新计算（参数规范化由调用方负责）。
type CreateInput struct {
	Action            string
	TargetType        string
	TargetID          string
	ParamsHash        string
	IntentHash        string
	RequiredApprovals int
	ApproverRole      string
	Reason            string
	// ExpiresIn 是申请有效期；0 表示默认 24 小时，范围 1 分钟到 24 小时。
	ExpiresIn time.Duration
}

// ListFilter 是审批收件箱过滤条件。RequestedBy 为空表示按组织范围查询；
// 没有 approvals:grant 权限的调用方由 HTTP 层强制收窄到本人。
type ListFilter struct {
	Status      Status
	Action      string
	TargetType  string
	TargetID    string
	RequestedBy string
	Cursor      string
	Limit       int
}

// AuditEvent 是审批操作预留给审计账本的事件。P3.1 会把 AuditAppender 接到
// 与状态变更相同的事务；P2.2 只定义接口，不伪造审计记录。
type AuditEvent struct {
	OrganizationID string
	ActorID        string
	ActorType      string
	Action         string
	RequestID      string
	GrantID        string
	Outcome        string
	Reason         string
}

// AuditAppender 由 P3.1 的审计账本实现。审批状态变更与审计写入必须同事务，
// 审计失败时审批也必须失败（fail-closed）。
type AuditAppender interface {
	AppendApprovalEvent(ctx context.Context, event AuditEvent) error
}
