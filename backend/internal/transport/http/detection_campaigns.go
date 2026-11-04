package httptransport

import (
	"context"
	"net/http"
	"strconv"

	"github.com/UzJu/Axivow/backend/internal/runtime/detection"
)

func (s *server) handleListDetectionCampaigns(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	store, ok := s.runtime.(interface {
		ListCampaigns(context.Context, string, int) ([]detection.Campaign, error)
	})
	if !ok {
		writeError(w, r, http.StatusServiceUnavailable, "detection_unavailable", "跨会话活动数据不可用")
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	items, err := store.ListCampaigns(r.Context(), p.User.OrganizationID, limit)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "读取跨会话活动失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"campaigns": items})
}
