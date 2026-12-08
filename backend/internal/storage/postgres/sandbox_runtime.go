package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/UzJu/Axivow/backend/internal/sandbox/protocol"
)

type SandboxFilter = protocol.SandboxFilter

type TransitionFields = protocol.TransitionFields

type LifecycleEvent = protocol.LifecycleEvent

const sandboxColumns = `id, organization_id, type, state, runtime, worker_id, image_ref, image_digest,
 guest_kernel, failure_reason, resource_profile, cpu_milli, memory_mb, pids_limit, disk_mb,
 timeout_seconds, network_policy_id, owner_user_id, owner_agent_id, session_id,
 workspace_mb, workspace_ref, labels, created_at, updated_at, started_at, expires_at, stopped_at, last_activity_at`

func (s *Store) CreateSandbox(ctx context.Context, req protocol.CreateSandboxRequest, idempotencyKey string) (protocol.Sandbox, error) {
	labels, err := json.Marshal(req.Labels)
	if err != nil {
		return protocol.Sandbox{}, fmt.Errorf("labels: %w", err)
	}
	const q = `
INSERT INTO sandbox.sandboxes (
    organization_id, type, state, runtime, image_ref, image_digest,
    resource_profile, cpu_milli, memory_mb, pids_limit, disk_mb, timeout_seconds,
    network_policy_id, owner_user_id, owner_agent_id, session_id, workspace_mb, labels,
    idempotency_key, expires_at
) VALUES ($1,$2,'requested',$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17::jsonb,
          $18, CASE WHEN $19 > 0 THEN now()+make_interval(secs=>$19) ELSE NULL END)
ON CONFLICT (organization_id, idempotency_key) DO UPDATE SET updated_at = sandbox.sandboxes.updated_at
RETURNING ` + sandboxColumns
	row := s.pool.QueryRow(ctx, q, req.OrganizationID, string(req.Type), req.EffectiveRuntime(),
		req.ImageRef, req.ImageDigest, req.Resources.Profile, req.Resources.CPUMilli,
		req.Resources.MemoryMB, req.Resources.PIDs, req.Resources.DiskMB,
		req.Resources.TimeoutSeconds, req.NetworkPolicy, req.Owner.UserID,
		req.Owner.AgentID, req.Owner.SessionID, req.WorkspaceMB, labels, idempotencyKey, req.TTLSeconds)
	return scanSandbox(row)
}

func (s *Store) GetSandbox(ctx context.Context, orgID, id string) (protocol.Sandbox, error) {
	row := s.pool.QueryRow(ctx, `SELECT `+sandboxColumns+` FROM sandbox.sandboxes WHERE organization_id=$1 AND id=$2`, orgID, id)
	sb, err := scanSandbox(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return protocol.Sandbox{}, protocol.ErrSandboxNotFound
	}
	return sb, err
}

// GetSandboxByID 供受 mTLS 保护的 Egress Gateway 解析策略；调用方已由证书认证。
func (s *Store) GetSandboxByID(ctx context.Context, id string) (protocol.Sandbox, error) {
	row := s.pool.QueryRow(ctx, `SELECT `+sandboxColumns+` FROM sandbox.sandboxes WHERE id=$1`, id)
	sb, err := scanSandbox(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return protocol.Sandbox{}, protocol.ErrSandboxNotFound
	}
	return sb, err
}

func (s *Store) ListSandboxes(ctx context.Context, orgID string, f protocol.SandboxFilter) ([]protocol.Sandbox, error) {
	limit := f.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	rows, err := s.pool.Query(ctx, `
SELECT `+sandboxColumns+` FROM sandbox.sandboxes
WHERE organization_id=$1
  AND ($2 = '' OR type = $2)
  AND ($3 = '' OR state = $3)
  AND ($4 = '' OR worker_id = $4)
  AND ($5::timestamptz IS NULL OR created_at < $5)
ORDER BY created_at DESC LIMIT $6`,
		orgID, string(f.Type), string(f.State), f.Worker, nullableTime(f.Cursor), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanSandboxes(rows)
}

func (s *Store) TransitionSandbox(ctx context.Context, orgID, id string, from []protocol.SandboxState, to protocol.SandboxState, f protocol.TransitionFields) (bool, error) {
	states := make([]string, len(from))
	for i, st := range from {
		states[i] = string(st)
	}
	const q = `
UPDATE sandbox.sandboxes SET
    state = $4,
    worker_id = CASE WHEN $5 <> '' THEN $5 ELSE worker_id END,
    failure_reason = CASE WHEN $6 <> '' THEN $6 ELSE failure_reason END,
    guest_kernel = CASE WHEN $7 <> '' THEN $7 ELSE guest_kernel END,
    workspace_ref = CASE WHEN $8 <> '' THEN $8 ELSE workspace_ref END,
    started_at = COALESCE($9, started_at),
    expires_at = CASE WHEN $4 = 'running' THEN COALESCE($10, expires_at) ELSE expires_at END,
    stopped_at = COALESCE($11, stopped_at),
    last_activity_at = COALESCE($12, last_activity_at),
    updated_at = now()
WHERE organization_id = $1 AND id = $2 AND state = ANY($3::text[])
RETURNING id`
	var out string
	err := s.pool.QueryRow(ctx, q, orgID, id, states, string(to), f.WorkerID, f.FailureReason,
		f.GuestKernel, f.WorkspaceRef, f.StartedAt, f.ExpiresAt, f.StoppedAt, f.LastActivityAt).Scan(&out)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

func (s *Store) SetSandboxRuntime(ctx context.Context, orgID, id, runtime, workerID, guestKernel string) error {
	_, err := s.pool.Exec(ctx, `UPDATE sandbox.sandboxes SET runtime=$3, worker_id=$4,
        guest_kernel=CASE WHEN $5 <> '' THEN $5 ELSE guest_kernel END, updated_at=now()
        WHERE organization_id=$1 AND id=$2`, orgID, id, runtime, workerID, guestKernel)
	return err
}

func (s *Store) TouchSandbox(ctx context.Context, orgID, id string, at time.Time) error {
	_, err := s.pool.Exec(ctx, `UPDATE sandbox.sandboxes SET last_activity_at=$3, updated_at=now()
        WHERE organization_id=$1 AND id=$2`, orgID, id, at)
	return err
}

func (s *Store) UpsertWorker(ctx context.Context, w protocol.WorkerStatus) error {
	runtimes, _ := json.Marshal(w.Runtimes)
	primary, _ := json.Marshal(w.Runtime)
	caps, _ := json.Marshal(w.Capabilities)
	_, err := s.pool.Exec(ctx, `
INSERT INTO sandbox.sandbox_workers (id, node_name, address, state, runtime, runtimes, kata_version,
    guest_kernel, docker_version, qemu_version, kvm, nested_virt, capabilities,
    max_sandboxes, active_sandboxes, last_heartbeat_at, updated_at)
VALUES ($1,$2,$3,$4,$5,$6::jsonb,$7,$8,$9,$10,$11,$12,$13::jsonb,$14,$15,$16,now())
ON CONFLICT (id) DO UPDATE SET node_name=$2, address=$3, state=$4, runtime=$5,
    runtimes=$6::jsonb, kata_version=$7, guest_kernel=$8, docker_version=$9,
    qemu_version=$10, kvm=$11, nested_virt=$12, capabilities=$13::jsonb,
    max_sandboxes=$14, active_sandboxes=$15, last_heartbeat_at=$16, updated_at=now()`,
		w.ID, w.NodeName, w.Address, w.State, string(primary), runtimes, w.Runtime.KataVersion,
		w.Runtime.GuestKernel, w.Runtime.DockerVersion, w.Runtime.QEMUVersion, w.Runtime.KVM,
		w.Runtime.NestedVirt, caps, w.MaxSandboxes, w.ActiveSandboxes, w.LastHeartbeat)
	return err
}

func (s *Store) ListWorkers(ctx context.Context) ([]protocol.WorkerStatus, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, node_name, address, state, runtime, runtimes,
        capabilities, max_sandboxes, active_sandboxes, last_heartbeat_at
        FROM sandbox.sandbox_workers ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []protocol.WorkerStatus
	for rows.Next() {
		var w protocol.WorkerStatus
		var runtime, runtimes, caps []byte
		var heartbeat *time.Time
		if err := rows.Scan(&w.ID, &w.NodeName, &w.Address, &w.State, &runtime, &runtimes,
			&caps, &w.MaxSandboxes, &w.ActiveSandboxes, &heartbeat); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(runtime, &w.Runtime)
		w.Runtimes = map[string]protocol.RuntimeInfo{}
		_ = json.Unmarshal(runtimes, &w.Runtimes)
		_ = json.Unmarshal(caps, &w.Capabilities)
		if heartbeat != nil {
			w.LastHeartbeat = *heartbeat
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

func (s *Store) AppendLifecycleEvent(ctx context.Context, ev protocol.LifecycleEvent) error {
	detail := ev.Detail
	if detail == nil {
		detail = map[string]any{}
	}
	b, _ := json.Marshal(detail)
	_, err := s.pool.Exec(ctx, `INSERT INTO sandbox.sandbox_lifecycle_events
        (organization_id, sandbox_id, event, actor, reason, detail)
        VALUES ($1,$2,$3,$4,$5,$6::jsonb)`,
		ev.OrganizationID, ev.SandboxID, ev.Event, ev.Actor, ev.Reason, b)
	return err
}

func (s *Store) ListLifecycleEvents(ctx context.Context, orgID, sandboxID string, limit int) ([]protocol.LifecycleEvent, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.pool.Query(ctx, `SELECT id, event, actor, reason, detail, created_at
        FROM sandbox.sandbox_lifecycle_events WHERE organization_id=$1 AND sandbox_id=$2
        ORDER BY created_at ASC, id ASC LIMIT $3`, orgID, sandboxID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []protocol.LifecycleEvent
	for rows.Next() {
		ev := protocol.LifecycleEvent{OrganizationID: orgID, SandboxID: sandboxID}
		var detail []byte
		if err := rows.Scan(&ev.ID, &ev.Event, &ev.Actor, &ev.Reason, &detail, &ev.CreatedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(detail, &ev.Detail)
		out = append(out, ev)
	}
	return out, rows.Err()
}

func (s *Store) ReapExpired(ctx context.Context, now time.Time) ([]protocol.Sandbox, error) {
	rows, err := s.pool.Query(ctx, `UPDATE sandbox.sandboxes SET state='timed_out', stopped_at=$1, updated_at=now()
        WHERE state='running' AND expires_at IS NOT NULL AND expires_at < $1
        RETURNING `+sandboxColumns, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanSandboxes(rows)
}

func (s *Store) CreateExecution(ctx context.Context, e protocol.Execution) (string, error) {
	var id string
	err := s.pool.QueryRow(ctx, `INSERT INTO sandbox.sandbox_executions
        (organization_id, sandbox_id, argv_summary, started_at)
        VALUES ($1,$2,$3,COALESCE($4, now())) RETURNING id`,
		e.OrganizationID, e.SandboxID, e.ArgvSummary, nullableTime(e.StartedAt)).Scan(&id)
	return id, err
}

func (s *Store) FinishExecution(ctx context.Context, orgID, id string, exitCode int, stdout, stderr string, truncated bool, endedAt time.Time) error {
	_, err := s.pool.Exec(ctx, `UPDATE sandbox.sandbox_executions SET exit_code=$3,
        stdout_summary=$4, stderr_summary=$5, truncated=$6, ended_at=$7
        WHERE organization_id=$1 AND id=$2`, orgID, id, exitCode, stdout, stderr, truncated, endedAt)
	return err
}

func (s *Store) GetExecution(ctx context.Context, orgID, sandboxID, id string) (protocol.Execution, error) {
	row := s.pool.QueryRow(ctx, `SELECT id, organization_id, sandbox_id, argv_summary, exit_code,
        stdout_summary, stderr_summary, truncated, started_at, ended_at
        FROM sandbox.sandbox_executions WHERE organization_id=$1 AND sandbox_id=$2 AND id=$3`, orgID, sandboxID, id)
	return scanExecution(row)
}

func (s *Store) ListExecutions(ctx context.Context, orgID, sandboxID string, limit int) ([]protocol.Execution, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.pool.Query(ctx, `SELECT id, organization_id, sandbox_id, argv_summary, exit_code,
        stdout_summary, stderr_summary, truncated, started_at, ended_at
        FROM sandbox.sandbox_executions WHERE organization_id=$1 AND sandbox_id=$2
        ORDER BY started_at DESC LIMIT $3`, orgID, sandboxID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []protocol.Execution
	for rows.Next() {
		e, err := scanExecution(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (s *Store) AddNetworkEvent(ctx context.Context, ev protocol.NetworkEvent) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO sandbox.sandbox_network_events
        (organization_id, sandbox_id, direction, protocol, host, port, decision, reason, observed_at)
        VALUES ($1,$2,$3,$4,$5,$6,$7,$8,COALESCE($9,now()))`,
		ev.OrganizationID, ev.SandboxID, ev.Direction, ev.Protocol, ev.Host, ev.Port,
		ev.Decision, ev.Reason, nullableTime(ev.ObservedAt))
	return err
}

func (s *Store) ListNetworkEvents(ctx context.Context, orgID, sandboxID string, limit int) ([]protocol.NetworkEvent, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.pool.Query(ctx, `SELECT id, direction, protocol, host, port, decision, reason, observed_at
        FROM sandbox.sandbox_network_events WHERE organization_id=$1 AND sandbox_id=$2
        ORDER BY observed_at DESC LIMIT $3`, orgID, sandboxID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []protocol.NetworkEvent
	for rows.Next() {
		ev := protocol.NetworkEvent{OrganizationID: orgID, SandboxID: sandboxID}
		if err := rows.Scan(&ev.ID, &ev.Direction, &ev.Protocol, &ev.Host, &ev.Port,
			&ev.Decision, &ev.Reason, &ev.ObservedAt); err != nil {
			return nil, err
		}
		out = append(out, ev)
	}
	return out, rows.Err()
}

func (s *Store) CountPersistent(ctx context.Context, orgID string) (int, error) {
	var n int
	err := s.pool.QueryRow(ctx, `SELECT count(*) FROM sandbox.sandboxes
        WHERE organization_id=$1 AND type='persistent' AND state NOT IN ('destroyed','failed','cancelled')`, orgID).Scan(&n)
	return n, err
}

func (s *Store) ReapRetention(ctx context.Context, executionDays, networkDays, lifecycleDays int) error {
	if executionDays > 0 {
		if _, err := s.pool.Exec(ctx, `DELETE FROM sandbox.sandbox_executions
            WHERE started_at < now() - make_interval(days => $1)`, executionDays); err != nil {
			return err
		}
	}
	if networkDays > 0 {
		if _, err := s.pool.Exec(ctx, `DELETE FROM sandbox.sandbox_network_events
            WHERE observed_at < now() - make_interval(days => $1)`, networkDays); err != nil {
			return err
		}
	}
	if lifecycleDays > 0 {
		if _, err := s.pool.Exec(ctx, `DELETE FROM sandbox.sandbox_lifecycle_events
            WHERE created_at < now() - make_interval(days => $1)`, lifecycleDays); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) SandboxCounts(ctx context.Context) (map[protocol.SandboxType]map[protocol.SandboxState]int, error) {
	rows, err := s.pool.Query(ctx, `SELECT type, state, count(*) FROM sandbox.sandboxes GROUP BY type, state`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[protocol.SandboxType]map[protocol.SandboxState]int{}
	for rows.Next() {
		var typ, state string
		var count int
		if err := rows.Scan(&typ, &state, &count); err != nil {
			return nil, err
		}
		if out[protocol.SandboxType(typ)] == nil {
			out[protocol.SandboxType(typ)] = map[protocol.SandboxState]int{}
		}
		out[protocol.SandboxType(typ)][protocol.SandboxState(state)] = count
	}
	return out, rows.Err()
}

func scanSandbox(row pgx.Row) (protocol.Sandbox, error) {
	var sb protocol.Sandbox
	var typ, state, runtime, profile string
	var labels []byte
	var started, expires, stopped, activity *time.Time
	err := row.Scan(&sb.ID, &sb.OrganizationID, &typ, &state, &runtime, &sb.WorkerID,
		&sb.ImageRef, &sb.ImageDigest, &sb.GuestKernel, &sb.FailureReason, &profile,
		&sb.Resources.CPUMilli, &sb.Resources.MemoryMB, &sb.Resources.PIDs,
		&sb.Resources.DiskMB, &sb.Resources.TimeoutSeconds, &sb.NetworkPolicy,
		&sb.Owner.UserID, &sb.Owner.AgentID, &sb.Owner.SessionID,
		&sb.WorkspaceMB, &sb.WorkspaceRef, &labels, &sb.CreatedAt, &sb.UpdatedAt,
		&started, &expires, &stopped, &activity)
	if err != nil {
		return protocol.Sandbox{}, err
	}
	sb.Type, sb.State, sb.Runtime, sb.Resources.Profile = protocol.SandboxType(typ), protocol.SandboxState(state), runtime, profile
	sb.StartedAt, sb.ExpiresAt, sb.StoppedAt, sb.LastActivityAt = started, expires, stopped, activity
	sb.Labels = map[string]string{}
	_ = json.Unmarshal(labels, &sb.Labels)
	return sb, nil
}

func scanSandboxes(rows pgx.Rows) ([]protocol.Sandbox, error) {
	var out []protocol.Sandbox
	for rows.Next() {
		sb, err := scanSandbox(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, sb)
	}
	return out, rows.Err()
}

func scanExecution(row pgx.Row) (protocol.Execution, error) {
	var e protocol.Execution
	var ended *time.Time
	err := row.Scan(&e.ID, &e.OrganizationID, &e.SandboxID, &e.ArgvSummary, &e.ExitCode,
		&e.StdoutSummary, &e.StderrSummary, &e.Truncated, &e.StartedAt, &ended)
	e.EndedAt = ended
	return e, err
}

func nullableTime(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t
}

func (s *Store) CountPersistentWorkspaceMB(ctx context.Context, orgID string) (int64, error) {
	var n int64
	err := s.pool.QueryRow(ctx, `SELECT COALESCE(sum(workspace_mb),0) FROM sandbox.sandboxes
        WHERE organization_id=$1 AND type='persistent' AND state NOT IN ('destroyed','failed','cancelled')`).Scan(&n)
	return n, err
}

func (s *Store) ListActiveSandboxesOnWorker(ctx context.Context, workerID string) ([]protocol.Sandbox, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+sandboxColumns+` FROM sandbox.sandboxes
        WHERE worker_id=$1 AND state IN ('scheduled','creating','running','degraded')`, workerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanSandboxes(rows)
}

func (s *Store) ReapIdleSessions(ctx context.Context, cutoff time.Time) ([]protocol.Sandbox, error) {
	rows, err := s.pool.Query(ctx, `UPDATE sandbox.sandboxes SET state='stopped', stopped_at=now(), updated_at=now()
        WHERE type='session' AND state='running'
          AND COALESCE(last_activity_at, started_at, created_at) < $1
        RETURNING `+sandboxColumns, cutoff)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanSandboxes(rows)
}

const egressPolicyColumns = `id, organization_id, name, rules, created_at, updated_at`

func (s *Store) CreateEgressPolicy(ctx context.Context, p protocol.EgressPolicy) (protocol.EgressPolicy, error) {
	rules, err := json.Marshal(p.Rules)
	if err != nil {
		return protocol.EgressPolicy{}, fmt.Errorf("egress rules: %w", err)
	}
	row := s.pool.QueryRow(ctx, `INSERT INTO sandbox.egress_policies (organization_id, name, rules)
        VALUES ($1,$2,$3::jsonb) RETURNING `+egressPolicyColumns, p.OrganizationID, p.Name, rules)
	return scanEgressPolicy(row)
}

func (s *Store) GetEgressPolicy(ctx context.Context, orgID, id string) (protocol.EgressPolicy, error) {
	row := s.pool.QueryRow(ctx, `SELECT `+egressPolicyColumns+`
        FROM sandbox.egress_policies WHERE organization_id=$1 AND id=$2`, orgID, id)
	p, err := scanEgressPolicy(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return protocol.EgressPolicy{}, protocol.ErrEgressPolicyNotFound
	}
	return p, err
}

func (s *Store) ListEgressPolicies(ctx context.Context, orgID string) ([]protocol.EgressPolicy, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+egressPolicyColumns+`
        FROM sandbox.egress_policies WHERE organization_id=$1 ORDER BY updated_at DESC`, orgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []protocol.EgressPolicy
	for rows.Next() {
		p, err := scanEgressPolicy(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) UpdateEgressPolicy(ctx context.Context, p protocol.EgressPolicy) (protocol.EgressPolicy, error) {
	rules, err := json.Marshal(p.Rules)
	if err != nil {
		return protocol.EgressPolicy{}, fmt.Errorf("egress rules: %w", err)
	}
	row := s.pool.QueryRow(ctx, `UPDATE sandbox.egress_policies SET name=$3, rules=$4::jsonb, updated_at=now()
        WHERE organization_id=$1 AND id=$2 RETURNING `+egressPolicyColumns,
		p.OrganizationID, p.ID, p.Name, rules)
	out, err := scanEgressPolicy(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return protocol.EgressPolicy{}, protocol.ErrEgressPolicyNotFound
	}
	return out, err
}

func (s *Store) DeleteEgressPolicy(ctx context.Context, orgID, id string) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM sandbox.egress_policies WHERE organization_id=$1 AND id=$2`, orgID, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return protocol.ErrEgressPolicyNotFound
	}
	return nil
}

func scanEgressPolicy(row pgx.Row) (protocol.EgressPolicy, error) {
	var p protocol.EgressPolicy
	var rules []byte
	if err := row.Scan(&p.ID, &p.OrganizationID, &p.Name, &rules, &p.CreatedAt, &p.UpdatedAt); err != nil {
		return protocol.EgressPolicy{}, err
	}
	p.Rules = []protocol.EgressRule{}
	_ = json.Unmarshal(rules, &p.Rules)
	return p, nil
}
