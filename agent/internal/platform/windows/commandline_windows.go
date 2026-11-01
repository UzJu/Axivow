//go:build windows

package windows

import (
	"errors"
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	// ProcessCommandLineInformation 是 NtQueryInformationProcess 的信息类
	// （Windows 8.1+）。只需要 PROCESS_QUERY_LIMITED_INFORMATION。
	processCommandLineInformation = 60
	// STATUS_INFO_LENGTH_MISMATCH 表示缓冲区不足，ReturnLength 给出所需长度。
	statusInfoLengthMismatch = 0xC0000004
	// maxCommandLineBytes 限制读取命令行的缓冲区，避免异常长度放大内存。
	maxCommandLineBytes = 64 * 1024
)

var procNtQueryInformationProcess = windows.NewLazySystemDLL("ntdll.dll").NewProc("NtQueryInformationProcess")

// unicodeString 对应 Windows UNICODE_STRING。
type unicodeString struct {
	Length        uint16
	MaximumLength uint16
	Buffer        *uint16
}

// processCommandLine 通过 NtQueryInformationProcess(ProcessCommandLineInformation)
// 读取另一个进程的命令行。调用方必须持有 PROCESS_QUERY_LIMITED_INFORMATION
// 句柄；受保护进程会返回错误，由调用方标注 coverage。
func processCommandLine(handle windows.Handle) (string, error) {
	var size uint32
	var probe unicodeString
	status, _, _ := procNtQueryInformationProcess.Call(
		uintptr(handle),
		processCommandLineInformation,
		uintptr(unsafe.Pointer(&probe)),
		uintptr(unsafe.Sizeof(probe)),
		uintptr(unsafe.Pointer(&size)),
	)
	if uint32(status) != statusInfoLengthMismatch {
		if status != 0 {
			return "", fmt.Errorf("NtQueryInformationProcess(ProcessCommandLineInformation) 状态 %#x", status)
		}
		return "", nil
	}
	if size == 0 || size < uint32(unsafe.Sizeof(probe)) {
		return "", errors.New("NtQueryInformationProcess 返回的命令行长度无效")
	}
	if size > maxCommandLineBytes {
		size = maxCommandLineBytes
	}
	buffer := make([]byte, size)
	info := (*unicodeString)(unsafe.Pointer(&buffer[0]))
	head := uint32(unsafe.Sizeof(probe))
	info.Buffer = (*uint16)(unsafe.Pointer(&buffer[head]))
	info.MaximumLength = uint16(size - head)
	status, _, _ = procNtQueryInformationProcess.Call(
		uintptr(handle),
		processCommandLineInformation,
		uintptr(unsafe.Pointer(info)),
		uintptr(size),
		uintptr(unsafe.Pointer(&size)),
	)
	if status != 0 {
		return "", fmt.Errorf("读取进程命令行失败: 状态 %#x", status)
	}
	length := int(info.Length) / 2
	if length <= 0 {
		return "", nil
	}
	available := int(size-head) / 2
	if length > available {
		length = available
	}
	return windows.UTF16ToString(unsafe.Slice(info.Buffer, length)), nil
}
