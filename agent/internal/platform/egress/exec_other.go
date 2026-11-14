//go:build !darwin && !linux && !windows

package egress

import (
	"context"
	"fmt"
	"runtime"

	"github.com/UzJu/Axivow/agent/internal/platform"
)

type unsupportedExecutor struct{}

func newPlatformExecutor() Executor { return unsupportedExecutor{} }

// Apply 在当前 OS 明确不支持系统出口强制，不会静默成功。
func (unsupportedExecutor) Apply(_ context.Context, table string, chains []Chain) (Result, error) {
	return Result{OS: runtime.GOOS, Target: table, DefaultAction: firstDefaultAction(chains)},
		fmt.Errorf("%w: 当前 OS 不支持系统出口强制", platform.ErrUnsupported)
}

// ApplyChain 在当前 OS 明确不支持系统出口强制。
func (unsupportedExecutor) ApplyChain(_ context.Context, table string, chain Chain) (Result, error) {
	return Result{OS: runtime.GOOS, Target: table}, fmt.Errorf("%w: 当前 OS 不支持系统出口强制", platform.ErrUnsupported)
}

// DeleteChain 在当前 OS 无规则可删除；幂等成功。
func (unsupportedExecutor) DeleteChain(_ context.Context, _, _ string) error { return nil }

// Delete 在当前 OS 无规则可删除；幂等成功，卸载不会被阻断。
func (unsupportedExecutor) Delete(_ context.Context, _ string) error { return nil }

// List 在当前 OS 没有可读取的表。
func (unsupportedExecutor) List(_ context.Context, _ string) (string, error) { return "", nil }

func firstDefaultAction(chains []Chain) Action {
	for _, chain := range chains {
		for _, rule := range chain.Rules {
			if rule.Comment == DefaultDenyComment {
				return ActionDeny
			}
		}
	}
	return ActionAllow
}
