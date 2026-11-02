package httptransport

import (
	"errors"
	"net/http"
	"strings"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

type mcpRiskListResponse struct {
	Items  []inventory.MCPServerRisk `json:"items"`
	Total  int64                     `json:"total"`
	Limit  int                       `json:"limit"`
	Offset int                       `json:"offset"`
}

func (s *server) mcpRiskStore() (inventory.MCPServerRiskStore, bool) {
	store, ok := s.assets.(inventory.MCPServerRiskStore)
	return store, ok
}

// handleListMCPServerRisks returns the same page of MCP Servers as the
// catalogue endpoint, each with deterministic configuration/catalogue risk
// findings. It is not a code scan: the rules only read observed fields.
func (s *server) handleListMCPServerRisks(w http.ResponseWriter, r *http.Request) {
	store, ok := s.mcpRiskStore()
	if !ok {
		writeError(w, r, http.StatusNotImplemented, "not_implemented", "MCP 风险核对暂不可用")
		return
	}
	p, _ := principalFrom(r.Context())
	limit := queryInt(r, "limit", 50, 200)
	offset := queryInt(r, "offset", 0, 0)
	items, total, err := store.ListMCPServerRisks(r.Context(), p.User.OrganizationID, inventory.MCPServerFilter{
		Query:            strings.TrimSpace(r.URL.Query().Get("q")),
		AgentProduct:     strings.TrimSpace(r.URL.Query().Get("agent_product")),
		EndpointID:       strings.TrimSpace(r.URL.Query().Get("endpoint_id")),
		EndpointHostname: strings.TrimSpace(r.URL.Query().Get("endpoint_hostname")),
	}, limit, offset)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询 MCP 风险核对失败")
		return
	}
	if items == nil {
		items = []inventory.MCPServerRisk{}
	}
	writeJSON(w, http.StatusOK, mcpRiskListResponse{Items: items, Total: total, Limit: limit, Offset: offset})
}

// handleGetMCPServerRisk returns one MCP Server's risk assessment.
func (s *server) handleGetMCPServerRisk(w http.ResponseWriter, r *http.Request) {
	store, ok := s.mcpRiskStore()
	if !ok {
		writeError(w, r, http.StatusNotImplemented, "not_implemented", "MCP 风险核对暂不可用")
		return
	}
	p, _ := principalFrom(r.Context())
	risk, err := store.GetMCPServerRisk(r.Context(), p.User.OrganizationID, r.PathValue("id"))
	if errors.Is(err, inventory.ErrNotFound) {
		writeError(w, r, http.StatusNotFound, "not_found", "MCP Server 不存在")
		return
	}
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询 MCP 风险核对失败")
		return
	}
	writeJSON(w, http.StatusOK, risk)
}
