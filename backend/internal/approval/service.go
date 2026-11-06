package approval

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/UzJu/Axivow/backend/internal/authorization"
	"github.com/UzJu/Axivow/backend/internal/identity"
)

// ErrPostApprovalFailed 表示审批已持久化，但后续授权（ToolGrant）创建失败。
// 审批不能因此被表述为授权已生效；调用方应重试或人工处理。
var ErrPostApprovalFailed = errors.New("approval: post-approval grant creation failed")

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
	// onApproved 在审批事务提交后运行；失败返回 ErrPostApprovalFailed。
	onApproved OnApprovedFunc
}

// Option 配置审批服务。
type Option func(*service)

// WithAudit 预留审计账本注入点。P3.1 接入后审批与审计必须同事务、fail-closed。
func WithAudit(appender AuditAppender) Option {
	return func(s *service) { s.audit = appender }
}

// WithOnApproved 注册审批通过后的授权落地 hook。hook 在审批事务提交后运行，
// 失败不会回滚已持久化的审批状态，但 Approve 会返回 ErrPostApprovalFailed，
// 调用方不得据此宣称授权已生效。
func WithOnApproved(hook OnApprovedFunc) Option {
	return func(s *service) { s.onApproved = hook }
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
	req, err := s.buildRequest(orgID, requestedBy, in)
	if err != nil {
		return Request{}, err
	}
	return s.store.CreateRequest(ctx, req)
}

// EnsureToolRequest validates a tool-action approval and reuses the pending
// request for the same principal/product/tool/action/params_hash tuple.
func (s *service) EnsureToolRequest(ctx context.Context, orgID, requestedBy string, in CreateInput) (Request, error) {
	if in.ToolContext == nil {
		return Request{}, fmt.Errorf("%w: tool_context 不能为空", ErrInvalidInput)
	}
	req, err := s.buildRequest(orgID, requestedBy, in)
	if err != nil {
		return Request{}, err
	}
	saved, _, err := s.store.EnsureToolRequest(ctx, req)
	return saved, err
}

// buildRequest validates CreateInput and returns the domain request. It does
// not touch the store, so CreateRequest and EnsureToolRequest share exactly the
// same validation.
func (s *service) buildRequest(orgID, requestedBy string, in CreateInput) (Request, error) {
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
	toolContext, err := normalizeToolContext(in.ToolContext)
	if err != nil {
		return Request{}, err
	}
	now := s.now()
	return Request{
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
		ToolContext:       toolContext,
	}, nil
}

// normalizeToolContext trims and validates the optional tool context. Unknown
// principal types are rejected so a request can never be reused by a different
// identity class.
func normalizeToolContext(in *ToolContext) (*ToolContext, error) {
	if in == nil {
		return nil, nil
	}
	out := &ToolContext{
		PrincipalType: strings.TrimSpace(in.PrincipalType),
		PrincipalID:   strings.TrimSpace(in.PrincipalID),
		Product:       strings.TrimSpace(in.Product),
		Tool:          strings.TrimSpace(in.Tool),
		Action:        strings.TrimSpace(in.Action),
		ParamsHash:    strings.TrimSpace(in.ParamsHash),
	}
	switch out.PrincipalType {
	case principalTypeAgent, principalTypeUser, principalTypeSystem:
	default:
		return nil, fmt.Errorf("%w: tool_context.principal_type 需要为 agent、user 或 system", ErrInvalidInput)
	}
	if out.PrincipalID == "" || len(out.PrincipalID) > 256 {
		return nil, fmt.Errorf("%w: tool_context.principal_id 缺失或过长", ErrInvalidInput)
	}
	if len(out.Product) > 256 {
		return nil, fmt.Errorf("%w: tool_context.product 过长", ErrInvalidInput)
	}
	if out.Tool == "" || len(out.Tool) > 256 {
		return nil, fmt.Errorf("%w: tool_context.tool 缺失或过长", ErrInvalidInput)
	}
	if out.Action == "" || len(out.Action) > MaxActionLength {
		return nil, fmt.Errorf("%w: tool_context.action 缺失或过长", ErrInvalidInput)
	}
	if out.ParamsHash == "" || len(out.ParamsHash) > MaxHashLength {
		return nil, fmt.Errorf("%w: tool_context.params_hash 缺失或过长", ErrInvalidInput)
	}
	if len(in.Resource) > 0 {
		if !json.Valid(in.Resource) {
			return nil, fmt.Errorf("%w: tool_context.resource 需要是合法 JSON", ErrInvalidInput)
		}
		out.Resource = append(json.RawMessage(nil), in.Resource...)
	}
	return out, nil
}

const (
	principalTypeAgent  = "agent"
	principalTypeUser   = "user"
	principalTypeSystem = "system"
)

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
	req, grant, err := s.store.ApproveRequest(ctx, orgID, requestID, approverID, reason, ttl, now)
	if err != nil {
		return Request{}, Grant{}, err
	}
	if s.onApproved != nil && req.ToolContext != nil && req.Status == StatusApproved {
		if err := s.onApproved(ctx, orgID, req, grant); err != nil {
			// 审批已持久化，但授权落地失败：不能静默吞掉，也不能让调用方
			// 以为授权已生效。重复审批会幂等地再次执行 hook。
			return Request{}, Grant{}, fmt.Errorf("%w: %v", ErrPostApprovalFailed, err)
		}
	}
	return req, grant, nil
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
