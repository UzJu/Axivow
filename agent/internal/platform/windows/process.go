//go:build windows

package windows

import (
	"context"
	"errors"
	"fmt"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/UzJu/Axivow/agent/internal/platform"
)

const probeOS = "windows"

// Probe 是 Windows 的最小安全实现：只使用用户态只读 API（Toolhelp 快照、
// PROCESS_QUERY_LIMITED_INFORMATION、iphlpapi 网络表），不安装 WFP callout
// 或内核驱动。所有实现仍需 Windows 实机验证，能力声明中如实标注。
type Probe struct{}

// New 返回 Windows Probe。
func New() platform.Probe { return &Probe{} }

// OS 返回平台名。
func (*Probe) OS() string { return probeOS }

// Capabilities 返回 Windows 探针能力矩阵。
func (*Probe) Capabilities() []platform.Capability {
	return platform.CapabilitiesForOS(probeOS)
}

// EnumerateProcesses 使用 Toolhelp32Snapshot + Process32First/Next 枚举 PID、
// PPID 与进程名，并尽力用 OpenProcess(PROCESS_QUERY_LIMITED_INFORMATION) 补全
// 可执行文件路径、命令行、启动时间与用户 SID。
//
// 单个进程受保护或权限不足时，对应字段留空并在 Coverage 中标注；快照本身
// 被拒绝时返回 permission_denied 语义。绝不 panic。
func (*Probe) EnumerateProcesses(ctx context.Context) ([]platform.Process, error) {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, snapshotError("创建进程快照", err)
	}
	defer windows.CloseHandle(snapshot)

	entry := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	if err := windows.Process32First(snapshot, &entry); err != nil {
		if errors.Is(err, windows.ERROR_NO_MORE_FILES) {
			return nil, errors.New("进程快照为空")
		}
		return nil, snapshotError("读取首个进程", err)
	}

	processes := make([]platform.Process, 0, 256)
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		pid := int(entry.ProcessID)
		if pid != 0 { // PID 0 是 System Idle Process，没有可执行映像
			process := platform.Process{
				PID:  pid,
				PPID: int(entry.ParentProcessID),
				Name: windows.UTF16ToString(entry.ExeFile[:]),
			}
			fillProcessDetails(&process)
			processes = append(processes, process)
		}

		entry.Size = uint32(unsafe.Sizeof(windows.ProcessEntry32{}))
		err := windows.Process32Next(snapshot, &entry)
		if errors.Is(err, windows.ERROR_NO_MORE_FILES) {
			break
		}
		if err != nil {
			return nil, snapshotError("遍历进程快照", err)
		}
	}
	if len(processes) == 0 {
		return nil, errors.New("进程快照中没有可解析的进程")
	}
	return processes, nil
}

// fillProcessDetails 用一个 PROCESS_QUERY_LIMITED_INFORMATION 句柄读取可执行
// 文件、命令行、启动时间与用户 SID。任一字段失败只记录 coverage，不影响其他
// 字段与整轮枚举。
func fillProcessDetails(process *platform.Process) {
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(process.PID))
	if err != nil {
		reason := "OpenProcess(PROCESS_QUERY_LIMITED_INFORMATION) 被拒绝：受保护进程或权限不足"
		process.Coverage = append(process.Coverage,
			platform.FieldCoverage{Path: "executable", State: platform.CoverageNotObserved, Reason: reason},
			platform.FieldCoverage{Path: "cmdline", State: platform.CoverageNotObserved, Reason: reason},
			platform.FieldCoverage{Path: "start_time", State: platform.CoverageNotObserved, Reason: reason},
			platform.FieldCoverage{Path: "os_user_id", State: platform.CoverageNotObserved, Reason: reason},
		)
		process.Coverage = append(process.Coverage, platform.FieldCoverage{
			Path: "argv", State: platform.CoverageNotCollected, Reason: "Windows 只提供命令行字符串，本批不解析 argv 边界",
		})
		return
	}
	defer windows.CloseHandle(handle)

	if executable, err := processImagePath(handle); err == nil {
		process.Executable = executable
	} else {
		process.Coverage = append(process.Coverage, platform.FieldCoverage{
			Path: "executable", State: platform.CoverageNotObserved, Reason: "QueryFullProcessImageName 失败（受保护进程或权限不足）",
		})
	}
	if commandLine, err := processCommandLine(handle); err == nil && commandLine != "" {
		process.Cmdline = commandLine
	} else {
		reason := "NtQueryInformationProcess(ProcessCommandLineInformation) 未返回命令行"
		if err != nil {
			reason = "命令行读取失败：" + err.Error()
		}
		process.Coverage = append(process.Coverage, platform.FieldCoverage{
			Path: "cmdline", State: platform.CoverageNotObserved, Reason: reason,
		})
	}
	process.Coverage = append(process.Coverage, platform.FieldCoverage{
		Path: "argv", State: platform.CoverageNotCollected, Reason: "Windows 只提供命令行字符串，本批不解析 argv 边界",
	})
	if started, err := processStartTime(handle); err == nil {
		process.StartTime = &started
	} else {
		process.Coverage = append(process.Coverage, platform.FieldCoverage{
			Path: "start_time", State: platform.CoverageNotObserved, Reason: "GetProcessTimes 失败（受保护进程或权限不足）",
		})
	}
	if sid, err := processUserSID(uint32(process.PID), handle); err == nil && sid != "" {
		process.OSUserID = sid
	} else {
		process.Coverage = append(process.Coverage, platform.FieldCoverage{
			Path: "os_user_id", State: platform.CoverageNotObserved, Reason: "进程令牌不可读（需要更高权限或受保护进程）",
		})
	}
}

// processImagePath 读取可执行文件路径；使用 MAX_LONG_PATH 缓冲区避免长路径截断。
func processImagePath(handle windows.Handle) (string, error) {
	buffer := make([]uint16, windows.MAX_LONG_PATH)
	size := uint32(len(buffer))
	if err := windows.QueryFullProcessImageName(handle, 0, &buffer[0], &size); err != nil {
		return "", err
	}
	if size == 0 || int(size) > len(buffer) {
		return "", errors.New("可执行文件路径长度无效")
	}
	return windows.UTF16ToString(buffer[:size]), nil
}

// processStartTime 通过 GetProcessTimes 读取进程创建时间。
func processStartTime(handle windows.Handle) (time.Time, error) {
	var creation, exit, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(handle, &creation, &exit, &kernel, &user); err != nil {
		return time.Time{}, err
	}
	nanos := creation.Nanoseconds()
	if nanos <= 0 {
		return time.Time{}, errors.New("进程创建时间为空")
	}
	return time.Unix(0, nanos).UTC(), nil
}

// processUserSID 读取进程令牌中的用户 SID。SID 是稳定身份，不是显示名。
// PROCESS_QUERY_LIMITED_INFORMATION 句柄不足以 OpenProcessToken 时，对同一
// 用户的进程再尝试 PROCESS_QUERY_INFORMATION；两者都被拒绝则返回错误，由
// 调用方标注 coverage。
func processUserSID(pid uint32, handle windows.Handle) (string, error) {
	var token windows.Token
	if err := windows.OpenProcessToken(handle, windows.TOKEN_QUERY, &token); err != nil {
		query, openErr := windows.OpenProcess(windows.PROCESS_QUERY_INFORMATION, false, pid)
		if openErr != nil {
			return "", err
		}
		defer windows.CloseHandle(query)
		if err := windows.OpenProcessToken(query, windows.TOKEN_QUERY, &token); err != nil {
			return "", err
		}
	}
	defer token.Close()
	user, err := token.GetTokenUser()
	if err != nil || user.User.Sid == nil {
		return "", err
	}
	return user.User.Sid.String(), nil
}

func snapshotError(action string, err error) error {
	if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		return fmt.Errorf("%w: %s: %v", platform.ErrPermissionDenied, action, err)
	}
	return fmt.Errorf("%s 失败: %w", action, err)
}
