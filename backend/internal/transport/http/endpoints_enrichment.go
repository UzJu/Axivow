package httptransport

import (
	"errors"
	"net/http"

	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/inventory"
)

// endpointRowInventory is one row's inventory projection. It mirrors the
// inventory-summary item without repeating endpoint_id on every row.
type endpointRowInventory struct {
	Assets   []inventory.EndpointAsset  `json:"assets"`
	Coverage []inventory.EndpointAsset  `json:"coverage"`
	Scopes   []inventory.DiscoveryScope `json:"scopes"`
}

// endpointListRow is the console endpoint row. Inventory and risk are opt-in so
// other list consumers keep the lean Endpoint payload.
type endpointListRow struct {
	inventory.Endpoint
	Inventory *endpointRowInventory        `json:"inventory,omitempty"`
	Risk      []inventory.AssetRiskSummary `json:"risk,omitempty"`
}

// endpointListEnvelope carries the paged list plus enrichment state. The
// error/denied fields let the console keep a failed or unauthorized column
// distinct from an empty one.
type endpointListEnvelope struct {
	Items          []endpointListRow `json:"items"`
	NextCursor     any               `json:"next_cursor"`
	Total          int               `json:"total"`
	InventoryError string            `json:"inventory_error,omitempty"`
	RiskError      string            `json:"risk_error,omitempty"`
	RiskDenied     bool              `json:"risk_denied,omitempty"`
}

// writeEndpointList renders the console endpoint page. Inventory and risk are
// resolved server-side for the current page so every column of a row settles in
// the same response instead of the console chaining dependent requests.
func (s *server) writeEndpointList(w http.ResponseWriter, r *http.Request, p principal, endpoints []inventory.Endpoint, next string, total int, includeInventory, includeRisk bool) {
	rows := make([]endpointListRow, len(endpoints))
	for i := range endpoints {
		rows[i].Endpoint = endpoints[i]
	}
	var cursor any
	if next != "" {
		cursor = next
	}
	envelope := endpointListEnvelope{Items: rows, NextCursor: cursor, Total: total}
	if !includeInventory && !includeRisk {
		writeJSON(w, http.StatusOK, envelope)
		return
	}

	summaries, summaryErr := s.endpointRowInventory(r, p.User.OrganizationID, endpoints)
	if includeInventory {
		envelope.InventoryError = summaryErr
		for i := range rows {
			summary, ok := summaries[rows[i].ID]
			if !ok {
				continue
			}
			rows[i].Inventory = &endpointRowInventory{
				Assets:   summary.Assets,
				Coverage: summary.Coverage,
				Scopes:   summary.Scopes,
			}
		}
	}
	if includeRisk {
		s.attachEndpointRisk(r, p, rows, summaries, summaryErr, &envelope)
	}
	writeJSON(w, http.StatusOK, envelope)
}

// attachEndpointRisk fills each row with the permission-filtered risk summaries
// of its risk-bearing assets. A failed or unauthorized risk read is reported on
// the envelope and never rendered as "no risk".
func (s *server) attachEndpointRisk(r *http.Request, p principal, rows []endpointListRow, summaries map[string]inventory.EndpointInventorySummary, summaryErr string, envelope *endpointListEnvelope) {
	switch {
	case !p.hasPermission(identity.PermAssetsRead):
		envelope.RiskDenied = true
		return
	case summaryErr != "":
		// Without the row's assets there is nothing to ask risk about; do not
		// invent an empty result.
		envelope.RiskError = summaryErr
		return
	}
	assetIDs := endpointRiskAssetIDs(rows, summaries)
	if len(assetIDs) == 0 {
		return
	}
	items, _, err := s.assetRiskSummariesFor(r.Context(), p, riskSourceOrder, assetIDs)
	switch {
	case errors.Is(err, errAssetRiskStoreUnavailable):
		envelope.RiskError = err.Error()
	case err != nil:
		envelope.RiskError = "查询资产风险汇总失败"
	default:
		attachRiskToRows(rows, summaries, items)
	}
}

func (s *server) endpointRowInventory(r *http.Request, orgID string, endpoints []inventory.Endpoint) (map[string]inventory.EndpointInventorySummary, string) {
	if len(endpoints) == 0 {
		return map[string]inventory.EndpointInventorySummary{}, ""
	}
	store, ok := s.assets.(inventory.InventorySummaryStore)
	if !ok {
		return nil, "端点清单摘要暂不可用"
	}
	ids := make([]string, len(endpoints))
	for i := range endpoints {
		ids[i] = endpoints[i].ID
	}
	items, err := store.EndpointInventorySummaries(r.Context(), orgID, ids)
	if err != nil {
		return nil, "查询端点清单摘要失败"
	}
	byID := make(map[string]inventory.EndpointInventorySummary, len(items))
	for _, item := range items {
		byID[item.EndpointID] = item
	}
	return byID, ""
}

// endpointRiskAssetIDs collects the distinct risk-bearing asset IDs of the page
// in row order. Only Skill and MCP Server assets carry risk sources.
func endpointRiskAssetIDs(rows []endpointListRow, summaries map[string]inventory.EndpointInventorySummary) []string {
	seen := make(map[string]bool)
	var out []string
	for i := range rows {
		summary, ok := summaries[rows[i].ID]
		if !ok {
			continue
		}
		for _, asset := range summary.Assets {
			if !assetCarriesRisk(asset.AssetType) || seen[asset.AssetID] {
				continue
			}
			seen[asset.AssetID] = true
			out = append(out, asset.AssetID)
		}
	}
	return out
}

func assetCarriesRisk(assetType inventory.AssetType) bool {
	return assetType == inventory.AssetTypeSkill || assetType == inventory.AssetTypeMCPServer
}

func attachRiskToRows(rows []endpointListRow, summaries map[string]inventory.EndpointInventorySummary, items []inventory.AssetRiskSummary) {
	byAsset := make(map[string]inventory.AssetRiskSummary, len(items))
	for _, item := range items {
		byAsset[item.AssetID] = item
	}
	for i := range rows {
		summary, ok := summaries[rows[i].ID]
		if !ok {
			continue
		}
		seen := make(map[string]bool)
		risk := make([]inventory.AssetRiskSummary, 0, len(summary.Assets))
		for _, asset := range summary.Assets {
			if !assetCarriesRisk(asset.AssetType) || seen[asset.AssetID] {
				continue
			}
			seen[asset.AssetID] = true
			if item, ok := byAsset[asset.AssetID]; ok {
				risk = append(risk, item)
			}
		}
		if len(risk) > 0 {
			rows[i].Risk = risk
		}
	}
}
