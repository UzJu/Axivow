package httptransport

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/UzJu/Axivow/backend/internal/assessment"
	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/inventory"
)

func (s *server) handleListAssets(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	filter := assetFilterFromQuery(r)
	assets, next, err := s.assets.ListAssets(r.Context(), p.User.OrganizationID, r.URL.Query().Get("cursor"), parseLimit(r), filter)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询资产失败")
		return
	}
	total, err := s.assets.CountAssets(r.Context(), p.User.OrganizationID, filter)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "统计资产失败")
		return
	}
	if assets == nil {
		assets = []inventory.Asset{}
	}
	writeListWithTotal(w, assets, next, total)
}

// assetFilterFromQuery parses the list filters. Product and endpoint filters
// match through endpoint observations, not the organization-level asset row.
func assetFilterFromQuery(r *http.Request) inventory.AssetFilter {
	q := r.URL.Query()
	filter := inventory.AssetFilter{
		Query:        strings.TrimSpace(q.Get("q")),
		AssetType:    inventory.AssetType(q.Get("asset_type")),
		AgentProduct: q.Get("agent_product"),
		EndpointID:   q.Get("endpoint_id"),
	}
	if ap := q.Get("approved"); ap != "" {
		v := ap == "true"
		filter.Approved = &v
	}
	return filter
}

type assetDetail struct {
	inventory.Asset
	Versions      []inventory.AssetVersion             `json:"versions"`
	Relationships []inventory.AssetRelationship        `json:"relationships"`
	Observations  []inventory.EndpointAssetObservation `json:"observations"`
	// ObservationCount is the full observation count behind the list. The
	// embedded observations are capped at detailObservationLimit; callers that
	// need every endpoint page through /assets/{assetID}/observations and must
	// use this count instead of len(observations).
	ObservationCount int `json:"observation_count"`
}

// detailObservationLimit bounds the observations embedded in the asset detail
// response. A widely installed Skill is observed on every terminal, so the
// detail payload must not grow with the fleet.
const detailObservationLimit = 50

func (s *server) handleGetAsset(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	assetID := r.PathValue("id")
	asset, err := s.assets.GetAsset(r.Context(), p.User.OrganizationID, assetID)
	if err != nil {
		if errors.Is(err, inventory.ErrNotFound) {
			writeError(w, r, http.StatusNotFound, "not_found", "资产不存在")
			return
		}
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询资产失败")
		return
	}
	versions, err := s.assets.GetAssetVersions(r.Context(), p.User.OrganizationID, assetID)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询资产版本失败")
		return
	}
	relationships, _ := s.assets.GetAssetRelationships(r.Context(), p.User.OrganizationID, assetID)
	observations, _, err := s.assets.ListAssetObservations(r.Context(), p.User.OrganizationID, assetID, "", detailObservationLimit, inventory.AssetObservationFilter{})
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询资产观测失败")
		return
	}
	observationCount, err := s.assets.CountAssetObservations(r.Context(), p.User.OrganizationID, assetID, inventory.AssetObservationFilter{})
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "统计资产观测失败")
		return
	}
	if versions == nil {
		versions = []inventory.AssetVersion{}
	}
	if relationships == nil {
		relationships = []inventory.AssetRelationship{}
	}
	if observations == nil {
		observations = []inventory.EndpointAssetObservation{}
	}
	if asset.AssetType == inventory.AssetTypeModelEndpoint {
		for i := range observations {
			observations[i].AddressClass = inventory.ClassifyEndpointMetadata(observations[i].Metadata)
		}
	}
	writeJSON(w, http.StatusOK, assetDetail{
		Asset:            asset,
		Versions:         versions,
		Relationships:    relationships,
		Observations:     observations,
		ObservationCount: observationCount,
	})
}

// observationFilterFromQuery parses the observation list filters. Unknown
// states are rejected instead of silently returning an empty page.
func observationFilterFromQuery(r *http.Request) (inventory.AssetObservationFilter, error) {
	q := r.URL.Query()
	filter := inventory.AssetObservationFilter{
		Query:        strings.TrimSpace(q.Get("q")),
		AgentProduct: strings.TrimSpace(q.Get("agent_product")),
	}
	switch state := q.Get("state"); state {
	case "", "observed", "removed":
		filter.State = state
	default:
		return filter, fmt.Errorf("state 只支持 observed 或 removed")
	}
	return filter, nil
}

func (s *server) handleListAssetObservations(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	orgID := p.User.OrganizationID
	assetID := r.PathValue("id")
	filter, err := observationFilterFromQuery(r)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_filter", err.Error())
		return
	}
	asset, err := s.assets.GetAsset(r.Context(), orgID, assetID)
	if err != nil {
		if errors.Is(err, inventory.ErrNotFound) {
			writeError(w, r, http.StatusNotFound, "not_found", "资产不存在")
			return
		}
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询资产失败")
		return
	}
	observations, next, err := s.assets.ListAssetObservations(r.Context(), orgID, assetID, r.URL.Query().Get("cursor"), parseLimit(r), filter)
	if errors.Is(err, inventory.ErrInvalidCursor) {
		writeError(w, r, http.StatusBadRequest, "invalid_cursor", "分页游标无效，请重新加载列表")
		return
	}
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询资产观测失败")
		return
	}
	total, err := s.assets.CountAssetObservations(r.Context(), orgID, assetID, filter)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "统计资产观测失败")
		return
	}
	if observations == nil {
		observations = []inventory.EndpointAssetObservation{}
	}
	if asset.AssetType == inventory.AssetTypeModelEndpoint {
		for i := range observations {
			observations[i].AddressClass = inventory.ClassifyEndpointMetadata(observations[i].Metadata)
		}
	}
	writeListWithTotal(w, observations, next, total)
}

type assetApprovalRequest struct {
	Approved bool    `json:"approved"`
	OwnerID  *string `json:"owner_id"`
	Reason   string  `json:"reason"`
}

func (s *server) handleApproveAsset(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	var req assetApprovalRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "请求体不是有效 JSON")
		return
	}
	asset, err := s.assets.ApproveAsset(r.Context(), p.User.OrganizationID, r.PathValue("id"), req.Approved, req.OwnerID)
	if err != nil {
		if errors.Is(err, inventory.ErrNotFound) {
			writeError(w, r, http.StatusNotFound, "not_found", "资产不存在")
			return
		}
		writeError(w, r, http.StatusInternalServerError, "internal_error", "更新审批状态失败")
		return
	}
	writeJSON(w, http.StatusOK, asset)
}

type skillPreviewResponse struct {
	AssetID   string                       `json:"asset_id"`
	SHA256    string                       `json:"sha256"`
	Files     []inventory.SkillPreviewFile `json:"files"`
	Truncated bool                         `json:"truncated"`
}

func (s *server) handleGetAssetContent(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	assetID := r.PathValue("id")
	versions, err := s.assets.GetAssetVersions(r.Context(), p.User.OrganizationID, assetID)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询资产内容失败")
		return
	}
	var contentHash string
	requestedHash := r.URL.Query().Get("content_hash")
	if requestedHash != "" {
		// Evidence is bound to the assessed version. Only serve the hash when it
		// belongs to this asset, so a finding can never be paired with a newer,
		// unrelated content version.
		for _, v := range versions {
			if v.ContentHash == requestedHash {
				contentHash = requestedHash
				break
			}
		}
		if contentHash == "" {
			writeError(w, r, http.StatusNotFound, "not_found", "指定内容版本不属于该资产")
			return
		}
	} else {
		for _, v := range versions {
			if v.ContentHash != "" {
				contentHash = v.ContentHash
				break
			}
		}
	}
	if contentHash == "" {
		writeError(w, r, http.StatusNotFound, "not_found", "资产没有已上传的 Skill 内容")
		return
	}
	content, err := s.assets.GetSkillContent(r.Context(), p.User.OrganizationID, contentHash)
	if err != nil {
		writeError(w, r, http.StatusNotFound, "not_found", "Skill 内容不存在")
		return
	}
	// The console reads a bounded JSON preview; the default response stays the
	// original archive for download and external tooling.
	if r.URL.Query().Get("format") == "preview" {
		preview, err := inventory.BuildSkillPreview(content.Archive)
		if err != nil {
			writeError(w, r, http.StatusUnprocessableEntity, "invalid_archive", "Skill 归档无法解析")
			return
		}
		s.auditContentRead(r, assetID, contentHash, "preview")
		writeJSON(w, http.StatusOK, skillPreviewResponse{
			AssetID:   assetID,
			SHA256:    contentHash,
			Files:     preview.Files,
			Truncated: preview.Truncated,
		})
		return
	}
	s.auditContentRead(r, assetID, contentHash, "archive")
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Content-Length", strconv.FormatInt(int64(len(content.Archive)), 10))
	_, _ = w.Write(content.Archive)
}

// auditContentRead records every successful Skill content read. The archive is
// a controlled asset, so who exported which version has to stay traceable.
func (s *server) auditContentRead(r *http.Request, assetID, sha256, format string) {
	s.recordAudit(r, "asset.content.read", "asset", assetID, "success", map[string]any{
		"sha256": sha256,
		"format": format,
	})
}

// handleUploadSkillContent receives a complete, authorized Skill archive. It
// requires the per-Agent Bearer token and resolves organization/endpoint scope
// from the authenticated installation. Browser sessions and forwarded headers
// cannot authorize this endpoint.
func (s *server) handleUploadSkillContent(w http.ResponseWriter, r *http.Request) {
	sha := strings.ToLower(r.PathValue("sha256"))
	if _, err := hex.DecodeString(sha); len(sha) != 64 || err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "sha256 无效")
		return
	}
	if r.Header.Get("Idempotency-Key") == "" {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "缺少 Idempotency-Key")
		return
	}

	inst, ok := s.agentInstallation(r)
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "agent_token_invalid", "Agent 令牌无效或已撤销")
		return
	}

	body := http.MaxBytesReader(w, r.Body, s.skillUploadMax+1)
	data, err := io.ReadAll(body)
	if err != nil {
		writeError(w, r, http.StatusRequestEntityTooLarge, "too_large", "内容超过上传上限")
		return
	}
	if int64(len(data)) > s.skillUploadMax {
		writeError(w, r, http.StatusRequestEntityTooLarge, "too_large", "内容超过上传上限")
		return
	}
	if declared := r.ContentLength; declared >= 0 && int64(len(data)) != declared {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "声明长度与实际字节数不一致")
		return
	}

	sum := sha256.Sum256(data)
	actual := hex.EncodeToString(sum[:])
	if actual != sha {
		writeError(w, r, http.StatusUnprocessableEntity, "hash_mismatch", "内容哈希不匹配，未保存")
		return
	}

	exists, err := s.assets.SkillContentExists(r.Context(), inst.OrganizationID, sha)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "上传失败")
		return
	}
	if exists {
		s.enqueueAutoAssessments(r.Context(), inst.OrganizationID, sha, agentAuditActor(inst))
		w.WriteHeader(http.StatusNoContent)
		return
	}
	// Derive the manifest from the verified gzip body. Older Agents may still
	// send X-Axivow-Manifest, which is intentionally ignored.
	manifest, err := inventory.BuildArchiveManifest(data)
	if err != nil {
		writeError(w, r, http.StatusUnprocessableEntity, "invalid_archive", "Skill 归档无法解析")
		return
	}
	// 关联到已声明的资产版本（按内容哈希），便于评估定位不可变内容。
	var versionID *string
	if id, ok, err := s.assets.FindAssetVersionByHash(r.Context(), inst.OrganizationID, sha); err == nil && ok {
		versionID = &id
	}
	if err := s.assets.StoreSkillContent(r.Context(), inst.OrganizationID, inventory.SkillContent{
		SHA256:         sha,
		AssetVersionID: versionID,
		Archive:        data,
		Manifest:       manifest,
		ByteSize:       int64(len(data)),
	}); err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "上传失败")
		return
	}
	s.enqueueAutoAssessments(r.Context(), inst.OrganizationID, sha, agentAuditActor(inst))
	w.WriteHeader(http.StatusCreated)
}

// skillContentIndex 是按内容哈希反查资产版本的可选端口；实现方必须按组织
// 作用域查询。未实现时上传保持成功，仅跳过自动评估触发。
type skillContentIndex interface {
	ListAssetVersionIDsByHash(ctx context.Context, orgID, contentHash string) ([]string, error)
}

// agentAuditActor records upload-triggered auto runs under the Agent
// installation. The upload endpoint has no browser principal, so the system
// actor would hide which endpoint caused the run.
func agentAuditActor(inst inventory.AgentInstallation) assessment.AuditActor {
	return assessment.AuditActor{Type: "agent", ID: inst.InstallationID}
}

// enqueueAutoAssessments 在上传成功后为同一内容的全部资产版本创建自动评估
// 任务。任何失败只记录日志，绝不影响上传响应；模型不可用时不回退静态。
func (s *server) enqueueAutoAssessments(ctx context.Context, orgID, sha string, actor assessment.AuditActor) {
	if s.autoEnqueuer == nil {
		return
	}
	settingsStore := s.skillAssessmentSettings()
	if settingsStore == nil {
		s.warnAuto("自动评估跳过：评估设置不可用", "org", orgID)
		return
	}
	settings, err := settingsStore.GetSkillAssessmentSettings(ctx, orgID)
	if err != nil {
		s.warnAuto("自动评估跳过：读取评估设置失败", "org", orgID, "error", err)
		return
	}
	if !settings.AutoEnabled {
		s.warnAuto("自动评估跳过：组织已关闭自动评估", "org", orgID)
		return
	}
	index, ok := s.assets.(skillContentIndex)
	if !ok {
		return
	}
	policy, available := s.autoAssessmentPolicy()
	if !available {
		s.warnAuto("自动评估跳过：模型不可用", "org", orgID, "sha256", sha)
		return
	}
	versions, err := index.ListAssetVersionIDsByHash(ctx, orgID, sha)
	if err != nil {
		s.warnAuto("自动评估查询版本失败", "org", orgID, "sha256", sha, "error", err)
		return
	}
	if len(versions) == 0 {
		return
	}
	if actorEnqueuer, ok := s.autoEnqueuer.(assessment.PolicyActorEnqueuer); ok {
		err = actorEnqueuer.EnqueueWithPolicyAs(ctx, orgID, versions, "auto", policy, actor)
	} else if policyEnqueuer, ok := s.autoEnqueuer.(assessment.PolicyEnqueuer); ok {
		err = policyEnqueuer.EnqueueWithPolicy(ctx, orgID, versions, "auto", policy)
	} else {
		err = s.autoEnqueuer.Enqueue(ctx, orgID, versions, "auto")
	}
	if err != nil {
		s.warnAuto("自动评估入队失败", "org", orgID, "sha256", sha, "error", err)
	}
}

// autoAssessmentPolicy 从当前模型配置构建自动评估策略。模型配置通过
// models_file 热更新，因此每次触发都读取当前视图而不是启动时快照。检测器
// 与模型 Profile 来自部署配置；只含 static 时不需要模型。
func (s *server) autoAssessmentPolicy() (assessment.AutoPolicy, bool) {
	detectors := s.autoDetectors
	if len(detectors) == 0 {
		detectors = []string{"ai"}
	}
	policy := assessment.AutoPolicy{
		Detectors:       append([]string(nil), detectors...),
		StaticVersion:   assessment.StaticDetectorVersion,
		SemanticVersion: assessment.SemanticDetectorVersion,
		PromptVersion:   assessment.SemanticPromptVersion,
	}
	if !policy.Has("ai") {
		// 纯静态自动评估不需要模型配置。
		return policy, true
	}
	models := s.models
	if s.modelManager != nil {
		current, err := s.modelManager.Current()
		if err != nil {
			return policy, false
		}
		models = current
	}
	if models == nil {
		return policy, false
	}
	view := models.View()
	if s.autoModelProfile == "" && view.DefaultProfile == "" {
		return policy, false
	}
	profile, err := models.ResolveProfile(s.autoModelProfile)
	if err != nil {
		return policy, false
	}
	policy.ModelDigest = view.ConfigurationHash
	policy.ModelRevision = view.Revision
	policy.ModelProfile = profile.ID
	return policy, true
}

func (s *server) warnAuto(msg string, args ...any) {
	if s.logger != nil {
		s.logger.Warn(msg, args...)
	}
}

// agentInstallation resolves `Authorization: Bearer <agent_token>` to a live
// installation. The presented token is hashed and matched against the stored
// SHA-256; the raw token is never logged or persisted.
func (s *server) agentInstallation(r *http.Request) (inventory.AgentInstallation, bool) {
	token, ok := bearerToken(r.Header.Get("Authorization"))
	if !ok {
		return inventory.AgentInstallation{}, false
	}
	inst, err := s.inventory.GetAgentInstallationByToken(r.Context(), identity.HashToken(token))
	if err != nil {
		return inventory.AgentInstallation{}, false
	}
	return inst, true
}

// bearerToken extracts the credential from an `Authorization: Bearer <token>`
// header value. The scheme comparison is case-insensitive.
func bearerToken(header string) (string, bool) {
	const prefix = "bearer "
	if len(header) <= len(prefix) || !strings.EqualFold(header[:len(prefix)], prefix) {
		return "", false
	}
	token := strings.TrimSpace(header[len(prefix):])
	if token == "" {
		return "", false
	}
	return token, true
}
