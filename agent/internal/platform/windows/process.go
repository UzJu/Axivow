//go:build windows

package windows

import (
	"context"
	"errors"
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/UzJu/Axivow/agent/internal/platform"
)

const probeOS = "windows"

// Probe 是 Windows 的最小安全实现：只使用用户态只读 API（Toolhelp 快照、
// 进程查询、iphlpapi 网络表），不安装 WFP callout 或内核驱动。
// 所有实现仍需 Windows 实机验证，能力声明中如实标注。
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
// PPID 与进程名，并尽力用 OpenProcess(PROCESS_QUERY_LIMITED_INFORMATION) +
// QueryFullProcessImageName 补全可执行文件路径。
//
// 单个进程受保护或权限不足时只缺失 Executable，不使整轮枚举失败；快照本身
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
				PID:        pid,
				PPID:       int(entry.ParentProcessID),
				Name:       windows.UTF16ToString(entry.ExeFile[:]),
				Executable: processExecutable(uint32(pid)),
			}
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

// processExecutable 尽力读取可执行文件路径。受保护进程可能返回
// ERROR_ACCESS_DENIED，此时返回空字符串并保留其余元数据，属于已知覆盖缺口。
func processExecutable(pid uint32) string {
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(handle)

	// 使用 MAX_LONG_PATH 缓冲区，避免长路径被截断。
	buffer := make([]uint16, windows.MAX_LONG_PATH)
	size := uint32(len(buffer))
	if err := windows.QueryFullProcessImageName(handle, 0, &buffer[0], &size); err != nil {
		return ""
	}
	if size == 0 || int(size) > len(buffer) {
		return ""
	}
	return windows.UTF16ToString(buffer[:size])
}

func snapshotError(action string, err error) error {
	if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		return fmt.Errorf("%w: %s: %v", platform.ErrPermissionDenied, action, err)
	}
	return fmt.Errorf("%s 失败: %w", action, err)
}
