//go:build !windows

package main

import "os"

// processIsRoot 报告当前进程是否以 root 运行。系统托管 Codex hooks 写入
// /etc/codex，必须由 root 执行。
func processIsRoot() bool { return os.Geteuid() == 0 }
