package httptransport

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/UzJu/Axivow/backend/internal/authorization"
)

// 多 Agent 委派授权 API。响应只包含委派标识、动作和资源范围，不包含任何
// 密钥或凭证。

type delegationJSON struct {
	ID                 string                        `json:"id"`
	OrganizationID     string                        `json:"organization_id,omitempty"`
	ParentAgentID      string                        `json:"parent_agent_id"`
	ChildAgentID       string                        `json:"child_agent_id"`
	Product            string                        `json:"product,omitempty"`
	AllowedActions     []string                      `json:"allowed_actions"`
	ResourceScope      authorization.DelegationScope `json:"resource_scope"`
	MaxTTLSeconds      int64                         `json:"max_ttl_seconds"`
	ParentDelegationID string                        `json:"parent_delegation_id,omitempty"`
	CreatedBy          string                        `json:"created_by,omitempty"`
	CreatedAt          time.Time                     `json:"created_at"`
	ExpiresAt          time.Time                     `json:"expires_at"`
	RevokedAt          *time.Time                    `json:"revoked_at,omitempty"`
}

type delegationCreateJSON struct {
	ParentAgentID      string                        `json:"parent_agent_id"`
	ChildAgentID       string                        `json:"child_agent_id"`
	Product            string                        `json:"product"`
	AllowedActions     []string                      `json:"allowed_actions"`
	ResourceScope      authorization.DelegationScope `json:"resource_scope"`
	TTLSeconds         int64                         `json:"ttl_seconds"`
	ExpiresAt          *time.Time                    `json:"expires_at"`
	ParentDelegationID string                        `json:"parent_delegation_id"`
}

type delegationRevokeJSON struct {
	Reason string `json:"reason"`
}

func delegationResponse(delegation authorization.Delegation) delegationJSON {
	actions := make([]string, 0, len(delegation.AllowedActions))
	for _, action := range delegation.AllowedActions {
		actions = append(actions, string(action))
	}
	return delegationJSON{
		ID:                 delegation.ID,
		OrganizationID:     delegation.OrganizationID,
		ParentAgentID:      delegation.ParentAgentID,
		ChildAgentID:       delegation.ChildAgentID,
		Product:            delegation.Product,
		AllowedActions:     actions,
		ResourceScope:      delegation.ResourceScope,
		MaxTTLSeconds:      int64(delegation.MaxTTL / time.Second),
		ParentDelegationID: delegation.ParentDelegationID,
		CreatedBy:          delegation.CreatedBy,
		CreatedAt:          delegation.CreatedAt,
		ExpiresAt:          delegation.ExpiresAt,
		RevokedAt:          delegation.RevokedAt,
	}
}

func (s *server) handleListAgentDelegations(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	q := r.URL.Query()
	filter := authorization.DelegationListFilter{
		ParentAgentID: strings.TrimSpace(q.Get("parent_agent_id")),
		ChildAgentID:  strings.TrimSpace(q.Get("child_agent_id")),
		Product:       strings.TrimSpace(q.Get("product")),
		Cursor:        q.Get("cursor"),
		Limit:         parseLimit(r),
	}
	if raw := strings.TrimSpace(q.Get("active")); raw != "" {
		active, err := strconv.ParseBool(raw)
		if err != nil {
			writeError(w, r, http.StatusBadRequest, "invalid_request", "active 需要为布尔值")
			return
		}
		filter.ActiveOnly = active
	}
	items, next, err := s.delegations.List(r.Context(), p.User.OrganizationID, filter)
	if err != nil {
		s.writeDelegationError(w, r, err)
		return
	}
	out := make([]delegationJSON, 0, len(items))
	for _, item := range items {
		out = append(out, delegationResponse(item))
	}
	writeList(w, out, next)
}

func (s *server) handleCreateAgentDelegation(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	var body delegationCreateJSON
	if err := decodeJSON(w, r, &body); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "请求体需要是合法 JSON 且不能包含未知字段")
		return
	}
	if body.TTLSeconds < 0 || body.TTLSeconds > int64(authorization.MaxDelegationTTL/time.Second) {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "ttl_seconds 超出允许范围")
		return
	}
	actions := make([]authorization.DelegatedAction, 0, len(body.AllowedActions))
	for _, action := range body.AllowedActions {
		actions = append(actions, authorization.DelegatedAction(strings.TrimSpace(action)))
	}
	in := authorization.CreateDelegationInput{
		ParentAgentID:      strings.TrimSpace(body.ParentAgentID),
		ChildAgentID:       strings.TrimSpace(body.ChildAgentID),
		Product:            strings.TrimSpace(body.Product),
		AllowedActions:     actions,
		ResourceScope:      body.ResourceScope,
		ExpiresAt:          body.ExpiresAt,
		ParentDelegationID: strings.TrimSpace(body.ParentDelegationID),
	}
	if body.TTLSeconds > 0 {
		in.TTL = time.Duration(body.TTLSeconds) * time.Second
	}
	// 委派只能指向已注册（端点）或已上报（运行时实例）的 Agent；协议两者都接受，
	// 却没有任何存储层外键约束，因此在这里校验，避免手填/绕过前端写入无效委派。
	if status, code, message := s.requireAgentReferences(r.Context(), p.User.OrganizationID, []agentReferenceCheck{
		{field: "parent_agent_id", id: in.ParentAgentID},
		{field: "child_agent_id", id: in.ChildAgentID},
	}); status != 0 {
		writeError(w, r, status, code, message)
		return
	}
	delegation, err := s.delegations.Create(r.Context(), p.User.OrganizationID, p.User.ID, p.User.Role, in)
	if err != nil {
		s.writeDelegationError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, delegationResponse(delegation))
}

func (s *server) handleRevokeAgentDelegation(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	// 撤销理由预留给审计账本，当前不落表；请求体可为空。
	if r.ContentLength > 0 {
		var body delegationRevokeJSON
		if err := decodeJSON(w, r, &body); err != nil {
			writeError(w, r, http.StatusBadRequest, "invalid_request", "请求体需要是合法 JSON 且不能包含未知字段")
			return
		}
	}
	delegation, err := s.delegations.Revoke(r.Context(), p.User.OrganizationID, r.PathValue("id"))
	if err != nil {
		s.writeDelegationError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, delegationResponse(delegation))
}

// writeDelegationError 把委派领域 sentinel 映射为 OpenAPI 错误响应。
func (s *server) writeDelegationError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, authorization.ErrDelegationNotFound):
		writeError(w, r, http.StatusNotFound, "not_found", "委派不存在")
	case errors.Is(err, authorization.ErrDelegationPermissionDenied):
		writeError(w, r, http.StatusForbidden, "permission_denied", "缺少创建委派的权限")
	case errors.Is(err, authorization.ErrDelegationInvalid):
		writeError(w, r, http.StatusBadRequest, "invalid_request", err.Error())
	case errors.Is(err, authorization.ErrDelegationInvalidCursor):
		writeError(w, r, http.StatusBadRequest, "invalid_cursor", "分页游标无效")
	case errors.Is(err, authorization.ErrDelegationScopeExceeded):
		// 子委派超过父级权限是权限问题，不能通过调整请求参数绕过。
		writeError(w, r, http.StatusForbidden, "delegation_scope_exceeded", "委派不能超过父级权限")
	case errors.Is(err, authorization.ErrDelegationExpired):
		writeError(w, r, http.StatusConflict, "delegation_expired", "委派已过期")
	case errors.Is(err, authorization.ErrDelegationRevoked):
		writeError(w, r, http.StatusConflict, "delegation_revoked", "父委派已撤销")
	default:
		if s.logger != nil {
			s.logger.Error("委派操作失败", "error", err, "method", r.Method, "path", r.URL.Path)
		}
		writeError(w, r, http.StatusInternalServerError, "internal_error", "委派操作失败")
	}
}
