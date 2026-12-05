package httptransport

import (
	"errors"
	"io"
	"net/http"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

type endpointDeleteRequest struct {
	Reason string `json:"reason"`
}

// handleDeleteEndpoint 永久删除已撤销或已卸载的端点。删除会级联清理该终端
// 的安装实例、资产、会话和运行时事件；审计记录保留。仍在册的端点返回
// 409，必须先撤销或卸载，避免误删在线终端并清除证据。
func (s *server) handleDeleteEndpoint(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	var req endpointDeleteRequest
	if err := decodeJSON(w, r, &req); err != nil && !errors.Is(err, io.EOF) {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "请求体不是有效 JSON")
		return
	}
	endpointID := r.PathValue("id")
	if err := s.inventory.DeleteEndpoint(r.Context(), p.User.OrganizationID, endpointID); err != nil {
		switch {
		case errors.Is(err, inventory.ErrNotFound):
			writeError(w, r, http.StatusNotFound, "not_found", "端点不存在")
		case errors.Is(err, inventory.ErrEndpointNotDeletable):
			writeError(w, r, http.StatusConflict, "endpoint_not_deletable", "仅已撤销或已卸载的终端可以删除，请先撤销或卸载")
		default:
			writeError(w, r, http.StatusInternalServerError, "internal_error", "删除终端失败")
		}
		return
	}
	s.recordAudit(r, "endpoint.delete", "endpoint", endpointID, "success", map[string]any{"reason": req.Reason})
	w.WriteHeader(http.StatusNoContent)
}
