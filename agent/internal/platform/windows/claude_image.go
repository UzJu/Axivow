//go:build windows

package windows

import (
	"crypto/sha256"
	"fmt"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// HookCreationTime reads the client's process identity for helper requests.
func HookCreationTime() int64 {
	started, err := processStartTime(windows.CurrentProcess())
	if err != nil {
		return 0
	}
	return started.UnixNano()
}

// ClaudeLaunchImage resolves the live ancestry of the named Hook. The file
// handle must address the image mapped by the kernel, even after a replacement.
func ClaudeLaunchImage(hookPID uint32, createdNS int64) (string, string) {
	if hookPID == 0 || createdNS <= 0 {
		return "", ""
	}
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return "", ""
	}
	defer windows.CloseHandle(snap)
	parents := make(map[uint32]uint32)
	entry := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	for err := windows.Process32First(snap, &entry); err == nil; err = windows.Process32Next(snap, &entry) {
		parents[entry.ProcessID] = entry.ParentProcessID
	}
	self, err := processUserSID(windows.GetCurrentProcessId(), windows.CurrentProcess())
	if err != nil || self == "" {
		return "", ""
	}
	var childStart time.Time
	pid := hookPID
	for depth := 0; depth < 12 && pid != 0; depth++ {
		proc, err := windows.OpenProcess(windows.PROCESS_QUERY_INFORMATION|windows.SYNCHRONIZE, false, pid)
		if err != nil {
			return "", ""
		}
		defer windows.CloseHandle(proc)
		started, err := processStartTime(proc)
		state, liveErr := windows.WaitForSingleObject(proc, 0)
		if err != nil || liveErr != nil || state != uint32(windows.WAIT_TIMEOUT) ||
			(depth == 0 && started.UnixNano() != createdNS) || (depth > 0 && !started.Before(childStart)) {
			return "", ""
		}
		user, err := processUserSID(pid, proc)
		if err != nil || user != self {
			return "", ""
		}
		path, err := processImagePath(proc)
		if err != nil {
			return "", ""
		}
		if depth == 0 {
			// A helper header must refer to a live copy of this Axivow binary.
			ownPath, err := processImagePath(windows.CurrentProcess())
			if err != nil || !strings.EqualFold(path, ownPath) {
				return "", ""
			}
		} else if strings.EqualFold(filepath.Base(path), "claude.exe") || claudeProductName(path) {
			if canonical, fileID := pinnedClaudeImage(proc, path); canonical != "" {
				id := sha256.Sum256([]byte(fmt.Sprintf("%s/%d/%d/%s", user, pid, started.UnixNano(), fileID)))
				return canonical, fmt.Sprintf("claude-launch-%x", id[:16])
			}
			return "", ""
		}
		childStart, pid = started, parents[pid]
	}
	return "", ""
}

func pinnedClaudeImage(proc windows.Handle, path string) (string, string) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return "", ""
	}
	f, err := windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_EXECUTE, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		return "", ""
	}
	defer windows.CloseHandle(f)
	var info windows.ByHandleFileInformation
	if windows.GetFileInformationByHandle(f, &info) != nil || (info.FileIndexHigh == 0 && info.FileIndexLow == 0) || !sameProcessImage(proc, f) {
		return "", ""
	}
	canonical := canonicalImagePath(f)
	if canonical == "" || !claudeProductName(canonical) || !claudePublisher(f, canonical) {
		return "", ""
	}
	// Detect a changed path resolution during verification, e.g. a parent junction.
	canonicalName, err := windows.UTF16PtrFromString(canonical)
	if err != nil {
		return "", ""
	}
	current, err := windows.CreateFile(canonicalName, windows.GENERIC_READ|windows.GENERIC_EXECUTE, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		return "", ""
	}
	defer windows.CloseHandle(current)
	if !sameProcessImage(proc, current) || !strings.EqualFold(canonicalImagePath(current), canonical) {
		return "", ""
	}
	return canonical, fmt.Sprintf("%08x/%08x%08x", info.VolumeSerialNumber, info.FileIndexHigh, info.FileIndexLow)
}

func sameProcessImage(proc, file windows.Handle) bool {
	// ProcessImageFileMapping checks the supplied executable file handle against
	// the image section. Unsupported or denied requests yield no evidence.
	const processImageFileMapping = 44
	status, _, _ := procNtQueryInformationProcess.Call(uintptr(proc), processImageFileMapping,
		uintptr(unsafe.Pointer(&file)), unsafe.Sizeof(file), 0)
	return status == 0
}
