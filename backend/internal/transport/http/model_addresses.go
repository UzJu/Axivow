package httptransport

import (
	"net/http"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

// modelEgressKeyChunk matches the storage guard on IN-list size.
const modelEgressKeyChunk = 500

// handleListModelAddresses returns one page of collected model addresses with
// their latest egress evidence. Aggregation, filtering and paging happen in
// SQL over every model identity, so the total is exact; the egress join only
// covers the returned page.
func (s *server) handleListModelAddresses(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	page := parsePage(r)
	limit := parseLimit(r)
	result, err := s.modelUsage.ListModelAddresses(r.Context(), p.User.OrganizationID,
		r.URL.Query().Get("query"), (page-1)*limit, limit)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询模型地址失败")
		return
	}
	entries := result.Items
	if entries == nil {
		entries = []inventory.ModelAddressEntry{}
	}
	if s.modelEgress != nil && len(entries) > 0 {
		keys := inventory.AddressKeysOf(entries)
		records := make([]inventory.ModelEgressRecord, 0, len(keys))
		for start := 0; start < len(keys); start += modelEgressKeyChunk {
			chunkEnd := start + modelEgressKeyChunk
			if chunkEnd > len(keys) {
				chunkEnd = len(keys)
			}
			chunk, err := s.modelEgress.ListModelEgressByKeys(r.Context(), p.User.OrganizationID, keys[start:chunkEnd])
			if err != nil {
				writeError(w, r, http.StatusInternalServerError, "internal_error", "查询模型地址访问控制状态失败")
				return
			}
			records = append(records, chunk...)
		}
		entries = inventory.ApplyModelAddressEgress(entries, records)
	}

	writeJSON(w, http.StatusOK, inventory.ModelAddressList{
		Items:         entries,
		Total:         result.Total,
		Page:          page,
		Limit:         limit,
		ScannedModels: result.ScannedModels,
		Truncated:     false,
	})
}
