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
	// lstartFieldCount 是 ps lstart 的固定字段数：
	// "Mon Jan _2 15:04:05 2006"。
	lstartFieldCount = 5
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

// EnumerateProcesses 通过 `ps -axww -o pid=,ppid=,uid=,lstart=,args=` 获取进程
// 元数据：PID、PPID、UID、启动时间与命令行。未绑定 libproc/sysctl，属于不需要
// entitlement 的等价实现；-ww 避免长命令行被截断。
// ps 因权限被拒时返回 permission_denied；空输出或全部行无法解析时返回明确错误，
// 不静默当作成功。
func (*Probe) EnumerateProcesses(ctx context.Context) ([]platform.Process, error) {
	ctx, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()

	out, err := exec.CommandContext(ctx, "ps", "-axww", "-o", "pid=,ppid=,uid=,lstart=,args=").Output()
	if err != nil {
		return nil, psError(err)
	}
	processes := parsePSOutput(string(out))
	if len(processes) == 0 {
		return nil, errors.New("ps 输出中没有可解析的进程")
	}
	return processes, nil
}

// parsePSOutput 解析 `pid ppid uid lstart args` 行。lstart 固定占 5 个字段，
// 其余为命令行（可能包含空格）。空行与字段不足的行被跳过；任何异常输入都不会
// panic。
func parsePSOutput(out string) []platform.Process {
	processes := make([]platform.Process, 0, 256)
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		minimum := 3 + lstartFieldCount + 1
		if len(fields) < minimum {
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
		uid, err := strconv.ParseUint(fields[2], 10, 32)
		if err != nil {
			continue
		}
		process := platform.Process{PID: pid, PPID: ppid, OSUserID: strconv.FormatUint(uid, 10)}
		if started, err := time.ParseInLocation("Mon Jan _2 15:04:05 2006",
			strings.Join(fields[3:3+lstartFieldCount], " "), time.Local); err == nil {
			process.StartTime = &started
		} else {
			process.Coverage = append(process.Coverage, platform.FieldCoverage{
				Path: "start_time", State: platform.CoverageUnknown, Reason: "ps lstart 无法解析",
			})
		}
		args := fields[3+lstartFieldCount:]
		command := strings.ToValidUTF8(strings.Join(args, " "), "�")
		if len(command) > platform.MaxCmdlineBytes {
			command = strings.ToValidUTF8(command[:platform.MaxCmdlineBytes], "")
			process.Coverage = append(process.Coverage, platform.FieldCoverage{
				Path: "cmdline", State: platform.CoverageUnknown, Reason: fmt.Sprintf("命令行超过 %d 字节，已截断", platform.MaxCmdlineBytes),
			})
		}
		if command == "" {
			process.Coverage = append(process.Coverage,
				platform.FieldCoverage{Path: "cmdline", State: platform.CoverageNotObserved, Reason: "ps 未提供命令行（受保护或内核进程）"},
				platform.FieldCoverage{Path: "argv", State: platform.CoverageNotCollected, Reason: "ps 不保留 argv 边界"},
			)
		} else {
			process.Cmdline = command
			// ps 输出不保留 argv 边界（引号、含空格的参数无法还原），不做猜测性
			// 切分，只标记未采集。
			process.Coverage = append(process.Coverage, platform.FieldCoverage{
				Path: "argv", State: platform.CoverageNotCollected, Reason: "ps 只提供命令行字符串，不保留 argv 边界",
			})
		}
		if args[0] != "" {
			process.Name = filepath.Base(args[0])
			if filepath.IsAbs(args[0]) {
				process.Executable = args[0]
			}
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
