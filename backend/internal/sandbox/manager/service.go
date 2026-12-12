package manager

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/UzJu/Axivow/backend/internal/sandbox"
	"github.com/UzJu/Axivow/backend/internal/sandbox/protocol"
)

var (
	ErrWorkerUnavailable = errors.New("sandbox worker unavailable")
	ErrExecutionNotFound = errors.New("execution not found")
	ErrQuotaExceeded     = errors.New("persistent sandbox quota exceeded")
	ErrSandboxNotRunning = errors.New("sandbox is not running")
)

type Store interface {
	CreateSandbox(context.Context, protocol.CreateSandboxRequest, string) (protocol.Sandbox, error)
	GetSandbox(context.Context, string, string) (protocol.Sandbox, error)
	ListSandboxes(context.Context, string, protocol.SandboxFilter) ([]protocol.Sandbox, error)
	TransitionSandbox(context.Context, string, string, []protocol.SandboxState, protocol.SandboxState, protocol.TransitionFields) (bool, error)
	SetSandboxRuntime(context.Context, string, string, string, string, string) error
	TouchSandbox(context.Context, string, string, time.Time) error
	ListWorkers(context.Context) ([]protocol.WorkerStatus, error)
	UpsertWorker(context.Context, protocol.WorkerStatus) error
	AppendLifecycleEvent(context.Context, protocol.LifecycleEvent) error
	ReapExpired(context.Context, time.Time) ([]protocol.Sandbox, error)
	CreateExecution(context.Context, protocol.Execution) (string, error)
	FinishExecution(context.Context, string, string, int, string, string, bool, time.Time) error
	GetExecution(context.Context, string, string, string) (protocol.Execution, error)
	ListExecutions(context.Context, string, string, protocol.PageCursor, int) ([]protocol.Execution, error)
	ListLifecycleEvents(context.Context, string, string, protocol.PageCursor, int) ([]protocol.LifecycleEvent, error)
	AddNetworkEvent(context.Context, protocol.NetworkEvent) error
	ListNetworkEvents(context.Context, string, string, protocol.PageCursor, int) ([]protocol.NetworkEvent, error)
	CountPersistent(context.Context, string) (int, error)
	CountPersistentWorkspaceMB(context.Context, string) (int64, error)
	ListActiveSandboxesOnWorker(context.Context, string) ([]protocol.Sandbox, error)
	ReapIdleSessions(context.Context, time.Time) ([]protocol.Sandbox, error)
	CreateEgressPolicy(context.Context, protocol.EgressPolicy) (protocol.EgressPolicy, error)
	GetEgressPolicy(context.Context, string, string) (protocol.EgressPolicy, error)
	ListEgressPolicies(context.Context, string) ([]protocol.EgressPolicy, error)
	UpdateEgressPolicy(context.Context, protocol.EgressPolicy) (protocol.EgressPolicy, error)
	DeleteEgressPolicy(context.Context, string, string) error
	GetSandboxByID(context.Context, string) (protocol.Sandbox, error)
	SandboxCounts(context.Context) (map[protocol.SandboxType]map[protocol.SandboxState]int, error)
	ReapRetention(context.Context, int, int, int) error
}

type WorkerPool interface {
	Create(context.Context, string, string, protocol.CreateSandboxRequest) (protocol.WorkerCreateResult, error)
	Exec(context.Context, string, string, protocol.ExecRequest) (protocol.ExecResult, error)
	Destroy(context.Context, string, string) error
	Stop(context.Context, string, string) error
	Assessment(context.Context, string, string, protocol.AssessmentTask) (sandbox.Observation, error)
	ListFiles(context.Context, string, string, string) ([]protocol.FileEntry, error)
	ReadFile(context.Context, string, string, string) (protocol.FileContent, error)
	WriteFile(context.Context, string, string, string, []byte) (protocol.FileContent, error)
	Upsert(protocol.WorkerStatus) error
	Remove(id string)
}

type Options struct {
	MaxPersistentPerOrg            int
	MaxPersistentWorkspaceMBPerOrg int64
	SessionIdleTimeout             time.Duration
	Now                            func() time.Time
}

type Service struct {
	logger  *slog.Logger
	store   Store
	workers WorkerPool
	opts    Options

	createCount    atomic.Int64
	createNanos    atomic.Int64
	destroyCount   atomic.Int64
	destroyNanos   atomic.Int64
	reconcileOK    atomic.Int64
	reconcileError atomic.Int64
}

func NewService(logger *slog.Logger, store Store, workers WorkerPool, opts Options) *Service {
	if logger == nil {
		logger = slog.Default()
	}
	if opts.MaxPersistentPerOrg <= 0 {
		opts.MaxPersistentPerOrg = 20
	}
	if opts.MaxPersistentWorkspaceMBPerOrg <= 0 {
		opts.MaxPersistentWorkspaceMBPerOrg = 50 * 1024
	}
	return &Service{logger: logger, store: store, workers: workers, opts: opts}
}

func (s *Service) now() time.Time {
	if s.opts.Now != nil {
		return s.opts.Now()
	}
	return time.Now()
}

func (s *Service) Create(ctx context.Context, req protocol.CreateSandboxRequest, idempotencyKey string) (protocol.Sandbox, error) {
	start := time.Now()
	defer func() {
		s.createCount.Add(1)
		s.createNanos.Add(time.Since(start).Nanoseconds())
	}()
	return s.create(ctx, req, idempotencyKey)
}

func (s *Service) create(ctx context.Context, req protocol.CreateSandboxRequest, idempotencyKey string) (protocol.Sandbox, error) {
	if err := protocol.ValidateCreate(req); err != nil {
		return protocol.Sandbox{}, err
	}
	if idempotencyKey == "" || len(idempotencyKey) > 128 {
		return protocol.Sandbox{}, errors.New("idempotency key 必须在 1–128 字符")
	}
	req.EgressRules = nil
	if req.NetworkPolicy != "" {
		p, err := s.store.GetEgressPolicy(ctx, req.OrganizationID, req.NetworkPolicy)
		if err != nil {
			return protocol.Sandbox{}, err
		}
		req.EgressRules = p.Rules
	}
	if req.Type == protocol.SandboxPersistent {
		count, err := s.store.CountPersistent(ctx, req.OrganizationID)
		if err != nil {
			return protocol.Sandbox{}, err
		}
		if count >= s.opts.MaxPersistentPerOrg {
			return protocol.Sandbox{}, ErrQuotaExceeded
		}
		used, err := s.store.CountPersistentWorkspaceMB(ctx, req.OrganizationID)
		if err != nil {
			return protocol.Sandbox{}, err
		}
		if used+req.WorkspaceMB > s.opts.MaxPersistentWorkspaceMBPerOrg {
			return protocol.Sandbox{}, ErrQuotaExceeded
		}
	}
	sb, err := s.store.CreateSandbox(ctx, req, idempotencyKey)
	if err != nil {
		return protocol.Sandbox{}, err
	}
	if sb.State != protocol.StateRequested {
		return sb, nil
	}
	return s.scheduleAndCreate(ctx, sb, req)
}

func (s *Service) scheduleAndCreate(ctx context.Context, sb protocol.Sandbox, req protocol.CreateSandboxRequest) (protocol.Sandbox, error) {
	workers, err := s.store.ListWorkers(ctx)
	if err != nil {
		return protocol.Sandbox{}, err
	}
	w, err := SelectWorkerForType(workers, req.Type, req.EffectiveRuntime(), req.NetworkPolicy != "", req.Resources)
	if err != nil {
		s.fail(ctx, sb, err.Error())
		return protocol.Sandbox{}, err
	}
	if ok, err := s.store.TransitionSandbox(ctx, sb.OrganizationID, sb.ID,
		[]protocol.SandboxState{sb.State}, protocol.StateScheduled,
		protocol.TransitionFields{WorkerID: w.ID}); err != nil || !ok {
		return s.store.GetSandbox(ctx, sb.OrganizationID, sb.ID)
	}
	if ok, err := s.store.TransitionSandbox(ctx, sb.OrganizationID, sb.ID,
		[]protocol.SandboxState{protocol.StateScheduled}, protocol.StateCreating,
		protocol.TransitionFields{WorkerID: w.ID}); err != nil || !ok {
		return s.store.GetSandbox(ctx, sb.OrganizationID, sb.ID)
	}
	created, err := s.workers.Create(ctx, w.ID, sb.ID, req)
	if err != nil {
		s.fail(ctx, sb, err.Error())
		return protocol.Sandbox{}, err
	}
	if created.Runtime.Name != req.EffectiveRuntime() {
		_ = s.workers.Destroy(ctx, w.ID, sb.ID)
		s.fail(ctx, sb, "runtime_mismatch")
		return protocol.Sandbox{}, fmt.Errorf("runtime_mismatch: 请求 %s，实际 %s", req.EffectiveRuntime(), created.Runtime.Name)
	}
	_ = s.store.SetSandboxRuntime(ctx, sb.OrganizationID, sb.ID, created.Runtime.Name, w.ID, created.Runtime.GuestKernel)
	now := s.now()
	var expires *time.Time
	if req.TTLSeconds > 0 {
		t := now.Add(time.Duration(req.TTLSeconds) * time.Second)
		expires = &t
	}
	_, _ = s.store.TransitionSandbox(ctx, sb.OrganizationID, sb.ID,
		[]protocol.SandboxState{protocol.StateCreating}, protocol.StateRunning,
		protocol.TransitionFields{WorkerID: w.ID, GuestKernel: created.Runtime.GuestKernel,
			StartedAt: &now, ExpiresAt: expires, LastActivityAt: &now})
	_ = s.store.AppendLifecycleEvent(ctx, protocol.LifecycleEvent{
		OrganizationID: sb.OrganizationID, SandboxID: sb.ID, Event: "running",
		Detail: map[string]any{"worker_id": w.ID, "runtime": created.Runtime.Name}})
	return s.store.GetSandbox(ctx, sb.OrganizationID, sb.ID)
}

func (s *Service) fail(ctx context.Context, sb protocol.Sandbox, reason string) {
	_, _ = s.store.TransitionSandbox(ctx, sb.OrganizationID, sb.ID,
		[]protocol.SandboxState{protocol.StateRequested, protocol.StateScheduled, protocol.StateCreating},
		protocol.StateFailed, protocol.TransitionFields{FailureReason: truncate(reason, 500)})
	_ = s.store.AppendLifecycleEvent(ctx, protocol.LifecycleEvent{
		OrganizationID: sb.OrganizationID, SandboxID: sb.ID, Event: "failed", Reason: truncate(reason, 500)})
}

func (s *Service) Get(ctx context.Context, orgID, id string) (protocol.Sandbox, error) {
	return s.store.GetSandbox(ctx, orgID, id)
}

func (s *Service) List(ctx context.Context, orgID string, f protocol.SandboxFilter) ([]protocol.Sandbox, error) {
	return s.store.ListSandboxes(ctx, orgID, f)
}

func (s *Service) Delete(ctx context.Context, orgID, id, reason string) error {
	start := time.Now()
	defer func() {
		s.destroyCount.Add(1)
		s.destroyNanos.Add(time.Since(start).Nanoseconds())
	}()
	sb, err := s.store.GetSandbox(ctx, orgID, id)
	if err != nil {
		return err
	}
	if sb.State == protocol.StateDestroyed {
		return nil
	}
	if sb.State == protocol.StateDestroying {
		if err := s.workers.Destroy(ctx, sb.WorkerID, id); err != nil {
			// 不能把未实际销毁的容器标记为 destroyed；保留 destroying 供重试。
			return err
		}
		_, _ = s.store.TransitionSandbox(ctx, orgID, id, []protocol.SandboxState{sb.State}, protocol.StateDestroyed, protocol.TransitionFields{})
		return nil
	}
	if ok, _ := s.store.TransitionSandbox(ctx, orgID, id,
		[]protocol.SandboxState{sb.State}, protocol.StateDestroying, protocol.TransitionFields{FailureReason: reason}); !ok {
		return nil
	}
	if err := s.workers.Destroy(ctx, sb.WorkerID, id); err != nil {
		return err
	}
	now := s.now()
	if _, err := s.store.TransitionSandbox(ctx, orgID, id,
		[]protocol.SandboxState{protocol.StateDestroying}, protocol.StateDestroyed,
		protocol.TransitionFields{StoppedAt: &now}); err != nil {
		return err
	}
	return s.store.AppendLifecycleEvent(ctx, protocol.LifecycleEvent{
		OrganizationID: orgID, SandboxID: id, Event: "destroyed", Reason: reason})
}

func (s *Service) Exec(ctx context.Context, orgID, id string, req protocol.ExecRequest) (protocol.ExecResult, error) {
	if err := protocol.ValidateExec(req); err != nil {
		return protocol.ExecResult{}, err
	}
	sb, err := s.store.GetSandbox(ctx, orgID, id)
	if err != nil {
		return protocol.ExecResult{}, err
	}
	if sb.State != protocol.StateRunning {
		return protocol.ExecResult{}, ErrSandboxNotRunning
	}
	execID, err := s.store.CreateExecution(ctx, protocol.Execution{
		OrganizationID: orgID, SandboxID: id, ArgvSummary: argvSummary(req.Argv), StartedAt: s.now()})
	if err != nil {
		return protocol.ExecResult{}, err
	}
	result, err := s.workers.Exec(ctx, sb.WorkerID, id, req)
	_ = s.store.FinishExecution(ctx, orgID, execID, result.ExitCode, truncate(result.Stdout, 32<<10),
		truncate(result.Stderr, 32<<10), result.Truncated, s.now())
	_ = s.store.TouchSandbox(ctx, orgID, id, s.now())
	return result, err
}

func (s *Service) Assessment(ctx context.Context, task protocol.AssessmentTask) (sandbox.Observation, error) {
	if task.OrganizationID == "" || task.TaskID == "" || task.Attempt <= 0 {
		return sandbox.Observation{}, errors.New("assessment 需要 organization_id、task_id 与正数 attempt")
	}
	workers, err := s.store.ListWorkers(ctx)
	if err != nil {
		return sandbox.Observation{}, err
	}
	resources := protocol.ResourceSpec{Profile: "small", CPUMilli: 1000, MemoryMB: 512, PIDs: 128, TimeoutSeconds: 300}
	runtime := "runc"
	w, err := SelectWorkerForType(workers, protocol.SandboxTask, runtime, false, resources)
	if errors.Is(err, ErrNoWorker) {
		// 只有“没有 runc 节点”才尝试 kata；容量不足必须失败，不能静默换 runtime。
		runtime = "kata"
		w, err = SelectWorkerForType(workers, protocol.SandboxTask, runtime, false, resources)
	}
	if err != nil {
		return sandbox.Observation{}, err
	}
	req := protocol.CreateSandboxRequest{
		OrganizationID: task.OrganizationID,
		Type:           protocol.SandboxTask,
		Runtime:        runtime,
		ImageRef:       task.ImageRef,
		ImageDigest:    task.ImageDigest,
		Resources:      resources,
		TTLSeconds:     900,
		Labels: map[string]string{
			"consumer": "skill-assessment", "task_id": task.TaskID,
			"attempt": fmt.Sprintf("%d", task.Attempt),
		},
	}
	if err := protocol.ValidateCreate(req); err != nil {
		return sandbox.Observation{}, err
	}
	key := fmt.Sprintf("assessment-run-%s-%d", task.TaskID, task.Attempt)
	sb, err := s.store.CreateSandbox(ctx, req, key)
	if err != nil {
		return sandbox.Observation{}, err
	}
	if sb.State != protocol.StateRequested {
		return sandbox.Observation{}, ErrAssessmentConflict
	}
	for _, step := range []struct{ from, to protocol.SandboxState }{
		{protocol.StateRequested, protocol.StateScheduled},
		{protocol.StateScheduled, protocol.StateCreating},
	} {
		ok, err := s.store.TransitionSandbox(ctx, sb.OrganizationID, sb.ID,
			[]protocol.SandboxState{step.from}, step.to, protocol.TransitionFields{WorkerID: w.ID})
		if err != nil || !ok {
			return sandbox.Observation{}, ErrAssessmentConflict
		}
	}
	execID, _ := s.store.CreateExecution(ctx, protocol.Execution{
		OrganizationID: task.OrganizationID, SandboxID: sb.ID, ArgvSummary: "assessment harness", StartedAt: s.now()})
	task.Runtime = runtime
	obs, err := s.workers.Assessment(ctx, w.ID, sb.ID, task)
	if err != nil {
		s.fail(ctx, sb, err.Error())
		_ = s.store.FinishExecution(ctx, task.OrganizationID, execID, -1, "", truncate(err.Error(), 4096), false, s.now())
		return obs, err
	}
	actualRuntime := obs.Evidence.Runtime
	if actualRuntime != "" {
		_ = s.store.SetSandboxRuntime(ctx, task.OrganizationID, sb.ID, actualRuntime, w.ID, "")
	}
	if obs.State == "failed" || obs.State == "timed_out" {
		s.fail(ctx, sb, obs.TerminationReason)
		_ = s.store.FinishExecution(ctx, task.OrganizationID, execID, obs.ExitCode,
			truncate(obs.LogSummary, 32<<10), truncate(obs.TerminationReason, 4096), false, s.now())
		return obs, nil
	}
	now := s.now()
	_, _ = s.store.TransitionSandbox(ctx, task.OrganizationID, sb.ID,
		[]protocol.SandboxState{protocol.StateCreating}, protocol.StateRunning,
		protocol.TransitionFields{WorkerID: w.ID, StartedAt: &now})
	_, _ = s.store.TransitionSandbox(ctx, task.OrganizationID, sb.ID,
		[]protocol.SandboxState{protocol.StateRunning}, protocol.StateCompleted,
		protocol.TransitionFields{StoppedAt: &now})
	_ = s.store.FinishExecution(ctx, task.OrganizationID, execID, obs.ExitCode,
		truncate(obs.LogSummary, 32<<10), "", false, s.now())
	return obs, nil
}

func argvSummary(argv []string) string {
	const limit = 512
	out := ""
	for _, a := range argv {
		if out != "" {
			out += " "
		}
		out += a
		if len(out) >= limit {
			return out[:limit] + "…"
		}
	}
	return out
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
