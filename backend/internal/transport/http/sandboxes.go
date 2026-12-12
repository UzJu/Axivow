package httptransport

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/sandbox/protocol"
)

// SandboxAPI is the console-facing subset of the Sandbox Manager client.
type SandboxAPI interface {
	CreateSandbox(context.Context, string, protocol.SandboxType, string, protocol.Owner, int64, string) (protocol.Sandbox, error)
	ListSandboxes(context.Context, string, protocol.SandboxFilter) ([]protocol.Sandbox, error)
	GetSandbox(context.Context, string, string) (protocol.Sandbox, error)
	DeleteSandbox(context.Context, string, string, string) error
	ListWorkers(context.Context) ([]protocol.WorkerStatus, error)
	ListExecutions(context.Context, string, string, string, int) (protocol.Page[protocol.Execution], error)
	ListEvents(context.Context, string, string, string, int) (protocol.Page[protocol.LifecycleEvent], error)
	GetExecutionLogs(context.Context, string, string, string) (protocol.Execution, error)
	ListNetworkEvents(context.Context, string, string, string, int) (protocol.Page[protocol.NetworkEvent], error)
	Exec(context.Context, string, string, protocol.ExecRequest) (protocol.ExecResult, error)
	StopSandbox(context.Context, string, string, string) error
	StartSandbox(context.Context, string, string, string) (protocol.Sandbox, error)
	ListFiles(context.Context, string, string, string, int, int) (protocol.FilePage, error)
	ReadFile(context.Context, string, string, string) (protocol.FileContent, error)
	WriteFile(context.Context, string, string, string, []byte) (protocol.FileContent, error)
	ListEgressPolicies(context.Context, string) ([]protocol.EgressPolicy, error)
	CreateEgressPolicy(context.Context, string, string, []protocol.EgressRule) (protocol.EgressPolicy, error)
	UpdateEgressPolicy(context.Context, string, string, string, []protocol.EgressRule) (protocol.EgressPolicy, error)
	DeleteEgressPolicy(context.Context, string, string) error
}

type SkillRunnerStatus func() protocol.WorkerStatus

func (s *server) sandboxUnavailable(w http.ResponseWriter, r *http.Request) bool {
	if s.sandboxes != nil {
		return false
	}
	writeError(w, r, http.StatusServiceUnavailable, "sandbox_manager_unavailable", "Sandbox Manager 未配置")
	return true
}

func (s *server) handleListSandboxes(w http.ResponseWriter, r *http.Request) {
	if s.sandboxUnavailable(w, r) {
		return
	}
	p, _ := principalFrom(r.Context())
	limit := parseLimit(r)
	f := protocol.SandboxFilter{
		Type:   protocol.SandboxType(r.URL.Query().Get("type")),
		State:  protocol.SandboxState(r.URL.Query().Get("state")),
		Worker: r.URL.Query().Get("worker_id"), Limit: limit + 1,
	}
	if raw := r.URL.Query().Get("before"); raw != "" {
		t, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			writeError(w, r, http.StatusBadRequest, "invalid_cursor", "before 必须是 RFC3339 时间")
			return
		}
		f.Cursor = t
	}
	items, err := s.sandboxes.ListSandboxes(r.Context(), p.User.OrganizationID, f)
	if err != nil {
		s.writeSandboxError(w, r, err)
		return
	}
	// 以最后一条的创建时间作为下一页游标；列表按 created_at DESC 排序，
	// 下一页查询使用 created_at < cursor。多取一条只用于判断是否还有更多。
	next := ""
	if len(items) > limit {
		items = items[:limit]
		next = items[len(items)-1].CreatedAt.UTC().Format(time.RFC3339Nano)
	}
	writeList(w, emptyIfNil(items), next)
}

func (s *server) handleGetSandbox(w http.ResponseWriter, r *http.Request) {
	if s.sandboxUnavailable(w, r) {
		return
	}
	p, _ := principalFrom(r.Context())
	sb, err := s.sandboxes.GetSandbox(r.Context(), p.User.OrganizationID, r.PathValue("id"))
	if err != nil {
		s.writeSandboxError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, sb)
}

func (s *server) handleCreateSandbox(w http.ResponseWriter, r *http.Request) {
	if s.sandboxUnavailable(w, r) {
		return
	}
	p, _ := principalFrom(r.Context())
	var body struct {
		Type          protocol.SandboxType `json:"type"`
		Runtime       string               `json:"runtime"`
		WorkspaceMB   int64                `json:"workspace_mb"`
		NetworkPolicy string               `json:"network_policy_id"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "请求体无效")
		return
	}
	if body.Type != protocol.SandboxSession && body.Type != protocol.SandboxPersistent {
		writeError(w, r, http.StatusBadRequest, "invalid_type", "只允许创建 session 或 persistent")
		return
	}
	if body.Runtime == "" {
		if s.sandboxRuncEnabled {
			body.Runtime = "runc"
		} else {
			body.Runtime = "kata"
		}
	}
	if body.Runtime == "runc" && !s.sandboxRuncEnabled {
		writeError(w, r, http.StatusForbidden, "runc_disabled", "部署已禁用普通 Docker 容器")
		return
	}
	if body.Runtime != "runc" && body.Runtime != "kata" {
		writeError(w, r, http.StatusBadRequest, "invalid_runtime", "runtime 必须是 runc 或 kata")
		return
	}
	if body.WorkspaceMB < 64 || body.WorkspaceMB > 102400 {
		writeError(w, r, http.StatusBadRequest, "invalid_workspace", "workspace_mb 必须在 64 到 102400 之间")
		return
	}
	sb, err := s.sandboxes.CreateSandbox(r.Context(), p.User.OrganizationID, body.Type, body.Runtime,
		protocol.Owner{UserID: p.User.ID}, body.WorkspaceMB, body.NetworkPolicy)
	if err != nil {
		s.writeSandboxError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, sb)
}

func (s *server) handleDeleteSandbox(w http.ResponseWriter, r *http.Request) {
	if s.sandboxUnavailable(w, r) {
		return
	}
	p, _ := principalFrom(r.Context())
	var body struct {
		Reason string `json:"reason"`
	}
	_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body)
	if len(body.Reason) == 0 || len(body.Reason) > 200 {
		writeError(w, r, http.StatusBadRequest, "invalid_reason", "reason 必须为 1–200 字符")
		return
	}
	if err := s.sandboxes.DeleteSandbox(r.Context(), p.User.OrganizationID, r.PathValue("id"), body.Reason); err != nil {
		s.writeSandboxError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func (s *server) handleSandboxExecutions(w http.ResponseWriter, r *http.Request) {
	if s.sandboxUnavailable(w, r) {
		return
	}
	p, _ := principalFrom(r.Context())
	page, err := s.sandboxes.ListExecutions(r.Context(), p.User.OrganizationID, r.PathValue("id"),
		r.URL.Query().Get("cursor"), parseLimit(r))
	if err != nil {
		s.writeSandboxError(w, r, err)
		return
	}
	writeList(w, emptyIfNil(page.Items), page.NextCursor)
}

func (s *server) handleSandboxEvents(w http.ResponseWriter, r *http.Request) {
	if s.sandboxUnavailable(w, r) {
		return
	}
	p, _ := principalFrom(r.Context())
	page, err := s.sandboxes.ListEvents(r.Context(), p.User.OrganizationID, r.PathValue("id"),
		r.URL.Query().Get("cursor"), parseLimit(r))
	if err != nil {
		s.writeSandboxError(w, r, err)
		return
	}
	writeList(w, emptyIfNil(page.Items), page.NextCursor)
}

func (s *server) handleSandboxLogs(w http.ResponseWriter, r *http.Request) {
	if s.sandboxUnavailable(w, r) {
		return
	}
	p, _ := principalFrom(r.Context())
	execID := r.URL.Query().Get("execution_id")
	if execID == "" {
		writeError(w, r, http.StatusBadRequest, "missing_execution_id", "execution_id 必填")
		return
	}
	item, err := s.sandboxes.GetExecutionLogs(r.Context(), p.User.OrganizationID, r.PathValue("id"), execID)
	if err != nil {
		s.writeSandboxError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *server) handleSandboxNetworkEvents(w http.ResponseWriter, r *http.Request) {
	if s.sandboxUnavailable(w, r) {
		return
	}
	p, _ := principalFrom(r.Context())
	page, err := s.sandboxes.ListNetworkEvents(r.Context(), p.User.OrganizationID, r.PathValue("id"),
		r.URL.Query().Get("cursor"), parseLimit(r))
	if err != nil {
		s.writeSandboxError(w, r, err)
		return
	}
	writeList(w, emptyIfNil(page.Items), page.NextCursor)
}

func (s *server) handleSandboxExec(w http.ResponseWriter, r *http.Request) {
	if s.sandboxUnavailable(w, r) {
		return
	}
	p, _ := principalFrom(r.Context())
	var req protocol.ExecRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "请求体无效")
		return
	}
	result, err := s.sandboxes.Exec(r.Context(), p.User.OrganizationID, r.PathValue("id"), req)
	if err != nil {
		s.writeSandboxError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *server) handleStopSandbox(w http.ResponseWriter, r *http.Request) {
	if s.sandboxUnavailable(w, r) {
		return
	}
	p, _ := principalFrom(r.Context())
	if err := s.sandboxes.StopSandbox(r.Context(), p.User.OrganizationID, r.PathValue("id"), p.User.ID); err != nil {
		s.writeSandboxError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) handleStartSandbox(w http.ResponseWriter, r *http.Request) {
	if s.sandboxUnavailable(w, r) {
		return
	}
	p, _ := principalFrom(r.Context())
	sb, err := s.sandboxes.StartSandbox(r.Context(), p.User.OrganizationID, r.PathValue("id"), p.User.ID)
	if err != nil {
		s.writeSandboxError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, sb)
}

func (s *server) handleSandboxFiles(w http.ResponseWriter, r *http.Request) {
	if s.sandboxUnavailable(w, r) {
		return
	}
	p, _ := principalFrom(r.Context())
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	if offset < 0 {
		offset = 0
	}
	page, err := s.sandboxes.ListFiles(r.Context(), p.User.OrganizationID, r.PathValue("id"),
		r.URL.Query().Get("path"), offset, parseLimit(r))
	if err != nil {
		s.writeSandboxError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": emptyIfNil(page.Items), "total": page.Total})
}

func (s *server) handleReadSandboxFile(w http.ResponseWriter, r *http.Request) {
	if s.sandboxUnavailable(w, r) {
		return
	}
	p, _ := principalFrom(r.Context())
	content, err := s.sandboxes.ReadFile(r.Context(), p.User.OrganizationID, r.PathValue("id"), r.URL.Query().Get("path"))
	if err != nil {
		s.writeSandboxError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, content)
}

func (s *server) handleWriteSandboxFile(w http.ResponseWriter, r *http.Request) {
	if s.sandboxUnavailable(w, r) {
		return
	}
	p, _ := principalFrom(r.Context())
	var body struct {
		Path    string `json:"path"`
		Content []byte `json:"content"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "请求体无效")
		return
	}
	content, err := s.sandboxes.WriteFile(r.Context(), p.User.OrganizationID, r.PathValue("id"), body.Path, body.Content)
	if err != nil {
		s.writeSandboxError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, content)
}

func (s *server) handleSandboxWorkers(w http.ResponseWriter, r *http.Request) {
	if s.skillRunnerStatus == nil && s.sandboxUnavailable(w, r) {
		return
	}
	var workers []protocol.WorkerStatus
	if s.sandboxes != nil {
		var err error
		workers, err = s.sandboxes.ListWorkers(r.Context())
		if err != nil {
			s.writeSandboxError(w, r, err)
			return
		}
	}
	if s.skillRunnerStatus != nil {
		workers = append(workers, s.skillRunnerStatus())
	}
	writeJSON(w, http.StatusOK, emptyIfNil(workers))
}

func (s *server) handleSandboxRuntimeOptions(w http.ResponseWriter, r *http.Request) {
	runtimes := []string{"kata"}
	defaultRuntime := "kata"
	if s.sandboxRuncEnabled {
		runtimes = []string{"runc", "kata"}
		defaultRuntime = "runc"
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"runtimes": runtimes, "default": defaultRuntime,
		"manager_configured": s.sandboxes != nil, "skill_runner_configured": s.skillRunnerStatus != nil,
	})
}

func (s *server) writeSandboxError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, protocol.ErrInvalidCursor):
		writeError(w, r, http.StatusBadRequest, "invalid_cursor", "分页游标无效")
	case errors.Is(err, protocol.ErrSandboxNotFound):
		writeError(w, r, http.StatusNotFound, "sandbox_not_found", "沙箱不存在")
	case errors.Is(err, protocol.ErrExecutionNotFound):
		writeError(w, r, http.StatusNotFound, "execution_not_found", "执行记录不存在")
	default:
		writeError(w, r, http.StatusBadGateway, "sandbox_manager_error", err.Error())
	}
}

var _ = identity.PermSandboxesRead
