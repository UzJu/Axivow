//go:build darwin

package main

import (
	"os"
	"os/exec"
	"strconv"
	"strings"
)

// readPlatformMetrics 用 ps 读 RSS，用 lsof 统计 FD。lsof 不可用时 FD=-1，
// 判据跳过 FD 增长检查；macOS 仅用于本地观察，门禁以 Linux VM 为准。
func readPlatformMetrics() procMetrics {
	m := procMetrics{RSSKB: -1, FDs: -1}
	pid := strconv.Itoa(os.Getpid())
	if out, err := exec.Command("ps", "-o", "rss=", "-p", pid).Output(); err == nil {
		if v, err := strconv.ParseInt(strings.TrimSpace(string(out)), 10, 64); err == nil {
			m.RSSKB = v
		}
	}
	if out, err := exec.Command("lsof", "-nP", "-p", pid).Output(); err == nil {
		lines := strings.Split(strings.TrimSpace(string(out)), "\n")
		if len(lines) > 0 && lines[0] != "" {
			m.FDs = len(lines) - 1 // 去掉表头
		}
	}
	return m
}
