package httptransport

import (
	"errors"
	"net/http"
	"strings"

	"github.com/UzJu/Axivow/backend/internal/audit"
	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// handleRevealSensitiveOriginal 返回某条敏感数据事件中被捕获的原文样本。
// 仅具备 dlp:reveal 的用户可调用；每次成功查看都会写入审计，且响应禁止缓存。
func (s *server) handleRevealSensitiveOriginal(w http.ResponseWriter, r *http.Request) {
	p, ok := principalFrom(r.Context())
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "unauthorized", "未认证")
		return
	}
	eventID := strings.TrimSpace(r.PathValue("eventID"))
	if eventID == "" {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "缺少事件 ID")
		return
	}
	var req struct {
		Field    string `json:"field"`
		Category string `json:"category"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "请求体不是有效 JSON")
		return
	}
	field := strings.TrimSpace(req.Field)
	category := strings.TrimSpace(req.Category)
	if field == "" && category == "" {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "field 与 category 至少提供一个")
		return
	}

	event, err := s.runtime.GetSensitiveEvent(r.Context(), p.User.OrganizationID, eventID)
	if errors.Is(err, runtime.ErrNotFound) {
		writeError(w, r, http.StatusNotFound, "not_found", "事件不存在或不属于当前组织")
		return
	}
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询敏感数据事件失败")
		return
	}

	for _, detection := range event.Detections {
		if detection.Field != field || detection.Category != category {
			continue
		}
		if detection.Original == "" {
			s.recordAudit(r, "sensitive_event.reveal", "runtime_event", eventID, "no_sample", map[string]any{
				"field":    field,
				"category": category,
			})
			writeError(w, r, http.StatusConflict, "no_sample", "该命中未上报原文样本；需要策略开启 captureOriginal 并重新下发")
			return
		}
		// 审计失败时不返回原文，避免出现无审计的查看。
		if s.identity == nil {
			writeError(w, r, http.StatusServiceUnavailable, "audit_unavailable", "审计不可用，拒绝返回原文")
			return
		}
		if err := s.identity.AppendAudit(r.Context(), p.User.OrganizationID, audit.Record{
			ActorID:    p.User.ID,
			ActorType:  "user",
			Action:     "sensitive_event.reveal",
			TargetType: "runtime_event",
			TargetID:   eventID,
			RequestID:  requestIDFrom(r.Context()),
			Result:     "success",
			Diff: map[string]any{
				"field":    field,
				"category": category,
			},
		}); err != nil {
			writeError(w, r, http.StatusServiceUnavailable, "audit_unavailable", "审计写入失败，拒绝返回原文")
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusOK, map[string]any{
			"value":     detection.Original,
			"truncated": detection.Truncated,
		})
		return
	}

	writeError(w, r, http.StatusNotFound, "not_found", "该事件没有此字段与分类的命中记录")
}
