package httptransport

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

const (
	maxDepartmentNameLength = 64
	maxOwnerNameLength      = 64
	maxOwnerAccountLength   = 64
	maxBulkEndpoints        = 200
)

// departmentStore resolves the optional DepartmentStore port. Fakes that only
// embed inventory.Store keep compiling and get 501 instead of a panic.
func (s *server) departmentStore() (inventory.DepartmentStore, bool) {
	store, ok := s.inventory.(inventory.DepartmentStore)
	return store, ok
}

// writeDepartmentError maps inventory department errors to the stable API
// error codes in the OpenAPI contract. ErrNotFound is treated as a missing
// department because it is only returned from department-scoped operations.
func writeDepartmentError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, inventory.ErrDepartmentNameConflict):
		writeError(w, r, http.StatusConflict, "department_name_conflict", "同级已存在同名部门")
	case errors.Is(err, inventory.ErrDepartmentCycle):
		writeError(w, r, http.StatusBadRequest, "department_cycle", "不能把部门移动到自身或其后代")
	case errors.Is(err, inventory.ErrDepartmentDepthExceeded):
		writeError(w, r, http.StatusBadRequest, "department_depth_exceeded", "部门层级不能超过 8 层")
	case errors.Is(err, inventory.ErrDepartmentHasChildren):
		writeError(w, r, http.StatusConflict, "department_has_children", "请先移动或删除子部门")
	case errors.Is(err, inventory.ErrDepartmentNoParent):
		writeError(w, r, http.StatusBadRequest, "department_no_parent", "根部门没有可迁移的上级部门")
	case errors.Is(err, inventory.ErrDepartmentDeleteStrategyRequired):
		writeError(w, r, http.StatusBadRequest, "department_delete_strategy_required", "部门下仍有终端，必须选择迁移或置为未归属")
	case errors.Is(err, inventory.ErrDepartmentNotFound), errors.Is(err, inventory.ErrNotFound):
		writeError(w, r, http.StatusNotFound, "department_not_found", "部门不存在")
	case errors.Is(err, inventory.ErrDepartmentConflict):
		writeError(w, r, http.StatusConflict, "department_conflict", "部门已被其他操作修改，请刷新后重试")
	case errors.Is(err, inventory.ErrTooManyEndpoints):
		writeError(w, r, http.StatusBadRequest, "too_many_endpoints", "单次最多处理 200 台终端")
	default:
		writeError(w, r, http.StatusInternalServerError, "internal_error", "部门操作失败")
	}
}

func (s *server) handleListDepartments(w http.ResponseWriter, r *http.Request) {
	store, ok := s.departmentStore()
	if !ok {
		writeError(w, r, http.StatusNotImplemented, "not_implemented", "部门功能未启用")
		return
	}
	p, _ := principalFrom(r.Context())
	items, unassigned, err := store.ListDepartments(r.Context(), p.User.OrganizationID, r.URL.Query().Get("q"))
	if err != nil {
		if errors.Is(err, inventory.ErrDepartmentCycle) || errors.Is(err, inventory.ErrDepartmentDepthExceeded) {
			writeDepartmentError(w, r, err)
			return
		}
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询部门失败")
		return
	}
	if items == nil {
		items = []inventory.Department{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items":                     items,
		"unassigned_endpoint_count": unassigned,
	})
}

func (s *server) handleGetDepartment(w http.ResponseWriter, r *http.Request) {
	store, ok := s.departmentStore()
	if !ok {
		writeError(w, r, http.StatusNotImplemented, "not_implemented", "部门功能未启用")
		return
	}
	p, _ := principalFrom(r.Context())
	dept, err := store.GetDepartment(r.Context(), p.User.OrganizationID, r.PathValue("id"))
	if err != nil {
		writeDepartmentError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, dept)
}

type departmentCreateRequest struct {
	Name     string            `json:"name"`
	ParentID *string           `json:"parent_id"`
	Labels   map[string]string `json:"labels"`
}

func (s *server) handleCreateDepartment(w http.ResponseWriter, r *http.Request) {
	store, ok := s.departmentStore()
	if !ok {
		writeError(w, r, http.StatusNotImplemented, "not_implemented", "部门功能未启用")
		return
	}
	var req departmentCreateRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "请求体不是有效 JSON")
		return
	}
	name, ok := validateDepartmentName(w, r, req.Name)
	if !ok {
		return
	}
	if req.ParentID != nil && strings.TrimSpace(*req.ParentID) == "" {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "parent_id 不能为空字符串")
		return
	}
	p, _ := principalFrom(r.Context())
	dept, err := store.CreateDepartment(r.Context(), p.User.OrganizationID, inventory.DepartmentCreate{
		Name:     name,
		ParentID: req.ParentID,
		Labels:   req.Labels,
	})
	if err != nil {
		writeDepartmentError(w, r, err)
		return
	}
	s.recordAudit(r, "department.create", "department", dept.ID, "success", map[string]any{
		"name":      dept.Name,
		"parent_id": dept.ParentID,
		"path":      dept.Path,
	})
	writeJSON(w, http.StatusCreated, dept)
}

type departmentUpdateRequest struct {
	Name     *string           `json:"name"`
	ParentID json.RawMessage   `json:"parent_id"`
	Labels   map[string]string `json:"labels"`
}

func (s *server) handleUpdateDepartment(w http.ResponseWriter, r *http.Request) {
	store, ok := s.departmentStore()
	if !ok {
		writeError(w, r, http.StatusNotImplemented, "not_implemented", "部门功能未启用")
		return
	}
	var req departmentUpdateRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "请求体不是有效 JSON")
		return
	}

	update := inventory.DepartmentUpdate{}
	provided := false
	if req.Name != nil {
		name, ok := validateDepartmentName(w, r, *req.Name)
		if !ok {
			return
		}
		update.Name = &name
		provided = true
	}
	if len(req.ParentID) > 0 {
		provided = true
		update.ParentIDSet = true
		if string(req.ParentID) == "null" {
			update.ParentID = nil
		} else {
			var parentID string
			if err := json.Unmarshal(req.ParentID, &parentID); err != nil {
				writeError(w, r, http.StatusBadRequest, "invalid_request", "parent_id 必须是字符串或 null")
				return
			}
			parentID = strings.TrimSpace(parentID)
			if parentID == "" {
				writeError(w, r, http.StatusBadRequest, "invalid_request", "parent_id 不能为空字符串")
				return
			}
			update.ParentID = &parentID
		}
	}
	if req.Labels != nil {
		update.Labels = req.Labels
		provided = true
	}
	if !provided {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "至少提供一个字段")
		return
	}

	p, _ := principalFrom(r.Context())
	deptID := r.PathValue("id")
	before, err := store.GetDepartment(r.Context(), p.User.OrganizationID, deptID)
	if err != nil {
		writeDepartmentError(w, r, err)
		return
	}
	after, err := store.UpdateDepartment(r.Context(), p.User.OrganizationID, deptID, update)
	if err != nil {
		writeDepartmentError(w, r, err)
		return
	}

	if update.ParentIDSet && !stringPointerEqual(before.ParentID, after.ParentID) {
		s.recordAudit(r, "department.move", "department", after.ID, "success", map[string]any{
			"from_parent_id": before.ParentID,
			"to_parent_id":   after.ParentID,
			"from_path":      before.Path,
			"to_path":        after.Path,
		})
	}
	if update.Name != nil || update.Labels != nil {
		s.recordAudit(r, "department.update", "department", after.ID, "success", map[string]any{
			"name_before": before.Name,
			"name_after":  after.Name,
			"path":        after.Path,
		})
	}
	writeJSON(w, http.StatusOK, after)
}

type departmentDeleteRequest struct {
	Strategy string `json:"strategy"`
}

func (s *server) handleDeleteDepartment(w http.ResponseWriter, r *http.Request) {
	store, ok := s.departmentStore()
	if !ok {
		writeError(w, r, http.StatusNotImplemented, "not_implemented", "部门功能未启用")
		return
	}
	var req departmentDeleteRequest
	if err := decodeJSON(w, r, &req); err != nil && !errors.Is(err, io.EOF) {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "请求体不是有效 JSON")
		return
	}
	p, _ := principalFrom(r.Context())
	deptID := r.PathValue("id")
	result, err := store.DeleteDepartment(r.Context(), p.User.OrganizationID, deptID,
		inventory.DepartmentDeleteStrategy(req.Strategy))
	if err != nil {
		writeDepartmentError(w, r, err)
		return
	}
	s.recordAudit(r, "department.delete", "department", deptID, "success", map[string]any{
		"path":           result.Department.Path,
		"strategy":       result.Strategy,
		"affected_count": result.AffectedCount,
	})
	w.WriteHeader(http.StatusNoContent)
}

func validateDepartmentName(w http.ResponseWriter, r *http.Request, raw string) (string, bool) {
	name := strings.TrimSpace(raw)
	if name == "" || utf8.RuneCountInString(name) > maxDepartmentNameLength {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "部门名称长度需为 1-64 个字符")
		return "", false
	}
	return name, true
}

func stringPointerEqual(a, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}
