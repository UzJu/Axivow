package httptransport

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"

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
	// CaptureOriginal controls whether the Agent uploads truncated plaintext
	// samples for matched sensitive fields. It is stored in the sensitive
	// policy YAML, so changing it requires save + publish.
	CaptureOriginal bool `json:"capture_original"`
	// Published is the latest published revision. The top-level fields above
	// describe the current (possibly unpublished) draft revision, so the
	// console needs both to show "currently published" separately from "draft".
	Published *sensitiveProtectionSnapshot `json:"published,omitempty"`
}

// sensitiveProtectionSnapshot is one immutable revision as consumed by the
// Agent bundle and AI Gateway.
type sensitiveProtectionSnapshot struct {
	Revision        int            `json:"revision"`
	Mode            string         `json:"mode"`
	Status          string         `json:"status"`
	Detectors       []dlp.Detector `json:"detectors"`
	Rules           []dlp.Rule     `json:"rules"`
	CaptureOriginal bool           `json:"capture_original"`
}

// sensitivePublishedReader is implemented by the Postgres policy store. Test
// fakes and older stores may omit it; published then stays nil and the console
// shows "not published / unavailable" instead of guessing.
type sensitivePublishedReader interface {
	PublishedSensitivePolicy(ctx context.Context, orgID string) (yamlText, version string, ok bool, err error)
}

// publishedSensitiveSnapshot reads the latest published sensitive-data
// revision. A parse failure is logged and treated as unavailable rather than
// failing the whole GET: legacy revisions may carry fields the current parser
// rejects, and the draft editor must remain usable.
func (s *server) publishedSensitiveSnapshot(ctx context.Context, orgID string) *sensitiveProtectionSnapshot {
	reader, ok := s.policies.(sensitivePublishedReader)
	if !ok {
		return nil
	}
	yamlText, version, ok, err := reader.PublishedSensitivePolicy(ctx, orgID)
	if err != nil || !ok {
		if err != nil && s.logger != nil {
			s.logger.Warn("读取已发布敏感信息防护策略失败", "error", err)
		}
		return nil
	}
	mode, _, detectors, rules, err := dlp.ParsePolicyConfig(yamlText)
	if err != nil {
		if s.logger != nil {
			s.logger.Warn("解析已发布敏感信息防护策略失败", "error", err)
		}
		return nil
	}
	captureOriginal, err := dlp.ParseCaptureOriginal(yamlText)
	if err != nil {
		if s.logger != nil {
			s.logger.Warn("解析已发布敏感信息防护策略失败", "error", err)
		}
		return nil
	}
	revision, err := strconv.Atoi(version)
	if err != nil {
		revision = 0
	}
	if detectors == nil {
		detectors = []dlp.Detector{}
	}
	if rules == nil {
		rules = []dlp.Rule{}
	}
	status := string(policy.StatusObservePublished)
	if mode == dlp.ModeBlock {
		status = string(policy.StatusBlockPublished)
	}
	return &sensitiveProtectionSnapshot{
		Revision:        revision,
		Mode:            mode,
		Status:          status,
		Detectors:       detectors,
		Rules:           rules,
		CaptureOriginal: captureOriginal,
	}
}

// handleGetSensitiveProtection 返回当前敏感数据防护配置；未创建策略时返回
// 内置检测器作为默认值。运行时内置规则目录已退役，不再提供独立管理端点。
func (s *server) handleGetSensitiveProtection(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	resp := sensitiveProtectionResponse{
		Mode:            dlp.ModeObserve,
		Status:          string(policy.StatusDraft),
		Scope:           sensitiveProtectionScope{Products: []string{}},
		Detectors:       dlp.BuiltinDetectors(),
		Rules:           []dlp.Rule{},
		CaptureOriginal: s.captureOriginal,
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
	resp.Published = s.publishedSensitiveSnapshot(r.Context(), p.User.OrganizationID)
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
	mode, products, detectors, rules, err := dlp.ParsePolicyConfig(rev.PolicyYAML)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "invalid_policy", "解析敏感信息防护策略失败")
		return
	}
	captureOriginal, err := dlp.ParseCaptureOriginal(rev.PolicyYAML)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "invalid_policy", "解析敏感信息防护策略失败")
		return
	}
	if products == nil {
		products = []string{}
	}
	resp.Mode = mode
	resp.Scope = sensitiveProtectionScope{Products: products}
	resp.Detectors = detectors
	resp.Rules = rules
	resp.CaptureOriginal = captureOriginal
	writeJSON(w, http.StatusOK, resp)
}

type sensitiveProtectionSaveRequest struct {
	Mode string `json:"mode"`
	// Scope 可选；声明 products 后才能在产品专有的可改写控制点上使用 redact。
	// 省略时保留当前策略的 scope。
	Scope *sensitiveProtectionScope `json:"scope"`
	// Detectors/Rules 省略时保留当前版本的对应配置。
	Detectors *[]dlp.Detector `json:"detectors"`
	Rules     *[]dlp.Rule     `json:"rules"`
	// CaptureOriginal 省略时保留当前策略值；首次保存回退到服务端默认值。
	CaptureOriginal *bool `json:"capture_original"`
}

type sensitiveProtectionSaveResponse struct {
	PolicyID string `json:"policy_id"`
	Revision int    `json:"revision"`
	Hash     string `json:"hash"`
	YAML     string `json:"yaml"`
}

// handleSaveSensitiveProtection 合并内置检测器、校验配置并保存为新版本。
func (s *server) handleSaveSensitiveProtection(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	var req sensitiveProtectionSaveRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "请求体不是有效 JSON")
		return
	}
	pol, polErr := s.policies.GetPolicyByCategory(r.Context(), p.User.OrganizationID, policy.CategorySensitiveData)
	if polErr != nil && !errors.Is(polErr, policy.ErrNotFound) {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询敏感信息防护策略失败")
		return
	}
	currentDetectors := dlp.BuiltinDetectors()
	currentRules := []dlp.Rule{}
	var currentProducts []string
	captureOriginal := s.captureOriginal
	if polErr == nil && pol.CurrentRevision > 0 {
		rev, err := s.policies.GetRevision(r.Context(), p.User.OrganizationID, pol.ID, pol.CurrentRevision)
		if err != nil {
			writeError(w, r, http.StatusInternalServerError, "internal_error", "查询当前策略版本失败")
			return
		}
		_, products, detectors, rules, err := dlp.ParsePolicyConfig(rev.PolicyYAML)
		if err != nil {
			writeError(w, r, http.StatusInternalServerError, "invalid_policy", "解析当前策略失败")
			return
		}
		currentProducts, currentDetectors, currentRules = products, detectors, rules
		captureOriginal, err = dlp.ParseCaptureOriginal(rev.PolicyYAML)
		if err != nil {
			writeError(w, r, http.StatusInternalServerError, "invalid_policy", "解析当前策略失败")
			return
		}
	}

	detectors := currentDetectors
	if req.Detectors != nil {
		var err error
		detectors, err = dlp.MergeBuiltins(*req.Detectors)
		if err != nil {
			writeError(w, r, http.StatusBadRequest, "invalid_detectors", err.Error())
			return
		}
	}
	rules := currentRules
	if req.Rules != nil {
		rules = *req.Rules
	}
	products := currentProducts
	if req.Scope != nil {
		products = normalizedScopeProducts(req.Scope)
	}

	if err := dlp.ValidateConfig(req.Mode, products, detectors, rules); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_policy", err.Error())
		return
	}
	if req.CaptureOriginal != nil {
		captureOriginal = *req.CaptureOriginal
	}
	yamlText, err := dlp.RenderPolicyYAMLWithCapture(sensitivePolicyName, req.Mode, products, detectors, rules, captureOriginal)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_policy", err.Error())
		return
	}

	if polErr != nil {
		pol, err = s.policies.CreatePolicy(r.Context(), p.User.OrganizationID, sensitivePolicyName, policy.CategorySensitiveData)
		if err != nil {
			writeError(w, r, http.StatusInternalServerError, "internal_error", "创建敏感信息防护策略失败")
			return
		}
	}

	revision := pol.CurrentRevision + 1
	sum := sha256.Sum256([]byte(yamlText))
	hash := hex.EncodeToString(sum[:])
	rev, err := s.policies.UpsertRevision(r.Context(), p.User.OrganizationID, pol.ID, revision, yamlText, hash)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "保存敏感信息防护策略失败")
		return
	}
	s.recordAudit(r, "sensitive_protection.save", "policy", pol.ID, "success", map[string]any{
		"revision": rev.Revision, "mode": req.Mode, "capture_original": captureOriginal,
	})
	writeJSON(w, http.StatusOK, sensitiveProtectionSaveResponse{
		PolicyID: pol.ID,
		Revision: rev.Revision,
		Hash:     rev.Hash,
		YAML:     yamlText,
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
	if !p.hasPermission(required) {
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
	s.syncGatewayPolicy(r.Context())
	s.recordAudit(r, "sensitive_protection.publish", "policy", pol.ID, "success", map[string]any{
		"revision": target.Revision, "mode": string(mode),
	})
	writeJSON(w, http.StatusAccepted, updated)
}

// syncGatewayPolicy refreshes the in-process gateway rule snapshot after a
// sensitive-data policy publish so the console reports the pending gateway
// publish. It deliberately does not publish a bundle: a bundle publish signs
// the current snapshot but also requires gateway:write and the strict-streaming
// route prerequisite. A refresh failure must not fail the policy publish that
// already committed; it is logged and the next explicit publish retries.
func (s *server) syncGatewayPolicy(ctx context.Context) {
	if s.gatewayPolicySync == nil {
		return
	}
	if err := s.gatewayPolicySync(ctx); err != nil {
		logger := s.logger
		if logger == nil {
			logger = slog.Default()
		}
		logger.Warn("敏感数据策略已发布，但 Gateway 检测规则刷新失败", "error", err)
	}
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
