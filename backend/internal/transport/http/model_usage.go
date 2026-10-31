package httptransport

import (
	"encoding/base64"
	"net/http"
	"strconv"
	"strings"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

// Model identity keys are free-form strings (provider/model/address); the API
// exposes them as URL-safe tokens so they can be path segments.
func encodeModelUsageKey(key string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(key))
}

func decodeModelUsageKey(token string) (string, bool) {
	decoded, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(decoded) == 0 {
		return "", false
	}
	return string(decoded), true
}

func modelUsageFilterFromQuery(r *http.Request) inventory.ModelUsageFilter {
	q := r.URL.Query()
	filter := inventory.ModelUsageFilter{
		Query:        strings.TrimSpace(q.Get("query")),
		AgentProduct: q.Get("agent_product"),
		EndpointID:   q.Get("endpoint_id"),
	}
	if raw := q.Get("approved"); raw != "" {
		approved := raw == "true"
		filter.Approved = &approved
	}
	return filter
}

// parsePage reads a 1-based page number; invalid input starts at page 1.
func parsePage(r *http.Request) int {
	raw := r.URL.Query().Get("page")
	if raw == "" {
		return 1
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 {
		return 1
	}
	// Bound the page so offset arithmetic cannot overflow on hostile input.
	if n > 100000 {
		return 100000
	}
	return n
}

type modelUsageListResponse struct {
	Items   []inventory.ModelEndpointUsage `json:"items"`
	Page    int                            `json:"page"`
	Limit   int                            `json:"limit"`
	Summary inventory.ModelUsageSummary    `json:"summary"`
}

func (s *server) handleListModelUsage(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	filter := modelUsageFilterFromQuery(r)
	page := parsePage(r)
	limit := parseLimit(r)
	items, err := s.modelUsage.ListModelUsage(r.Context(), p.User.OrganizationID, filter, (page-1)*limit, limit)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询模型使用情况失败")
		return
	}
	summary, err := s.modelUsage.ModelUsageSummary(r.Context(), p.User.OrganizationID, filter)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "汇总模型使用情况失败")
		return
	}
	if items == nil {
		items = []inventory.ModelEndpointUsage{}
	}
	for i := range items {
		items[i].Key = encodeModelUsageKey(items[i].Key)
	}
	writeJSON(w, http.StatusOK, modelUsageListResponse{
		Items: items, Page: page, Limit: limit, Summary: summary,
	})
}

type modelUsageObservationsResponse struct {
	Items []inventory.ModelEndpointObservation `json:"items"`
	Total int64                                `json:"total"`
	Page  int                                  `json:"page"`
	Limit int                                  `json:"limit"`
}

func (s *server) handleListModelUsageObservations(w http.ResponseWriter, r *http.Request) {
	key, ok := decodeModelUsageKey(r.PathValue("key"))
	if !ok {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "模型标识无效")
		return
	}
	p, _ := principalFrom(r.Context())
	page := parsePage(r)
	limit := parseLimit(r)
	items, total, err := s.modelUsage.ListModelUsageObservations(r.Context(), p.User.OrganizationID, key,
		r.URL.Query().Get("agent_product"), strings.TrimSpace(r.URL.Query().Get("query")),
		(page-1)*limit, limit)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询模型终端明细失败")
		return
	}
	if items == nil {
		items = []inventory.ModelEndpointObservation{}
	}
	writeJSON(w, http.StatusOK, modelUsageObservationsResponse{
		Items: items, Total: total, Page: page, Limit: limit,
	})
}
