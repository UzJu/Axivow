package httptransport

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

type mcpListResponse struct {
	Items   []inventory.MCPServerSummary `json:"items"`
	Total   int64                        `json:"total"`
	Limit   int                          `json:"limit"`
	Offset  int                          `json:"offset"`
	Summary inventory.MCPSummaryTotals   `json:"summary"`
}

type mcpUsageResponse struct {
	Items  []inventory.MCPUsageRow `json:"items"`
	Total  int64                   `json:"total"`
	Limit  int                     `json:"limit"`
	Offset int                     `json:"offset"`
}

func queryInt(r *http.Request, name string, fallback, max int) int {
	value, err := strconv.Atoi(r.URL.Query().Get(name))
	if err != nil || value < 0 {
		return fallback
	}
	if max > 0 && value > max {
		return max
	}
	return value
}

func (s *server) mcpStore() (inventory.MCPServerStore, bool) {
	store, ok := s.assets.(inventory.MCPServerStore)
	return store, ok
}

// handleListMCPServers returns one row per MCP Server with usage counts
// aggregated in PostgreSQL, so the console can page through thousands of
// servers and endpoints without loading endpoint inventories.
func (s *server) handleListMCPServers(w http.ResponseWriter, r *http.Request) {
	store, ok := s.mcpStore()
	if !ok {
		writeError(w, r, http.StatusNotImplemented, "not_implemented", "MCP 汇总暂不可用")
		return
	}
	p, _ := principalFrom(r.Context())
	limit := queryInt(r, "limit", 50, 200)
	offset := queryInt(r, "offset", 0, 0)
	items, total, err := store.ListMCPServers(r.Context(), p.User.OrganizationID, inventory.MCPServerFilter{
		Query:            strings.TrimSpace(r.URL.Query().Get("q")),
		AgentProduct:     strings.TrimSpace(r.URL.Query().Get("agent_product")),
		EndpointID:       strings.TrimSpace(r.URL.Query().Get("endpoint_id")),
		EndpointHostname: strings.TrimSpace(r.URL.Query().Get("endpoint_hostname")),
		AssetID:          strings.TrimSpace(r.URL.Query().Get("asset_id")),
	}, limit, offset)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询 MCP 汇总失败")
		return
	}
	summary, err := store.MCPSummary(r.Context(), p.User.OrganizationID)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询 MCP 汇总失败")
		return
	}
	if items == nil {
		items = []inventory.MCPServerSummary{}
	}
	writeJSON(w, http.StatusOK, mcpListResponse{Items: items, Total: total, Limit: limit, Offset: offset, Summary: summary})
}

// handleListMCPUsage pages one MCP Server's endpoint/agent observations.
func (s *server) handleListMCPUsage(w http.ResponseWriter, r *http.Request) {
	store, ok := s.mcpStore()
	if !ok {
		writeError(w, r, http.StatusNotImplemented, "not_implemented", "MCP 汇总暂不可用")
		return
	}
	p, _ := principalFrom(r.Context())
	assetID := r.PathValue("id")
	if _, err := s.assets.GetAsset(r.Context(), p.User.OrganizationID, assetID); err != nil {
		writeError(w, r, http.StatusNotFound, "not_found", "MCP Server 不存在")
		return
	}
	limit := queryInt(r, "limit", 50, 200)
	offset := queryInt(r, "offset", 0, 0)
	items, total, err := store.ListMCPUsage(r.Context(), p.User.OrganizationID, assetID,
		strings.TrimSpace(r.URL.Query().Get("q")), limit, offset)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询 MCP 使用明细失败")
		return
	}
	if items == nil {
		items = []inventory.MCPUsageRow{}
	}
	writeJSON(w, http.StatusOK, mcpUsageResponse{Items: items, Total: total, Limit: limit, Offset: offset})
}
