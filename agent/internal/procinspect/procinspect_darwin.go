//go:build darwin

package procinspect

import (
	"context"

	"github.com/UzJu/Axivow/agent/internal/platform"
	"github.com/UzJu/Axivow/agent/internal/platform/darwin"
)

// DefaultEnumerator 返回 macOS 的进程枚举器。调用方通常注入自定义枚举器做测试。
func DefaultEnumerator() func(context.Context) ([]platform.Process, error) {
	return darwin.New().EnumerateProcesses
}
