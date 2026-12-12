package httptransport

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/UzJu/Axivow/backend/internal/audit"
)

type auditCheckpointsResponse struct {
	Items []audit.Checkpoint `json:"items"`
}

// handleCreateAuditCheckpoint anchors and signs the current chain head.
func (s *server) handleCreateAuditCheckpoint(w http.ResponseWriter, r *http.Request) {
	p, ok := principalFrom(r.Context())
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "unauthenticated", "未登录")
		return
	}
	admin, ok := s.auditAdminStore(w, r)
	if !ok {
		return
	}
	checkpoint, err := admin.CreateAuditCheckpoint(r.Context(), p.User.OrganizationID)
	if err != nil {
		if errors.Is(err, audit.ErrSignerNotConfigured) {
			writeError(w, r, http.StatusServiceUnavailable, "audit_signer_unavailable", "审计签名器未配置")
			return
		}
		writeError(w, r, http.StatusInternalServerError, "internal_error", "创建审计 checkpoint 失败")
		return
	}
	writeJSON(w, http.StatusCreated, checkpoint)
}

func (s *server) handleListAuditCheckpoints(w http.ResponseWriter, r *http.Request) {
	p, ok := principalFrom(r.Context())
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "unauthenticated", "未登录")
		return
	}
	admin, ok := s.auditAdminStore(w, r)
	if !ok {
		return
	}
	items, next, err := admin.ListAuditCheckpoints(r.Context(), p.User.OrganizationID, r.URL.Query().Get("cursor"), parseLimit(r))
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询审计 checkpoint 失败")
		return
	}
	if items == nil {
		items = []audit.Checkpoint{}
	}
	writeList(w, items, next)
}

// handleVerifyAuditCheckpoint verifies the checkpoint signature and the current
// chain hash at its seq. A failed verification is still 200 with ok=false, like
// /audit/verify; a missing deployment verifier is reported in the result.
func (s *server) handleVerifyAuditCheckpoint(w http.ResponseWriter, r *http.Request) {
	p, ok := principalFrom(r.Context())
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "unauthenticated", "未登录")
		return
	}
	admin, ok := s.auditAdminStore(w, r)
	if !ok {
		return
	}
	seq, err := strconv.ParseInt(strings.TrimSpace(r.PathValue("seq")), 10, 64)
	if err != nil || seq < 0 {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "seq 需要非负整数")
		return
	}
	verification, err := admin.VerifyAuditCheckpoint(r.Context(), p.User.OrganizationID, seq)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "校验审计 checkpoint 失败")
		return
	}
	writeJSON(w, http.StatusOK, verification)
}

type legalHoldRequest struct {
	Scope      string `json:"scope"`
	Action     string `json:"action"`
	TargetType string `json:"target_type"`
	TargetID   string `json:"target_id"`
	FromSeq    int64  `json:"from_seq"`
	ToSeq      int64  `json:"to_seq"`
	Reason     string `json:"reason"`
}

func (req legalHoldRequest) toLegalHold(orgID, createdBy string) audit.LegalHold {
	return audit.LegalHold{
		OrgID:      orgID,
		Scope:      strings.TrimSpace(req.Scope),
		Action:     strings.TrimSpace(req.Action),
		TargetType: strings.TrimSpace(req.TargetType),
		TargetID:   strings.TrimSpace(req.TargetID),
		FromSeq:    req.FromSeq,
		ToSeq:      req.ToSeq,
		Reason:     strings.TrimSpace(req.Reason),
		CreatedBy:  createdBy,
	}
}

func (s *server) handleCreateAuditLegalHold(w http.ResponseWriter, r *http.Request) {
	p, ok := principalFrom(r.Context())
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "unauthenticated", "未登录")
		return
	}
	admin, ok := s.auditAdminStore(w, r)
	if !ok {
		return
	}
	var req legalHoldRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "法律保留参数无效")
		return
	}
	hold, err := admin.CreateAuditLegalHold(r.Context(), p.User.OrganizationID,
		req.toLegalHold(p.User.OrganizationID, p.User.ID))
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, hold)
}

func (s *server) handleListAuditLegalHolds(w http.ResponseWriter, r *http.Request) {
	p, ok := principalFrom(r.Context())
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "unauthenticated", "未登录")
		return
	}
	admin, ok := s.auditAdminStore(w, r)
	if !ok {
		return
	}
	items, next, err := admin.ListAuditLegalHolds(r.Context(), p.User.OrganizationID,
		r.URL.Query().Get("cursor"), parseLimit(r))
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询法律保留失败")
		return
	}
	// 计数覆盖组织内全部保留，不随分页变化；页面用它展示生效中的条数。
	total, active, err := admin.CountAuditLegalHolds(r.Context(), p.User.OrganizationID)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询法律保留失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items":        items,
		"next_cursor":  next,
		"total":        total,
		"active_total": active,
	})
}

func (s *server) handleReleaseAuditLegalHold(w http.ResponseWriter, r *http.Request) {
	p, ok := principalFrom(r.Context())
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "unauthenticated", "未登录")
		return
	}
	admin, ok := s.auditAdminStore(w, r)
	if !ok {
		return
	}
	hold, err := admin.ReleaseAuditLegalHold(r.Context(), p.User.OrganizationID,
		r.PathValue("id"), p.User.ID)
	if err != nil {
		if errors.Is(err, audit.ErrLegalHoldNotFound) {
			writeError(w, r, http.StatusNotFound, "not_found", "法律保留不存在")
			return
		}
		writeError(w, r, http.StatusInternalServerError, "internal_error", "释放法律保留失败")
		return
	}
	writeJSON(w, http.StatusOK, hold)
}
