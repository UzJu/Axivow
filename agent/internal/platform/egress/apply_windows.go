//go:build windows

package egress

import (
	"context"
	"fmt"
	"runtime"

	"github.com/UzJu/Axivow/agent/internal/platform"
	"github.com/UzJu/Axivow/agent/internal/platform/windows"
)

// Apply 幂等替换 Axivow 出站防火墙规则组。失败时返回明确错误；netsh 没有
// 事务，部分添加失败会在错误中说明。
//
// default_action=deny 在 Windows 上明确不受支持：Windows 防火墙的 block 规则
// 优先于 allow 规则，用 netsh 生成“拒绝所有 + 放行保护地址”会连 backend 一起
// 阻断并把 Agent 锁死。这里返回 unsupported，而不是假装已覆盖。
func Apply(ctx context.Context, plan Plan) (Result, error) {
	result := Result{
		OS:            runtime.GOOS,
		Target:        windows.DefaultEgressRuleGroup,
		DefaultAction: plan.DefaultAction,
	}
	if plan.DefaultAction == ActionDeny {
		return result, fmt.Errorf("%w: Windows netsh 出站规则无法安全表达 default_action=deny（block 优先于 allow，会锁死 Agent）；请改用显式 deny 规则", platform.ErrUnsupported)
	}
	rules := make([]windows.EgressRule, 0, len(plan.Rules))
	for _, rule := range plan.Rules {
		// Windows Firewall rejects loopback IPv6 addresses and does not filter
		// loopback traffic at all, so the synthetic loopback allow rules are
		// unnecessary here and would make the whole apply fail.
		if rule.Comment == LoopbackComment {
			continue
		}
		item := windows.EgressRule{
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
	if err := windows.ApplyEgress(ctx, windows.DefaultEgressRuleGroup, windows.DefaultEgressRulePrefix, rules); err != nil {
		return result, err
	}
	result.RuleCount = len(plan.Rules)
	return result, nil
}

// Restore 删除 Axivow 规则组；没有匹配规则时视为成功。
func Restore(ctx context.Context) error {
	return windows.DeleteEgress(ctx, windows.DefaultEgressRuleGroup)
}

// Supported 报告当前 OS 是否有出口强制实现。
func Supported() bool { return true }
