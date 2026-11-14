package httptransport

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/toolgrant"
)

type toolGrantJSON struct {
	ID                string                  `json:"id"`
	OrganizationID    string                  `json:"organization_id,omitempty"`
	PrincipalType     string                  `json:"principal_type"`
	PrincipalID       string                  `json:"principal_id"`
	Product           string                  `json:"product"`
	ToolPattern       string                  `json:"tool_pattern"`
	AllowedActions    []string                `json:"allowed_actions"`
	Effect            string                  `json:"effect"`
	ResourceScope     toolgrant.ResourceScope `json:"resource_scope"`
	Constraints       toolgrant.Constraints   `json:"constraints"`
	Source            string                  `json:"source"`
	ParamsHash        string                  `json:"params_hash,omitempty"`
	ApprovalRequestID string                  `json:"approval_request_id,omitempty"`
	ExpiresAt         *time.Time              `json:"expires_at,omitempty"`
	RevokedAt         *time.Time              `json:"revoked_at,omitempty"`
	CreatedBy         string                  `json:"created_by,omitempty"`
	CreatedAt         time.Time               `json:"created_at"`
}

type toolGrantCreateJSON struct {
	PrincipalType  string                  `json:"principal_type"`
	PrincipalID    string                  `json:"principal_id"`
	Product        string                  `json:"product"`
	ToolPattern    string                  `json:"tool_pattern"`
	AllowedActions []string                `json:"allowed_actions"`
	Effect         string                  `json:"effect"`
	ResourceScope  toolgrant.ResourceScope `json:"resource_scope"`
	Constraints    toolgrant.Constraints   `json:"constraints"`
	Source         string                  `json:"source"`
	ExpiresAt      *time.Time              `json:"expires_at"`
}

type toolGrantRevokeJSON struct {
	Reason string `json:"reason"`
}

func toolGrantResponse(grant toolgrant.Grant) toolGrantJSON {
	actions := make([]string, 0, len(grant.AllowedActions))
	for _, action := range grant.AllowedActions {
		actions = append(actions, string(action))
	}
	return toolGrantJSON{
		ID:                grant.ID,
		OrganizationID:    grant.OrganizationID,
		PrincipalType:     string(grant.Principal.Type),
		PrincipalID:       grant.Principal.ID,
		Product:           grant.Product,
		ToolPattern:       grant.ToolPattern,
		AllowedActions:    actions,
		Effect:            string(grant.Effect),
		ResourceScope:     grant.ResourceScope,
		Constraints:       grant.Constraints,
		Source:            string(grant.Source),
		ParamsHash:        grant.ParamsHash,
		ApprovalRequestID: grant.ApprovalRequestID,
		ExpiresAt:         grant.ExpiresAt,
		RevokedAt:         grant.RevokedAt,
		CreatedBy:         grant.CreatedBy,
		CreatedAt:         grant.CreatedAt,
	}
}

func (s *server) handleListToolGrants(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	q := r.URL.Query()
	filter := toolgrant.ListFilter{
		PrincipalType: toolgrant.PrincipalType(strings.TrimSpace(q.Get("principal_type"))),
		PrincipalID:   strings.TrimSpace(q.Get("principal_id")),
		Product:       strings.TrimSpace(q.Get("product")),
		ToolPattern:   strings.TrimSpace(q.Get("tool_pattern")),
		Source:        toolgrant.Source(strings.TrimSpace(q.Get("source"))),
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
	items, next, err := s.toolGrants.List(r.Context(), p.User.OrganizationID, filter)
	if err != nil {
		s.writeToolGrantError(w, r, err)
		return
	}
	out := make([]toolGrantJSON, 0, len(items))
	for _, item := range items {
		out = append(out, toolGrantResponse(item))
	}
	writeList(w, out, next)
}

func (s *server) handleCreateToolGrant(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	var body toolGrantCreateJSON
	if err := decodeJSON(w, r, &body); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "请求体需要是合法 JSON 且不能包含未知字段")
		return
	}
	actions := make([]toolgrant.Action, 0, len(body.AllowedActions))
	for _, action := range body.AllowedActions {
		actions = append(actions, toolgrant.Action(strings.TrimSpace(action)))
	}
	if status, code, message := s.requireToolGrantPrincipal(r.Context(), p.User.OrganizationID, body.PrincipalType, body.PrincipalID); status != 0 {
		writeError(w, r, status, code, message)
		return
	}
	grant, err := s.toolGrants.Create(r.Context(), p.User.OrganizationID, p.User.ID, toolgrant.CreateInput{
		Principal: toolgrant.Principal{
			Type: toolgrant.PrincipalType(strings.TrimSpace(body.PrincipalType)),
			ID:   strings.TrimSpace(body.PrincipalID),
		},
		Product:        body.Product,
		ToolPattern:    body.ToolPattern,
		AllowedActions: actions,
		Effect:         toolgrant.GrantEffect(strings.TrimSpace(body.Effect)),
		ResourceScope:  body.ResourceScope,
		Constraints:    body.Constraints,
		Source:         toolgrant.Source(strings.TrimSpace(body.Source)),
		ExpiresAt:      body.ExpiresAt,
	})
	if err != nil {
		s.writeToolGrantError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, toolGrantResponse(grant))
}

// requireToolGrantPrincipal 校验授权主体确实存在：user 必须是本组织账号，
// agent 必须是已注册或已上报的实例；system 是部署内置标识，不校验。返回的
// status 为 0 表示通过。
func (s *server) requireToolGrantPrincipal(ctx context.Context, orgID, principalType, principalID string) (int, string, string) {
	id := strings.TrimSpace(principalID)
	if id == "" {
		return 0, "", ""
	}
	switch toolgrant.PrincipalType(strings.TrimSpace(principalType)) {
	case toolgrant.PrincipalUser:
		if s.identity == nil {
			return 0, "", ""
		}
		if _, err := s.identity.GetUser(ctx, orgID, id); err != nil {
			if errors.Is(err, identity.ErrNotFound) {
				return http.StatusBadRequest, "invalid_reference", "principal_id 引用的用户不存在：" + id
			}
			return http.StatusInternalServerError, "internal_error", "无法校验 principal 引用，请稍后重试"
		}
	case toolgrant.PrincipalAgent:
		return s.requireAgentReferences(ctx, orgID, []agentReferenceCheck{{field: "principal_id", id: id}})
	}
	return 0, "", ""
}

func (s *server) handleRevokeToolGrant(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	// 撤销理由目前只用于未来审计账本（P3.3），表中没有对应列；请求体可为空。
	if r.ContentLength > 0 {
		var body toolGrantRevokeJSON
		if err := decodeJSON(w, r, &body); err != nil {
			writeError(w, r, http.StatusBadRequest, "invalid_request", "请求体需要是合法 JSON 且不能包含未知字段")
			return
		}
	}
	grant, err := s.toolGrants.Revoke(r.Context(), p.User.OrganizationID, r.PathValue("id"))
	if err != nil {
		s.writeToolGrantError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toolGrantResponse(grant))
}

// writeToolGrantError maps domain sentinels to the OpenAPI error responses.
func (s *server) writeToolGrantError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, toolgrant.ErrNotFound):
		writeError(w, r, http.StatusNotFound, "not_found", "工具授权不存在")
	case errors.Is(err, toolgrant.ErrInvalidInput):
		writeError(w, r, http.StatusBadRequest, "invalid_request", err.Error())
	case errors.Is(err, toolgrant.ErrInvalidCursor):
		writeError(w, r, http.StatusBadRequest, "invalid_cursor", "分页游标无效")
	case errors.Is(err, toolgrant.ErrGrantExpired):
		writeError(w, r, http.StatusConflict, "grant_expired", "工具授权已过期")
	default:
		if s.logger != nil {
			s.logger.Error("工具授权操作失败", "error", err, "method", r.Method, "path", r.URL.Path)
		}
		writeError(w, r, http.StatusInternalServerError, "internal_error", "工具授权操作失败")
	}
}
