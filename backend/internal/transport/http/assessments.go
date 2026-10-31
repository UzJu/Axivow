package httptransport

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/UzJu/Axivow/backend/internal/assessment"
)

type assessmentCreateRequest struct {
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

	templates := append([]string(nil), req.TaskTemplateIDs...)
	sort.Strings(templates)
	canonical := req.AssetVersionID + "|" + strings.Join(detectors, ",") + "|" + strings.Join(templates, ",")
	sum := sha256.Sum256([]byte(canonical))
	requestHash := hex.EncodeToString(sum[:])

	run, err := s.assessments.CreateRun(r.Context(), p.User.OrganizationID, req.AssetVersionID, requestHash, detectors)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "创建评估任务失败")
		return
	}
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
		AssetID:  r.URL.Query().Get("asset_id"),
		Severity: assessment.Severity(r.URL.Query().Get("severity")),
		State:    assessment.FindingState(r.URL.Query().Get("state")),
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
	patch := assessment.FindingPatch{State: req.State, AssigneeID: req.AssigneeID, Comment: req.Comment}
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
		if errors.Is(err, assessment.ErrNotFound) {
			writeError(w, r, http.StatusNotFound, "not_found", "发现不存在")
			return
		}
		writeError(w, r, http.StatusInternalServerError, "internal_error", "更新发现失败")
		return
	}
	writeJSON(w, http.StatusOK, finding)
}

func parseDate(s string) (time.Time, error) {
	return time.Parse("2006-01-02", s)
}
