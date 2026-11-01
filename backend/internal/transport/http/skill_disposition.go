package httptransport

import (
	"errors"
	"net/http"
	"strings"

	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/runtime"
)

type skillDispositionRequest struct {
	AssetID             string `json:"asset_id"`
	AssetVersionID      string `json:"asset_version_id"`
	EndpointID          string `json:"endpoint_id"`
	Action              string `json:"action"`
	SourcePath          string `json:"source_path"`
	ContentHash         string `json:"content_hash"`
	QuarantineCommandID string `json:"quarantine_command_id"`
	Reason              string `json:"reason"`
	IdempotencyKey      string `json:"idempotency_key"`
}

// handleSkillDisposition queues a quarantine, delete or restore command for one
// endpoint. The backend verifies the asset version and content hash; the Agent
// independently re-validates the path and hash before touching any file.
func (s *server) handleSkillDisposition(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	var req skillDispositionRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "请求体不是有效 JSON")
		return
	}
	req.Action = strings.ToLower(strings.TrimSpace(req.Action))
	req.SourcePath = strings.TrimSpace(req.SourcePath)
	req.Reason = strings.TrimSpace(req.Reason)
	if req.EndpointID == "" {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "缺少 endpoint_id")
		return
	}
	if req.IdempotencyKey == "" {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "缺少 idempotency_key")
		return
	}
	if len(req.SourcePath) > 4096 || len(req.Reason) > 2000 {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "路径或原因超出长度限制")
		return
	}
	if _, err := s.inventory.GetEndpoint(r.Context(), p.User.OrganizationID, req.EndpointID); err != nil {
		writeError(w, r, http.StatusNotFound, "not_found", "端点不存在")
		return
	}

	var actionType string
	params := map[string]string{}
	switch req.Action {
	case "quarantine", "delete":
		if req.AssetID == "" || req.AssetVersionID == "" || req.SourcePath == "" || req.ContentHash == "" || req.Reason == "" {
			writeError(w, r, http.StatusBadRequest, "invalid_request", "缺少资产版本、路径、哈希或处置原因")
			return
		}
		versions, err := s.assets.GetAssetVersions(r.Context(), p.User.OrganizationID, req.AssetID)
		if err != nil {
			writeError(w, r, http.StatusInternalServerError, "internal_error", "查询资产版本失败")
			return
		}
		var version *inventory.AssetVersion
		for i := range versions {
			if versions[i].ID == req.AssetVersionID {
				version = &versions[i]
				break
			}
		}
		if version == nil {
			writeError(w, r, http.StatusNotFound, "not_found", "资产版本不存在")
			return
		}
		if version.ContentHash != req.ContentHash {
			writeError(w, r, http.StatusConflict, "hash_mismatch", "内容哈希与资产版本不一致")
			return
		}
		if !version.ContentAvailable {
			writeError(w, r, http.StatusConflict, "content_unavailable", "该版本内容尚未就绪")
			return
		}
		if req.Action == "quarantine" {
			actionType = "skill_quarantine"
		} else {
			actionType = "skill_delete"
		}
		params = map[string]string{
			"asset_id":         req.AssetID,
			"asset_version_id": req.AssetVersionID,
			"content_hash":     req.ContentHash,
			"source_path":      req.SourcePath,
		}
	case "restore":
		if req.QuarantineCommandID == "" {
			writeError(w, r, http.StatusBadRequest, "invalid_request", "缺少 quarantine_command_id")
			return
		}
		original, err := s.runtime.GetAction(r.Context(), p.User.OrganizationID, req.QuarantineCommandID)
		if errors.Is(err, runtime.ErrNotFound) {
			writeError(w, r, http.StatusNotFound, "not_found", "隔离动作不存在")
			return
		}
		if err != nil {
			writeError(w, r, http.StatusInternalServerError, "internal_error", "查询隔离动作失败")
			return
		}
		if original.Type != "skill_quarantine" || original.TargetType != "endpoint" || original.TargetID != req.EndpointID {
			writeError(w, r, http.StatusConflict, "invalid_action", "只能恢复同一端点上的隔离动作")
			return
		}
		actionType = "skill_restore"
		params = map[string]string{
			"quarantine_command_id": original.ID,
			"asset_id":              original.Parameters["asset_id"],
			"asset_version_id":      original.Parameters["asset_version_id"],
			"content_hash":          original.Parameters["content_hash"],
			"source_path":           original.Parameters["source_path"],
		}
	default:
		writeError(w, r, http.StatusBadRequest, "invalid_request", "action 必须是 quarantine、delete 或 restore")
		return
	}

	action, err := s.runtime.CreateAction(r.Context(), p.User.OrganizationID, runtime.Action{
		Type:           actionType,
		TargetType:     "endpoint",
		TargetID:       req.EndpointID,
		Status:         runtime.ActionRequested,
		Reason:         req.Reason,
		IdempotencyKey: req.IdempotencyKey,
		Parameters:     params,
	})
	if err != nil {
		writeError(w, r, http.StatusConflict, "duplicate_action", err.Error())
		return
	}
	s.recordAudit(r, "skill.disposition", "asset", req.AssetID, "success", map[string]any{
		"action":       req.Action,
		"endpoint_id":  req.EndpointID,
		"source_path":  req.SourcePath,
		"content_hash": req.ContentHash,
		"action_id":    action.ID,
	})
	writeJSON(w, http.StatusAccepted, action)
}
