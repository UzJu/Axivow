package httptransport

import (
	"net/http"
	"strconv"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// handleListSensitiveEvents 返回 Agent 上报的 DLP 脱敏事件摘要。
func (s *server) handleListSensitiveEvents(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	events, err := s.runtime.ListSensitiveEvents(r.Context(), p.User.OrganizationID, runtime.SensitiveEventFilter{
		EndpointID: r.URL.Query().Get("endpoint_id"),
		Category:   r.URL.Query().Get("category"),
		Limit:      parseSensitiveEventLimit(r),
	})
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询敏感事件失败")
		return
	}
	if events == nil {
		events = []runtime.SensitiveEvent{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": events})
}

func parseSensitiveEventLimit(r *http.Request) int {
	raw := r.URL.Query().Get("limit")
	if raw == "" {
		return 100
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 {
		return 100
	}
	if n > 500 {
		return 500
	}
	return n
}
