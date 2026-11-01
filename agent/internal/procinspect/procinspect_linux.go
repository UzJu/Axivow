//go:build linux

package procinspect

import (
	"context"

	"github.com/UzJu/Axivow/agent/internal/platform"
	"github.com/UzJu/Axivow/agent/internal/platform/linux"
)

// DefaultEnumerator 返回 Linux 的进程枚举器。调用方通常注入自定义枚举器做测试。
func DefaultEnumerator() func(context.Context) ([]platform.Process, error) {
	return linux.New().EnumerateProcesses
}
