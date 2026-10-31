//go:build linux

package linux

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/platform"
)

const probeOS = "linux"

// Probe 是 Linux 的最小安全实现：只读 /proc，不要求 eBPF、fanotify、
// CAP_SYS_ADMIN 或内核模块。
type Probe struct{}

// New 返回 Linux Probe。
func New() platform.Probe { return &Probe{} }

// OS 返回平台名。
func (*Probe) OS() string { return probeOS }

// Capabilities 返回 Linux 探针能力矩阵。
func (*Probe) Capabilities() []platform.Capability {
	return platform.CapabilitiesForOS(probeOS)
}

// EnumerateProcesses 读取 /proc 获取进程 PID、父 PID、comm 与可执行文件路径。
// /proc 整体不可读时返回 permission_denied；单个进程退出或不可读时跳过。
func (*Probe) EnumerateProcesses(ctx context.Context) ([]platform.Process, error) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, procError("读取 /proc", err)
	}
	processes := make([]platform.Process, 0, 256)
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !entry.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(entry.Name())
		if err != nil {
			continue
		}
		stat, err := os.ReadFile(filepath.Join("/proc", entry.Name(), "stat"))
		if err != nil {
			continue // 进程已退出或不可读：跳过单个进程
		}
		ppid, comm, ok := parseProcStat(string(stat))
		if !ok {
			continue
		}
		process := platform.Process{PID: pid, PPID: ppid, Name: comm}
		if executable, err := os.Readlink(filepath.Join("/proc", entry.Name(), "exe")); err == nil {
			process.Executable = executable
		}
		processes = append(processes, process)
	}
	if len(processes) == 0 {
		return nil, errors.New("/proc 中没有可解析的进程")
	}
	return processes, nil
}

// parseProcStat 解析 /proc/<pid>/stat。comm 可能包含空格和括号，因此以
// 最后一个 ')' 作为分界；其后的第一个字段是 state，第二个字段是 ppid。
func parseProcStat(stat string) (ppid int, comm string, ok bool) {
	open := strings.IndexByte(stat, '(')
	end := strings.LastIndexByte(stat, ')')
	if open < 0 || end < 0 || open > end {
		return 0, "", false
	}
	comm = stat[open+1 : end]
	rest := strings.Fields(stat[end+1:])
	if len(rest) < 2 {
		return 0, "", false
	}
	ppid, err := strconv.Atoi(rest[1])
	if err != nil {
		return 0, "", false
	}
	return ppid, comm, true
}

func procError(action string, err error) error {
	if platform.IsPermissionDenied(err) {
		return fmt.Errorf("%w: %s: %v", platform.ErrPermissionDenied, action, err)
	}
	return fmt.Errorf("%s 失败: %w", action, err)
}
