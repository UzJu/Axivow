package httptransport

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/productversion"
	"github.com/UzJu/Axivow/backend/internal/runtime"
)

func (s *server) handleListEndpoints(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	q := r.URL.Query()
	unassigned := q.Get("unassigned") == "true"
	departmentID := strings.TrimSpace(q.Get("department_id"))
	if departmentID != "" && unassigned {
		writeError(w, r, http.StatusBadRequest, "invalid_filter", "department_id 与 unassigned 不能同时使用")
		return
	}
	filter := inventory.EndpointFilter{
		Status:             inventory.EndpointStatus(q.Get("status")),
		GroupID:            q.Get("group_id"),
		OS:                 strings.TrimSpace(q.Get("os")),
		AgentProduct:       strings.TrimSpace(q.Get("agent_product")),
		Query:              strings.TrimSpace(q.Get("q")),
		DepartmentID:       departmentID,
		IncludeDescendants: q.Get("include_descendants") == "true",
		Unassigned:         unassigned,
	}
	endpoints, next, err := s.listEndpointRows(r.Context(), p.User.OrganizationID, q.Get("cursor"), parseLimit(r), filter,
		q.Get("include_capabilities") == "true")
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
	if err := s.decorateEndpointsDepartment(r.Context(), p.User.OrganizationID, endpoints); err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询部门失败")
		return
	}
	s.writeEndpointList(w, r, p, endpoints, next, total,
		q.Get("include_inventory") == "true", q.Get("include_risk") == "true")
}

// listEndpointRows loads the console endpoint list. The capability matrix is
// excluded by default: it is tens of kilobytes per endpoint and no list column
// uses it. Callers that render capability state (runtime trace views) opt in
// with include_capabilities=true. The summary path also avoids loading and
// parsing the stored matrix per row.
func (s *server) listEndpointRows(ctx context.Context, orgID, cursor string, limit int, filter inventory.EndpointFilter, includeCapabilities bool) ([]inventory.Endpoint, string, error) {
	if includeCapabilities {
		return s.inventory.ListEndpoints(ctx, orgID, cursor, limit, filter)
	}
	if lister, ok := s.inventory.(inventory.EndpointSummaryStore); ok {
		return lister.ListEndpointSummaries(ctx, orgID, cursor, limit, filter)
	}
	// Test fakes and older stores only implement ListEndpoints; trim the
	// matrix before it is serialized.
	items, next, err := s.inventory.ListEndpoints(ctx, orgID, cursor, limit, filter)
	if err != nil {
		return nil, "", err
	}
	for i := range items {
		items[i].Capabilities = nil
	}
	return items, next, nil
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
	endpoint, err = s.decorateEndpointDepartment(r.Context(), p.User.OrganizationID, endpoint)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询部门失败")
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
	if endpoint, err = s.decorateEndpointDepartment(r.Context(), p.User.OrganizationID, endpoint); err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询部门失败")
		return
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
		window, status := s.endpointProductVersions(r, p.User.OrganizationID, endpointID)
		var verifyNative func(string, string, int64) bool
		if catalog, ok := s.productVersions.(interface {
			VerifyClaudeNative(context.Context, string, string, string, string, int64) bool
		}); ok && (endpoint.OS == "linux" || endpoint.OS == "darwin") {
			ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
			defer cancel()
			verifyNative = func(version, digest string, size int64) bool {
				return ctx.Err() == nil && catalog.VerifyClaudeNative(ctx, endpoint.OS, endpoint.Architecture, version, digest, size)
			}
		}
		for i := range window.Rows {
			window.Rows[i].VerifyLaunch(endpoint.OS, verifyNative)
		}
		payload["runtime_versions"] = window.Rows
		if window.Size > 0 {
			payload["runtime_versions_page"] = window
		}
		payload["runtime_versions_status"] = status
		payload["install_versions"] = inventory.VerifiedInstallationObservations(assets, endpoint.OS == "windows", verifyNative)
		observed := make(map[string]bool, len(products))
		for _, product := range products {
			observed[product.AgentProduct] = true
		}
		for _, product := range window.Products {
			observed[product] = true
		}
		channels := []productversion.Channel{}
		if s.productVersions != nil {
			channels = s.productVersions.Channels(r.Context(), endpoint.OS, endpoint.Architecture, observed)
		}
		payload["channel_versions"] = channels
	}
	writeJSON(w, http.StatusOK, payload)
}

const runtimeVersionsPageSize = 100

type runtimeVersionWindow struct {
	productversion.Page `json:"-"`
	Number              int64     `json:"number"`
	Size                int       `json:"size"`
	Total               int64     `json:"total"`
	Until               time.Time `json:"until"`
}

func (s *server) endpointProductVersions(r *http.Request, orgID, endpointID string) (runtimeVersionWindow, string) {
	window := runtimeVersionWindow{Page: productversion.Page{Rows: []productversion.Observation{}}}
	now := time.Now().UTC()
	query := r.URL.Query()
	if index, err := strconv.ParseInt(query.Get("runtime_versions_page"), 10, 32); err == nil && index > 0 {
		if store, ok := s.runtime.(productversion.PagedStore); ok {
			window.Number, window.Size, window.Until = index, runtimeVersionsPageSize, now
			if until, err := time.Parse(time.RFC3339Nano, query.Get("runtime_versions_until")); err == nil && !until.After(now) && until.After(now.Add(-24*time.Hour)) {
				window.Until = until.UTC()
			}
			page, err := store.EndpointProductVersionsPage(r.Context(), orgID, endpointID, window.Until.Add(-7*24*time.Hour), window.Until, window.Size, (index-1)*int64(window.Size))
			if err != nil {
				s.logger.Warn("query endpoint runtime version page", "error", err)
				return window, "unavailable"
			}
			window.Page, window.Total = page, page.Total
			return window, "observed"
		}
	}
	store, ok := s.runtime.(productversion.Store)
	if !ok {
		return window, "unavailable"
	}
	rows, err := store.EndpointProductVersions(r.Context(), orgID, endpointID, now.Add(-7*24*time.Hour))
	if err != nil {
		s.logger.Warn("query endpoint runtime versions", "error", err)
		return window, "unavailable"
	}
	if rows != nil {
		window.Rows = rows
	}
	for _, row := range window.Rows {
		window.Products = append(window.Products, row.Product)
	}
	return window, "observed"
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
