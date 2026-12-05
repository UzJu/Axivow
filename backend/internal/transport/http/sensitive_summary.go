package httptransport

import (
	"net/http"
	"strings"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// handleSensitiveEventSummary 返回终端维度的敏感事件汇总。筛选参数与列表一致，
// 但刻意不接收 action：该页面只回答“哪个终端命中了多少、命中了什么类型”，
// 不展示 Agent 处置结果。
func (s *server) handleSensitiveEventSummary(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	query := r.URL.Query()

	from, err := parseOptionalTime(query.Get("from"))
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_time", "from 必须是 RFC3339 时间")
		return
	}
	to, err := parseOptionalTime(query.Get("to"))
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_time", "to 必须是 RFC3339 时间")
		return
	}

	summary, err := s.runtime.SummarizeSensitiveEvents(r.Context(), p.User.OrganizationID, runtime.SensitiveEventFilter{
		EndpointID: query.Get("endpoint_id"),
		Category:   query.Get("category"),
		Event:      query.Get("event"),
		Search:     strings.TrimSpace(query.Get("q")),
		From:       from,
		To:         to,
	})
	if err != nil {
		if s.logger != nil {
			s.logger.Error("汇总敏感事件失败", "error", err, "path", r.URL.Path)
		}
		writeError(w, r, http.StatusInternalServerError, "internal_error", "汇总敏感事件失败")
		return
	}
	if summary.Categories == nil {
		summary.Categories = []runtime.SensitiveFacet{}
	}
	if summary.Endpoints == nil {
		summary.Endpoints = []runtime.SensitiveEndpointGroup{}
	}
	writeJSON(w, http.StatusOK, summary)
}
