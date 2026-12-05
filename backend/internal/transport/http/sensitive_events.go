package httptransport

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// handleListSensitiveEvents 返回 Agent 上报的 DLP 脱敏事件摘要，支持分页和筛选。
func (s *server) handleListSensitiveEvents(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	query := r.URL.Query()

	limit, offset := parseSensitiveEventPage(query.Get("page"), query.Get("page_size"), query.Get("limit"), query.Get("offset"))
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
	action := query.Get("action")
	if action != "" && action != "applied" && action != "detected" {
		writeError(w, r, http.StatusBadRequest, "invalid_action", "action 只能是 applied 或 detected")
		return
	}

	page, err := s.runtime.ListSensitiveEvents(r.Context(), p.User.OrganizationID, runtime.SensitiveEventFilter{
		EndpointID:   query.Get("endpoint_id"),
		AgentProduct: query.Get("agent_product"),
		Category:     query.Get("category"),
		Event:        query.Get("event"),
		Action:       action,
		Search:       strings.TrimSpace(query.Get("q")),
		From:         from,
		To:           to,
		Limit:        limit,
		Offset:       offset,
	})
	if err != nil {
		if s.logger != nil {
			s.logger.Error("查询敏感事件失败", "error", err, "path", r.URL.Path)
		}
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询敏感事件失败")
		return
	}
	if page.Items == nil {
		page.Items = []runtime.SensitiveEvent{}
	}
	writeJSON(w, http.StatusOK, page)
}

func parseSensitiveEventPage(pageRaw, pageSizeRaw, limitRaw, offsetRaw string) (limit, offset int) {
	page := parsePositiveInt(pageRaw, 1)
	pageSize := parsePositiveInt(pageSizeRaw, 20)
	if pageSizeRaw == "" && limitRaw != "" {
		pageSize = parsePositiveInt(limitRaw, 20)
	}
	if pageSize > 100 {
		pageSize = 100
	}
	offset = (page - 1) * pageSize
	if pageRaw == "" && offsetRaw != "" {
		offset = parsePositiveInt(offsetRaw, 0)
	}
	if offset < 0 {
		offset = 0
	}
	return pageSize, offset
}

func parsePositiveInt(raw string, fallback int) int {
	if raw == "" {
		return fallback
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 {
		return fallback
	}
	return n
}

func parseOptionalTime(raw string) (*time.Time, error) {
	if raw == "" {
		return nil, nil
	}
	parsed, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return nil, err
	}
	return &parsed, nil
}
