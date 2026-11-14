//go:build linux

package main

import (
	"os"
	"strconv"
	"strings"
)

// readPlatformMetrics 从 /proc 读取 RSS 与 FD；goroutine 数由 runtime 提供。
func readPlatformMetrics() procMetrics {
	m := procMetrics{RSSKB: -1, FDs: -1}
	if data, err := os.ReadFile("/proc/self/statm"); err == nil {
		fields := strings.Fields(string(data))
		if len(fields) >= 2 {
			if pages, err := strconv.ParseInt(fields[1], 10, 64); err == nil {
				m.RSSKB = pages * int64(os.Getpagesize()) / 1024
			}
		}
	}
	if entries, err := os.ReadDir("/proc/self/fd"); err == nil {
		m.FDs = len(entries)
	}
	return m
}
