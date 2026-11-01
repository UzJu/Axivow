package httptransport

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"

	"github.com/UzJu/Axivow/backend/internal/dlp"
	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/policy"
)

// sensitivePolicyName 是敏感数据防护策略的固定名称。
const sensitivePolicyName = "敏感信息防护"

// sensitiveProtectionScope 是敏感数据防护策略的产品作用域。products 为空表示
// 适用于所有产品；产品专有事件（例如 Cursor 的 preToolUse 改写）必须显式声明。
type sensitiveProtectionScope struct {
	Products []string `json:"products"`
}

func normalizedScopeProducts(scope *sensitiveProtectionScope) []string {
	if scope == nil || len(scope.Products) == 0 {
		return nil
	}
	return scope.Products
}

type sensitiveProtectionResponse struct {
	PolicyID        string                   `json:"policy_id"`
	PolicyName      string                   `json:"policy_name"`
	Mode            string                   `json:"mode"`
	Status          string                   `json:"status"`
	CurrentRevision int                      `json:"current_revision"`
	Scope           sensitiveProtectionScope `json:"scope"`
	Detectors       []dlp.Detector           `json:"detectors"`
	Rules           []dlp.Rule               `json:"rules"`
	// BuiltinRules 是内置运行时规则目录（含未实现计划项）与策略覆盖折算后的
	// 有效状态，参数化规则附带默认值与覆盖合并后的当前 params；未创建策略或
	// 旧策略没有 builtinRules 时返回默认值。
	BuiltinRules []dlp.BuiltinRuleState `json:"builtin_rules"`
}

// defaultBuiltinRuleStates 返回全部内置规则的默认状态。目录是静态且已校验
// 的，这里忽略理论上的错误。
func defaultBuiltinRuleStates() []dlp.BuiltinRuleState {
	states, _ := dlp.BuiltinRuleStates(nil)
	return states
}

// handleGetSensitiveProtection 返回当前敏感数据防护配置；未创建策略时返回
// 内置检测器作为默认值。
func (s *server) handleGetSensitiveProtection(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	resp := sensitiveProtectionResponse{
		Mode:         dlp.ModeObserve,
		Status:       string(policy.StatusDraft),
		Scope:        sensitiveProtectionScope{Products: []string{}},
		Detectors:    dlp.BuiltinDetectors(),
		Rules:        []dlp.Rule{},
		BuiltinRules: defaultBuiltinRuleStates(),
	}
	pol, err := s.policies.GetPolicyByCategory(r.Context(), p.User.OrganizationID, policy.CategorySensitiveData)
	if errors.Is(err, policy.ErrNotFound) {
		writeJSON(w, http.StatusOK, resp)
		return
	}
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询敏感信息防护策略失败")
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
	mode, products, detectors, rules, builtinOverrides, err := dlp.ParsePolicyConfigWithBuiltins(rev.PolicyYAML)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "invalid_policy", "解析敏感信息防护策略失败")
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
	resp.Detectors = detectors
	resp.Rules = rules
	resp.BuiltinRules = builtinRules
	writeJSON(w, http.StatusOK, resp)
}

type sensitiveProtectionSaveRequest struct {
	Mode string `json:"mode"`
	// Scope 可选；声明 products 后才能在产品专有的可改写控制点上使用 redact。
	Scope     *sensitiveProtectionScope `json:"scope"`
	Detectors []dlp.Detector            `json:"detectors"`
	Rules     []dlp.Rule                `json:"rules"`
	// BuiltinRules 是内置规则覆盖；缺省表示全部沿用默认值。
	BuiltinRules []dlp.BuiltinRuleOverride `json:"builtin_rules"`
}

type sensitiveProtectionSaveResponse struct {
	PolicyID string `json:"policy_id"`
	Revision int    `json:"revision"`
	Hash     string `json:"hash"`
	YAML     string `json:"yaml"`
	// BuiltinRules 是保存后折算出的内置规则状态（含 product_support），
	// 形状与 GET /sensitive-protection 的 builtin_rules 一致，便于控制台
	// 保存后直接刷新逐产品能力，不必额外重新读取。
	BuiltinRules []dlp.BuiltinRuleState `json:"builtin_rules"`
}

// handleSaveSensitiveProtection 合并内置检测器、校验配置并保存为新版本。
func (s *server) handleSaveSensitiveProtection(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	var req sensitiveProtectionSaveRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "请求体不是有效 JSON")
		return
	}
	merged, err := dlp.MergeBuiltins(req.Detectors)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_detectors", err.Error())
		return
	}
	products := normalizedScopeProducts(req.Scope)
	if err := dlp.ValidateConfig(req.Mode, products, merged, req.Rules); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_policy", err.Error())
		return
	}
	if err := dlp.ValidateBuiltinRuleOverrides(req.BuiltinRules); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_builtin_rules", err.Error())
		return
	}
	builtinRules, err := dlp.BuiltinRuleStates(req.BuiltinRules)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_builtin_rules", err.Error())
		return
	}
	yamlText, err := dlp.RenderPolicyYAMLWithBuiltins(sensitivePolicyName, req.Mode, products, merged, req.Rules, req.BuiltinRules, s.captureOriginal)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_policy", err.Error())
		return
	}

	pol, err := s.policies.GetPolicyByCategory(r.Context(), p.User.OrganizationID, policy.CategorySensitiveData)
	if errors.Is(err, policy.ErrNotFound) {
		pol, err = s.policies.CreatePolicy(r.Context(), p.User.OrganizationID, sensitivePolicyName, policy.CategorySensitiveData)
	}
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "创建敏感信息防护策略失败")
		return
	}

	revision := pol.CurrentRevision + 1
	sum := sha256.Sum256([]byte(yamlText))
	hash := hex.EncodeToString(sum[:])
	rev, err := s.policies.UpsertRevision(r.Context(), p.User.OrganizationID, pol.ID, revision, yamlText, hash)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "保存敏感信息防护策略失败")
		return
	}
	writeJSON(w, http.StatusOK, sensitiveProtectionSaveResponse{
		PolicyID:     pol.ID,
		Revision:     rev.Revision,
		Hash:         rev.Hash,
		YAML:         yamlText,
		BuiltinRules: builtinRules,
	})
}

type sensitiveProtectionPublishRequest struct {
	Mode string `json:"mode"`
}

// handlePublishSensitiveProtection 发布当前版本，发布模式必须与 YAML 一致。
func (s *server) handlePublishSensitiveProtection(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	var req sensitiveProtectionPublishRequest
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

	pol, err := s.policies.GetPolicyByCategory(r.Context(), p.User.OrganizationID, policy.CategorySensitiveData)
	if errors.Is(err, policy.ErrNotFound) {
		writeError(w, r, http.StatusNotFound, "not_found", "尚未创建敏感信息防护策略")
		return
	}
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询敏感信息防护策略失败")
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
	yamlMode, _, _, _, err := dlp.ParsePolicyConfig(target.PolicyYAML)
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
		writeError(w, r, http.StatusInternalServerError, "internal_error", "发布敏感信息防护策略失败")
		return
	}
	writeJSON(w, http.StatusAccepted, updated)
}

type sensitivePatternTestRequest struct {
	Pattern        string `json:"pattern"`
	Sample         string `json:"sample"`
	CounterExample string `json:"counter_example"`
}

type sensitivePatternTestResponse struct {
	Valid          bool `json:"valid"`
	SampleMatches  bool `json:"sample_matches"`
	CounterMatches bool `json:"counter_matches"`
}

// handleValidateSensitivePattern 用 Go RE2 实际匹配样例与反例，供控制台预览。
func (s *server) handleValidateSensitivePattern(w http.ResponseWriter, r *http.Request) {
	var req sensitivePatternTestRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "请求体不是有效 JSON")
		return
	}
	if req.Pattern == "" {
		writeError(w, r, http.StatusBadRequest, "invalid_pattern", "正则不能为空")
		return
	}
	if len(req.Pattern) > 512 {
		writeError(w, r, http.StatusBadRequest, "invalid_pattern", "正则不能超过 512 字节")
		return
	}
	sampleMatches, counterMatches, err := dlp.TestPattern(req.Pattern, req.Sample, req.CounterExample)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_pattern", fmt.Sprintf("正则无效: %v", err))
		return
	}
	writeJSON(w, http.StatusOK, sensitivePatternTestResponse{
		Valid:          true,
		SampleMatches:  sampleMatches,
		CounterMatches: counterMatches,
	})
}
