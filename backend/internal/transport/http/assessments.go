package httptransport

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/UzJu/Axivow/backend/internal/assessment"
	"github.com/UzJu/Axivow/backend/internal/sandbox"
)

type assessmentCreateRequest struct {
	ModelProfile    string   `json:"model_profile"`
	IdempotencyKey  string   `json:"idempotency_key"`
	AssetVersionID  string   `json:"asset_version_id"`
	Static          bool     `json:"static"`
	AI              bool     `json:"ai"`
	Sandbox         bool     `json:"sandbox"`
	TaskTemplateIDs []string `json:"task_template_ids"`
}

func (s *server) handleCreateAssessment(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	var req assessmentCreateRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "请求体不是有效 JSON")
		return
	}
	if req.AssetVersionID == "" {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "缺少 asset_version_id")
		return
	}

	if checker, ok := s.assessments.(interface {
		AssessmentContentAvailable(context.Context, string, string) (bool, error)
	}); ok {
		available, err := checker.AssessmentContentAvailable(r.Context(), p.User.OrganizationID, req.AssetVersionID)
		if err != nil {
			writeError(w, r, 400, "invalid_request", "所选内容版本不可用")
			return
		}
		if !available {
			writeError(w, r, 409, "content_unavailable", "所选版本内容尚未上传或已过期，请重新采集")
			return
		}
	}
	if !req.Static && !req.AI && !req.Sandbox {
		req.Static = true
	}
	var detectors []string
	if req.Static {
		detectors = append(detectors, "static")
	}
	if req.AI {
		detectors = append(detectors, "ai")
	}
	if req.Sandbox {
		detectors = append(detectors, "sandbox")
	}

	if req.AI {
		ready := s.readiness()
		if !ready.AI && req.ModelProfile == "" {
			writeError(w, r, 409, ready.AIReason, "AI 检测尚未就绪，请在系统配置中设置默认模型")
			return
		}
	}
	if req.Sandbox && !s.sandboxConfigured {
		writeError(w, r, 409, "sandbox_unavailable", "沙箱尚未部署，请先选择静态或 AI 检测")
		return
	}
	snapshot := assessment.RequestConfig{}
	if req.Sandbox {
		// 沙箱策略修订在提交时绑定，Worker 不依赖部署配置。
		snapshot.SandboxPolicyRevision = sandbox.PolicyRevision(sandbox.EvalRevisionValue(s.sandboxEvalRevision))
	}
	if req.AI {
		snapshot.PromptRevision = assessment.SemanticPromptVersion
		models := s.models
		if s.modelManager != nil {
			var err error
			models, err = s.modelManager.Current()
			if err != nil {
				writeError(w, r, 503, "model_config_unavailable", "模型配置不可读取")
				return
			}
		}
		if models != nil {
			view := models.View()
			snapshot.ModelDigest = view.ConfigurationHash
			snapshot.ModelRevision = view.Revision
			profile, err := models.ResolveProfile(req.ModelProfile)
			if err != nil {
				writeError(w, r, 409, "model_unavailable", "所选模型不可用，请重新选择")
				return
			}
			snapshot.ModelProfile = profile.ID
		}
	}
	if len(req.IdempotencyKey) > 128 {
		writeError(w, r, 400, "invalid_request", "请求标识过长")
		return
	}
	snapshotJSON, _ := json.Marshal(snapshot)
	templates := append([]string(nil), req.TaskTemplateIDs...)
	sort.Strings(templates)
	canonical := req.IdempotencyKey + "|" + assessment.StaticDetectorVersion + "|" + assessment.SemanticDetectorVersion + "|" + string(snapshotJSON) + "|" + req.AssetVersionID + "|" + strings.Join(detectors, ",") + "|" + strings.Join(templates, ",")
	sum := sha256.Sum256([]byte(canonical))
	requestHash := hex.EncodeToString(sum[:])
	// 快速阶段策略修订绑定所选检测器版本与模型配置，供自动回填去重使用。
	policyRevision := assessment.PolicyRevisionFor(detectors, snapshot.ModelDigest, snapshot.ModelProfile)

	run, err := s.assessments.CreateRunWithMeta(r.Context(), p.User.OrganizationID, req.AssetVersionID, requestHash, policyRevision, detectors, snapshot)
	if err != nil {
		if errors.Is(err, assessment.ErrNotFound) {
			writeError(w, r, http.StatusNotFound, "not_found", "Skill 版本不存在")
			return
		}
		writeError(w, r, http.StatusInternalServerError, "internal_error", "创建评估任务失败")
		return
	}
	s.recordAudit(r, "assessment.create", "assessment", run.ID, "success", map[string]any{"detectors": detectors, "model_revision": snapshot.ModelRevision, "model_profile": snapshot.ModelProfile})
	writeJSON(w, http.StatusCreated, run)
}

func (s *server) handleListAssessments(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	runs, next, err := s.assessments.ListRuns(r.Context(), p.User.OrganizationID, r.URL.Query().Get("cursor"), parseLimit(r))
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询评估任务失败")
		return
	}
	if runs == nil {
		runs = []assessment.Run{}
	}
	writeList(w, runs, next)
}

func (s *server) handleGetAssessment(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	run, err := s.assessments.GetRun(r.Context(), p.User.OrganizationID, r.PathValue("id"))
	if err != nil {
		if errors.Is(err, assessment.ErrNotFound) {
			writeError(w, r, http.StatusNotFound, "not_found", "评估任务不存在")
			return
		}
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询评估任务失败")
		return
	}
	writeJSON(w, http.StatusOK, run)
}

func (s *server) handleListFindings(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	filter := assessment.FindingFilter{
		AssessmentRunID: r.URL.Query().Get("assessment_run_id"),
		AssetID:         r.URL.Query().Get("asset_id"),
		EndpointID:      r.URL.Query().Get("endpoint_id"),
		Severity:        assessment.Severity(r.URL.Query().Get("severity")),
		State:           assessment.FindingState(r.URL.Query().Get("state")),
	}
	findings, next, err := s.assessments.ListFindings(r.Context(), p.User.OrganizationID, r.URL.Query().Get("cursor"), parseLimit(r), filter)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询发现失败")
		return
	}
	if findings == nil {
		findings = []assessment.Finding{}
	}
	writeList(w, findings, next)
}

type findingPatchRequest struct {
	State      *assessment.FindingState `json:"state"`
	AssigneeID *string                  `json:"assignee_id"`
	Comment    *string                  `json:"comment"`
	DueDate    *string                  `json:"due_date"`
}

func (s *server) handleTriageFinding(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	var req findingPatchRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "请求体不是有效 JSON")
		return
	}
	if req.State != nil {
		switch *req.State {
		case assessment.FindingOpen, assessment.FindingTriaged, assessment.FindingRemediationRequested, assessment.FindingAcceptedRisk, assessment.FindingFalsePositive, assessment.FindingResolved:
		default:
			writeError(w, r, 400, "invalid_request", "处置状态无效")
			return
		}
	}
	if req.State != nil && (*req.State == assessment.FindingAcceptedRisk || *req.State == assessment.FindingFalsePositive || *req.State == assessment.FindingResolved || *req.State == assessment.FindingRemediationRequested) && (req.Comment == nil || strings.TrimSpace(*req.Comment) == "") {
		writeError(w, r, 400, "invalid_request", "请填写处理说明")
		return
	}
	if req.State != nil && *req.State == assessment.FindingRemediationRequested && (req.AssigneeID == nil || *req.AssigneeID == "") {
		writeError(w, r, 400, "invalid_request", "请选择修复负责人")
		return
	}
	if req.Comment != nil && len(*req.Comment) > 4000 {
		writeError(w, r, 400, "invalid_request", "处理说明过长")
		return
	}
	name := p.User.DisplayName
	if name == "" {
		name = p.User.Username
	}
	if req.AssigneeID != nil && strings.TrimSpace(*req.AssigneeID) == "" {
		writeError(w, r, 400, "invalid_assignee", "请选择有效的负责人")
		return
	}
	patch := assessment.FindingPatch{State: req.State, AssigneeID: req.AssigneeID, Comment: req.Comment, ActorID: p.User.ID, ActorName: name}
	if req.DueDate != nil && *req.DueDate != "" {
		d, err := parseDate(*req.DueDate)
		if err != nil {
			writeError(w, r, http.StatusBadRequest, "invalid_request", "due_date 无效")
			return
		}
		patch.DueDate = &d
	}
	finding, err := s.assessments.UpdateFinding(r.Context(), p.User.OrganizationID, r.PathValue("id"), patch)
	if err != nil {
		if errors.Is(err, assessment.ErrInvalidPatch) {
			writeError(w, r, 400, "invalid_assignee", "所选负责人不可用")
			return
		}
		if errors.Is(err, assessment.ErrNotFound) {
			writeError(w, r, http.StatusNotFound, "not_found", "发现不存在")
			return
		}
		writeError(w, r, http.StatusInternalServerError, "internal_error", "更新发现失败")
		return
	}
	s.recordAudit(r, "finding.triage", "finding", finding.ID, "success", map[string]any{"state": finding.State, "assessment_run_id": finding.AssessmentRunID})
	writeJSON(w, http.StatusOK, finding)
}

func parseDate(s string) (time.Time, error) {
	return time.Parse("2006-01-02", s)
}

func (s *server) handleCancelAssessment(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	store, ok := s.assessments.(interface {
		CancelAssessment(context.Context, string, string) (assessment.Run, error)
	})
	if !ok {
		writeError(w, r, 503, "unavailable", "取消功能不可用")
		return
	}
	run, err := store.CancelAssessment(r.Context(), p.User.OrganizationID, r.PathValue("id"))
	if err != nil {
		writeError(w, r, 404, "not_found", "任务不存在")
		return
	}
	s.recordAudit(r, "assessment.cancel", "assessment", run.ID, "success", nil)
	writeJSON(w, 200, run)
}
