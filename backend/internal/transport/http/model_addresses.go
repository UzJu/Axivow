package httptransport

import (
	"net/http"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

// modelAddressScanLimit bounds the model identities scanned to build the
// organization-wide address inventory. Identities are models, not terminals.
const modelAddressScanLimit = 2000

// modelEgressKeyChunk matches the storage guard on IN-list size.
const modelEgressKeyChunk = 500

// handleListModelAddresses returns one page of collected model addresses with
// their latest egress evidence. Address inventories can reach thousands of
// rows, so filtering and paging happen before the egress join; only the rows
// on the requested page are matched against model_endpoint_egress.
func (s *server) handleListModelAddresses(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	items, err := s.modelUsage.ListModelUsage(r.Context(), p.User.OrganizationID,
		inventory.ModelUsageFilter{}, 0, modelAddressScanLimit)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询模型地址失败")
		return
	}
	entries, keysByAuthority := inventory.AggregateModelAddresses(items)
	filtered := inventory.FilterModelAddresses(entries, r.URL.Query().Get("query"))

	page := parsePage(r)
	limit := parseLimit(r)
	offset := (page - 1) * limit
	if offset > len(filtered) {
		offset = len(filtered)
	}
	end := offset + limit
	if end > len(filtered) {
		end = len(filtered)
	}
	pageEntries := filtered[offset:end]
	if pageEntries == nil {
		pageEntries = []inventory.ModelAddressEntry{}
	}
	if s.modelEgress != nil && len(pageEntries) > 0 {
		keys := inventory.AddressKeysFor(keysByAuthority, pageEntries)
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
		pageEntries = inventory.ApplyModelAddressEgress(pageEntries, records)
	}

	writeJSON(w, http.StatusOK, inventory.ModelAddressList{
		Items:         pageEntries,
		Total:         len(filtered),
		Page:          page,
		Limit:         limit,
		ScannedModels: len(items),
		Truncated:     len(items) >= modelAddressScanLimit,
	})
}
