package runtime

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const (
	sessionWriteHelperEnv     = "AXIVOW_TEST_SESSION_WRITE_HELPER"
	sessionWriteSpoolEnv      = "AXIVOW_TEST_SESSION_WRITE_SPOOL"
	sessionWriteSessionEnv    = "AXIVOW_TEST_SESSION_WRITE_SESSION"
	sessionWriteWorkerEnv     = "AXIVOW_TEST_SESSION_WRITE_WORKER"
	sessionWriteIterationsEnv = "AXIVOW_TEST_SESSION_WRITE_ITERATIONS"
)

// TestSessionPIDWriteHelperProcess 是跨进程压力用例的子进程入口。
func TestSessionPIDWriteHelperProcess(t *testing.T) {
	if os.Getenv(sessionWriteHelperEnv) != "1" {
		t.Skip("仅作为 TestSessionPIDConcurrentCrossProcessWrites 的子进程运行")
	}
	spool := os.Getenv(sessionWriteSpoolEnv)
	sessionID := os.Getenv(sessionWriteSessionEnv)
	worker, err := strconv.Atoi(os.Getenv(sessionWriteWorkerEnv))
	if err != nil {
		t.Fatalf("worker: %v", err)
	}
	iterations, err := strconv.Atoi(os.Getenv(sessionWriteIterationsEnv))
	if err != nil {
		t.Fatalf("iterations: %v", err)
	}
	for i := 0; i < iterations; i++ {
		hookPID := 100000 + worker*1000 + i
		if err := RecordHookSessionPID(spool, sessionID, ProductCodex, hookPID); err != nil {
			t.Fatalf("RecordHookSessionPID(worker=%d i=%d): %v", worker, i, err)
		}
	}
}

// TestSessionPIDConcurrentCrossProcessWrites 让多个真实子进程同时读写同一会话
// 记录，验证跨进程锁（Unix flock / Windows LockFileEx）下没有写入错误、损坏
// JSON 或覆盖丢失。Windows 上并发 os.Rename 曾出现 Access is denied，因此该
// 用例必须在 Windows 实机运行。
func TestSessionPIDConcurrentCrossProcessWrites(t *testing.T) {
	if os.Getenv(sessionWriteHelperEnv) == "1" {
		t.Skip("子进程模式")
	}
	const workers = 6
	const iterations = 60
	const sessionID = "sess-cross-process"
	dir := t.TempDir()
	spool := filepath.Join(dir, "events.jsonl")
	self, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	allowed := map[int]bool{}
	for worker := 0; worker < workers; worker++ {
		for i := 0; i < iterations; i++ {
			allowed[100000+worker*1000+i] = true
		}
	}
	cmds := make([]*exec.Cmd, 0, workers)
	outputs := make([]*strings.Builder, 0, workers)
	for worker := 0; worker < workers; worker++ {
		cmd := exec.Command(self, "-test.run=^TestSessionPIDWriteHelperProcess$", "-test.count=1")
		cmd.Env = append(os.Environ(),
			sessionWriteHelperEnv+"=1",
			sessionWriteSpoolEnv+"="+spool,
			sessionWriteSessionEnv+"="+sessionID,
			sessionWriteWorkerEnv+"="+strconv.Itoa(worker),
			sessionWriteIterationsEnv+"="+strconv.Itoa(iterations),
		)
		var out strings.Builder
		cmd.Stdout = &out
		cmd.Stderr = &out
		if err := cmd.Start(); err != nil {
			t.Fatalf("启动子进程 %d: %v", worker, err)
		}
		cmds = append(cmds, cmd)
		outputs = append(outputs, &out)
	}
	for i, cmd := range cmds {
		if err := cmd.Wait(); err != nil {
			t.Fatalf("子进程 %d 失败: %v\n%s", i, err, outputs[i].String())
		}
	}
	rec, err := LoadSessionPID(dir, sessionID)
	if err != nil {
		t.Fatalf("LoadSessionPID: %v", err)
	}
	if rec.SessionID != sessionID || rec.EffectiveProduct() != ProductCodex {
		t.Fatalf("记录内容异常: %+v", rec)
	}
	if !allowed[rec.HookPID] {
		t.Fatalf("HookPID = %d 不属于任何写入值", rec.HookPID)
	}
	if rec.ObservedAt.IsZero() {
		t.Fatalf("ObservedAt 为空: %+v", rec)
	}
	// 锁文件必须存在且不会干扰记录读取。
	if _, err := os.Stat(filepath.Join(dir, "sessions", sessionPIDLockFile)); err != nil {
		t.Fatalf("缺少会话锁文件: %v", err)
	}
	records := ListSessionPIDs(dir)
	if len(records) != 1 || records[0].HookPID != rec.HookPID {
		t.Fatalf("ListSessionPIDs = %+v", records)
	}
}
