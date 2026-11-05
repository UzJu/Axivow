package httptransport

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"strconv"

	"go.yaml.in/yaml/v3"

	"github.com/UzJu/Axivow/backend/internal/dlp"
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
	pol, err := s.policies.CreatePolicy(r.Context(), p.User.OrganizationID, req.Name, policy.CategoryRuntime)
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
	// 发布模式必须与 YAML 一致，否则拥有 publish_observe 的用户可以借 YAML
	// 里的 mode: block 绕过 publish_block 权限校验。
	doc, err := parsePolicy(target.PolicyYAML)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_policy", err.Error())
		return
	}
	if doc.Spec.Mode != string(mode) {
		writeError(w, r, http.StatusBadRequest, "mode_mismatch", "发布模式与策略 YAML 的 spec.mode 不一致")
		return
	}
	updated, err := s.policies.PublishRevision(r.Context(), p.User.OrganizationID, pol.ID, target.Revision, mode)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "发布失败")
		return
	}
	s.recordAudit(r, "policy.publish", "policy", pol.ID, "success", map[string]any{
		"revision": target.Revision, "mode": string(mode), "hash": target.Hash,
	})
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
	pol, err := s.policies.GetPolicy(r.Context(), p.User.OrganizationID, r.PathValue("id"))
	if err != nil {
		if errors.Is(err, policy.ErrNotFound) {
			writeError(w, r, http.StatusNotFound, "not_found", "策略不存在")
			return
		}
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询策略失败")
		return
	}
	// 回滚同样复用该分类的校验：历史修订可能由旧校验写入，不能绕过当前
	// 事件白名单与同步点判定重新进入可发布状态。
	target, err := s.policies.GetRevision(r.Context(), p.User.OrganizationID, pol.ID, req.Revision)
	if err != nil {
		if errors.Is(err, policy.ErrNotFound) {
			writeError(w, r, http.StatusNotFound, "not_found", "版本不存在")
			return
		}
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询版本失败")
		return
	}
	if err := validateStoredRevision(pol, target.PolicyYAML); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_policy", err.Error())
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
	s.recordAudit(r, "policy.rollback", "policy", pol.ID, "success", map[string]any{"revision": req.Revision})
	writeJSON(w, http.StatusAccepted, rev)
}

type policyDocument struct {
	APIVersion string `yaml:"apiVersion"`
	Kind       string `yaml:"kind"`
	Spec       struct {
		Mode      string         `yaml:"mode"`
		Detectors []dlp.Detector `yaml:"detectors"`
		Scope     struct {
			Products []string `yaml:"products"`
		} `yaml:"scope"`
		Rules []struct {
			ID       string `yaml:"id"`
			Priority int    `yaml:"priority"`
			When     struct {
				Event    string `yaml:"event"`
				Field    string `yaml:"field"`
				Detector string `yaml:"detector"`
			} `yaml:"when"`
			Then struct {
				Action      string `yaml:"action"`
				Replacement string `yaml:"replacement"`
			} `yaml:"then"`
		} `yaml:"rules"`
	} `yaml:"spec"`
}

// parsePolicy validates the document shape and returns it for further checks.
func parsePolicy(text string) (policyDocument, error) {
	var doc policyDocument
	if err := yaml.Unmarshal([]byte(text), &doc); err != nil {
		return doc, err
	}
	if doc.APIVersion != "axivow/v1" {
		return doc, errors.New("apiVersion 必须是 axivow/v1")
	}
	if doc.Kind != "RuntimePolicy" {
		return doc, errors.New("kind 必须是 RuntimePolicy")
	}
	if doc.Spec.Mode != string(policy.ModeObserve) && doc.Spec.Mode != string(policy.ModeBlock) {
		return doc, errors.New("spec.mode 必须是 observe 或 block")
	}
	for _, r := range doc.Spec.Rules {
		switch r.Then.Action {
		case "deny", "redact":
			// 事件名、动作与同步/可改写控制点统一交给 dlp.ValidateRuleEvents：
			// redact 只在显式 scope.products 下、事件为已验证的可改写点时接受。
		default:
			return doc, errors.New("规则 " + r.ID + " 的 action 无效")
		}
	}
	rules := make([]dlp.Rule, 0, len(doc.Spec.Rules))
	for _, r := range doc.Spec.Rules {
		rules = append(rules, dlp.Rule{
			ID:          r.ID,
			Priority:    r.Priority,
			Event:       r.When.Event,
			Field:       r.When.Field,
			Detector:    r.When.Detector,
			Action:      r.Then.Action,
			Replacement: r.Then.Replacement,
		})
	}
	// 事件名、动作与同步控制点按产品目录校验；未知产品与未知事件明确拒绝。
	if err := dlp.ValidateRuleEvents(doc.Spec.Mode, doc.Spec.Scope.Products, rules); err != nil {
		return doc, err
	}
	// 含检测器的策略走 DLP 校验：非法正则、未知/禁用检测器和未知事件
	// 都会在通用策略端点被拒绝，避免绕过敏感数据防护的配置校验。
	if len(doc.Spec.Detectors) > 0 {
		merged, err := dlp.MergeBuiltins(doc.Spec.Detectors)
		if err != nil {
			return doc, err
		}
		if err := dlp.ValidateConfig(doc.Spec.Mode, doc.Spec.Scope.Products, merged, rules); err != nil {
			return doc, err
		}
	}
	return doc, nil
}

func validatePolicyYAML(text string) error {
	_, err := parsePolicy(text)
	return err
}

// validateStoredRevision applies the same validation used when the policy was
// saved: sensitive data policies carry DLP detectors/rules and are validated by
// the DLP config validator, while generic runtime policies use the RuntimePolicy
// document validator. This keeps rollback from bypassing either check.
func validateStoredRevision(pol policy.Policy, yamlText string) error {
	if pol.Category != policy.CategorySensitiveData {
		return validatePolicyYAML(yamlText)
	}
	mode, products, detectors, rules, err := dlp.ParsePolicyConfig(yamlText)
	if err != nil {
		return err
	}
	if err := dlp.ValidateDetectors(detectors); err != nil {
		return err
	}
	return dlp.ValidateConfig(mode, products, detectors, rules)
}
