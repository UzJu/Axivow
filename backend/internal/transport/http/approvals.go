package httptransport

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/UzJu/Axivow/backend/internal/approval"
	"github.com/UzJu/Axivow/backend/internal/identity"
)

type approvalRequestCreateJSON struct {
	Action            string         `json:"action"`
	ActionVersion     string         `json:"action_version"`
	TargetType        string         `json:"target_type"`
	TargetID          string         `json:"target_id"`
	Product           string         `json:"product"`
	Parameters        map[string]any `json:"parameters"`
	ParamsHash        string         `json:"params_hash"`
	IntentHash        string         `json:"intent_hash"`
	RequiredApprovals int            `json:"required_approvals"`
	ApproverRole      string         `json:"approver_role"`
	Reason            string         `json:"reason"`
	BreakGlass        bool           `json:"break_glass"`
	ExpiresInSeconds  int            `json:"expires_in_seconds"`
}

type approvalDecisionJSON struct {
	Reason     string `json:"reason"`
	TTLSeconds int    `json:"ttl_seconds"`
}

type approvalRevokeJSON struct {
	Reason string `json:"reason"`
}

type approvalGrantJSON struct {
	ID             string     `json:"id"`
	RequestID      string     `json:"request_id"`
	OrganizationID string     `json:"organization_id,omitempty"`
	ParamsHash     string     `json:"params_hash"`
	ApprovedBy     string     `json:"approved_by"`
	GrantedAt      time.Time  `json:"granted_at"`
	ExpiresAt      time.Time  `json:"expires_at"`
	ConsumedAt     *time.Time `json:"consumed_at,omitempty"`
	RevokedAt      *time.Time `json:"revoked_at,omitempty"`
	RevokeReason   string     `json:"revoke_reason,omitempty"`
}

type approvalRequestJSON struct {
	ID                string                `json:"id"`
	OrganizationID    string                `json:"organization_id,omitempty"`
	Action            string                `json:"action"`
	TargetType        string                `json:"target_type"`
	TargetID          string                `json:"target_id"`
	ParamsHash        string                `json:"params_hash"`
	IntentHash        string                `json:"intent_hash,omitempty"`
	RequestedBy       string                `json:"requested_by"`
	RequiredApprovals int                   `json:"required_approvals"`
	ApproverRole      string                `json:"approver_role,omitempty"`
	Status            string                `json:"status"`
	Reason            string                `json:"reason,omitempty"`
	ToolContext       *approval.ToolContext `json:"tool_context,omitempty"`
	DecidedBy         []string              `json:"decided_by"`
	Grants            []approvalGrantJSON   `json:"grants,omitempty"`
	ExpiresAt         time.Time             `json:"expires_at"`
	DecidedAt         *time.Time            `json:"decided_at,omitempty"`
	CreatedAt         time.Time             `json:"created_at"`
}

func approvalGrantResponse(grant approval.Grant) approvalGrantJSON {
	out := approvalGrantJSON{
		ID:             grant.ID,
		RequestID:      grant.RequestID,
		OrganizationID: grant.OrganizationID,
		ParamsHash:     grant.ParamsHash,
		ApprovedBy:     grant.ApprovedBy,
		GrantedAt:      grant.GrantedAt,
		ExpiresAt:      grant.ExpiresAt,
		ConsumedAt:     grant.ConsumedAt,
		RevokedAt:      grant.RevokedAt,
	}
	if grant.RevokedAt != nil {
		out.RevokeReason = grant.Reason
	}
	return out
}

func approvalRequestResponse(req approval.Request) approvalRequestJSON {
	grants := make([]approvalGrantJSON, 0, len(req.Grants))
	decidedBy := make([]string, 0, len(req.Grants))
	seen := make(map[string]bool)
	for _, grant := range req.Grants {
		grants = append(grants, approvalGrantResponse(grant))
		if grant.ApprovedBy != "" && !seen[grant.ApprovedBy] {
			seen[grant.ApprovedBy] = true
			decidedBy = append(decidedBy, grant.ApprovedBy)
		}
	}
	return approvalRequestJSON{
		ID:                req.ID,
		OrganizationID:    req.OrganizationID,
		Action:            req.Action,
		TargetType:        req.TargetType,
		TargetID:          req.TargetID,
		ParamsHash:        req.ParamsHash,
		IntentHash:        req.IntentHash,
		RequestedBy:       req.RequestedBy,
		RequiredApprovals: req.RequiredApprovals,
		ApproverRole:      req.ApproverRole,
		Status:            string(req.Status),
		Reason:            req.Reason,
		ToolContext:       req.ToolContext,
		DecidedBy:         decidedBy,
		Grants:            grants,
		ExpiresAt:         req.ExpiresAt,
		DecidedAt:         req.DecidedAt,
		CreatedAt:         req.CreatedAt,
	}
}

func (s *server) handleListApprovalRequests(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	q := r.URL.Query()
	filter := approval.ListFilter{
		Cursor:      q.Get("cursor"),
		Limit:       parseLimit(r),
		Action:      strings.TrimSpace(q.Get("action")),
		TargetType:  strings.TrimSpace(q.Get("target_type")),
		TargetID:    strings.TrimSpace(q.Get("target_id")),
		RequestedBy: strings.TrimSpace(q.Get("requested_by")),
	}
	if raw := q.Get("status"); raw != "" {
		status := approval.Status(raw)
		if !status.Valid() {
			writeError(w, r, http.StatusBadRequest, "invalid_status", "status 无效")
			return
		}
		filter.Status = status
	}
	// 没有审批权限的调用方只能看到自己发起的申请，不能通过 requested_by
	// 参数扩大到组织范围。
	if !identity.HasPermission(p.User.Role, identity.PermApprovalsGrant) {
		filter.RequestedBy = p.User.ID
	}
	items, next, err := s.approvals.ListRequests(r.Context(), p.User.OrganizationID, filter)
	if err != nil {
		s.writeApprovalError(w, r, err)
		return
	}
	out := make([]approvalRequestJSON, 0, len(items))
	for _, item := range items {
		// 列表不加载 grants（OpenAPI 中该字段可选），避免 N+1 查询；
		// 审批/拒绝响应会带回完整 grants。
		out = append(out, approvalRequestResponse(item))
	}
	writeList(w, out, next)
}

func (s *server) handleCreateApprovalRequest(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	var body approvalRequestCreateJSON
	if err := decodeJSON(w, r, &body); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "请求体需要是合法 JSON 且不能包含未知字段")
		return
	}
	// action_version、product、parameters、break_glass 是 OpenAPI 可选字段；
	// 00070 表结构没有对应列，params_hash 是唯一绑定依据，因此这里不落库。
	req, err := s.approvals.CreateRequest(r.Context(), p.User.OrganizationID, p.User.ID, approval.CreateInput{
		Action:            body.Action,
		TargetType:        body.TargetType,
		TargetID:          body.TargetID,
		ParamsHash:        body.ParamsHash,
		IntentHash:        body.IntentHash,
		RequiredApprovals: body.RequiredApprovals,
		ApproverRole:      body.ApproverRole,
		Reason:            body.Reason,
		ExpiresIn:         time.Duration(body.ExpiresInSeconds) * time.Second,
	})
	if err != nil {
		s.writeApprovalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, approvalRequestResponse(req))
}

func (s *server) handleApproveApprovalRequest(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	var body approvalDecisionJSON
	if err := decodeJSON(w, r, &body); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "请求体需要是合法 JSON 且不能包含未知字段")
		return
	}
	ttl := time.Duration(body.TTLSeconds) * time.Second
	req, _, err := s.approvals.Approve(r.Context(), p.User.OrganizationID, r.PathValue("id"), p.User.ID, p.User.Role, body.Reason, ttl)
	if err != nil {
		s.writeApprovalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, approvalRequestResponse(req))
}

func (s *server) handleDenyApprovalRequest(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	var body approvalDecisionJSON
	if err := decodeJSON(w, r, &body); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "请求体需要是合法 JSON 且不能包含未知字段")
		return
	}
	req, err := s.approvals.Deny(r.Context(), p.User.OrganizationID, r.PathValue("id"), p.User.ID, p.User.Role, body.Reason)
	if err != nil {
		s.writeApprovalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, approvalRequestResponse(req))
}

func (s *server) handleRevokeApprovalGrant(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	var body approvalRevokeJSON
	if err := decodeJSON(w, r, &body); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "请求体需要是合法 JSON 且不能包含未知字段")
		return
	}
	grant, err := s.approvals.RevokeGrant(r.Context(), p.User.OrganizationID, r.PathValue("id"), p.User.ID, p.User.Role, body.Reason)
	if err != nil {
		s.writeApprovalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, approvalGrantResponse(grant))
}

// writeApprovalError maps domain sentinels to the OpenAPI error responses.
func (s *server) writeApprovalError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, approval.ErrNotFound):
		writeError(w, r, http.StatusNotFound, "not_found", "审批请求或 grant 不存在")
	case errors.Is(err, approval.ErrSelfApproval):
		writeError(w, r, http.StatusForbidden, "self_approval", "不能审批自己发起的请求")
	case errors.Is(err, approval.ErrForbidden):
		writeError(w, r, http.StatusForbidden, "forbidden", "没有审批权限或审批角色不匹配")
	case errors.Is(err, approval.ErrInvalidInput):
		writeError(w, r, http.StatusBadRequest, "invalid_request", err.Error())
	case errors.Is(err, approval.ErrInvalidCursor):
		writeError(w, r, http.StatusBadRequest, "invalid_cursor", "分页游标无效")
	case errors.Is(err, approval.ErrDuplicatePending):
		writeError(w, r, http.StatusConflict, "approval_exists", "同一参数已有待审批申请")
	case errors.Is(err, approval.ErrRequestExpired):
		writeError(w, r, http.StatusConflict, "request_expired", "审批请求已过期")
	case errors.Is(err, approval.ErrRequestNotPending):
		writeError(w, r, http.StatusConflict, "request_not_pending", "审批请求不在待审批状态")
	case errors.Is(err, approval.ErrAlreadyDecided):
		writeError(w, r, http.StatusConflict, "already_decided", "审批请求已经处理")
	case errors.Is(err, approval.ErrGrantExpired):
		writeError(w, r, http.StatusConflict, "grant_expired", "审批 grant 已过期")
	case errors.Is(err, approval.ErrGrantConsumed):
		writeError(w, r, http.StatusConflict, "grant_consumed", "审批 grant 已被消费")
	case errors.Is(err, approval.ErrGrantRevoked):
		writeError(w, r, http.StatusConflict, "grant_revoked", "审批 grant 已撤销")
	case errors.Is(err, approval.ErrGrantInvalid):
		writeError(w, r, http.StatusConflict, "grant_invalid", "审批 grant 不可用")
	case errors.Is(err, approval.ErrParamsMismatch):
		writeError(w, r, http.StatusConflict, "params_mismatch", "参数哈希与审批 grant 不匹配")
	case errors.Is(err, approval.ErrPostApprovalFailed):
		// 审批已持久化，但授权落地失败；不能向调用方宣称授权已生效。
		if s.logger != nil {
			s.logger.Error("审批通过后授权落地失败", "error", err, "path", r.URL.Path)
		}
		writeError(w, r, http.StatusInternalServerError, "post_approval_failed", "审批已记录，但创建工具授权失败；授权尚未生效，请重试")
	default:
		if s.logger != nil {
			s.logger.Error("审批操作失败", "error", err, "method", r.Method, "path", r.URL.Path)
		}
		writeError(w, r, http.StatusInternalServerError, "internal_error", "审批操作失败")
	}
}
