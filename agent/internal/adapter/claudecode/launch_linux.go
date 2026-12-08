package claudecode

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

const unixLaunchSource = "claude-linux-proc-exe"

func launchBootID() string {
	data, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

func launchProcess(pid int) (liveProcess, bool) {
	base := fmt.Sprintf("/proc/%d/", pid)
	data, err := os.ReadFile(base + "stat")
	if err != nil {
		return liveProcess{}, false
	}
	// comm can contain spaces and ')'. The numeric fields follow its final ')'.
	i := strings.LastIndexByte(string(data), ')')
	if i < 0 {
		return liveProcess{}, false
	}
	fields := strings.Fields(string(data[i+1:]))
	if len(fields) <= 19 || strings.Contains("ZXx", fields[0]) {
		return liveProcess{}, false
	}
	parent, pErr := strconv.Atoi(fields[1])
	started, sErr := strconv.ParseInt(fields[19], 10, 64)
	status, err := os.ReadFile(base + "status")
	if pErr != nil || sErr != nil || started <= 0 || err != nil {
		return liveProcess{}, false
	}
	for _, line := range strings.Split(string(status), "\n") {
		if uids := strings.Fields(line); len(uids) == 5 && uids[0] == "Uid:" {
			uid := strconv.Itoa(os.Getuid())
			return liveProcess{parent, started}, uids[1] == uid && uids[2] == uid && uids[3] == uid && uids[4] == uid
		}
	}
	return liveProcess{}, false
}

func launchPath(pid int) string {
	path, err := os.Readlink(fmt.Sprintf("/proc/%d/exe", pid))
	if err != nil || strings.HasSuffix(path, " (deleted)") {
		return ""
	}
	return path
}

func openLaunchImage(pid int, _ string) (*os.File, error) {
	return os.Open(fmt.Sprintf("/proc/%d/exe", pid))
}

func mappedLaunchImage(pid int, _ liveProcess, _ string, image unix.Stat_t, _ time.Time) bool {
	var current unix.Stat_t
	return unix.Stat(fmt.Sprintf("/proc/%d/exe", pid), &current) == nil && sameLaunchFile(image, current)
}
