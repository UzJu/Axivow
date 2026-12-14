package httptransport

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/rollout"
)

// rolloutAPI is the HTTP-facing rollout surface implemented by
// *rollout.Service. Signatures follow the domain service; the handlers adapt
// domain results to the frozen console contract without reimplementing rules.
type rolloutAPI interface {
	Create(ctx context.Context, orgID, createdBy string, in rollout.CreateInput) (rollout.CreateResult, error)
	List(ctx context.Context, orgID, status, targetVersion, cursor string, limit int) ([]inventory.AgentRollout, string, error)
	Get(ctx context.Context, orgID, rolloutID string) (rollout.Detail, error)
	ListTargets(ctx context.Context, orgID, rolloutID, status, osName, waveID, cursor string, limit int) ([]inventory.RolloutTarget, string, error)
	Start(ctx context.Context, orgID, rolloutID string) (inventory.AgentRollout, error)
	Promote(ctx context.Context, orgID, rolloutID string) (inventory.AgentRollout, error)
	Pause(ctx context.Context, orgID, rolloutID, reason string) (inventory.AgentRollout, error)
	Resume(ctx context.Context, orgID, rolloutID string) (inventory.AgentRollout, error)
	Abort(ctx context.Context, orgID, rolloutID, reason string) (inventory.AgentRollout, error)
	// MetricsSnapshot feeds the unauthenticated deployment-level /metrics
	// exporter; the snapshot is aggregated across the deployment, not scoped
	// to the caller's organization.
	MetricsSnapshot(ctx context.Context) (rollout.MetricsSnapshot, error)
}

// registerAgentRolloutRoutes mounts the rollout management API. Without a
// service the routes stay unregistered, so older embeddings do not expose a
// half-working surface.
func (s *server) registerAgentRolloutRoutes(mux *http.ServeMux) {
	if s.rollouts == nil {
		return
	}
	// Deployment-level rollout metrics. Mounted at the root path and without
	// session authentication like the Gateway /metrics endpoint; production
	// restricts scraping to the operations network at the reverse proxy.
	mux.Handle("GET /metrics", s.requestID(http.HandlerFunc(s.handleRolloutMetrics)))
	// Agent upgrade rollouts: manual wave-based rollout of a signed release.
	mux.Handle("GET /api/v1/agent-rollouts", s.wrap(s.handleListAgentRollouts, identity.PermEndpointsRead))
	mux.Handle("POST /api/v1/agent-rollouts", s.wrap(s.handleCreateAgentRollout, identity.PermEndpointsUpdate))
	mux.Handle("GET /api/v1/agent-rollouts/{id}", s.wrap(s.handleGetAgentRollout, identity.PermEndpointsRead))
	mux.Handle("GET /api/v1/agent-rollouts/{id}/targets", s.wrap(s.handleListAgentRolloutTargets, identity.PermEndpointsRead))
	mux.Handle("POST /api/v1/agent-rollouts/{id}/start", s.wrap(s.handleStartAgentRollout, identity.PermEndpointsUpdate))
	mux.Handle("POST /api/v1/agent-rollouts/{id}/promote", s.wrap(s.handlePromoteAgentRollout, identity.PermEndpointsUpdate))
	mux.Handle("POST /api/v1/agent-rollouts/{id}/pause", s.wrap(s.handlePauseAgentRollout, identity.PermEndpointsUpdate))
	mux.Handle("POST /api/v1/agent-rollouts/{id}/resume", s.wrap(s.handleResumeAgentRollout, identity.PermEndpointsUpdate))
	mux.Handle("POST /api/v1/agent-rollouts/{id}/abort", s.wrap(s.handleAbortAgentRollout, identity.PermEndpointsUpdate))
	mux.Handle("POST /api/v1/agent-rollouts/{id}/rollback", s.wrap(s.handleRollbackAgentRollout, identity.PermEndpointsUpdate))
}

type rolloutScopeDTO struct {
	Type     string            `json:"type"`
	GroupIDs []string          `json:"group_ids"`
	Match    map[string]string `json:"match"`
	Percent  int               `json:"percent"`
}

// toDomain narrows the DTO to the domain scope. Unknown JSON fields are already
// rejected by decodeJSON; scope type rules live in rollout.ValidateScope.
func (s rolloutScopeDTO) toDomain() inventory.RolloutScope {
	scope := inventory.RolloutScope{
		Type:     s.Type,
		GroupIDs: append([]string(nil), s.GroupIDs...),
		Percent:  s.Percent,
	}
	if len(s.Match) > 0 {
		scope.Match = make(map[string]string, len(s.Match))
		for k, v := range s.Match {
			scope.Match[k] = v
		}
	}
	return scope
}

type rolloutWaveSpecDTO struct {
	Percent float64 `json:"percent"`
}

type rolloutCreateRequest struct {
	TargetVersion    string               `json:"target_version"`
	Scope            rolloutScopeDTO      `json:"scope"`
	Waves            []rolloutWaveSpecDTO `json:"waves"`
	FailureThreshold float64              `json:"failure_threshold"`
	// AutoAdvance 省略时默认 true（自动启动并按波自动推进）；显式 false 才是手动模式。
	AutoAdvance     *bool  `json:"auto_advance"`
	WindowStart     string `json:"window_start"`
	WindowEnd       string `json:"window_end"`
	RollbackVersion string `json:"rollback_version"`
	DryRun          bool   `json:"dry_run"`
}

func (req rolloutCreateRequest) autoAdvance() bool {
	return req.AutoAdvance == nil || *req.AutoAdvance
}

type rolloutIssueDTO struct {
	Code        string   `json:"code"`
	Message     string   `json:"message"`
	EndpointIDs []string `json:"endpoint_ids,omitempty"`
}

type rolloutWavePreviewDTO struct {
	Seq       int `json:"seq"`
	Endpoints int `json:"endpoints"`
}

// rolloutPreviewDTO is the frozen console preview shape. The domain report
// carries by_os_arch plus per-wave endpoint lists; this adapter projects it to
// the counts the console renders.
type rolloutPreviewDTO struct {
	Total     int                     `json:"total"`
	ByOS      map[string]int          `json:"by_os"`
	ByArch    map[string]int          `json:"by_arch"`
	ByVersion map[string]int          `json:"by_version"`
	Waves     []rolloutWavePreviewDTO `json:"waves"`
	// ExcludedAlreadyOnVersion 统计因当前版本已不低于目标版本而被排除的端点，
	// dry-run 与随后的正式创建使用同一快照口径。
	ExcludedAlreadyOnVersion int `json:"excluded_already_on_version"`
}

type agentRolloutDetailDTO struct {
	Rollout      inventory.AgentRollout  `json:"rollout"`
	Waves        []inventory.RolloutWave `json:"waves"`
	TargetCounts map[string]int          `json:"target_counts"`
}

// validate works on the DTO so a request cannot reach the domain with a
// partially defaulted shape. Wave count/sum rules stay in the domain.
func (req rolloutCreateRequest) validate() string {
	if strings.TrimSpace(req.TargetVersion) == "" {
		return "缺少 target_version"
	}
	// 创建 API 不暴露内部 endpoints scope；group/labels/percent 的字段规则
	// 与内部回滚校验共用 rollout.ValidateScope，避免两处语义漂移。
	if err := rollout.ValidateScope(req.Scope.toDomain(), false); err != nil {
		return err.Error()
	}
	if len(req.Waves) == 0 {
		return "waves 不能为空"
	}
	for _, w := range req.Waves {
		if w.Percent <= 0 || w.Percent > 100 {
			return "waves.percent 必须在 (0,100] 之间"
		}
	}
	if req.FailureThreshold < 0 || req.FailureThreshold > 1 {
		return "failure_threshold 必须在 [0,1] 之间"
	}
	start, ok := parseRolloutTime(req.WindowStart)
	if req.WindowStart != "" && !ok {
		return "window_start 必须是 RFC 3339 时间"
	}
	end, ok := parseRolloutTime(req.WindowEnd)
	if req.WindowEnd != "" && !ok {
		return "window_end 必须是 RFC 3339 时间"
	}
	if req.WindowStart != "" && req.WindowEnd != "" && !end.After(start) {
		return "window_end 必须晚于 window_start"
	}
	return ""
}

func parseRolloutTime(raw string) (time.Time, bool) {
	if strings.TrimSpace(raw) == "" {
		return time.Time{}, false
	}
	parsed, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return time.Time{}, false
	}
	return parsed, true
}

func (req rolloutCreateRequest) toInput() rollout.CreateInput {
	in := rollout.CreateInput{
		TargetVersion:    strings.TrimSpace(req.TargetVersion),
		Scope:            req.Scope.toDomain(),
		FailureThreshold: req.FailureThreshold,
		AutoAdvance:      req.autoAdvance(),
		RollbackVersion:  strings.TrimSpace(req.RollbackVersion),
		DryRun:           req.DryRun,
	}
	for _, w := range req.Waves {
		in.Waves = append(in.Waves, rollout.WaveSpec{Percent: w.Percent})
	}
	if start, ok := parseRolloutTime(req.WindowStart); ok {
		in.WindowStart = &start
	}
	if end, ok := parseRolloutTime(req.WindowEnd); ok {
		in.WindowEnd = &end
	}
	return in
}

func previewDTO(result rollout.PreflightResult) rolloutPreviewDTO {
	dto := rolloutPreviewDTO{
		Total:                    result.Summary.TotalEndpoints,
		ByOS:                     map[string]int{},
		ByArch:                   map[string]int{},
		ByVersion:                result.Summary.ByFromVersion,
		Waves:                    make([]rolloutWavePreviewDTO, 0, len(result.Waves)),
		ExcludedAlreadyOnVersion: result.Summary.ExcludedAlreadyOnVersion,
	}
	if dto.ByVersion == nil {
		dto.ByVersion = map[string]int{}
	}
	for platform, count := range result.Summary.ByOSArch {
		osName, arch, _ := strings.Cut(platform, "/")
		dto.ByOS[osName] += count
		if arch != "" {
			dto.ByArch[arch] += count
		}
	}
	for _, wave := range result.Waves {
		dto.Waves = append(dto.Waves, rolloutWavePreviewDTO{Seq: wave.Seq, Endpoints: len(wave.Targets)})
	}
	return dto
}

// issuesDTO always returns a non-nil slice so the console can render "[]"
// instead of branching on null.
func issuesDTO(issues []rollout.Issue) []rolloutIssueDTO {
	out := make([]rolloutIssueDTO, 0, len(issues))
	for _, issue := range issues {
		out = append(out, rolloutIssueDTO{Code: string(issue.Code), Message: issue.Message, EndpointIDs: issue.EndpointIDs})
	}
	return out
}

func detailDTO(detail rollout.Detail) agentRolloutDetailDTO {
	waves := detail.Waves
	if waves == nil {
		waves = []inventory.RolloutWave{}
	}
	counts := detail.TargetCounts
	if counts == nil {
		counts = map[string]int{}
	}
	return agentRolloutDetailDTO{Rollout: detail.Rollout, Waves: waves, TargetCounts: counts}
}

// writeRolloutError maps domain sentinels to the frozen API error codes.
func (s *server) writeRolloutError(w http.ResponseWriter, r *http.Request, err error) {
	var preflight *rollout.PreflightError
	switch {
	case errors.As(err, &preflight):
		writeJSON(w, http.StatusBadRequest, errorBody{
			Code: "rollout_preflight_failed", Message: "升级计划预检失败",
			RequestID: requestIDFrom(r.Context()),
			Details:   map[string]any{"issues": issuesDTO(preflight.Issues)},
		})
	case errors.Is(err, rollout.ErrInvalidInput), errors.Is(err, rollout.ErrInvalidWaves):
		writeError(w, r, http.StatusBadRequest, "invalid_request", err.Error())
	case errors.Is(err, inventory.ErrNotFound):
		writeError(w, r, http.StatusNotFound, "not_found", "升级计划不存在")
	case errors.Is(err, inventory.ErrInvalidCursor):
		writeError(w, r, http.StatusBadRequest, "invalid_cursor", "分页游标无效或已过期")
	case errors.Is(err, rollout.ErrDuplicate):
		writeError(w, r, http.StatusConflict, "duplicate_rollout", err.Error())
	case errors.Is(err, rollout.ErrNoVerifiedTargets):
		writeError(w, r, http.StatusConflict, "no_verified_targets", "没有可回滚的已验证端点")
	case errors.Is(err, inventory.ErrRolloutConflict),
		errors.Is(err, inventory.ErrRolloutStateConflict),
		errors.Is(err, rollout.ErrInvalidTransition),
		errors.Is(err, rollout.ErrWaveNotFinished),
		errors.Is(err, rollout.ErrNoActiveWave),
		errors.Is(err, rollout.ErrTargetNotRestarted),
		errors.Is(err, rollout.ErrVersionMismatch):
		writeError(w, r, http.StatusConflict, "rollout_conflict", err.Error())
	default:
		writeError(w, r, http.StatusInternalServerError, "internal_error", "升级计划操作失败")
	}
}

func (s *server) handleCreateAgentRollout(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	var req rolloutCreateRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "请求体不是有效 JSON")
		return
	}
	if msg := req.validate(); msg != "" {
		writeError(w, r, http.StatusBadRequest, "invalid_request", msg)
		return
	}
	result, err := s.rollouts.Create(r.Context(), p.User.OrganizationID, p.User.ID, req.toInput())
	if err != nil {
		s.writeRolloutError(w, r, err)
		return
	}
	if req.DryRun {
		// Preview contract shared with the console: {ok, issues, preview}.
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":      len(result.Preview.Issues) == 0,
			"issues":  issuesDTO(result.Preview.Issues),
			"preview": previewDTO(result.Preview),
		})
		return
	}
	created := result.Rollout
	s.recordAudit(r, "agent.rollout.create", "agent_rollout", created.ID, "success", map[string]any{
		"target_version": created.TargetVersion,
		"waves":          len(req.Waves),
		"auto_advance":   req.autoAdvance(),
		"started":        created.StartedAt != nil,
	})
	writeJSON(w, http.StatusCreated, map[string]any{
		"ok":      true,
		"issues":  []rolloutIssueDTO{},
		"preview": nil,
		"rollout": created,
	})
}

func (s *server) handleListAgentRollouts(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	q := r.URL.Query()
	items, next, err := s.rollouts.List(r.Context(), p.User.OrganizationID,
		strings.TrimSpace(q.Get("status")), strings.TrimSpace(q.Get("target_version")),
		strings.TrimSpace(q.Get("cursor")), parseLimit(r))
	if err != nil {
		s.writeRolloutError(w, r, err)
		return
	}
	if items == nil {
		items = []inventory.AgentRollout{}
	}
	writeList(w, items, next)
}

func (s *server) handleGetAgentRollout(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	detail, err := s.rollouts.Get(r.Context(), p.User.OrganizationID, r.PathValue("id"))
	if err != nil {
		s.writeRolloutError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, detailDTO(detail))
}

func (s *server) handleListAgentRolloutTargets(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	q := r.URL.Query()
	items, next, err := s.rollouts.ListTargets(r.Context(), p.User.OrganizationID, r.PathValue("id"),
		strings.TrimSpace(q.Get("status")), strings.TrimSpace(q.Get("os")),
		strings.TrimSpace(q.Get("wave_id")), strings.TrimSpace(q.Get("cursor")), parseLimit(r))
	if err != nil {
		s.writeRolloutError(w, r, err)
		return
	}
	if items == nil {
		items = []inventory.RolloutTarget{}
	}
	writeList(w, items, next)
}
