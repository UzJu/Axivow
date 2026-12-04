package httptransport

import (
	"errors"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/runtime"
)

type revokeRequest struct {
	Reason         string `json:"reason"`
	IdempotencyKey string `json:"idempotency_key"`
}

// handleRevokeEndpoint 撤销端点、清空其安装令牌并关闭现存流。不声称远程卸载成功。
func (s *server) handleRevokeEndpoint(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	var req revokeRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "请求体不是有效 JSON")
		return
	}
	if req.IdempotencyKey == "" {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "缺少 idempotency_key")
		return
	}
	endpointID := r.PathValue("id")
	if err := s.inventory.SetEndpointStatus(r.Context(), p.User.OrganizationID, endpointID, inventory.EndpointRevoked); err != nil {
		if errors.Is(err, inventory.ErrNotFound) {
			writeError(w, r, http.StatusNotFound, "not_found", "端点不存在")
			return
		}
		writeError(w, r, http.StatusInternalServerError, "internal_error", "撤销失败")
		return
	}
	s.recordAudit(r, "endpoint.revoke", "endpoint", endpointID, "success", map[string]any{"reason": req.Reason})
	w.WriteHeader(http.StatusNoContent)
}

type upgradeJobRequest struct {
	ReleaseVersion string `json:"release_version"`
	RolloutID      string `json:"rollout_id"`
}

// handleCreateUpgradeJob 为端点建立升级任务（pending，非已成功）。
func (s *server) handleCreateUpgradeJob(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	var req upgradeJobRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "请求体不是有效 JSON")
		return
	}
	if req.ReleaseVersion == "" {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "缺少 release_version")
		return
	}
	endpointID := r.PathValue("id")
	if _, err := s.inventory.GetEndpoint(r.Context(), p.User.OrganizationID, endpointID); err != nil {
		writeError(w, r, http.StatusNotFound, "not_found", "端点不存在")
		return
	}
	action, err := s.runtime.CreateAction(r.Context(), p.User.OrganizationID, runtime.Action{
		Type:           "upgrade",
		TargetType:     "endpoint",
		TargetID:       endpointID,
		Status:         runtime.ActionRequested,
		Reason:         req.ReleaseVersion,
		IdempotencyKey: "upgrade-" + endpointID + "-" + req.ReleaseVersion,
	})
	if err != nil {
		writeError(w, r, http.StatusConflict, "duplicate_action", err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, action)
}

type scanJobRequest struct {
	Reason         string `json:"reason"`
	IdempotencyKey string `json:"idempotency_key"`
}

// handleCreateScanJob asks the endpoint Agent to run asset discovery now. The
// action is acknowledged by the Agent; results arrive as the next snapshot.
func (s *server) handleCreateScanJob(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	var req scanJobRequest
	if err := decodeJSON(w, r, &req); err != nil && !errors.Is(err, io.EOF) {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "请求体不是有效 JSON")
		return
	}
	endpointID := r.PathValue("id")
	if _, err := s.inventory.GetEndpoint(r.Context(), p.User.OrganizationID, endpointID); err != nil {
		writeError(w, r, http.StatusNotFound, "not_found", "端点不存在")
		return
	}
	// A scan is intentionally repeatable, so generate a unique key when the
	// caller does not supply one.
	key := req.IdempotencyKey
	if key == "" {
		key = "scan-" + endpointID + "-" + strconv.FormatInt(time.Now().UnixNano(), 10)
	}
	action, err := s.runtime.CreateAction(r.Context(), p.User.OrganizationID, runtime.Action{
		Type:           "scan",
		TargetType:     "endpoint",
		TargetID:       endpointID,
		Status:         runtime.ActionRequested,
		Reason:         req.Reason,
		IdempotencyKey: key,
	})
	if err != nil {
		writeError(w, r, http.StatusConflict, "duplicate_action", err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, action)
}

type uninstallJobRequest struct {
	Reason         string `json:"reason"`
	IdempotencyKey string `json:"idempotency_key"`
}

// handleCreateUninstallJob 为端点建立卸载任务（pending，非已成功）。
func (s *server) handleCreateUninstallJob(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	var req uninstallJobRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "请求体不是有效 JSON")
		return
	}
	if req.IdempotencyKey == "" {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "缺少 idempotency_key")
		return
	}
	endpointID := r.PathValue("id")
	if _, err := s.inventory.GetEndpoint(r.Context(), p.User.OrganizationID, endpointID); err != nil {
		writeError(w, r, http.StatusNotFound, "not_found", "端点不存在")
		return
	}
	if s.actions == nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "动作服务不可用")
		return
	}
	result, err := s.actions.Create(r.Context(), authorizationPrincipal(p), runtime.ActionIntent{
		Type:           "uninstall",
		TargetType:     "endpoint",
		TargetID:       endpointID,
		Reason:         req.Reason,
		IdempotencyKey: req.IdempotencyKey,
	})
	if err != nil {
		s.writeActionError(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, result.Action)
}
