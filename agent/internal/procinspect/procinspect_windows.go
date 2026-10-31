//go:build windows

package procinspect

import (
	"context"

	"github.com/UzJu/Axivow/agent/internal/platform"
	"github.com/UzJu/Axivow/agent/internal/platform/windows"
)

// DefaultEnumerator 返回 Windows 的进程枚举器。调用方通常注入自定义枚举器做测试。
func DefaultEnumerator() func(context.Context) ([]platform.Process, error) {
	return windows.New().EnumerateProcesses
}
