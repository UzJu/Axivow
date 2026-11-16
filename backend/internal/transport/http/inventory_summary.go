package httptransport

import (
	"errors"
	"net/http"
	"strings"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

const maxInventorySummaryIDs = 200

func parseEndpointIDList(raw string) ([]string, error) {
	ids, err := parseAssetIDList(raw)
	if err != nil {
		return nil, err
	}
	if len(ids) > maxInventorySummaryIDs {
		return nil, errors.New("endpoint_ids 最多 200 个")
	}
	return ids, nil
}

// handleEndpointInventorySummary serves the endpoint list's per-row inventory
// columns in one request instead of one full inventory request per row.
func (s *server) handleEndpointInventorySummary(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	ids, err := parseEndpointIDList(r.URL.Query().Get("endpoint_ids"))
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_endpoint_ids", err.Error())
		return
	}
	store, ok := s.assets.(inventory.InventorySummaryStore)
	if !ok {
		writeError(w, r, http.StatusNotImplemented, "not_implemented", "端点清单摘要暂不可用")
		return
	}
	items, err := store.EndpointInventorySummaries(r.Context(), p.User.OrganizationID, ids)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询端点清单摘要失败")
		return
	}
	if items == nil {
		items = []inventory.EndpointInventorySummary{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// handleInventoryStats serves the organization-level AI BOM counters used by
// the inventory overview tiles.
func (s *server) handleInventoryStats(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	store, ok := s.inventory.(inventory.InventorySummaryStore)
	if !ok {
		writeError(w, r, http.StatusNotImplemented, "not_implemented", "资产统计暂不可用")
		return
	}
	stats, err := store.OrgInventoryStats(r.Context(), p.User.OrganizationID)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询资产统计失败")
		return
	}
	writeJSON(w, http.StatusOK, stats)
}

// handleListProducts serves the server-aggregated AI product view.
func (s *server) handleListProducts(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	store, ok := s.assets.(inventory.InventorySummaryStore)
	if !ok {
		writeError(w, r, http.StatusNotImplemented, "not_implemented", "产品汇总暂不可用")
		return
	}
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	endpointID := strings.TrimSpace(r.URL.Query().Get("endpoint_id"))
	items, next, err := store.ListProductSummaries(r.Context(), p.User.OrganizationID, r.URL.Query().Get("cursor"), parseLimit(r), query, endpointID)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询产品汇总失败")
		return
	}
	total, err := store.CountProductSummaries(r.Context(), p.User.OrganizationID, query, endpointID)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "统计产品汇总失败")
		return
	}
	if items == nil {
		items = []inventory.ProductSummary{}
	}
	writeListWithTotal(w, items, next, total)
}

// handleListUnattributedAssets serves the console's unattributed component
// view, which is not owned by any AI product.
func (s *server) handleListUnattributedAssets(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	store, ok := s.assets.(inventory.InventorySummaryStore)
	if !ok {
		writeError(w, r, http.StatusNotImplemented, "not_implemented", "未归属组件暂不可用")
		return
	}
	items, next, err := store.ListUnattributedAssets(r.Context(), p.User.OrganizationID, r.URL.Query().Get("cursor"), parseLimit(r))
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询未归属组件失败")
		return
	}
	if items == nil {
		items = []inventory.EndpointAsset{}
	}
	writeList(w, items, next)
}
