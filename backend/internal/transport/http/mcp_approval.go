package httptransport

import (
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

type runtimeToolDefinitionListResponse struct {
	Items  []inventory.RuntimeToolDefinition `json:"items"`
	Total  int64                             `json:"total"`
	Limit  int                               `json:"limit"`
	Offset int                               `json:"offset"`
}

type mcpHashApprovalRequest struct {
	AssetID  string `json:"asset_id"`
	HashKind string `json:"hash_kind"`
	Hash     string `json:"hash"`
	Note     string `json:"note"`
}

func (s *server) runtimeToolStore() (inventory.RuntimeToolStore, bool) {
	store, ok := s.assets.(inventory.RuntimeToolStore)
	return store, ok
}

func runtimeToolFilterFromQuery(r *http.Request) (inventory.RuntimeToolFilter, error) {
	q := r.URL.Query()
	filter := inventory.RuntimeToolFilter{
		Server: strings.TrimSpace(q.Get("server")),
		Tool:   strings.TrimSpace(q.Get("tool")),
		Scope:  strings.TrimSpace(q.Get("scope")),
		Status: strings.TrimSpace(q.Get("status")),
	}
	if filter.Status != "" && !inventory.ValidMCPToolApprovalStatus(filter.Status) {
		return filter, errors.New("status 需要为 approved、unapproved、drift 或 unknown")
	}
	return filter, nil
}

// handleListRuntimeToolDefinitions returns the derived per-tool definition
// snapshot with its hash approval state. It refreshes the snapshot first so a
// newly observed hash is classified before it is shown; the refresh only writes
// hashes and bounded metadata.
func (s *server) handleListRuntimeToolDefinitions(w http.ResponseWriter, r *http.Request) {
	store, ok := s.runtimeToolStore()
	if !ok {
		writeError(w, r, http.StatusNotImplemented, "not_implemented", "MCP 工具定义审批暂不可用")
		return
	}
	p, _ := principalFrom(r.Context())
	filter, err := runtimeToolFilterFromQuery(r)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_filter", err.Error())
		return
	}
	limit := queryInt(r, "limit", 50, 200)
	offset := queryInt(r, "offset", 0, 0)
	if _, err := store.RefreshRuntimeToolDefinitions(r.Context(), p.User.OrganizationID); err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "刷新 MCP 工具定义失败")
		return
	}
	items, total, err := store.ListRuntimeToolDefinitions(r.Context(), p.User.OrganizationID, filter, limit, offset)
	if err != nil {
		if errors.Is(err, inventory.ErrInvalidFilter) {
			writeError(w, r, http.StatusBadRequest, "invalid_filter", "筛选条件无效")
			return
		}
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询 MCP 工具定义失败")
		return
	}
	if items == nil {
		items = []inventory.RuntimeToolDefinition{}
	}
	writeJSON(w, http.StatusOK, runtimeToolDefinitionListResponse{Items: items, Total: total, Limit: limit, Offset: offset})
}

// handleApproveMCPToolHash approves one exact definition hash. The approval is
// bound to (asset, hash_kind, hash), so a later hash needs its own approval.
func (s *server) handleApproveMCPToolHash(w http.ResponseWriter, r *http.Request) {
	s.handleHashApprovalWrite(w, r, true)
}

// handleRevokeMCPToolHash withdraws one hash approval.
func (s *server) handleRevokeMCPToolHash(w http.ResponseWriter, r *http.Request) {
	s.handleHashApprovalWrite(w, r, false)
}

func (s *server) handleHashApprovalWrite(w http.ResponseWriter, r *http.Request, approve bool) {
	store, ok := s.runtimeToolStore()
	if !ok {
		writeError(w, r, http.StatusNotImplemented, "not_implemented", "MCP 工具定义审批暂不可用")
		return
	}
	var req mcpHashApprovalRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "请求体不是有效 JSON")
		return
	}
	assetID, hashKind, hash, note, err := normalizeHashApprovalRequest(req)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	p, _ := principalFrom(r.Context())
	actorID := p.User.ID
	if p.APIKey != nil {
		actorID = p.APIKey.ID
	}
	var approval inventory.AssetHashApproval
	if approve {
		approval, err = store.ApproveAssetHash(r.Context(), p.User.OrganizationID, assetID, hashKind, hash, note, actorID)
	} else {
		approval, err = store.RevokeAssetHash(r.Context(), p.User.OrganizationID, assetID, hashKind, hash, actorID)
	}
	switch {
	case errors.Is(err, inventory.ErrNotFound):
		writeError(w, r, http.StatusNotFound, "not_found", "MCP 工具资产或审批记录不存在")
		return
	case errors.Is(err, inventory.ErrInvalidHashApproval):
		writeError(w, r, http.StatusBadRequest, "invalid_request", "hash_kind 需要为 content 或 source，且 hash 不能为空")
		return
	case err != nil:
		writeError(w, r, http.StatusInternalServerError, "internal_error", "更新工具定义审批失败")
		return
	}
	action := "asset.hash.revoke"
	result := "revoked"
	if approve {
		action = "asset.hash.approve"
		result = "approved"
	}
	diff := map[string]any{
		"hash_kind": hashKind,
		"hash":      hash,
		"status":    result,
	}
	if note != "" {
		diff["note"] = note
	}
	s.recordAudit(r, action, "asset", assetID, "success", diff)
	writeJSON(w, http.StatusOK, approval)
}

func normalizeHashApprovalRequest(req mcpHashApprovalRequest) (string, string, string, string, error) {
	assetID := strings.TrimSpace(req.AssetID)
	hashKind := strings.TrimSpace(req.HashKind)
	hash := strings.TrimSpace(req.Hash)
	note := strings.TrimSpace(req.Note)
	if assetID == "" {
		return "", "", "", "", errors.New("asset_id 不能为空")
	}
	if !inventory.ValidMCPHashKind(hashKind) {
		return "", "", "", "", errors.New("hash_kind 需要为 content 或 source")
	}
	if hash == "" {
		return "", "", "", "", errors.New("hash 不能为空")
	}
	if len(hash) > 128 {
		return "", "", "", "", errors.New("hash 过长")
	}
	if utf8.RuneCountInString(note) > inventory.MaxMCPApprovalNoteLength {
		return "", "", "", "", errors.New("note 过长")
	}
	return assetID, hashKind, hash, note, nil
}
