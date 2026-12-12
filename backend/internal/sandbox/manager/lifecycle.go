package manager

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/UzJu/Axivow/backend/internal/sandbox/protocol"
)

func (s *Service) Stop(ctx context.Context, orgID, id, actor string) error {
	sb, err := s.store.GetSandbox(ctx, orgID, id)
	if err != nil {
		return err
	}
	if sb.State != protocol.StateRunning {
		return ErrSandboxNotRunning
	}
	if err := s.workers.Stop(ctx, sb.WorkerID, id); err != nil {
		return err
	}
	now := s.now()
	if _, err := s.store.TransitionSandbox(ctx, orgID, id,
		[]protocol.SandboxState{protocol.StateRunning}, protocol.StateStopped,
		protocol.TransitionFields{StoppedAt: &now}); err != nil {
		return err
	}
	return s.store.AppendLifecycleEvent(ctx, protocol.LifecycleEvent{
		OrganizationID: orgID, SandboxID: id, Event: "stopped", Actor: actor})
}

func (s *Service) Start(ctx context.Context, orgID, id, actor string) (protocol.Sandbox, error) {
	sb, err := s.store.GetSandbox(ctx, orgID, id)
	if err != nil {
		return protocol.Sandbox{}, err
	}
	if sb.State != protocol.StateStopped && sb.State != protocol.StateDegraded {
		return protocol.Sandbox{}, ErrSandboxNotRunning
	}
	req := protocol.CreateSandboxRequest{
		OrganizationID: sb.OrganizationID, Type: sb.Type, Runtime: sb.Runtime,
		ImageRef: sb.ImageRef, ImageDigest: sb.ImageDigest, Resources: sb.Resources,
		NetworkPolicy: sb.NetworkPolicy, Owner: sb.Owner, WorkspaceMB: sb.WorkspaceMB,
		Labels: sb.Labels,
	}
	workers, err := s.store.ListWorkers(ctx)
	if err != nil {
		return protocol.Sandbox{}, err
	}
	var w protocol.WorkerStatus
	if sb.Type == protocol.SandboxPersistent && sb.WorkerID != "" {
		for _, candidate := range workers {
			if candidate.ID == sb.WorkerID && candidate.State == "ready" {
				w = candidate
				break
			}
		}
		if w.ID == "" {
			return protocol.Sandbox{}, ErrNoWorker
		}
	} else {
		w, err = SelectWorkerForType(workers, sb.Type, sb.Runtime, sb.NetworkPolicy != "", sb.Resources)
		if err != nil {
			return protocol.Sandbox{}, err
		}
	}
	if ok, _ := s.store.TransitionSandbox(ctx, orgID, id,
		[]protocol.SandboxState{sb.State}, protocol.StateScheduled,
		protocol.TransitionFields{WorkerID: w.ID}); !ok {
		return s.store.GetSandbox(ctx, orgID, id)
	}
	if ok, _ := s.store.TransitionSandbox(ctx, orgID, id,
		[]protocol.SandboxState{protocol.StateScheduled}, protocol.StateCreating,
		protocol.TransitionFields{WorkerID: w.ID}); !ok {
		return s.store.GetSandbox(ctx, orgID, id)
	}
	created, err := s.workers.Create(ctx, w.ID, id, req)
	if err != nil {
		s.fail(ctx, sb, err.Error())
		return protocol.Sandbox{}, err
	}
	now := s.now()
	_, _ = s.store.TransitionSandbox(ctx, orgID, id,
		[]protocol.SandboxState{protocol.StateCreating}, protocol.StateRunning,
		protocol.TransitionFields{WorkerID: w.ID, GuestKernel: created.Runtime.GuestKernel,
			StartedAt: &now, LastActivityAt: &now})
	_ = s.store.AppendLifecycleEvent(ctx, protocol.LifecycleEvent{
		OrganizationID: orgID, SandboxID: id, Event: "started", Actor: actor,
		Detail: map[string]any{"worker_id": w.ID, "runtime": created.Runtime.Name}})
	return s.store.GetSandbox(ctx, orgID, id)
}

// Files 返回目录条目。offset/limit 按目录快照切片（limit<=0 表示不截断），
// Total 为该目录全部条目数，供控制台显示全量分页。
func (s *Service) Files(ctx context.Context, orgID, id, dir string, offset, limit int) (protocol.FilePage, error) {
	sb, err := s.store.GetSandbox(ctx, orgID, id)
	if err != nil {
		return protocol.FilePage{}, err
	}
	if sb.State != protocol.StateRunning && sb.State != protocol.StateStopped {
		return protocol.FilePage{}, ErrSandboxNotRunning
	}
	entries, err := s.workers.ListFiles(ctx, sb.WorkerID, id, dir)
	if err != nil {
		return protocol.FilePage{}, err
	}
	total := len(entries)
	if offset < 0 {
		offset = 0
	}
	if offset >= total {
		entries = nil
	} else {
		entries = entries[offset:]
	}
	if limit > 0 && len(entries) > limit {
		entries = entries[:limit]
	}
	return protocol.FilePage{Items: entries, Total: total}, nil
}

func (s *Service) ReadFile(ctx context.Context, orgID, id, filePath string) (protocol.FileContent, error) {
	sb, err := s.store.GetSandbox(ctx, orgID, id)
	if err != nil {
		return protocol.FileContent{}, err
	}
	if sb.State != protocol.StateRunning && sb.State != protocol.StateStopped {
		return protocol.FileContent{}, ErrSandboxNotRunning
	}
	content, err := s.workers.ReadFile(ctx, sb.WorkerID, id, filePath)
	if err == nil && sb.State == protocol.StateRunning {
		_ = s.store.TouchSandbox(ctx, orgID, id, s.now())
	}
	return content, err
}

func (s *Service) WriteFile(ctx context.Context, orgID, id, filePath string, content []byte) (protocol.FileContent, error) {
	sb, err := s.store.GetSandbox(ctx, orgID, id)
	if err != nil {
		return protocol.FileContent{}, err
	}
	if sb.State != protocol.StateRunning && sb.State != protocol.StateStopped {
		return protocol.FileContent{}, ErrSandboxNotRunning
	}
	result, err := s.workers.WriteFile(ctx, sb.WorkerID, id, filePath, content)
	if err == nil && sb.State == protocol.StateRunning {
		_ = s.store.TouchSandbox(ctx, orgID, id, s.now())
	}
	return result, err
}

func (s *Service) NetworkEvents(ctx context.Context, orgID, id, rawCursor string, limit int) (protocol.Page[protocol.NetworkEvent], error) {
	if _, err := s.store.GetSandbox(ctx, orgID, id); err != nil {
		return protocol.Page[protocol.NetworkEvent]{}, err
	}
	cursor, err := protocol.DecodePageCursor(rawCursor)
	if err != nil {
		return protocol.Page[protocol.NetworkEvent]{}, err
	}
	limit = normalizePageLimit(limit)
	items, err := s.store.ListNetworkEvents(ctx, orgID, id, cursor, limit)
	if err != nil {
		return protocol.Page[protocol.NetworkEvent]{}, err
	}
	items, next := protocol.TrimPage(items, limit, func(ev protocol.NetworkEvent) protocol.PageCursor {
		return protocol.PageCursor{At: ev.ObservedAt, ID: strconv.FormatInt(ev.ID, 10)}
	})
	return protocol.Page[protocol.NetworkEvent]{Items: items, NextCursor: next}, nil
}

func (s *Service) RecordNetworkEvent(ctx context.Context, ev protocol.NetworkEvent) error {
	if _, err := s.store.GetSandbox(ctx, ev.OrganizationID, ev.SandboxID); err != nil {
		return err
	}
	return s.store.AddNetworkEvent(ctx, ev)
}

func (s *Service) Executions(ctx context.Context, orgID, sandboxID, rawCursor string, limit int) (protocol.Page[protocol.Execution], error) {
	if _, err := s.store.GetSandbox(ctx, orgID, sandboxID); err != nil {
		return protocol.Page[protocol.Execution]{}, err
	}
	cursor, err := protocol.DecodePageCursor(rawCursor)
	if err != nil {
		return protocol.Page[protocol.Execution]{}, err
	}
	limit = normalizePageLimit(limit)
	items, err := s.store.ListExecutions(ctx, orgID, sandboxID, cursor, limit)
	if err != nil {
		return protocol.Page[protocol.Execution]{}, err
	}
	items, next := protocol.TrimPage(items, limit, func(e protocol.Execution) protocol.PageCursor {
		return protocol.PageCursor{At: e.StartedAt, ID: e.ID}
	})
	return protocol.Page[protocol.Execution]{Items: items, NextCursor: next}, nil
}

func (s *Service) Events(ctx context.Context, orgID, sandboxID, rawCursor string, limit int) (protocol.Page[protocol.LifecycleEvent], error) {
	if _, err := s.store.GetSandbox(ctx, orgID, sandboxID); err != nil {
		return protocol.Page[protocol.LifecycleEvent]{}, err
	}
	cursor, err := protocol.DecodePageCursor(rawCursor)
	if err != nil {
		return protocol.Page[protocol.LifecycleEvent]{}, err
	}
	limit = normalizePageLimit(limit)
	items, err := s.store.ListLifecycleEvents(ctx, orgID, sandboxID, cursor, limit)
	if err != nil {
		return protocol.Page[protocol.LifecycleEvent]{}, err
	}
	items, next := protocol.TrimPage(items, limit, func(ev protocol.LifecycleEvent) protocol.PageCursor {
		return protocol.PageCursor{At: ev.CreatedAt, ID: strconv.FormatInt(ev.ID, 10)}
	})
	return protocol.Page[protocol.LifecycleEvent]{Items: items, NextCursor: next}, nil
}

// normalizePageLimit 与 HTTP 层一致：默认 50、上限 200。
func normalizePageLimit(limit int) int {
	if limit <= 0 {
		return 50
	}
	if limit > 200 {
		return 200
	}
	return limit
}

func (s *Service) Logs(ctx context.Context, orgID, sandboxID, executionID string) (protocol.Execution, error) {
	if _, err := s.store.GetSandbox(ctx, orgID, sandboxID); err != nil {
		return protocol.Execution{}, err
	}
	e, err := s.store.GetExecution(ctx, orgID, sandboxID, executionID)
	if errors.Is(err, protocol.ErrExecutionNotFound) {
		return protocol.Execution{}, ErrExecutionNotFound
	}
	return e, err
}

func (s *Service) Workers(ctx context.Context) ([]protocol.WorkerStatus, error) {
	return s.store.ListWorkers(ctx)
}

func (s *Service) RegisterWorker(ctx context.Context, w protocol.WorkerStatus) error {
	if w.ID == "" || w.Address == "" || w.MaxSandboxes < 1 || w.MaxSandboxes > 1000 {
		return ErrNoWorker
	}
	w.LastHeartbeat = s.now()
	if err := s.store.UpsertWorker(ctx, w); err != nil {
		return err
	}
	if err := s.workers.Upsert(w); err != nil {
		return err
	}
	if w.ActiveSandboxes > w.MaxSandboxes {
		s.logger.Warn("sandbox worker 容量上报超出上限", "worker", w.ID, "active", w.ActiveSandboxes, "max", w.MaxSandboxes)
	}
	return nil
}

// Reconcile marks workers without a recent heartbeat offline, degrades or fails
// their active sandboxes, stops idle sessions, and retries cleanup of expired
// sandboxes. It is safe to call concurrently with request handling.
func (s *Service) Reconcile(ctx context.Context) (err error) {
	defer func() {
		if err != nil {
			s.reconcileError.Add(1)
			return
		}
		s.reconcileOK.Add(1)
	}()
	now := s.now()
	workers, err := s.store.ListWorkers(ctx)
	if err != nil {
		return err
	}
	for _, w := range workers {
		if w.State != "ready" || now.Sub(w.LastHeartbeat) <= 30*time.Second {
			continue
		}
		w.State = "offline"
		_ = s.store.UpsertWorker(ctx, w)
		s.workers.Remove(w.ID)
		active, err := s.store.ListActiveSandboxesOnWorker(ctx, w.ID)
		if err != nil {
			continue
		}
		for _, sb := range active {
			_, _ = s.store.TransitionSandbox(ctx, sb.OrganizationID, sb.ID,
				[]protocol.SandboxState{protocol.StateScheduled, protocol.StateCreating, protocol.StateRunning},
				WorkerLostState(sb.Type), protocol.TransitionFields{FailureReason: "worker_offline"})
		}
	}
	if s.opts.SessionIdleTimeout > 0 {
		idle, err := s.store.ReapIdleSessions(ctx, now.Add(-s.opts.SessionIdleTimeout))
		if err != nil {
			return err
		}
		for _, sb := range idle {
			_ = s.workers.Stop(ctx, sb.WorkerID, sb.ID)
		}
	}
	expired, err := s.store.ReapExpired(ctx, now)
	if err != nil {
		return err
	}
	for _, sb := range expired {
		if sb.State != protocol.StateTimedOut {
			continue
		}
		_ = s.workers.Destroy(ctx, sb.WorkerID, sb.ID)
	}
	return nil
}
