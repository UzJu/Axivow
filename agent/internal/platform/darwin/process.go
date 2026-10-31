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

// Probe 是 macOS 的最小安全实现：只调用只读系统命令（ps/lsof），不加载内核扩展，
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

// EnumerateProcesses 通过 `ps -axww -o pid=,ppid=,comm=` 获取进程元数据。
// 未绑定 libproc/sysctl，属于最小实现；-ww 避免长可执行路径被截断。
// ps 因权限被拒时返回 permission_denied；空输出或全部行无法解析时返回明确错误，
// 不静默当作成功。
func (*Probe) EnumerateProcesses(ctx context.Context) ([]platform.Process, error) {
	ctx, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()

	out, err := exec.CommandContext(ctx, "ps", "-axww", "-o", "pid=,ppid=,comm=").Output()
	if err != nil {
		return nil, psError(err)
	}
	processes := parsePSOutput(string(out))
	if len(processes) == 0 {
		return nil, errors.New("ps 输出中没有可解析的进程")
	}
	return processes, nil
}

// parsePSOutput 解析 `pid ppid comm` 行。空行与字段不足的行被跳过；comm 允许包含
// 空格；可执行路径不可知时只保留 Name。任何异常输入都不会 panic。
func parsePSOutput(out string) []platform.Process {
	processes := make([]platform.Process, 0, 256)
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 3 {
			continue
		}
		pid, err := strconv.Atoi(fields[0])
		if err != nil || pid <= 0 {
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
	return processes
}

func psError(err error) error {
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		message := strings.ToLower(string(exitErr.Stderr))
		if strings.Contains(message, "operation not permitted") || strings.Contains(message, "permission denied") {
			return fmt.Errorf("%w: %s", platform.ErrPermissionDenied, strings.TrimSpace(string(exitErr.Stderr)))
		}
		return fmt.Errorf("执行 ps 失败（退出码 %d）: %s", exitErr.ExitCode(), strings.TrimSpace(string(exitErr.Stderr)))
	}
	return fmt.Errorf("执行 ps 失败: %w", err)
}
