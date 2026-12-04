package httptransport

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/productversion"
	"github.com/UzJu/Axivow/backend/internal/runtime"
)

func (s *server) handleListEndpoints(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	q := r.URL.Query()
	filter := inventory.EndpointFilter{
		Status:       inventory.EndpointStatus(q.Get("status")),
		GroupID:      q.Get("group_id"),
		OS:           strings.TrimSpace(q.Get("os")),
		AgentProduct: strings.TrimSpace(q.Get("agent_product")),
		Query:        strings.TrimSpace(q.Get("q")),
	}
	endpoints, next, err := s.inventory.ListEndpoints(r.Context(), p.User.OrganizationID, q.Get("cursor"), parseLimit(r), filter)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询端点失败")
		return
	}
	total, err := s.inventory.CountEndpoints(r.Context(), p.User.OrganizationID, filter)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "统计端点失败")
		return
	}
	if endpoints == nil {
		endpoints = []inventory.Endpoint{}
	}
	writeListWithTotal(w, endpoints, next, total)
}

func (s *server) handleGetEndpoint(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	endpoint, err := s.inventory.GetEndpoint(r.Context(), p.User.OrganizationID, r.PathValue("id"))
	if err != nil {
		if errors.Is(err, inventory.ErrNotFound) {
			writeError(w, r, http.StatusNotFound, "not_found", "端点不存在")
			return
		}
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询端点失败")
		return
	}
	writeJSON(w, http.StatusOK, endpoint)
}

// handleGetEndpointInventory returns one endpoint plus everything observed on
// that host: successfully identified assets, coverage gaps (not_found/
// unsupported/permission_denied/removed observations), per-product counts and
// recent OS probe evidence. The console uses it for the endpoint detail drawer
// ("这台主机上有哪些东西"). Only assets belongs in the asset list; coverage is
// displayed separately so unreadable or vanished scopes are not mistaken for
// identified assets. An optional agent_product query parameter narrows assets
// and coverage to one AI product.
func (s *server) handleGetEndpointInventory(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	endpointID := r.PathValue("id")
	agentProduct := r.URL.Query().Get("agent_product")
	endpoint, err := s.inventory.GetEndpoint(r.Context(), p.User.OrganizationID, endpointID)
	if err != nil {
		if errors.Is(err, inventory.ErrNotFound) {
			writeError(w, r, http.StatusNotFound, "not_found", "端点不存在")
			return
		}
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询端点失败")
		return
	}
	assets := []inventory.EndpointAsset{}
	coverage := []inventory.EndpointAsset{}
	products := []inventory.EndpointProduct{}
	if s.assets != nil {
		if assets, err = s.assets.EndpointAssets(r.Context(), p.User.OrganizationID, endpointID, agentProduct); err != nil {
			writeError(w, r, http.StatusInternalServerError, "internal_error", "查询端点资产失败")
			return
		}
		if assets == nil {
			assets = []inventory.EndpointAsset{}
		}
		if coverage, err = s.assets.EndpointCoverage(r.Context(), p.User.OrganizationID, endpointID, agentProduct); err != nil {
			writeError(w, r, http.StatusInternalServerError, "internal_error", "查询端点覆盖缺口失败")
			return
		}
		if coverage == nil {
			coverage = []inventory.EndpointAsset{}
		}
		if products, err = s.assets.EndpointProducts(r.Context(), p.User.OrganizationID, endpointID); err != nil {
			writeError(w, r, http.StatusInternalServerError, "internal_error", "查询端点产品摘要失败")
			return
		}
		if products == nil {
			products = []inventory.EndpointProduct{}
		}
	}
	inventory.ResolveModelEndpointAddresses(assets)
	inventory.AssignModelEndpointIdentities(assets)
	for i := range assets {
		if assets[i].AssetType == inventory.AssetTypeModelEndpoint {
			assets[i].AddressClass = inventory.ClassifyEndpointMetadata(assets[i].Metadata)
		}
	}
	probes := []runtime.StoredEvent{}
	if s.runtime != nil && r.URL.Query().Get("include_probes") != "false" {
		if probes, err = s.runtime.EndpointEvents(r.Context(), p.User.OrganizationID, endpointID, "AxivowOSProbe", 200); err != nil {
			writeError(w, r, http.StatusInternalServerError, "internal_error", "查询端点进程证据失败")
			return
		}
		if probes == nil {
			probes = []runtime.StoredEvent{}
		}
		// 端点证据不属于敏感事件接口；统一按非敏感投影，确保即使事件里误带
		// DLP 原文样本也不会经此接口泄露。
		probes = runtime.ProjectEvents(probes, false)
	}
	discoveryScopes := []inventory.DiscoveryScope{}
	if store, ok := s.assets.(inventory.DiscoveryScopeStore); ok {
		if discoveryScopes, err = store.ListDiscoveryScopes(r.Context(), p.User.OrganizationID, endpointID); err != nil {
			writeError(w, r, http.StatusInternalServerError, "internal_error", "查询发现范围失败")
			return
		}
		if discoveryScopes == nil {
			discoveryScopes = []inventory.DiscoveryScope{}
		}
	}
	payload := map[string]any{
		"endpoint":         endpoint,
		"assets":           assets,
		"coverage":         coverage,
		"products":         products,
		"probes":           probes,
		"discovery_scopes": discoveryScopes,
	}
	if r.URL.Query().Get("include_versions") == "true" {
		versions, status := s.endpointProductVersions(r, p.User.OrganizationID, endpointID)
		payload["runtime_versions"] = versions
		payload["runtime_versions_status"] = status
		payload["install_versions"] = inventory.InstallationObservations(assets, endpoint.OS == "windows")
		observed := make(map[string]bool, len(products))
		for _, product := range products {
			observed[product.AgentProduct] = true
		}
		for _, version := range versions {
			observed[version.Product] = true
		}
		channels := []productversion.Channel{}
		if s.productVersions != nil {
			channels = s.productVersions.Channels(r.Context(), endpoint.OS, endpoint.Architecture, observed)
		}
		payload["channel_versions"] = channels
	}
	writeJSON(w, http.StatusOK, payload)
}

func (s *server) endpointProductVersions(r *http.Request, orgID, endpointID string) ([]productversion.Observation, string) {
	store, ok := s.runtime.(productversion.Store)
	if !ok {
		return []productversion.Observation{}, "unavailable"
	}
	rows, err := store.EndpointProductVersions(r.Context(), orgID, endpointID, time.Now().UTC().Add(-7*24*time.Hour))
	if err != nil {
		s.logger.Warn("query endpoint runtime versions", "error", err)
		return []productversion.Observation{}, "unavailable"
	}
	if rows == nil {
		rows = []productversion.Observation{}
	}
	return rows, "observed"
}

func (s *server) handleListEndpointGroups(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	groups, next, err := s.inventory.ListEndpointGroups(r.Context(), p.User.OrganizationID, r.URL.Query().Get("cursor"), parseLimit(r))
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询设备组失败")
		return
	}
	if groups == nil {
		groups = []inventory.EndpointGroup{}
	}
	writeList(w, groups, next)
}

func (s *server) handleCreateEndpointGroup(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	var req inventory.EndpointGroupCreate
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "请求体不是有效 JSON")
		return
	}
	if req.Name == "" {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "缺少设备组名")
		return
	}
	group, err := s.inventory.CreateEndpointGroup(r.Context(), p.User.OrganizationID, req)
	if err != nil {
		writeError(w, r, http.StatusConflict, "group_exists", err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, group)
}

func (s *server) handleUpdateEndpointGroup(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	var req inventory.EndpointGroupCreate
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "请求体不是有效 JSON")
		return
	}
	if req.Name == "" {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "缺少设备组名")
		return
	}
	group, err := s.inventory.UpdateEndpointGroup(r.Context(), p.User.OrganizationID, r.PathValue("id"), req)
	if err != nil {
		if errors.Is(err, inventory.ErrNotFound) {
			writeError(w, r, http.StatusNotFound, "not_found", "设备组不存在")
			return
		}
		writeError(w, r, http.StatusConflict, "group_exists", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, group)
}
