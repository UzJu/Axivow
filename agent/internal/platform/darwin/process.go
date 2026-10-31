//go:build darwin

package darwin

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/UzJu/Axivow/agent/internal/platform"
)

const (
	probeOS        = "darwin"
	commandTimeout = 3 * time.Second
)

// Probe 是 macOS 的最小安全实现：只调用只读系统命令，不加载内核扩展，
// 不请求 Endpoint Security entitlement 或 Network Extension。
type Probe struct{}

// New 返回 macOS Probe。
func New() platform.Probe { return &Probe{} }

// OS 返回平台名。
func (*Probe) OS() string { return probeOS }

// Capabilities 返回 macOS 探针能力矩阵。
func (*Probe) Capabilities() []platform.Capability {
	return platform.CapabilitiesForOS(probeOS)
}

// EnumerateProcesses 通过 `ps -axo pid=,ppid=,comm=` 获取进程元数据。
// 未绑定 libproc/sysctl，属于最小实现；取得权限失败时返回 permission_denied。
func (*Probe) EnumerateProcesses(ctx context.Context) ([]platform.Process, error) {
	ctx, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()

	out, err := exec.CommandContext(ctx, "ps", "-axo", "pid=,ppid=,comm=").Output()
	if err != nil {
		return nil, psError(err)
	}

	processes := make([]platform.Process, 0, 256)
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 {
			continue
		}
		pid, err := strconv.Atoi(fields[0])
		if err != nil {
			continue
		}
		ppid, err := strconv.Atoi(fields[1])
		if err != nil {
			continue
		}
		// comm 可能包含空格，取前两个字段之后的剩余部分。
		comm := strings.Join(fields[2:], " ")
		process := platform.Process{PID: pid, PPID: ppid, Name: filepath.Base(comm)}
		if strings.HasPrefix(comm, "/") {
			process.Executable = comm
		}
		processes = append(processes, process)
	}
	if len(processes) == 0 {
		return nil, errors.New("ps 输出中没有可解析的进程")
	}
	return processes, nil
}

func psError(err error) error {
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		message := strings.ToLower(string(exitErr.Stderr))
		if strings.Contains(message, "operation not permitted") || strings.Contains(message, "permission denied") {
			return fmt.Errorf("%w: %s", platform.ErrPermissionDenied, strings.TrimSpace(string(exitErr.Stderr)))
		}
	}
	return fmt.Errorf("执行 ps 失败: %w", err)
}
