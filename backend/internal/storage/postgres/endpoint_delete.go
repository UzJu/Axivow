package postgres

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

// DeleteEndpoint 永久删除已撤销或已卸载的端点。安装实例、资产、会话、
// 运行时事件、DLP 事件、发布目标等由外键 ON DELETE CASCADE 清理。
// control_actions 及其 control_action_events 保留为操作历史：事件表是
// append-only 且外键为 ON DELETE RESTRICT，不能随端点清除；audit_records
// 同样以文本 target_id 保存删除轨迹。仍在册的端点必须先撤销或卸载，避免
// 一次点击使在线 Agent 失联并清除证据。
func (s *Store) DeleteEndpoint(ctx context.Context, orgID, endpointID string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var status inventory.EndpointStatus
	err = tx.QueryRow(ctx, `
SELECT status FROM endpoints WHERE organization_id = $1 AND id = $2 FOR UPDATE`,
		orgID, endpointID).Scan(&status)
	if errors.Is(err, pgx.ErrNoRows) {
		return inventory.ErrNotFound
	}
	if err != nil {
		return err
	}
	if status != inventory.EndpointRevoked && status != inventory.EndpointUninstalled {
		return inventory.ErrEndpointNotDeletable
	}

	if _, err := tx.Exec(ctx,
		`DELETE FROM endpoints WHERE organization_id = $1 AND id = $2`,
		orgID, endpointID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
