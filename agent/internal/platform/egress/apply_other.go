//go:build !darwin && !linux && !windows

package egress

import (
	"context"
	"fmt"
	"runtime"

	"github.com/UzJu/Axivow/agent/internal/platform"
)

// Apply 在当前 OS 明确不支持系统出口强制，不会静默成功。
func Apply(_ context.Context, plan Plan) (Result, error) {
	return Result{OS: runtime.GOOS, DefaultAction: plan.DefaultAction},
		fmt.Errorf("%w: 当前 OS 不支持系统出口强制", platform.ErrUnsupported)
}

// Restore 在当前 OS 无规则可恢复。
func Restore(_ context.Context) error {
	return fmt.Errorf("%w: 当前 OS 不支持系统出口强制", platform.ErrUnsupported)
}

// Supported 报告当前 OS 是否有出口强制实现。
func Supported() bool { return false }
