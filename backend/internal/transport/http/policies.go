package httptransport

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"strconv"

	"go.yaml.in/yaml/v3"

	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/policy"
)

func (s *server) handleListPolicies(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	policies, next, err := s.policies.ListPolicies(r.Context(), p.User.OrganizationID, r.URL.Query().Get("cursor"), parseLimit(r))
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询策略失败")
		return
	}
	if policies == nil {
		policies = []policy.Policy{}
	}
	writeList(w, policies, next)
}

func (s *server) handleGetPolicy(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	pol, err := s.policies.GetPolicy(r.Context(), p.User.OrganizationID, r.PathValue("id"))
	if err != nil {
		if errors.Is(err, policy.ErrNotFound) {
			writeError(w, r, http.StatusNotFound, "not_found", "策略不存在")
			return
		}
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询策略失败")
		return
	}
	writeJSON(w, http.StatusOK, pol)
}

type policyCreateRequest struct {
	Name string `json:"name"`
}

func (s *server) handleCreatePolicy(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	var req policyCreateRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "请求体不是有效 JSON")
		return
	}
	if req.Name == "" {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "缺少策略名")
		return
	}
	pol, err := s.policies.CreatePolicy(r.Context(), p.User.OrganizationID, req.Name)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "创建策略失败")
		return
	}
	writeJSON(w, http.StatusCreated, pol)
}

// handlePutPolicyRevision accepts a raw YAML policy body, validates it and
// stores it as a revision with a canonical SHA-256 hash.
func (s *server) handlePutPolicyRevision(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	revision, err := strconv.Atoi(r.PathValue("revision"))
	if err != nil || revision < 1 {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "revision 无效")
		return
	}
	body := http.MaxBytesReader(w, r.Body, 1<<20)
	buf, err := io.ReadAll(body)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "请求体过大或不可读")
		return
	}
	yamlText := string(buf)
	if err := validatePolicyYAML(yamlText); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_policy", err.Error())
		return
	}
	sum := sha256.Sum256([]byte(yamlText))
	hash := hex.EncodeToString(sum[:])
	rev, err := s.policies.UpsertRevision(r.Context(), p.User.OrganizationID, r.PathValue("id"), revision, yamlText, hash)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "保存策略版本失败")
		return
	}
	writeJSON(w, http.StatusOK, rev)
}

type policyPublishRequest struct {
	RevisionHash  string `json:"revision_hash"`
	Mode          string `json:"mode"`
	TargetGroupID string `json:"target_group_id"`
}

func (s *server) handlePublishPolicy(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	var req policyPublishRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "请求体不是有效 JSON")
		return
	}
	mode := policy.Mode(req.Mode)
	if mode != policy.ModeObserve && mode != policy.ModeBlock {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "mode 无效")
		return
	}
	required := identity.PermPoliciesPublishObserve
	if mode == policy.ModeBlock {
		required = identity.PermPoliciesPublishBlock
	}
	if !identity.HasPermission(p.User.Role, required) {
		writeError(w, r, http.StatusForbidden, "forbidden", "没有发布该模式的权限")
		return
	}

	// Find the revision matching the requested hash.
	pol, err := s.policies.GetPolicy(r.Context(), p.User.OrganizationID, r.PathValue("id"))
	if err != nil {
		writeError(w, r, http.StatusNotFound, "not_found", "策略不存在")
		return
	}
	target, err := s.policies.GetRevision(r.Context(), p.User.OrganizationID, pol.ID, pol.CurrentRevision)
	if err != nil || target.Hash != req.RevisionHash {
		writeError(w, r, http.StatusBadRequest, "revision_mismatch", "版本哈希不匹配")
		return
	}
	updated, err := s.policies.PublishRevision(r.Context(), p.User.OrganizationID, pol.ID, target.Revision, mode)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "发布失败")
		return
	}
	writeJSON(w, http.StatusAccepted, updated)
}

type policyRollbackRequest struct {
	Revision int `json:"revision"`
}

func (s *server) handleRollbackPolicy(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	var req policyRollbackRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "请求体不是有效 JSON")
		return
	}
	rev, err := s.policies.Rollback(r.Context(), p.User.OrganizationID, r.PathValue("id"), req.Revision)
	if err != nil {
		if errors.Is(err, policy.ErrNotFound) {
			writeError(w, r, http.StatusNotFound, "not_found", "版本不存在")
			return
		}
		writeError(w, r, http.StatusInternalServerError, "internal_error", "回滚失败")
		return
	}
	writeJSON(w, http.StatusAccepted, rev)
}

func validatePolicyYAML(text string) error {
	var doc struct {
		APIVersion string `yaml:"apiVersion"`
		Kind       string `yaml:"kind"`
	}
	if err := yaml.Unmarshal([]byte(text), &doc); err != nil {
		return err
	}
	if doc.APIVersion != "axivow/v1" {
		return errors.New("apiVersion 必须是 axivow/v1")
	}
	if doc.Kind == "" {
		return errors.New("缺少 kind")
	}
	return nil
}
