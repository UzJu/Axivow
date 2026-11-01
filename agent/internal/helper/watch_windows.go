//go:build windows

package helper

import (
	"os"
	"os/exec"
)

// restartHelperProcess 在 Windows 上启动新的 helper 进程后退出当前进程；
// 新进程继承标准输入输出，LaunchTask/计划任务下次登录仍会拉起 helper。
func restartHelperProcess(exe string) error {
	cmd := exec.Command(exe, os.Args[1:]...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		return err
	}
	os.Exit(0)
	return nil
}
