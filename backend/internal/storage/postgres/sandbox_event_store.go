package postgres

import (
	"context"
	"encoding/json"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/UzJu/Axivow/backend/internal/sandbox/protocol"
)

// 本文件承载沙箱生命周期事件、执行记录与网络事件：均为按时间排序的追加流，
// 列表查询使用 (时间, id) keyset 游标并多取一条判断是否还有下一页。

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

func (s *Store) ListLifecycleEvents(ctx context.Context, orgID, sandboxID string, cursor protocol.PageCursor, limit int) ([]protocol.LifecycleEvent, error) {
	limit = normalizeEventLimit(limit)
	cursorAt, cursorSeq, err := cursorTimeSeq(cursor)
	if err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `SELECT id, event, actor, reason, detail, created_at
        FROM sandbox.sandbox_lifecycle_events WHERE organization_id=$1 AND sandbox_id=$2
          AND ($3::timestamptz IS NULL OR (created_at, id) > ($3::timestamptz, $4::bigint))
        ORDER BY created_at ASC, id ASC LIMIT $5`, orgID, sandboxID, cursorAt, cursorSeq, limit+1)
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

func (s *Store) ListExecutions(ctx context.Context, orgID, sandboxID string, cursor protocol.PageCursor, limit int) ([]protocol.Execution, error) {
	limit = normalizeEventLimit(limit)
	cursorAt, cursorID, err := cursorTimeUUID(cursor)
	if err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `SELECT id, organization_id, sandbox_id, argv_summary, exit_code,
        stdout_summary, stderr_summary, truncated, started_at, ended_at
        FROM sandbox.sandbox_executions WHERE organization_id=$1 AND sandbox_id=$2
          AND ($3::timestamptz IS NULL OR (started_at, id) < ($3::timestamptz, $4::uuid))
        ORDER BY started_at DESC, id DESC LIMIT $5`, orgID, sandboxID, cursorAt, cursorID, limit+1)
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

func (s *Store) ListNetworkEvents(ctx context.Context, orgID, sandboxID string, cursor protocol.PageCursor, limit int) ([]protocol.NetworkEvent, error) {
	limit = normalizeEventLimit(limit)
	cursorAt, cursorSeq, err := cursorTimeSeq(cursor)
	if err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `SELECT id, direction, protocol, host, port, decision, reason, observed_at
        FROM sandbox.sandbox_network_events WHERE organization_id=$1 AND sandbox_id=$2
          AND ($3::timestamptz IS NULL OR (observed_at, id) < ($3::timestamptz, $4::bigint))
        ORDER BY observed_at DESC, id DESC LIMIT $5`, orgID, sandboxID, cursorAt, cursorSeq, limit+1)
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

func scanExecution(row pgx.Row) (protocol.Execution, error) {
	var e protocol.Execution
	var ended *time.Time
	err := row.Scan(&e.ID, &e.OrganizationID, &e.SandboxID, &e.ArgvSummary, &e.ExitCode,
		&e.StdoutSummary, &e.StderrSummary, &e.Truncated, &e.StartedAt, &ended)
	e.EndedAt = ended
	return e, err
}

// normalizeEventLimit 与 HTTP 层保持一致：默认 50、上限 200。
func normalizeEventLimit(limit int) int {
	if limit <= 0 {
		return 50
	}
	if limit > 200 {
		return 200
	}
	return limit
}

// cursorTimeSeq 把 bigserial ID 的游标转换为查询参数；无游标时两者都为 NULL，
// 让 (column, id) 行比较整体不生效。
func cursorTimeSeq(cursor protocol.PageCursor) (any, any, error) {
	if cursor.IsZero() {
		return nil, nil, nil
	}
	seq, err := strconv.ParseInt(cursor.ID, 10, 64)
	if err != nil {
		return nil, nil, protocol.ErrInvalidCursor
	}
	return cursor.At, seq, nil
}

// cursorTimeUUID 把 UUID ID 的游标转换为查询参数；空 ID 不能用空串做 ::uuid
// 转换，必须传 NULL。非法 UUID 直接按游标错误返回，避免数据库 500。
func cursorTimeUUID(cursor protocol.PageCursor) (any, any, error) {
	if cursor.IsZero() {
		return nil, nil, nil
	}
	var id pgtype.UUID
	if err := id.Scan(cursor.ID); err != nil {
		return nil, nil, protocol.ErrInvalidCursor
	}
	return cursor.At, cursor.ID, nil
}
