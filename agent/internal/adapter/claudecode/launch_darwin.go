package claudecode

import (
	"fmt"
	"os"
	"sync"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
	"golang.org/x/sys/unix"
)

const unixLaunchSource = "claude-macos-proc-image"

func launchBootID() string {
	started, err := unix.SysctlTimeval("kern.boottime")
	if err != nil || started.Sec <= 0 {
		return ""
	}
	return fmt.Sprintf("%d.%d", started.Sec, started.Usec)
}

func launchProcess(pid int) (liveProcess, bool) {
	p, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	uid := uint32(os.Getuid())
	if err != nil || p.Proc.P_pid != int32(pid) || p.Proc.P_stat == 0 || p.Proc.P_stat == 5 ||
		p.Eproc.Ucred.Uid != uid || p.Eproc.Pcred.P_ruid != uid || p.Eproc.Pcred.P_svuid != uid || p.Proc.P_starttime.Sec <= 0 {
		return liveProcess{}, false
	}
	return liveProcess{int(p.Eproc.Ppid), p.Proc.P_starttime.Sec*1e6 + int64(p.Proc.P_starttime.Usec)}, true
}

var libproc = sync.OnceValue(func() *darwinProcAPI {
	handle, err := purego.Dlopen("/usr/lib/libSystem.B.dylib", purego.RTLD_LAZY|purego.RTLD_LOCAL)
	if err != nil {
		return nil
	}
	path, err := purego.Dlsym(handle, "proc_pidpath")
	if err != nil {
		return nil
	}
	info, err := purego.Dlsym(handle, "proc_pidinfo")
	if err != nil {
		return nil
	}
	api := new(darwinProcAPI)
	purego.RegisterFunc(&api.path, path)
	purego.RegisterFunc(&api.info, info)
	return api
})

type darwinProcAPI struct {
	path func(pid int32, buffer *byte, size uint32) int32
	info func(pid, flavor int32, arg uint64, buffer *darwinRegionPathInfo, size int32) int32
}

func launchPath(pid int) string {
	api := libproc()
	if api == nil {
		return ""
	}
	var data [4096]byte // PROC_PIDPATHINFO_MAXSIZE
	n := api.path(int32(pid), &data[0], uint32(len(data)))
	if n <= 0 || n >= int32(len(data)) {
		return ""
	}
	return unix.ByteSliceToString(data[:])
}

func openLaunchImage(_ int, path string) (*os.File, error) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), path), nil
}

// struct proc_regionwithpathinfo from <sys/proc_info.h>: proc_regioninfo is
// 96 bytes (address at 80, size at 88), followed by vnode_info (152 bytes,
// dev at 96, inode at 104) and a MAXPATHLEN path at offset 248. proc_pidinfo
// validates the exact buffer size and returns 0 on any mismatch.
type darwinRegionPathInfo struct {
	protection uint32
	_          [76]byte
	address    uint64
	size       uint64
	vnode      darwinVnodeInfo
	path       [1024]byte
}

type darwinVnodeInfo struct {
	dev uint32
	_   [4]byte // vinfo_stat mode/nlink and padding
	ino uint64
	_   [136]byte // remaining vinfo_stat and vnode_info fields
}

func mappedLaunchImage(pid int, proc liveProcess, path string, image unix.Stat_t, deadline time.Time) bool {
	api := libproc()
	// A path replacement after exec cannot serve as evidence, even if the new
	// file is mapped elsewhere in the process. Use status-change time as a veto.
	if api == nil || image.Ctim.Sec*1e6+image.Ctim.Nsec/1e3 >= proc.started {
		return false
	}
	const procPIDRegionPathInfo = 8
	const vmProtExecute = 4
	for addr, count := uint64(0), 0; count < 4096 && time.Now().Before(deadline); count++ {
		var region darwinRegionPathInfo
		n := int32(unsafe.Sizeof(region))
		if api.info(int32(pid), procPIDRegionPathInfo, addr, &region, n) != n {
			return false
		}
		if region.protection&vmProtExecute != 0 && unix.ByteSliceToString(region.path[:]) == path {
			return region.vnode.dev == uint32(image.Dev) && region.vnode.ino != 0 && region.vnode.ino == image.Ino
		}
		next := region.address + region.size
		if next <= addr {
			return false
		}
		addr = next
	}
	return false
}
