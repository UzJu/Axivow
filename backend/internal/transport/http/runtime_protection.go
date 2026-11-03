package httptransport

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"

	"github.com/UzJu/Axivow/backend/internal/dlp"
	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/policy"
)

// runtimePolicyName 是运行时防护策略的固定名称。它与敏感信息防护策略使用
// 不同的 category 行、revision 和 mode，互不覆盖。
const runtimePolicyName = "运行时防护"

type runtimeProtectionResponse struct {
	PolicyID        string                   `json:"policy_id"`
	PolicyName      string                   `json:"policy_name"`
	Mode            string                   `json:"mode"`
	Status          string                   `json:"status"`
	CurrentRevision int                      `json:"current_revision"`
	Scope           sensitiveProtectionScope `json:"scope"`
	// BuiltinRules 是内置运行时规则目录与策略覆盖折算后的有效状态（含
	// product_support）；未创建策略时返回默认值。
	BuiltinRules []dlp.BuiltinRuleState `json:"builtin_rules"`
}

// defaultBuiltinRuleStates 返回全部内置规则的默认状态。目录是静态且已校验
// 的，这里忽略理论上的错误。
func defaultBuiltinRuleStates() []dlp.BuiltinRuleState {
	states, _ := dlp.BuiltinRuleStates(nil)
	return states
}

// handleGetRuntimeProtection 返回运行时防护配置；未创建策略时返回默认值。
func (s *server) handleGetRuntimeProtection(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	resp := runtimeProtectionResponse{
		PolicyName:   runtimePolicyName,
		Mode:         dlp.ModeObserve,
		Status:       string(policy.StatusDraft),
		Scope:        sensitiveProtectionScope{Products: []string{}},
		BuiltinRules: defaultBuiltinRuleStates(),
	}
	pol, err := s.policies.GetPolicyByCategory(r.Context(), p.User.OrganizationID, policy.CategoryRuntime)
	if errors.Is(err, policy.ErrNotFound) {
		writeJSON(w, http.StatusOK, resp)
		return
	}
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询运行时防护策略失败")
		return
	}
	resp.PolicyID = pol.ID
	resp.PolicyName = pol.Name
	resp.Mode = string(pol.Mode)
	resp.Status = string(pol.Status)
	resp.CurrentRevision = pol.CurrentRevision
	if pol.CurrentRevision < 1 {
		writeJSON(w, http.StatusOK, resp)
		return
	}
	rev, err := s.policies.GetRevision(r.Context(), p.User.OrganizationID, pol.ID, pol.CurrentRevision)
	if err != nil {
		if errors.Is(err, policy.ErrNotFound) {
			writeError(w, r, http.StatusInternalServerError, "revision_missing", "当前策略版本缺失")
			return
		}
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询策略版本失败")
		return
	}
	mode, products, _, _, builtinOverrides, err := dlp.ParsePolicyConfigWithBuiltins(rev.PolicyYAML)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "invalid_policy", "解析运行时防护策略失败")
		return
	}
	builtinRules, err := dlp.BuiltinRuleStates(builtinOverrides)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "invalid_policy", "解析内置规则覆盖失败")
		return
	}
	if products == nil {
		products = []string{}
	}
	resp.Mode = mode
	resp.Scope = sensitiveProtectionScope{Products: products}
	resp.BuiltinRules = builtinRules
	writeJSON(w, http.StatusOK, resp)
}

// runtimeProtectionSaveRequest 只接受运行时防护字段；detectors/rules 属于
// sensitive_data 分类，提交到本端点会被拒绝。
type runtimeProtectionSaveRequest struct {
	Mode string `json:"mode"`
	// Scope 可选；省略时保留当前策略的 scope。
	Scope *sensitiveProtectionScope `json:"scope"`
	// BuiltinRules 省略时保留当前版本的内置规则覆盖。
	BuiltinRules *[]dlp.BuiltinRuleOverride `json:"builtin_rules"`
}

type runtimeProtectionSaveResponse struct {
	PolicyID string `json:"policy_id"`
	Revision int    `json:"revision"`
	Hash     string `json:"hash"`
	YAML     string `json:"yaml"`
	// BuiltinRules 是保存后折算出的内置规则状态（含 product_support）。
	BuiltinRules []dlp.BuiltinRuleState `json:"builtin_rules"`
}

// handleSaveRuntimeProtection 校验并保存运行时防护策略为新版本，只写
// category=runtime 的策略行，不触碰敏感信息防护。
func (s *server) handleSaveRuntimeProtection(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	var req runtimeProtectionSaveRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "请求体不是有效 JSON 或包含未知字段")
		return
	}
	pol, polErr := s.policies.GetPolicyByCategory(r.Context(), p.User.OrganizationID, policy.CategoryRuntime)
	if polErr != nil && !errors.Is(polErr, policy.ErrNotFound) {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询运行时防护策略失败")
		return
	}
	var currentProducts []string
	var currentBuiltin []dlp.BuiltinRuleOverride
	if polErr == nil && pol.CurrentRevision > 0 {
		rev, err := s.policies.GetRevision(r.Context(), p.User.OrganizationID, pol.ID, pol.CurrentRevision)
		if err != nil {
			writeError(w, r, http.StatusInternalServerError, "internal_error", "查询当前策略版本失败")
			return
		}
		_, products, _, _, builtinOverrides, err := dlp.ParsePolicyConfigWithBuiltins(rev.PolicyYAML)
		if err != nil {
			writeError(w, r, http.StatusInternalServerError, "invalid_policy", "解析当前策略失败")
			return
		}
		currentProducts, currentBuiltin = products, builtinOverrides
	}

	builtinOverrides := currentBuiltin
	if req.BuiltinRules != nil {
		builtinOverrides = *req.BuiltinRules
	}
	products := currentProducts
	if req.Scope != nil {
		products = normalizedScopeProducts(req.Scope)
	}

	if err := dlp.ValidateConfig(req.Mode, products, nil, nil); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_policy", err.Error())
		return
	}
	if err := dlp.ValidateBuiltinRuleOverrides(builtinOverrides); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_builtin_rules", err.Error())
		return
	}
	builtinRules, err := dlp.BuiltinRuleStates(builtinOverrides)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_builtin_rules", err.Error())
		return
	}
	yamlText, err := dlp.RenderPolicyYAMLWithBuiltins(runtimePolicyName, req.Mode, products, nil, nil, builtinOverrides, false)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_policy", err.Error())
		return
	}

	if polErr != nil {
		pol, err = s.policies.CreatePolicy(r.Context(), p.User.OrganizationID, runtimePolicyName, policy.CategoryRuntime)
		if err != nil {
			writeError(w, r, http.StatusInternalServerError, "internal_error", "创建运行时防护策略失败")
			return
		}
	}

	revision := pol.CurrentRevision + 1
	sum := sha256.Sum256([]byte(yamlText))
	hash := hex.EncodeToString(sum[:])
	rev, err := s.policies.UpsertRevision(r.Context(), p.User.OrganizationID, pol.ID, revision, yamlText, hash)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "保存运行时防护策略失败")
		return
	}
	s.recordAudit(r, "runtime_protection.save", "policy", pol.ID, "success", map[string]any{
		"revision": rev.Revision, "mode": req.Mode,
	})
	writeJSON(w, http.StatusOK, runtimeProtectionSaveResponse{
		PolicyID:     pol.ID,
		Revision:     rev.Revision,
		Hash:         rev.Hash,
		YAML:         yamlText,
		BuiltinRules: builtinRules,
	})
}

type runtimeProtectionPublishRequest struct {
	Mode string `json:"mode"`
}

// handlePublishRuntimeProtection 发布运行时防护的当前版本，只作用于
// category=runtime，发布模式必须与 YAML 一致。
func (s *server) handlePublishRuntimeProtection(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	var req runtimeProtectionPublishRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "请求体不是有效 JSON")
		return
	}
	mode := policy.Mode(req.Mode)
	if mode != policy.ModeObserve && mode != policy.ModeBlock {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "mode 必须是 observe 或 block")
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

	pol, err := s.policies.GetPolicyByCategory(r.Context(), p.User.OrganizationID, policy.CategoryRuntime)
	if errors.Is(err, policy.ErrNotFound) {
		writeError(w, r, http.StatusNotFound, "not_found", "尚未创建运行时防护策略")
		return
	}
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询运行时防护策略失败")
		return
	}
	if pol.CurrentRevision < 1 {
		writeError(w, r, http.StatusBadRequest, "no_revision", "没有可发布的策略版本")
		return
	}
	target, err := s.policies.GetRevision(r.Context(), p.User.OrganizationID, pol.ID, pol.CurrentRevision)
	if err != nil {
		if errors.Is(err, policy.ErrNotFound) {
			writeError(w, r, http.StatusBadRequest, "no_revision", "当前策略版本不存在")
			return
		}
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询策略版本失败")
		return
	}
	yamlMode, _, _, _, _, err := dlp.ParsePolicyConfigWithBuiltins(target.PolicyYAML)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_policy", err.Error())
		return
	}
	if yamlMode != string(mode) {
		writeError(w, r, http.StatusBadRequest, "mode_mismatch", "发布模式与策略 YAML 的 spec.mode 不一致")
		return
	}
	updated, err := s.policies.PublishRevision(r.Context(), p.User.OrganizationID, pol.ID, target.Revision, mode)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "发布运行时防护策略失败")
		return
	}
	s.recordAudit(r, "runtime_protection.publish", "policy", pol.ID, "success", map[string]any{
		"revision": target.Revision, "mode": string(mode),
	})
	writeJSON(w, http.StatusAccepted, updated)
}
