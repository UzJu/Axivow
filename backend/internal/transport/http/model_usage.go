package httptransport

import (
	"encoding/base64"
	"net/http"
	"slices"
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

// modelUsageClassScanLimit bounds the identities scanned to apply the
// Go-side address classification before paging. Model identities are models,
// not terminals, so this stays small in practice.
const modelUsageClassScanLimit = 10000

func modelUsageFilterFromQuery(r *http.Request) inventory.ModelUsageFilter {
	q := r.URL.Query()
	filter := inventory.ModelUsageFilter{
		Query:        strings.TrimSpace(q.Get("query")),
		AgentProduct: q.Get("agent_product"),
		EndpointID:   q.Get("endpoint_id"),
		AddressClass: inventory.EndpointAddressClass(strings.TrimSpace(q.Get("address_class"))),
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
	// The console's deep link passes the opaque key token from a list row.
	if raw := strings.TrimSpace(r.URL.Query().Get("key")); raw != "" {
		key, ok := decodeModelUsageKey(raw)
		if !ok {
			writeError(w, r, http.StatusBadRequest, "invalid_request", "key 无效")
			return
		}
		filter.GroupKeys = []string{key}
	}
	if filter.AddressClass != "" && !inventory.ValidEndpointAddressClass(filter.AddressClass) {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "address_class 无效")
		return
	}
	page := parsePage(r)
	limit := parseLimit(r)
	if filter.AddressClass != "" {
		// Classification is Go-side, so scan the filtered identities first and
		// narrow the SQL query to the matching keys. Paging and summary still
		// run over the complete filtered set.
		candidates, err := s.modelUsage.ListModelUsage(r.Context(), p.User.OrganizationID, filter, 0, modelUsageClassScanLimit)
		if err != nil {
			writeError(w, r, http.StatusInternalServerError, "internal_error", "查询模型使用情况失败")
			return
		}
		keys := make([]string, 0, len(candidates))
		for _, item := range candidates {
			if filter.GroupKeys != nil && !slices.Contains(filter.GroupKeys, item.Key) {
				continue
			}
			if inventory.ClassifyAddresses(item.Addresses).Class == filter.AddressClass {
				keys = append(keys, item.Key)
			}
		}
		filter.GroupKeys = keys
		filter.AddressClass = ""
	}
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
		profile := inventory.ClassifyAddresses(items[i].Addresses)
		items[i].AddressClass = profile.Class
		items[i].AddressClasses = profile.Classes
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

// handleModelAddressSummary returns the organization-wide model address class
// overview. Classification happens in Go, so the scan is bounded by
// modelUsageClassScanLimit and counts model identities, not terminals.
func (s *server) handleModelAddressSummary(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	items, err := s.modelUsage.ListModelUsage(r.Context(), p.User.OrganizationID, inventory.ModelUsageFilter{}, 0, modelUsageClassScanLimit)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询模型地址失败")
		return
	}
	classes, relay := inventory.SummarizeModelAddressClasses(items)
	summary, err := s.modelUsage.ModelUsageSummary(r.Context(), p.User.OrganizationID, inventory.ModelUsageFilter{})
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "汇总模型地址失败")
		return
	}
	writeJSON(w, http.StatusOK, inventory.ModelAddressSummary{
		ModelCount:      summary.ModelCount,
		EndpointCount:   summary.EndpointCount,
		RelayModelCount: relay,
		Classes:         classes,
	})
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
	for i := range items {
		items[i].AddressClass = inventory.ClassifyEndpointMetadata(items[i].Metadata)
	}
	if s.modelEgress != nil {
		keys := make([]string, 0, len(items))
		for i := range items {
			if address := inventory.ModelAddressFromMetadata(items[i].Metadata); address != "" {
				keys = append(keys, address)
			}
		}
		if records, err := s.modelEgress.ListModelEgressByKeys(r.Context(), p.User.OrganizationID, keys); err == nil {
			type egressKey struct{ endpoint, product, address string }
			index := make(map[egressKey]inventory.ModelEgressRecord, len(records))
			for _, record := range records {
				index[egressKey{record.EndpointID, record.AgentProduct, record.AddressKey}] = record
			}
			for i := range items {
				address := inventory.ModelAddressFromMetadata(items[i].Metadata)
				if address == "" {
					continue
				}
				if record, ok := index[egressKey{items[i].EndpointID, items[i].AgentProduct, address}]; ok {
					copied := record
					items[i].Egress = &copied
				}
			}
		}
	}
	writeJSON(w, http.StatusOK, modelUsageObservationsResponse{
		Items: items, Total: total, Page: page, Limit: limit,
	})
}
