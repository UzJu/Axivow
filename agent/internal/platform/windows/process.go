//go:build windows

package windows

import (
	"context"
	"fmt"

	"github.com/UzJu/Axivow/agent/internal/platform"
)

const probeOS = "windows"

// Probe 仅声明 Windows 探针能力与接口。主体实现（Toolhelp32Snapshot 等）必须在
// Windows 实机上完成并验证，当前所有采集方法返回 ErrUnsupported。
type Probe struct{}

// New 返回 Windows Probe 骨架。
func New() platform.Probe { return &Probe{} }

// OS 返回平台名。
func (*Probe) OS() string { return probeOS }

// Capabilities 返回 Windows 探针能力矩阵（当前均为 planned）。
func (*Probe) Capabilities() []platform.Capability {
	return platform.CapabilitiesForOS(probeOS)
}

// EnumerateProcesses 待实机实现：Toolhelp32Snapshot / Process32First / Process32Next，
// 并处理 32/64 位进程跨位数读取与受保护进程的权限错误。
func (*Probe) EnumerateProcesses(context.Context) ([]platform.Process, error) {
	return nil, fmt.Errorf("%w: 进程枚举需实机实现 Toolhelp32Snapshot", platform.ErrUnsupported)
}
