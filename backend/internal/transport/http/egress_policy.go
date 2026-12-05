package httptransport

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"

	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/policy"
)

// egressPolicyName is the fixed display name of the model endpoint egress
// policy. It has its own category and lifecycle so it cannot overwrite the
// runtime or sensitive-data documents.
const egressPolicyName = "模型地址访问控制"

type egressPolicyResponse struct {
	PolicyID   string              `json:"policy_id"`
	PolicyName string              `json:"policy_name"`
	Revision   int                 `json:"revision"`
	Hash       string              `json:"hash,omitempty"`
	Status     string              `json:"status"`
	Mode       string              `json:"mode"`
	Policy     policy.EgressPolicy `json:"policy"`
	// YAML is the canonical document the console edits. It is rendered from the
	// default policy when the organization never saved one.
	YAML string `json:"yaml"`
}

func (s *server) loadEgressPolicy(r *http.Request) (policy.Policy, policy.Revision, policy.EgressPolicy, error) {
	p, _ := principalFrom(r.Context())
	pol, err := s.policies.GetPolicyByCategory(r.Context(), p.User.OrganizationID, policy.CategoryEgress)
	if errors.Is(err, policy.ErrNotFound) {
		return policy.Policy{}, policy.Revision{}, policy.DefaultEgressPolicy(), policy.ErrNotFound
	}
	if err != nil {
		return policy.Policy{}, policy.Revision{}, policy.EgressPolicy{}, err
	}
	if pol.CurrentRevision < 1 {
		return pol, policy.Revision{}, policy.DefaultEgressPolicy(), nil
	}
	rev, err := s.policies.GetRevision(r.Context(), p.User.OrganizationID, pol.ID, pol.CurrentRevision)
	if err != nil {
		return pol, policy.Revision{}, policy.EgressPolicy{}, err
	}
	doc, err := policy.ParseEgressPolicy(rev.PolicyYAML)
	if err != nil {
		return pol, rev, policy.EgressPolicy{}, err
	}
	return pol, rev, doc.Normalize(), nil
}

// handleGetEgressPolicy returns the current draft/revision. An organization
// that never saved one receives the built-in allow-nothing default.
func (s *server) handleGetEgressPolicy(w http.ResponseWriter, r *http.Request) {
	pol, rev, doc, err := s.loadEgressPolicy(r)
	if err != nil && !errors.Is(err, policy.ErrNotFound) {
		writeError(w, r, http.StatusInternalServerError, "invalid_policy", "解析模型地址访问控制策略失败")
		return
	}
	resp := egressPolicyResponse{
		PolicyName: egressPolicyName,
		Status:     string(policy.StatusDraft),
		Mode:       string(policy.ModeObserve),
		Policy:     doc,
	}
	if pol.ID != "" {
		resp.PolicyID = pol.ID
		resp.Status = string(pol.Status)
		resp.Mode = string(pol.Mode)
		resp.Revision = pol.CurrentRevision
	}
	if rev.Revision > 0 {
		resp.Revision = rev.Revision
		resp.Hash = rev.Hash
		resp.YAML = rev.PolicyYAML
	}
	if resp.YAML == "" {
		if rendered, err := policy.RenderEgressPolicy(doc); err == nil {
			resp.YAML = rendered
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

type egressPolicySaveRequest struct {
	// YAML is the canonical document edited by the console. Policy is the
	// structured form; exactly one of the two may be supplied.
	YAML             string               `json:"yaml"`
	Policy           *policy.EgressPolicy `json:"policy"`
	ExpectedRevision *int                 `json:"expected_revision"`
}

func (r egressPolicySaveRequest) document() (policy.EgressPolicy, error) {
	if r.YAML != "" && r.Policy != nil {
		return policy.EgressPolicy{}, errors.New("yaml 与 policy 只能二选一")
	}
	if r.YAML != "" {
		return policy.ParseEgressPolicy(r.YAML)
	}
	if r.Policy != nil {
		doc := r.Policy.Normalize()
		if err := doc.Validate(); err != nil {
			return policy.EgressPolicy{}, err
		}
		return doc, nil
	}
	return policy.EgressPolicy{}, errors.New("缺少 yaml 或 policy")
}

type egressPolicySaveResponse struct {
	PolicyID string `json:"policy_id"`
	Revision int    `json:"revision"`
	Hash     string `json:"hash"`
	YAML     string `json:"yaml"`
}

// handleSaveEgressPolicy validates and stores a new draft revision. A supplied
// expected_revision acts as a compare-and-swap guard.
func (s *server) handleSaveEgressPolicy(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	var req egressPolicySaveRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "请求体不是有效 JSON")
		return
	}
	doc, err := req.document()
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_egress_policy", err.Error())
		return
	}
	doc = doc.Normalize()
	if err := doc.Validate(); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_egress_policy", err.Error())
		return
	}
	pol, err := s.policies.GetPolicyByCategory(r.Context(), p.User.OrganizationID, policy.CategoryEgress)
	created := false
	if errors.Is(err, policy.ErrNotFound) {
		pol, err = s.policies.CreatePolicy(r.Context(), p.User.OrganizationID, egressPolicyName, policy.CategoryEgress)
		if err != nil {
			writeError(w, r, http.StatusInternalServerError, "internal_error", "创建模型地址访问控制策略失败")
			return
		}
		created = true
	} else if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询模型地址访问控制策略失败")
		return
	}
	if !created && req.ExpectedRevision != nil && *req.ExpectedRevision != pol.CurrentRevision {
		writeError(w, r, http.StatusConflict, "egress_revision_conflict", "策略已被修改，请刷新后重试")
		return
	}
	yamlText, err := policy.RenderEgressPolicy(doc)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_egress_policy", err.Error())
		return
	}
	revision := pol.CurrentRevision + 1
	sum := sha256.Sum256([]byte(yamlText))
	rev, err := s.policies.UpsertRevision(r.Context(), p.User.OrganizationID, pol.ID, revision, yamlText, hex.EncodeToString(sum[:]))
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "保存模型地址访问控制策略失败")
		return
	}
	s.recordAudit(r, "egress_policy.save", "policy", pol.ID, "success", map[string]any{
		"revision": rev.Revision, "rules": len(doc.Rules), "has_block": doc.HasBlock(),
	})
	writeJSON(w, http.StatusOK, egressPolicySaveResponse{
		PolicyID: pol.ID, Revision: rev.Revision, Hash: rev.Hash, YAML: yamlText,
	})
}

type egressPolicyPublishRequest struct {
	Revision int    `json:"revision"`
	Mode     string `json:"mode"`
}

// handlePublishEgressPolicy publishes a stored revision. Block content requires
// the block publish permission; publishing it as observe is allowed and is
// clamped before it reaches the agent.
func (s *server) handlePublishEgressPolicy(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	var req egressPolicyPublishRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "请求体不是有效 JSON")
		return
	}
	mode := policy.Mode(req.Mode)
	if mode != policy.ModeObserve && mode != policy.ModeBlock {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "mode 必须是 observe 或 block")
		return
	}
	pol, err := s.policies.GetPolicyByCategory(r.Context(), p.User.OrganizationID, policy.CategoryEgress)
	if errors.Is(err, policy.ErrNotFound) {
		writeError(w, r, http.StatusNotFound, "not_found", "尚未保存模型地址访问控制策略")
		return
	}
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询模型地址访问控制策略失败")
		return
	}
	rev, err := s.policies.GetRevision(r.Context(), p.User.OrganizationID, pol.ID, req.Revision)
	if err != nil {
		writeError(w, r, http.StatusNotFound, "not_found", "策略版本不存在")
		return
	}
	doc, err := policy.ParseEgressPolicy(rev.PolicyYAML)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_egress_policy", err.Error())
		return
	}
	if doc.DefaultAction == policy.EgressActionBlock {
		// Allowlist mode requires a persisted observe dry-run; it is not enabled
		// in P0, so refuse instead of publishing a policy that would block
		// every unlisted endpoint.
		writeError(w, r, http.StatusUnprocessableEntity, "egress_allowlist_dry_run_required", "白名单模式尚未启用，请改用 default_action=allow")
		return
	}
	if mode == policy.ModeBlock {
		if !doc.HasBlock() {
			// Publishing a policy without block content as block is harmless but
			// misleading; keep the mode consistent with the content.
			writeError(w, r, http.StatusBadRequest, "mode_mismatch", "策略没有阻断规则，不能以 block 模式发布")
			return
		}
		if !identity.HasPermission(p.User.Role, identity.PermPoliciesPublishBlock) {
			writeError(w, r, http.StatusForbidden, "egress_permission_denied", "没有发布阻断策略的权限")
			return
		}
		capable, err := s.egressCapableEndpointExists(r.Context(), p.User.OrganizationID)
		if err != nil {
			writeError(w, r, http.StatusInternalServerError, "internal_error", "查询端点出口能力失败")
			return
		}
		if !capable {
			// 没有任何端点能消费 egress 策略时，后端不会把 egress 段下发给它，
			// 发布阻断只会让控制台显示"已发布·阻断"而端点什么都没收到。
			writeError(w, r, http.StatusUnprocessableEntity, "egress_withheld", "当前没有端点声明可执行模型地址出口策略；请先在端点启用 runtime.egress.verified 并重启 Agent")
			return
		}
	} else if !identity.HasPermission(p.User.Role, identity.PermPoliciesPublishObserve) {
		writeError(w, r, http.StatusForbidden, "egress_permission_denied", "没有发布观察策略的权限")
		return
	}
	updated, err := s.policies.PublishRevision(r.Context(), p.User.OrganizationID, pol.ID, rev.Revision, mode)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "发布模型地址访问控制策略失败")
		return
	}
	s.recordAudit(r, "egress_policy.publish", "policy", pol.ID, "success", map[string]any{
		"revision": rev.Revision, "mode": req.Mode, "rules": len(doc.Rules), "has_block": doc.HasBlock(),
	})
	writeJSON(w, http.StatusOK, updated)
}

type egressPolicyRollbackRequest struct {
	ToRevision int    `json:"to_revision"`
	Mode       string `json:"mode"`
}

// handleRollbackEgressPolicy creates a new revision from the target and
// publishes it. The storage Rollback only creates the revision, so publishing
// is an explicit second step; otherwise the UI would report a rollback that
// never reached any agent.
func (s *server) handleRollbackEgressPolicy(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	var req egressPolicyRollbackRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "请求体不是有效 JSON")
		return
	}
	mode := policy.Mode(req.Mode)
	if mode != policy.ModeObserve && mode != policy.ModeBlock {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "mode 必须是 observe 或 block")
		return
	}
	pol, err := s.policies.GetPolicyByCategory(r.Context(), p.User.OrganizationID, policy.CategoryEgress)
	if errors.Is(err, policy.ErrNotFound) {
		writeError(w, r, http.StatusNotFound, "not_found", "尚未保存模型地址访问控制策略")
		return
	}
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询模型地址访问控制策略失败")
		return
	}
	target, err := s.policies.GetRevision(r.Context(), p.User.OrganizationID, pol.ID, req.ToRevision)
	if err != nil {
		writeError(w, r, http.StatusNotFound, "not_found", "目标策略版本不存在")
		return
	}
	doc, err := policy.ParseEgressPolicy(target.PolicyYAML)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_egress_policy", err.Error())
		return
	}
	if mode == policy.ModeBlock {
		if !doc.HasBlock() {
			writeError(w, r, http.StatusBadRequest, "mode_mismatch", "目标版本没有阻断规则，不能以 block 模式发布")
			return
		}
		if !identity.HasPermission(p.User.Role, identity.PermPoliciesPublishBlock) {
			writeError(w, r, http.StatusForbidden, "egress_permission_denied", "没有发布阻断策略的权限")
			return
		}
		capable, err := s.egressCapableEndpointExists(r.Context(), p.User.OrganizationID)
		if err != nil {
			writeError(w, r, http.StatusInternalServerError, "internal_error", "查询端点出口能力失败")
			return
		}
		if !capable {
			writeError(w, r, http.StatusUnprocessableEntity, "egress_withheld", "当前没有端点声明可执行模型地址出口策略；请先在端点启用 runtime.egress.verified 并重启 Agent")
			return
		}
	} else if !identity.HasPermission(p.User.Role, identity.PermPoliciesPublishObserve) {
		writeError(w, r, http.StatusForbidden, "egress_permission_denied", "没有发布观察策略的权限")
		return
	}
	rev, err := s.policies.Rollback(r.Context(), p.User.OrganizationID, pol.ID, req.ToRevision)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "回滚模型地址访问控制策略失败")
		return
	}
	updated, err := s.policies.PublishRevision(r.Context(), p.User.OrganizationID, pol.ID, rev.Revision, mode)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "发布回滚版本失败")
		return
	}
	s.recordAudit(r, "egress_policy.rollback", "policy", pol.ID, "success", map[string]any{
		"to_revision": req.ToRevision, "revision": rev.Revision, "mode": req.Mode,
	})
	writeJSON(w, http.StatusOK, updated)
}

type egressPolicyValidateRequest struct {
	YAML   string               `json:"yaml"`
	Policy *policy.EgressPolicy `json:"policy"`
}

type egressPolicyValidateResponse struct {
	Valid    bool                `json:"valid"`
	Policy   policy.EgressPolicy `json:"policy"`
	HasBlock bool                `json:"has_block"`
	// YAML is the canonical rendering of the normalized policy, used by the
	// console to switch from the rule form to the raw document.
	YAML string `json:"yaml"`
}

// handleValidateEgressPolicy parses and validates a document without storing
// it. It accepts either the canonical YAML or the structured JSON form.
func (s *server) handleValidateEgressPolicy(w http.ResponseWriter, r *http.Request) {
	var req egressPolicyValidateRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "请求体不是有效 JSON")
		return
	}
	var doc policy.EgressPolicy
	var err error
	if req.YAML != "" && req.Policy != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "yaml 与 policy 只能二选一")
		return
	}
	if req.YAML != "" {
		doc, err = policy.ParseEgressPolicy(req.YAML)
	} else if req.Policy != nil {
		doc = req.Policy.Normalize()
		err = doc.Validate()
	} else {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "缺少 yaml 或 policy")
		return
	}
	if err != nil {
		writeError(w, r, http.StatusUnprocessableEntity, "invalid_egress_policy", err.Error())
		return
	}
	doc = doc.Normalize()
	rendered, err := policy.RenderEgressPolicy(doc)
	if err != nil {
		writeError(w, r, http.StatusUnprocessableEntity, "invalid_egress_policy", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, egressPolicyValidateResponse{Valid: true, Policy: doc, HasBlock: doc.HasBlock(), YAML: rendered})
}

// egressCapabilityCounter 由支持按能力计数的端点存储实现。未实现时保持原有
// 发布行为，避免测试替身或旧部署被新增校验打断。
type egressCapabilityCounter interface {
	CountEndpointsWithCapability(ctx context.Context, orgID, capability, state string) (int, error)
}

// egressCapableEndpointExists reports whether at least one endpoint in the
// organization reports the egress policy capability as supported.
func (s *server) egressCapableEndpointExists(ctx context.Context, orgID string) (bool, error) {
	counter, ok := s.inventory.(egressCapabilityCounter)
	if !ok {
		return true, nil
	}
	count, err := counter.CountEndpointsWithCapability(ctx, orgID, "policy:egress:v1", "supported")
	if err != nil {
		return false, err
	}
	return count > 0, nil
}
