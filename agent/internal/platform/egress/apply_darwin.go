//go:build darwin

package egress

import (
	"context"
	"runtime"

	"github.com/UzJu/Axivow/agent/internal/platform/darwin"
)

// Apply 把计划装载进 Axivow 独占的 pf anchor 并启用 pf。失败时返回明确错误；
// pfctl 装载是 anchor 级原子替换，不会破坏原有规则。
func Apply(ctx context.Context, plan Plan) (Result, error) {
	rules := make([]darwin.EgressRule, 0, len(plan.Rules))
	for _, rule := range plan.Rules {
		item := darwin.EgressRule{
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
		Target:        darwin.DefaultEgressAnchor,
		DefaultAction: plan.DefaultAction,
	}
	if err := darwin.ApplyEgress(ctx, darwin.DefaultEgressAnchor, rules); err != nil {
		return result, err
	}
	result.RuleCount = len(plan.Rules)
	return result, nil
}

// Restore 清空 Axivow anchor；不关闭 pf，避免影响其他产品的规则。
func Restore(ctx context.Context) error {
	return darwin.FlushEgress(ctx, darwin.DefaultEgressAnchor)
}

// Supported 报告当前 OS 是否有出口强制实现。
func Supported() bool { return true }
