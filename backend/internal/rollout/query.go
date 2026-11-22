package rollout

import (
	"context"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

// Detail 是计划详情：计划本体、波次和按 target 状态汇总的计数。控制台详情页
// 与状态动作响应共用这一形状；计数由全部 target 聚合，避免前端分页统计。
type Detail struct {
	Rollout      inventory.AgentRollout
	Waves        []inventory.RolloutWave
	TargetCounts map[string]int
}

// List 返回组织内按创建时间倒序的计划页。
func (s *Service) List(ctx context.Context, orgID, status, cursor string, limit int) ([]inventory.AgentRollout, string, error) {
	return s.store.ListRollouts(ctx, orgID, inventory.RolloutFilter{
		Status: status, Cursor: cursor, Limit: limit,
	})
}

// Get 读取计划详情；未知或跨组织的计划返回 inventory.ErrNotFound。
func (s *Service) Get(ctx context.Context, orgID, rolloutID string) (Detail, error) {
	r, waves, err := s.load(ctx, orgID, rolloutID)
	if err != nil {
		return Detail{}, err
	}
	targets, err := s.allTargets(ctx, orgID, rolloutID)
	if err != nil {
		return Detail{}, err
	}
	counts := make(map[string]int, len(targets))
	for _, target := range targets {
		counts[string(target.Status)]++
	}
	return Detail{Rollout: r, Waves: waves, TargetCounts: counts}, nil
}

// ListTargets 返回计划下的 target 页。未知或跨组织的计划返回
// inventory.ErrNotFound，而不是空列表，避免把“计划不存在”误报为“没有端点”。
func (s *Service) ListTargets(ctx context.Context, orgID, rolloutID, status, osName, cursor string, limit int) ([]inventory.RolloutTarget, string, error) {
	if _, err := s.store.GetRollout(ctx, orgID, rolloutID); err != nil {
		return nil, "", err
	}
	return s.store.ListRolloutTargets(ctx, orgID, rolloutID, inventory.RolloutTargetFilter{
		Status: status, OS: osName, Cursor: cursor, Limit: limit,
	})
}
