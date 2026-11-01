//go:build linux

package linux

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/UzJu/Axivow/agent/internal/platform"
)

const probeOS = "linux"

// userHZ 是 /proc/<pid>/stat 中 starttime 的时钟频率。内核导出给用户态的
// 时钟单位固定为 USER_HZ=100，不随内核 HZ 配置变化。
const userHZ = 100

// maxCmdlineRead 限制读取 /proc/<pid>/cmdline 的字节数；单次读取有界，
// 避免异常长命令行放大内存。
const maxCmdlineRead = platform.MaxCmdlineBytes * 4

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

// EnumerateProcesses 读取 /proc 获取进程 PID、父 PID、comm、可执行文件路径、
// UID、启动时间与命令行。/proc 整体不可读时返回 permission_denied；单个进程
// 退出或不可读时跳过对应字段，并在 Process.Coverage 中标注缺口。
func (*Probe) EnumerateProcesses(ctx context.Context) ([]platform.Process, error) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, procError("读取 /proc", err)
	}
	bootTime, bootErr := procBootTime()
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
		dir := filepath.Join("/proc", entry.Name())
		stat, err := os.ReadFile(filepath.Join(dir, "stat"))
		if err != nil {
			continue // 进程已退出或不可读：跳过单个进程
		}
		parsed, ok := parseProcStat(string(stat))
		if !ok {
			continue
		}
		process := platform.Process{PID: pid, PPID: parsed.ppid, Name: parsed.comm}
		if executable, err := os.Readlink(filepath.Join(dir, "exe")); err == nil {
			process.Executable = executable
		} else {
			process.Coverage = append(process.Coverage, platform.FieldCoverage{
				Path: "executable", State: platform.CoverageNotObserved, Reason: "读取 /proc/<pid>/exe 失败（权限不足或进程已退出）",
			})
		}
		if uid, err := readProcUID(filepath.Join(dir, "status")); err == nil && uid != "" {
			process.OSUserID = uid
		} else {
			process.Coverage = append(process.Coverage, platform.FieldCoverage{
				Path: "os_user_id", State: platform.CoverageNotObserved, Reason: "读取 /proc/<pid>/status Uid 失败（权限不足或进程已退出）",
			})
		}
		argv, cmdlineTruncated, err := readProcCmdline(filepath.Join(dir, "cmdline"))
		switch {
		case err != nil:
			process.Coverage = append(process.Coverage,
				platform.FieldCoverage{Path: "cmdline", State: platform.CoverageNotObserved, Reason: "读取 /proc/<pid>/cmdline 失败（权限不足或进程已退出）"},
				platform.FieldCoverage{Path: "argv", State: platform.CoverageNotObserved, Reason: "读取 /proc/<pid>/cmdline 失败（权限不足或进程已退出）"},
			)
		case len(argv) == 0:
			process.Coverage = append(process.Coverage,
				platform.FieldCoverage{Path: "cmdline", State: platform.CoverageNotObserved, Reason: "进程未提供命令行（内核线程或短暂进程）"},
				platform.FieldCoverage{Path: "argv", State: platform.CoverageNotObserved, Reason: "进程未提供命令行（内核线程或短暂进程）"},
			)
		default:
			process.Argv = argv
			process.Cmdline = strings.Join(argv, " ")
			if len(process.Cmdline) > platform.MaxCmdlineBytes {
				process.Cmdline = strings.ToValidUTF8(process.Cmdline[:platform.MaxCmdlineBytes], "")
				cmdlineTruncated = true
			}
			if cmdlineTruncated {
				process.Coverage = append(process.Coverage,
					platform.FieldCoverage{Path: "cmdline", State: platform.CoverageUnknown, Reason: fmt.Sprintf("命令行超过 %d 字节或 %d 个参数，已截断", platform.MaxCmdlineBytes, platform.MaxArgvCount)},
					platform.FieldCoverage{Path: "argv", State: platform.CoverageUnknown, Reason: fmt.Sprintf("argv 超过 %d 项，已截断", platform.MaxArgvCount)},
				)
			}
		}
		switch {
		case bootErr != nil:
			process.Coverage = append(process.Coverage, platform.FieldCoverage{
				Path: "start_time", State: platform.CoverageUnknown, Reason: "无法读取 /proc/stat btime，无法换算启动时间",
			})
		case !parsed.startKnown:
			process.Coverage = append(process.Coverage, platform.FieldCoverage{
				Path: "start_time", State: platform.CoverageNotObserved, Reason: "/proc/<pid>/stat 缺少 starttime 字段",
			})
		default:
			started := bootTime.Add(time.Duration(parsed.startTicks) * time.Second / userHZ)
			process.StartTime = &started
		}
		processes = append(processes, process)
	}
	if len(processes) == 0 {
		return nil, errors.New("/proc 中没有可解析的进程")
	}
	return processes, nil
}

type procStatInfo struct {
	ppid       int
	comm       string
	startTicks uint64
	startKnown bool
}

// parseProcStat 解析 /proc/<pid>/stat。comm 可能包含空格和括号，因此以
// 最后一个 ')' 作为分界；其后的第一个字段是 state，第二个字段是 ppid，
// 第 20 个字段（偏移 19）是 starttime。字段不足时仍返回已解析部分，由调用方
// 标注 coverage。
func parseProcStat(stat string) (procStatInfo, bool) {
	var info procStatInfo
	open := strings.IndexByte(stat, '(')
	end := strings.LastIndexByte(stat, ')')
	if open < 0 || end < 0 || open > end {
		return info, false
	}
	info.comm = stat[open+1 : end]
	rest := strings.Fields(stat[end+1:])
	if len(rest) < 2 {
		return info, false
	}
	ppid, err := strconv.Atoi(rest[1])
	if err != nil {
		return info, false
	}
	info.ppid = ppid
	if len(rest) >= 20 {
		if ticks, err := strconv.ParseUint(rest[19], 10, 64); err == nil {
			info.startTicks = ticks
			info.startKnown = true
		}
	}
	return info, true
}

// readProcUID 读取 /proc/<pid>/status 中 "Uid:" 行的真实 UID（第一个值）。
func readProcUID(statusPath string) (string, error) {
	data, err := os.ReadFile(statusPath)
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(string(data), "\n") {
		if !strings.HasPrefix(line, "Uid:") {
			continue
		}
		fields := strings.Fields(strings.TrimPrefix(line, "Uid:"))
		if len(fields) == 0 {
			return "", errors.New("Uid 行缺少值")
		}
		return fields[0], nil
	}
	return "", errors.New("status 中缺少 Uid 行")
}

// readProcCmdline 读取 /proc/<pid>/cmdline（NUL 分隔的 argv）。返回的 argv
// 与命令行都有界；第二个返回值表示是否发生截断。
func readProcCmdline(cmdlinePath string) ([]string, bool, error) {
	file, err := os.Open(cmdlinePath)
	if err != nil {
		return nil, false, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxCmdlineRead))
	if err != nil {
		return nil, false, err
	}
	truncated := len(data) >= maxCmdlineRead
	parts := strings.Split(string(data), "\x00")
	argv := make([]string, 0, len(parts))
	for _, part := range parts {
		if part == "" {
			continue
		}
		if len(argv) >= platform.MaxArgvCount {
			truncated = true
			break
		}
		argv = append(argv, strings.ToValidUTF8(part, "�"))
	}
	return argv, truncated, nil
}

// procBootTime 读取 /proc/stat 的 btime（epoch 秒）。
func procBootTime() (time.Time, error) {
	data, err := os.ReadFile("/proc/stat")
	if err != nil {
		return time.Time{}, err
	}
	for _, line := range strings.Split(string(data), "\n") {
		if !strings.HasPrefix(line, "btime ") {
			continue
		}
		seconds, err := strconv.ParseInt(strings.TrimSpace(strings.TrimPrefix(line, "btime ")), 10, 64)
		if err != nil {
			return time.Time{}, err
		}
		return time.Unix(seconds, 0).UTC(), nil
	}
	return time.Time{}, errors.New("/proc/stat 中缺少 btime")
}

func procError(action string, err error) error {
	if platform.IsPermissionDenied(err) {
		return fmt.Errorf("%w: %s: %v", platform.ErrPermissionDenied, action, err)
	}
	return fmt.Errorf("%s 失败: %w", action, err)
}
