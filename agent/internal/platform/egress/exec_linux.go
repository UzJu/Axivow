//go:build linux

package egress

import (
	"context"
	"fmt"
	"runtime"

	"github.com/UzJu/Axivow/agent/internal/platform/linux"
)

type linuxExecutor struct{}

func newPlatformExecutor() Executor { return linuxExecutor{} }

// Apply 用一个 nft 事务重建 Axivow 表内的全部 yaml/model 链。
func (linuxExecutor) Apply(ctx context.Context, table string, chains []Chain) (Result, error) {
	if err := validateChains(chains); err != nil {
		return Result{OS: runtime.GOOS, Target: table}, err
	}
	converted := make([]linux.Chain, 0, len(chains))
	for _, chain := range chains {
		rules := make([]linux.EgressRule, 0, len(chain.Rules))
		for _, rule := range chain.Rules {
			cidr, ipv6, port, protocol, action, comment := ruleFields(rule)
			rules = append(rules, linux.EgressRule{
				CIDR:     cidr,
				IPv6:     ipv6,
				Port:     port,
				Protocol: protocol,
				Action:   action,
				Comment:  comment,
			})
		}
		converted = append(converted, linux.Chain{Name: chain.Name, Rules: rules})
	}
	result := Result{OS: runtime.GOOS, Target: table, RuleCount: len(flatRules(chains))}
	if err := linux.ApplyEgressChains(ctx, table, converted); err != nil {
		result.RuleCount = 0
		return result, err
	}
	return result, nil
}

// ApplyChain 只在 Axivow 表内替换一条来源链，其他链保持不变。
func (linuxExecutor) ApplyChain(ctx context.Context, table string, chain Chain) (Result, error) {
	if err := ValidateChainForLinux(chain); err != nil {
		return Result{OS: runtime.GOOS, Target: table}, err
	}
	converted, err := linuxChain(chain)
	if err != nil {
		return Result{OS: runtime.GOOS, Target: table}, err
	}
	result := Result{OS: runtime.GOOS, Target: table, RuleCount: len(chain.Rules)}
	if err := linux.ApplyEgressChain(ctx, table, converted); err != nil {
		result.RuleCount = 0
		return result, err
	}
	return result, nil
}

func (linuxExecutor) DeleteChain(ctx context.Context, table, chain string) error {
	return linux.DeleteEgressChain(ctx, table, chain)
}

func (linuxExecutor) Delete(ctx context.Context, table string) error {
	return linux.DeleteEgress(ctx, table)
}

func (linuxExecutor) List(ctx context.Context, table string) (string, error) {
	return linux.ListEgressTable(ctx, table)
}

// ValidateChainForLinux 校验链名与规则可表达性。
func ValidateChainForLinux(chain Chain) error {
	if !ValidChainName(chain.Name) {
		return fmt.Errorf("出口链名 %q 无效（只允许字母、数字和下划线）", chain.Name)
	}
	return nil
}

func linuxChain(chain Chain) (linux.Chain, error) {
	rules := make([]linux.EgressRule, 0, len(chain.Rules))
	for _, rule := range chain.Rules {
		cidr, ipv6, port, protocol, action, comment := ruleFields(rule)
		rules = append(rules, linux.EgressRule{
			CIDR:     cidr,
			IPv6:     ipv6,
			Port:     port,
			Protocol: protocol,
			Action:   action,
			Comment:  comment,
		})
	}
	return linux.Chain{Name: chain.Name, Rules: rules}, nil
}
