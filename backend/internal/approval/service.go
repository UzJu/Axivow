package approval

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/UzJu/Axivow/backend/internal/authorization"
	"github.com/UzJu/Axivow/backend/internal/identity"
)

const (
	// DefaultGrantTTL 与 MaxGrantTTL 均为 15 分钟：审批是短时能力，不能让
	// Hook 长时间阻塞等待。组织级操作即使需要 2 人审批，grant 也不会更长。
	DefaultGrantTTL = authorization.ApprovalGrantTTL
	MaxGrantTTL     = authorization.ApprovalGrantTTL
	MinGrantTTL     = time.Minute

	DefaultRequestTTL = 24 * time.Hour
	MaxRequestTTL     = 24 * time.Hour
	MinRequestTTL     = time.Minute

	MaxRequiredApprovals = 5
	MaxReasonLength      = 2000
	MaxActionLength      = 128
	MaxTargetIDLength    = 256
	MaxHashLength        = 128
)

// 目标类型与 OpenAPI ApprovalRequestCreate.target_type 的枚举保持一致。
var allowedTargetTypes = map[string]bool{
	"endpoint": true,
	"agent":    true,
	"session":  true,
}

// Service 是审批用例接口。它只负责审批注册表，不执行动作、不判断能力门禁；
// 执行侧必须重新校验 grant 与参数哈希。
type Service interface {
	CreateRequest(ctx context.Context, orgID, requestedBy string, in CreateInput) (Request, error)
	GetRequest(ctx context.Context, orgID, requestID string) (Request, error)
	ListRequests(ctx context.Context, orgID string, filter ListFilter) ([]Request, string, error)
	Approve(ctx context.Context, orgID, requestID, approverID, approverRole, reason string, ttl time.Duration) (Request, Grant, error)
	Deny(ctx context.Context, orgID, requestID, approverID, approverRole, reason string) (Request, error)
	RevokeGrant(ctx context.Context, orgID, grantID, revokedBy, revokedByRole, reason string) (Grant, error)
	ValidateGrant(ctx context.Context, orgID, grantID, paramsHash string) (Grant, error)
	ConsumeGrant(ctx context.Context, orgID, grantID, paramsHash string) (Grant, error)
}

type service struct {
	store Store
	now   func() time.Time
	// audit 由 P3.1 注入并在同一事务内写入；P2.2 不产生审计记录。
	audit AuditAppender
}

// Option 配置审批服务。
type Option func(*service)

// WithAudit 预留审计账本注入点。P3.1 接入后审批与审计必须同事务、fail-closed。
func WithAudit(appender AuditAppender) Option {
	return func(s *service) { s.audit = appender }
}

// NewService 构造审批服务。生产环境使用系统时钟。
func NewService(store Store, opts ...Option) Service {
	return newService(store, time.Now, opts...)
}

func newService(store Store, now func() time.Time, opts ...Option) *service {
	if now == nil {
		now = time.Now
	}
	s := &service{store: store, now: now}
	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}
	return s
}

func (s *service) CreateRequest(ctx context.Context, orgID, requestedBy string, in CreateInput) (Request, error) {
	orgID = strings.TrimSpace(orgID)
	requestedBy = strings.TrimSpace(requestedBy)
	if orgID == "" || requestedBy == "" {
		return Request{}, fmt.Errorf("%w: 组织或发起人缺失", ErrInvalidInput)
	}
	action, err := requiredString("action", in.Action, MaxActionLength)
	if err != nil {
		return Request{}, err
	}
	targetType, err := requiredString("target_type", in.TargetType, 64)
	if err != nil {
		return Request{}, err
	}
	if !allowedTargetTypes[targetType] {
		return Request{}, fmt.Errorf("%w: target_type 需要为 endpoint、agent 或 session", ErrInvalidInput)
	}
	targetID, err := requiredString("target_id", in.TargetID, MaxTargetIDLength)
	if err != nil {
		return Request{}, err
	}
	paramsHash, err := requiredString("params_hash", in.ParamsHash, MaxHashLength)
	if err != nil {
		return Request{}, err
	}
	intentHash := strings.TrimSpace(in.IntentHash)
	if len(intentHash) > MaxHashLength {
		return Request{}, fmt.Errorf("%w: intent_hash 过长", ErrInvalidInput)
	}
	reason, err := normalizeReason(in.Reason)
	if err != nil {
		return Request{}, err
	}
	required := in.RequiredApprovals
	if required == 0 {
		required = 1
	}
	if required < 1 || required > MaxRequiredApprovals {
		return Request{}, fmt.Errorf("%w: required_approvals 需要在 1 到 %d 之间", ErrInvalidInput, MaxRequiredApprovals)
	}
	approverRole := strings.TrimSpace(in.ApproverRole)
	if approverRole != "" && !identity.RoleExists(approverRole) {
		return Request{}, fmt.Errorf("%w: approver_role 不是内置角色", ErrInvalidInput)
	}
	expiresIn := in.ExpiresIn
	if expiresIn == 0 {
		expiresIn = DefaultRequestTTL
	}
	if expiresIn < MinRequestTTL || expiresIn > MaxRequestTTL {
		return Request{}, fmt.Errorf("%w: 申请有效期需要在 1 分钟到 24 小时之间", ErrInvalidInput)
	}
	now := s.now()
	req := Request{
		OrganizationID:    orgID,
		Action:            action,
		TargetType:        targetType,
		TargetID:          targetID,
		ParamsHash:        paramsHash,
		IntentHash:        intentHash,
		RequestedBy:       requestedBy,
		RequiredApprovals: required,
		ApproverRole:      approverRole,
		Status:            StatusPending,
		Reason:            reason,
		ExpiresAt:         now.Add(expiresIn),
		CreatedAt:         now,
	}
	return s.store.CreateRequest(ctx, req)
}

func (s *service) GetRequest(ctx context.Context, orgID, requestID string) (Request, error) {
	if strings.TrimSpace(requestID) == "" {
		return Request{}, fmt.Errorf("%w: request_id 缺失", ErrInvalidInput)
	}
	return s.store.GetRequest(ctx, orgID, requestID)
}

func (s *service) ListRequests(ctx context.Context, orgID string, filter ListFilter) ([]Request, string, error) {
	if filter.Status != "" && !filter.Status.Valid() {
		return nil, "", fmt.Errorf("%w: status 无效", ErrInvalidInput)
	}
	if filter.Limit <= 0 {
		filter.Limit = 50
	}
	if filter.Limit > 200 {
		filter.Limit = 200
	}
	return s.store.ListRequests(ctx, orgID, filter)
}

func (s *service) Approve(ctx context.Context, orgID, requestID, approverID, approverRole, reason string, ttl time.Duration) (Request, Grant, error) {
	if !identity.HasPermission(approverRole, identity.PermApprovalsGrant) {
		return Request{}, Grant{}, ErrForbidden
	}
	approverID = strings.TrimSpace(approverID)
	if approverID == "" || strings.TrimSpace(requestID) == "" {
		return Request{}, Grant{}, fmt.Errorf("%w: 审批人或请求 ID 缺失", ErrInvalidInput)
	}
	reason, err := normalizeReason(reason)
	if err != nil {
		return Request{}, Grant{}, err
	}
	if ttl <= 0 {
		ttl = DefaultGrantTTL
	}
	if ttl < MinGrantTTL || ttl > MaxGrantTTL {
		return Request{}, Grant{}, fmt.Errorf("%w: grant TTL 需要在 1 到 15 分钟之间", ErrInvalidInput)
	}
	req, err := s.store.GetRequest(ctx, orgID, requestID)
	if err != nil {
		return Request{}, Grant{}, err
	}
	if req.RequestedBy == approverID {
		return Request{}, Grant{}, ErrSelfApproval
	}
	if req.ApproverRole != "" && req.ApproverRole != approverRole {
		return Request{}, Grant{}, ErrForbidden
	}
	if req.Status == StatusExpired {
		return Request{}, Grant{}, ErrRequestExpired
	}
	now := s.now()
	if req.Status == StatusPending && !req.ExpiresAt.After(now) {
		return Request{}, Grant{}, ErrRequestExpired
	}
	return s.store.ApproveRequest(ctx, orgID, requestID, approverID, reason, ttl, now)
}

func (s *service) Deny(ctx context.Context, orgID, requestID, approverID, approverRole, reason string) (Request, error) {
	if !identity.HasPermission(approverRole, identity.PermApprovalsGrant) {
		return Request{}, ErrForbidden
	}
	approverID = strings.TrimSpace(approverID)
	if approverID == "" || strings.TrimSpace(requestID) == "" {
		return Request{}, fmt.Errorf("%w: 审批人或请求 ID 缺失", ErrInvalidInput)
	}
	reason, err := normalizeReason(reason)
	if err != nil {
		return Request{}, err
	}
	req, err := s.store.GetRequest(ctx, orgID, requestID)
	if err != nil {
		return Request{}, err
	}
	if req.ApproverRole != "" && req.ApproverRole != approverRole {
		return Request{}, ErrForbidden
	}
	if req.Status == StatusExpired {
		return Request{}, ErrRequestExpired
	}
	now := s.now()
	if req.Status == StatusPending && !req.ExpiresAt.After(now) {
		return Request{}, ErrRequestExpired
	}
	return s.store.DenyRequest(ctx, orgID, requestID, approverID, reason, now)
}

func (s *service) RevokeGrant(ctx context.Context, orgID, grantID, revokedBy, revokedByRole, reason string) (Grant, error) {
	if !identity.HasPermission(revokedByRole, identity.PermApprovalsRevoke) {
		return Grant{}, ErrForbidden
	}
	if strings.TrimSpace(revokedBy) == "" || strings.TrimSpace(grantID) == "" {
		return Grant{}, fmt.Errorf("%w: 撤销人或 grant ID 缺失", ErrInvalidInput)
	}
	reason, err := normalizeReason(reason)
	if err != nil {
		return Grant{}, err
	}
	return s.store.RevokeGrant(ctx, orgID, grantID, revokedBy, reason, s.now())
}

// ValidateGrant 只读校验 grant 当前是否可用于 paramsHash。它不消费 grant；
// 真正执行前必须再调用 ConsumeGrant 做原子消费。
func (s *service) ValidateGrant(ctx context.Context, orgID, grantID, paramsHash string) (Grant, error) {
	if strings.TrimSpace(grantID) == "" || strings.TrimSpace(paramsHash) == "" {
		return Grant{}, fmt.Errorf("%w: grant_id 或 params_hash 缺失", ErrInvalidInput)
	}
	grant, err := s.store.GetGrant(ctx, orgID, grantID)
	if err != nil {
		return Grant{}, err
	}
	req, err := s.store.GetRequest(ctx, orgID, grant.RequestID)
	if err != nil {
		return Grant{}, err
	}
	switch {
	case grant.ParamsHash != paramsHash:
		return Grant{}, ErrParamsMismatch
	case grant.RevokedAt != nil:
		return Grant{}, ErrGrantRevoked
	case grant.ConsumedAt != nil:
		return Grant{}, ErrGrantConsumed
	case !grant.ExpiresAt.After(s.now()):
		return Grant{}, ErrGrantExpired
	case req.Status != StatusApproved:
		return Grant{}, ErrGrantInvalid
	default:
		return grant, nil
	}
}

// ConsumeGrant 先做只读校验，再由存储层用条件更新原子消费。并发消费同一
// grant 时只有一个请求成功，其余返回 ErrGrantConsumed。
func (s *service) ConsumeGrant(ctx context.Context, orgID, grantID, paramsHash string) (Grant, error) {
	if _, err := s.ValidateGrant(ctx, orgID, grantID, paramsHash); err != nil {
		return Grant{}, err
	}
	return s.store.ConsumeGrant(ctx, orgID, grantID, paramsHash)
}

func requiredString(field, raw string, maxLen int) (string, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return "", fmt.Errorf("%w: %s 不能为空", ErrInvalidInput, field)
	}
	if len(value) > maxLen {
		return "", fmt.Errorf("%w: %s 过长", ErrInvalidInput, field)
	}
	return value, nil
}

func normalizeReason(raw string) (string, error) {
	reason := strings.TrimSpace(raw)
	if reason == "" {
		return "", fmt.Errorf("%w: reason 不能为空", ErrInvalidInput)
	}
	if len(reason) > MaxReasonLength {
		return "", fmt.Errorf("%w: reason 超过 %d 字符", ErrInvalidInput, MaxReasonLength)
	}
	return reason, nil
}
