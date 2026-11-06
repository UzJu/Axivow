package approval

import (
	"context"
	"time"
)

// Store 是审批持久化端口。所有方法都必须带 organization_id 过滤：跨组织
// 访问一律返回 ErrNotFound，不能返回其他组织的数据。
//
// 事务边界在实现层：ApproveRequest、DenyRequest、RevokeGrant、ConsumeGrant
// 必须在单个数据库事务内完成状态迁移与 grant 变更。ApproveRequest 使用行锁
// （FOR UPDATE）串行化并发审批；ConsumeGrant 使用条件更新完成单次消费。
type Store interface {
	// CreateRequest 插入一条 pending 申请。同一组织、同一 params_hash 已存在
	// 未过期 pending 申请时返回 ErrDuplicatePending。
	CreateRequest(ctx context.Context, req Request) (Request, error)
	// EnsureToolRequest 在事务内按 org + principal + product + tool + action +
	// params_hash 查找未过期 pending 工具审批；找到时返回现有记录，否则插入
	// 新记录。created 表示是否新建。
	EnsureToolRequest(ctx context.Context, req Request) (Request, bool, error)
	// GetRequest 返回请求及其 grants；不存在或跨组织返回 ErrNotFound。
	GetRequest(ctx context.Context, orgID, requestID string) (Request, error)
	// ListRequests 按 created_at DESC 返回分页请求。Cursor 由实现定义。
	ListRequests(ctx context.Context, orgID string, filter ListFilter) ([]Request, string, error)
	// ApproveRequest 在事务内锁定请求、校验状态/发起人/有效期，写入一条 grant，
	// 并在批准人数达到 required_approvals 时把请求置为 approved。
	// 重复审批幂等返回现有有效 grant；已 deny/revoke 返回 ErrAlreadyDecided，
	// 已过期返回 ErrRequestExpired。
	ApproveRequest(ctx context.Context, orgID, requestID, approvedBy, reason string, ttl time.Duration, now time.Time) (Request, Grant, error)
	// DenyRequest 在事务内把 pending 请求置为 denied。重复 deny 幂等。
	DenyRequest(ctx context.Context, orgID, requestID, decidedBy, reason string, now time.Time) (Request, error)
	// GetGrant 返回单个 grant；不存在或跨组织返回 ErrNotFound。
	GetGrant(ctx context.Context, orgID, grantID string) (Grant, error)
	// RevokeGrant 在事务内撤销未消费的 grant。重复撤销幂等；已消费返回
	// ErrGrantConsumed，已过期返回 ErrGrantExpired。
	RevokeGrant(ctx context.Context, orgID, grantID, revokedBy, reason string, now time.Time) (Grant, error)
	// ConsumeGrant 原子地消费 grant：只允许未消费、未撤销、未过期且
	// params_hash 匹配、所属请求为 approved 的 grant。
	ConsumeGrant(ctx context.Context, orgID, grantID, paramsHash string) (Grant, error)
}
