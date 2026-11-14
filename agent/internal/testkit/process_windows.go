//go:build windows

package testkit

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"testing"
	"time"
)

// Process 是一个由测试启动、可强杀的子进程。
type Process struct {
	cmd *exec.Cmd
}

// StartProcess 启动 argv 指定的子进程。env 为 nil 时继承当前环境。
func StartProcess(tb testing.TB, argv []string, env map[string]string) *Process {
	tb.Helper()
	if len(argv) == 0 {
		tb.Fatal("testkit: StartProcess 需要至少一个 argv")
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	if merged := mergeEnv(env); merged != nil {
		cmd.Env = merged
	}
	if err := cmd.Start(); err != nil {
		tb.Fatalf("testkit: 启动子进程失败: %v", err)
	}
	tb.Cleanup(func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
			_, _ = cmd.Process.Wait()
		}
	})
	return &Process{cmd: cmd}
}

// PID 返回子进程 PID。
func (p *Process) PID() int {
	if p == nil || p.cmd == nil || p.cmd.Process == nil {
		return 0
	}
	return p.cmd.Process.Pid
}

// Kill9 用 TerminateProcess 强杀。进程已退出时视为成功。
func (p *Process) Kill9(tb testing.TB) {
	tb.Helper()
	if p == nil || p.cmd == nil || p.cmd.Process == nil {
		tb.Fatal("testkit: Kill9 调用在未启动的进程上")
	}
	if err := p.cmd.Process.Kill(); err != nil && !errorsIsProcessDone(err) {
		tb.Fatalf("testkit: 强杀进程失败: %v", err)
	}
}

// WaitExit 等待子进程退出；超时返回错误。子进程以非零码退出时返回 *exec.ExitError。
func (p *Process) WaitExit(tb testing.TB, timeout time.Duration) error {
	tb.Helper()
	if p == nil || p.cmd == nil {
		return fmt.Errorf("testkit: WaitExit 调用在未启动的进程上")
	}
	done := make(chan error, 1)
	go func() { done <- p.cmd.Wait() }()
	select {
	case err := <-done:
		return err
	case <-time.After(timeout):
		return fmt.Errorf("testkit: 子进程 %d 在 %s 内未退出", p.PID(), timeout)
	}
}

// LongRunningArgv 返回一个可被强杀的长时间命令，用于跨平台进程测试。
// ping 在 Windows 上不依赖 stdin，适合无人值守运行。
func LongRunningArgv() []string {
	return []string{"cmd", "/c", "ping", "-n", "60", "127.0.0.1"}
}

func errorsIsProcessDone(err error) bool {
	return errors.Is(err, os.ErrProcessDone)
}
