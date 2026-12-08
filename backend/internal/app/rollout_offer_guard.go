package app

import (
	"context"
	"fmt"

	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/runtime"
	"github.com/UzJu/Axivow/backend/internal/storage/postgres"
)

// agentRolloutOfferGuard 镜像 agentgrpc 投递层用于升级中止守卫的
// runtime-store facet（GetRollout + GetRolloutTarget）。agentgrpc 的 facet 是
// 未导出接口，这里声明同形接口，供装配层断言实际传入的 store 仍具备该能力，
// 防止外层 wrapper 静默关闭 abort 守卫。
type agentRolloutOfferGuard interface {
	GetRollout(ctx context.Context, orgID, rolloutID string) (inventory.AgentRollout, error)
	GetRolloutTarget(ctx context.Context, orgID, rolloutID, endpointID string) (inventory.RolloutTarget, error)
}

// 编译期固定：具体存储必须持续提供该 facet。
var _ agentRolloutOfferGuard = (*postgres.Store)(nil)

// requireRolloutOfferGuard 在装配期校验实际传给 agentgrpc.NewServer 的
// runtime store 能回答 rollout target 查询；否则启动失败，而不是让已中止/
// 已终结计划的 upgrade offer 继续投递。
func requireRolloutOfferGuard(rt runtime.Store) error {
	if _, ok := rt.(agentRolloutOfferGuard); !ok {
		return fmt.Errorf("Agent gRPC runtime store %T 未实现 GetRollout/GetRolloutTarget，升级中止守卫会失效", rt)
	}
	return nil
}
