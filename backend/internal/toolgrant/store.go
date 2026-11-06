package toolgrant

import (
	"context"
	"time"
)

// Store 是 ToolGrant 持久化端口。所有方法都必须以 organization_id 过滤；
// 跨组织访问一律返回 ErrNotFound。
type Store interface {
	// CreateToolGrant 插入 grant。相同组织、principal、product、tool_pattern、
	// effect、source、动作集合与约束的有效 grant 已存在时返回现有记录，
	// 保证重复创建幂等。
	CreateToolGrant(ctx context.Context, grant Grant) (Grant, error)
	// GetToolGrant 返回单个 grant；不存在或跨组织返回 ErrNotFound。
	GetToolGrant(ctx context.Context, orgID, grantID string) (Grant, error)
	// ListToolGrants 按 created_at DESC 返回分页 grant。Cursor 由实现定义。
	ListToolGrants(ctx context.Context, orgID string, filter ListFilter) ([]Grant, string, error)
	// RevokeToolGrant 撤销 grant。已撤销时幂等返回现有记录；已过期返回
	// ErrGrantExpired。
	RevokeToolGrant(ctx context.Context, orgID, grantID string, now time.Time) (Grant, error)
	// ListToolGrantsForPrincipal 返回该 principal 在 product 下的全部 grant
	// （包括已过期/已撤销），供授权层区分拒绝原因。工具匹配在领域层完成。
	ListToolGrantsForPrincipal(ctx context.Context, orgID string, principal Principal, product string) ([]Grant, error)
}

// Service 是工具/数据授权用例接口。
type Service interface {
	Authorize(ctx context.Context, orgID string, principal Principal, req AuthorizeRequest) (Decision, error)
	Create(ctx context.Context, orgID, createdBy string, in CreateInput) (Grant, error)
	// CreateFromApproval 把已通过的审批请求落成短期 allow grant。它只覆盖
	// 审批绑定的 principal/product/tool/action/scope/params_hash，TTL 最多
	// 15 分钟，不能用于扩大到其他工具或参数。
	CreateFromApproval(ctx context.Context, orgID string, in ApprovalGrantInput) (Grant, error)
	Get(ctx context.Context, orgID, grantID string) (Grant, error)
	List(ctx context.Context, orgID string, filter ListFilter) ([]Grant, string, error)
	Revoke(ctx context.Context, orgID, grantID string) (Grant, error)
}
