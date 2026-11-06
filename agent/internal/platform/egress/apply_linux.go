//go:build linux

package egress

import (
	"context"
	"runtime"

	"github.com/UzJu/Axivow/agent/internal/platform/linux"
)

// Apply 在单个 nft 事务中替换 Axivow 独占表。失败时返回明确错误；nft 事务
// 失败不会破坏已有规则。
func Apply(ctx context.Context, plan Plan) (Result, error) {
	rules := make([]linux.EgressRule, 0, len(plan.Rules))
	for _, rule := range plan.Rules {
		item := linux.EgressRule{
			Port:     rule.Port,
			Protocol: string(rule.Protocol),
			Action:   string(rule.Action),
			Comment:  rule.Comment,
		}
		if rule.Network != nil {
			item.CIDR = rule.Network.String()
			item.IPv6 = rule.Network.IP.To4() == nil
		}
		rules = append(rules, item)
	}
	result := Result{
		OS:            runtime.GOOS,
		Target:        linux.DefaultEgressTable,
		DefaultAction: plan.DefaultAction,
	}
	if err := linux.ApplyEgress(ctx, linux.DefaultEgressTable, rules); err != nil {
		return result, err
	}
	result.RuleCount = len(plan.Rules)
	return result, nil
}

// Restore 删除 Axivow 表；表不存在时视为成功。
func Restore(ctx context.Context) error {
	return linux.DeleteEgress(ctx, linux.DefaultEgressTable)
}

// Supported 报告当前 OS 是否有出口强制实现。
func Supported() bool { return true }
