package httptransport

import (
	"errors"
	"net/http"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

func (s *server) handleListEndpoints(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	filter := inventory.EndpointFilter{
		Status:  inventory.EndpointStatus(r.URL.Query().Get("status")),
		GroupID: r.URL.Query().Get("group_id"),
	}
	endpoints, next, err := s.inventory.ListEndpoints(r.Context(), p.User.OrganizationID, r.URL.Query().Get("cursor"), parseLimit(r), filter)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询端点失败")
		return
	}
	if endpoints == nil {
		endpoints = []inventory.Endpoint{}
	}
	writeList(w, endpoints, next)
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
