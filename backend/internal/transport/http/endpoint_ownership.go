package httptransport

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

// endpointUpdateRequest uses RawMessage for department_id so an omitted field
// (leave unchanged) is distinguishable from an explicit null (unassign).
type endpointUpdateRequest struct {
	DepartmentID json.RawMessage `json:"department_id"`
	OwnerName    *string         `json:"owner_name"`
	OwnerAccount *string         `json:"owner_account"`
}

// decorateEndpointsDepartment fills Endpoint.Department from the organization
// directory in one lookup. Missing departments stay nil; they are never
// synthesized from the raw group_id.
func (s *server) decorateEndpointsDepartment(ctx context.Context, orgID string, endpoints []inventory.Endpoint) error {
	store, ok := s.departmentStore()
	if !ok {
		return nil
	}
	items, _, err := store.ListDepartments(ctx, orgID, "")
	if err != nil {
		return err
	}
	byID := make(map[string]inventory.DepartmentRef, len(items))
	for _, d := range items {
		byID[d.ID] = inventory.DepartmentRef{ID: d.ID, Name: d.Name, Path: d.Path}
	}
	for i := range endpoints {
		if endpoints[i].GroupID == nil {
			continue
		}
		if ref, found := byID[*endpoints[i].GroupID]; found {
			copied := ref
			endpoints[i].Department = &copied
		}
	}
	return nil
}

func (s *server) decorateEndpointDepartment(ctx context.Context, orgID string, endpoint inventory.Endpoint) (inventory.Endpoint, error) {
	items := []inventory.Endpoint{endpoint}
	if err := s.decorateEndpointsDepartment(ctx, orgID, items); err != nil {
		return endpoint, err
	}
	return items[0], nil
}

func parseDepartmentIDRaw(w http.ResponseWriter, r *http.Request, raw json.RawMessage) (*string, bool, bool) {
	if len(raw) == 0 {
		return nil, false, true
	}
	if string(raw) == "null" {
		return nil, true, true
	}
	var id string
	if err := json.Unmarshal(raw, &id); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "department_id 必须是字符串或 null")
		return nil, false, false
	}
	id = strings.TrimSpace(id)
	if id == "" {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "department_id 不能为空字符串")
		return nil, false, false
	}
	return &id, true, true
}

// validateOwnerFields trims and bounds the employee name/account. An empty
// name clears both values, so a non-empty account without a name is invalid.
func validateOwnerFields(w http.ResponseWriter, r *http.Request, name, account string) (string, string, bool) {
	name = strings.TrimSpace(name)
	account = strings.TrimSpace(account)
	if name == "" {
		if account != "" {
			writeError(w, r, http.StatusBadRequest, "invalid_request", "清空用户名时账号也必须为空")
			return "", "", false
		}
		return "", "", true
	}
	if utf8.RuneCountInString(name) > maxOwnerNameLength {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "用户名长度不能超过 64 个字符")
		return "", "", false
	}
	if utf8.RuneCountInString(account) > maxOwnerAccountLength {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "账号/工号长度不能超过 64 个字符")
		return "", "", false
	}
	return name, account, true
}

func (s *server) handleUpdateEndpoint(w http.ResponseWriter, r *http.Request) {
	store, ok := s.departmentStore()
	if !ok {
		writeError(w, r, http.StatusNotImplemented, "not_implemented", "终端归属功能未启用")
		return
	}
	var req endpointUpdateRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "请求体不是有效 JSON")
		return
	}
	departmentID, departmentSet, ok := parseDepartmentIDRaw(w, r, req.DepartmentID)
	if !ok {
		return
	}
	ownerSet := req.OwnerName != nil || req.OwnerAccount != nil
	if !departmentSet && !ownerSet {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "至少提供一个字段")
		return
	}

	p, _ := principalFrom(r.Context())
	endpointID := r.PathValue("id")
	before, err := s.inventory.GetEndpoint(r.Context(), p.User.OrganizationID, endpointID)
	if err != nil {
		if errors.Is(err, inventory.ErrNotFound) {
			writeError(w, r, http.StatusNotFound, "endpoint_not_found", "端点不存在")
			return
		}
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询端点失败")
		return
	}

	oldName, oldAccount := "", ""
	if before.Owner != nil {
		oldName, oldAccount = before.Owner.Name, before.Owner.Account
	}
	newName, newAccount := oldName, oldAccount
	if req.OwnerName != nil {
		newName = *req.OwnerName
		// Clearing the name clears the account unless the request explicitly
		// supplies a new account (which validation then rejects).
		if strings.TrimSpace(newName) == "" {
			newAccount = ""
		}
	}
	if req.OwnerAccount != nil {
		newAccount = *req.OwnerAccount
	}
	// Validate the owner before mutating anything so a client error cannot
	// leave the department changed while the owner update is rejected.
	if ownerSet {
		var valid bool
		newName, newAccount, valid = validateOwnerFields(w, r, newName, newAccount)
		if !valid {
			return
		}
	}

	if departmentSet {
		if err := store.AssignEndpointDepartment(r.Context(), p.User.OrganizationID, endpointID, departmentID); err != nil {
			switch {
			case errors.Is(err, inventory.ErrDepartmentNotFound):
				writeError(w, r, http.StatusNotFound, "department_not_found", "部门不存在")
			case errors.Is(err, inventory.ErrNotFound):
				writeError(w, r, http.StatusNotFound, "endpoint_not_found", "端点不存在")
			default:
				writeError(w, r, http.StatusInternalServerError, "internal_error", "更新终端部门失败")
			}
			return
		}
	}

	if ownerSet {
		if err := store.AssignEndpointOwner(r.Context(), p.User.OrganizationID, endpointID,
			inventory.EndpointOwner{Name: newName, Account: newAccount}); err != nil {
			if errors.Is(err, inventory.ErrNotFound) {
				writeError(w, r, http.StatusNotFound, "endpoint_not_found", "端点不存在")
				return
			}
			writeError(w, r, http.StatusInternalServerError, "internal_error", "更新终端用户名失败")
			return
		}
	}

	after, err := s.inventory.GetEndpoint(r.Context(), p.User.OrganizationID, endpointID)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询端点失败")
		return
	}
	after, err = s.decorateEndpointDepartment(r.Context(), p.User.OrganizationID, after)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询部门失败")
		return
	}

	if departmentSet {
		action := "endpoint.department.unassign"
		diff := map[string]any{"from_department_id": before.GroupID}
		if departmentID != nil {
			action = "endpoint.department.assign"
			diff["to_department_id"] = *departmentID
		}
		if after.Department != nil {
			diff["to_path"] = after.Department.Path
		}
		s.recordAudit(r, action, "endpoint", endpointID, "success", diff)
	}
	if ownerSet {
		action := "endpoint.owner.assign"
		if newName == "" {
			action = "endpoint.owner.unassign"
		}
		s.recordAudit(r, action, "endpoint", endpointID, "success", map[string]any{
			"from_name":    oldName,
			"from_account": oldAccount,
			"to_name":      newName,
			"to_account":   newAccount,
		})
	}
	writeJSON(w, http.StatusOK, after)
}

type departmentAssignmentRequest struct {
	EndpointIDs  []string        `json:"endpoint_ids"`
	DepartmentID json.RawMessage `json:"department_id"`
}

func (s *server) handleBulkAssignDepartments(w http.ResponseWriter, r *http.Request) {
	store, ok := s.departmentStore()
	if !ok {
		writeError(w, r, http.StatusNotImplemented, "not_implemented", "终端归属功能未启用")
		return
	}
	var req departmentAssignmentRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "请求体不是有效 JSON")
		return
	}
	if len(req.EndpointIDs) == 0 {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "endpoint_ids 不能为空")
		return
	}
	if len(req.EndpointIDs) > maxBulkEndpoints {
		writeError(w, r, http.StatusBadRequest, "too_many_endpoints", "单次最多处理 200 台终端")
		return
	}
	departmentID, _, ok := parseDepartmentIDRaw(w, r, req.DepartmentID)
	if !ok {
		return
	}
	if len(req.DepartmentID) == 0 {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "缺少 department_id（可为 null）")
		return
	}

	p, _ := principalFrom(r.Context())
	updated, failed, err := store.BulkAssignEndpointDepartment(r.Context(), p.User.OrganizationID, req.EndpointIDs, departmentID)
	if err != nil {
		switch {
		case errors.Is(err, inventory.ErrDepartmentNotFound):
			writeError(w, r, http.StatusNotFound, "department_not_found", "部门不存在")
		case errors.Is(err, inventory.ErrTooManyEndpoints):
			writeError(w, r, http.StatusBadRequest, "too_many_endpoints", "单次最多处理 200 台终端")
		default:
			writeError(w, r, http.StatusInternalServerError, "internal_error", "批量指派部门失败")
		}
		return
	}

	targetPath := any(nil)
	if departmentID != nil {
		if dept, err := store.GetDepartment(r.Context(), p.User.OrganizationID, *departmentID); err == nil {
			targetPath = dept.Path
		}
	}
	batchID := requestIDFrom(r.Context())
	failedIDs := make(map[string]struct{}, len(failed))
	for _, f := range failed {
		failedIDs[f.EndpointID] = struct{}{}
	}
	for _, endpointID := range req.EndpointIDs {
		if _, wasFailed := failedIDs[endpointID]; wasFailed {
			continue
		}
		action := "endpoint.department.unassign"
		diff := map[string]any{"batch_id": batchID}
		if departmentID != nil {
			action = "endpoint.department.assign"
			diff["to_department_id"] = *departmentID
			diff["to_path"] = targetPath
		}
		s.recordAudit(r, action, "endpoint", endpointID, "success", diff)
	}
	writeAssignmentResult(w, updated, failed)
}

type ownerAssignmentRequest struct {
	EndpointIDs  []string `json:"endpoint_ids"`
	OwnerName    string   `json:"owner_name"`
	OwnerAccount string   `json:"owner_account"`
}

func (s *server) handleBulkAssignOwners(w http.ResponseWriter, r *http.Request) {
	store, ok := s.departmentStore()
	if !ok {
		writeError(w, r, http.StatusNotImplemented, "not_implemented", "终端归属功能未启用")
		return
	}
	var req ownerAssignmentRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "请求体不是有效 JSON")
		return
	}
	if len(req.EndpointIDs) == 0 {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "endpoint_ids 不能为空")
		return
	}
	if len(req.EndpointIDs) > maxBulkEndpoints {
		writeError(w, r, http.StatusBadRequest, "too_many_endpoints", "单次最多处理 200 台终端")
		return
	}
	name, account, ok := validateOwnerFields(w, r, req.OwnerName, req.OwnerAccount)
	if !ok {
		return
	}

	p, _ := principalFrom(r.Context())
	updated, failed, err := store.BulkAssignEndpointOwner(r.Context(), p.User.OrganizationID, req.EndpointIDs,
		inventory.EndpointOwner{Name: name, Account: account})
	if err != nil {
		if errors.Is(err, inventory.ErrTooManyEndpoints) {
			writeError(w, r, http.StatusBadRequest, "too_many_endpoints", "单次最多处理 200 台终端")
			return
		}
		writeError(w, r, http.StatusInternalServerError, "internal_error", "批量设置用户名失败")
		return
	}

	batchID := requestIDFrom(r.Context())
	action := "endpoint.owner.assign"
	if name == "" {
		action = "endpoint.owner.unassign"
	}
	failedIDs := make(map[string]struct{}, len(failed))
	for _, f := range failed {
		failedIDs[f.EndpointID] = struct{}{}
	}
	for _, endpointID := range req.EndpointIDs {
		if _, wasFailed := failedIDs[endpointID]; wasFailed {
			continue
		}
		s.recordAudit(r, action, "endpoint", endpointID, "success", map[string]any{
			"batch_id":   batchID,
			"to_name":    name,
			"to_account": account,
		})
	}
	writeAssignmentResult(w, updated, failed)
}

func writeAssignmentResult(w http.ResponseWriter, updated int, failed []inventory.AssignmentFailure) {
	if failed == nil {
		failed = []inventory.AssignmentFailure{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"updated": updated,
		"failed":  failed,
	})
}
