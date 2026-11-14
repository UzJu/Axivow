package testkit_test

import (
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/testkit"
)

func TestStartProcessKill9(t *testing.T) {
	if testing.Short() {
		t.Skip("短模式跳过子进程强杀测试")
	}
	p := testkit.StartProcess(t, testkit.LongRunningArgv(), nil)
	if p.PID() <= 0 {
		t.Fatalf("PID = %d", p.PID())
	}
	p.Kill9(t)
	err := p.WaitExit(t, 5*time.Second)
	if err == nil {
		t.Fatal("被 SIGKILL/TerminateProcess 的进程应返回非零退出")
	}
}

func TestStartProcessWaitTimeout(t *testing.T) {
	if testing.Short() {
		t.Skip("短模式跳过子进程测试")
	}
	p := testkit.StartProcess(t, testkit.LongRunningArgv(), nil)
	defer p.Kill9(t)
	if err := p.WaitExit(t, 50*time.Millisecond); err == nil {
		t.Fatal("长时间运行进程不应在 50ms 内退出")
	}
}
