//go:build !windows

package app

import "os"

// processIsRoot 报告当前进程是否以 root 运行。系统托管 Codex hooks 只能由
// root 写入 /etc/codex。
func processIsRoot() bool { return os.Geteuid() == 0 }
