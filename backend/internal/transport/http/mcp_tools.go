package httptransport

import (
	"net/http"
	"strings"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

type mcpToolListResponse struct {
	Items  []inventory.MCPToolSummary `json:"items"`
	Total  int64                      `json:"total"`
	Limit  int                        `json:"limit"`
	Offset int                        `json:"offset"`
}

func (s *server) mcpToolStore() (inventory.MCPToolStore, bool) {
	store, ok := s.assets.(inventory.MCPToolStore)
	return store, ok
}

// handleListMCPTools returns one row per (server, tool, scope) with the hash
// reported by the newest observation, the previous distinct hash, and the
// hash variants across endpoints so callers can spot drift without loading
// every endpoint inventory.
func (s *server) handleListMCPTools(w http.ResponseWriter, r *http.Request) {
	store, ok := s.mcpToolStore()
	if !ok {
		writeError(w, r, http.StatusNotImplemented, "not_implemented", "MCP 工具汇总暂不可用")
		return
	}
	p, _ := principalFrom(r.Context())
	limit := queryInt(r, "limit", 50, 200)
	offset := queryInt(r, "offset", 0, 0)
	q := r.URL.Query()
	items, total, err := store.ListMCPTools(r.Context(), p.User.OrganizationID, inventory.MCPToolFilter{
		Query:            strings.TrimSpace(q.Get("q")),
		Server:           strings.TrimSpace(q.Get("server")),
		Tool:             strings.TrimSpace(q.Get("tool")),
		Scope:            strings.TrimSpace(q.Get("scope")),
		AgentProduct:     strings.TrimSpace(q.Get("agent_product")),
		EndpointID:       strings.TrimSpace(q.Get("endpoint_id")),
		EndpointHostname: strings.TrimSpace(q.Get("endpoint_hostname")),
	}, limit, offset)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询 MCP 工具失败")
		return
	}
	if items == nil {
		items = []inventory.MCPToolSummary{}
	}
	writeJSON(w, http.StatusOK, mcpToolListResponse{Items: items, Total: total, Limit: limit, Offset: offset})
}
