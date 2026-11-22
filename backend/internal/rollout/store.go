package rollout

import (
	"context"
	"time"

	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// ReleaseLoader 返回当前发布索引；生产使用 inventory.LoadReleaseIndex 包装，
// 测试注入固定目录或固定列表。禁止在 rollout 包内读取环境变量。
type ReleaseLoader func() ([]inventory.AgentRelease, error)

// Store 是 rollout 用例所需的最小持久化端口，由
// backend/internal/storage/postgres.Store 实现。
type Store interface {
	ListGroupEndpoints(ctx context.Context, orgID string, groupIDs []string) ([]inventory.Endpoint, error)
	ActiveRolloutEndpointIDs(ctx context.Context, orgID string) (map[string]string, error)
	CreateRollout(ctx context.Context, orgID string, r inventory.AgentRollout, waves []inventory.RolloutWave, targets []inventory.RolloutTargetDraft) (inventory.AgentRollout, error)
	GetRollout(ctx context.Context, orgID, rolloutID string) (inventory.AgentRollout, error)
	ListRollouts(ctx context.Context, orgID string, filter inventory.RolloutFilter) ([]inventory.AgentRollout, string, error)
	ListRolloutWaves(ctx context.Context, orgID, rolloutID string) ([]inventory.RolloutWave, error)
	ListRolloutTargets(ctx context.Context, orgID, rolloutID string, filter inventory.RolloutTargetFilter) ([]inventory.RolloutTarget, string, error)
	GetRolloutTarget(ctx context.Context, orgID, rolloutID, endpointID string) (inventory.RolloutTarget, error)
	// GetRestartedTargetByEndpoint 按端点索引读取唯一的 restarted target；
	// 心跳确认走该路径，避免扫描组织内全部非终态 target。
	GetRestartedTargetByEndpoint(ctx context.Context, orgID, endpointID string) (inventory.RolloutTarget, bool, error)
	ApplyRolloutTransition(ctx context.Context, orgID string, t inventory.RolloutTransition) error
	CreateAction(ctx context.Context, orgID string, a runtime.Action) (runtime.Action, error)
	ActionIDByIdempotencyKey(ctx context.Context, orgID, key string) (string, error)
	MarkTargetOffered(ctx context.Context, orgID, targetID, actionID string) (bool, error)
	// GetAction 用于传输层外观方法把 action 反查回 rollout target：upgrade
	// action 的 TargetID 是端点 ID，Parameters["rollout_id"] 是计划 ID。
	// postgres.Store 已实现同签名方法。
	GetAction(ctx context.Context, orgID, actionID string) (runtime.Action, error)
}

// Option 配置 Service。
type Option func(*Service)

// WithClock 注入时钟；测试使用固定时间，生产使用系统时钟。
func WithClock(now func() time.Time) Option {
	return func(s *Service) {
		if now != nil {
			s.now = now
		}
	}
}
