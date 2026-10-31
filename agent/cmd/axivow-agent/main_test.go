package main

import (
	"errors"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/integration"
)

// CLI 用法错误必须是 Claude Code 的非阻断退出码（1），不能是会阻断
// PreToolUse/UserPromptSubmit 的 exit 2；真正的 deny 只通过 Hook JSON 输出。
func TestRunHookCommandFlagErrorIsNonBlocking(t *testing.T) {
	if code := runHookCommand([]string{"-not-a-real-flag"}); code != 1 {
		t.Fatalf("参数解析失败退出码 = %d，期望 1", code)
	}
}

// TestHookExitCode 覆盖 fail-closed 退出码组合：只有 hermes + fail_closed +
// FailClosedError 才升级为 2；其他产品与普通错误保持 1。
func TestHookExitCode(t *testing.T) {
	failClosedErr := &integration.FailClosedError{Reason: "internal error"}
	otherErr := errors.New("internal error")
	cases := []struct {
		name       string
		agentID    string
		failClosed bool
		err        error
		want       int
	}{
		{"hermes fail-closed FailClosedError", productHermes, true, failClosedErr, 2},
		{"hermes fail-closed other error", productHermes, true, otherErr, 1},
		{"hermes fail-open FailClosedError", productHermes, false, failClosedErr, 1},
		{"claude-code fail-closed FailClosedError", "claude-code", true, failClosedErr, 1},
		{"codex fail-closed FailClosedError", "codex", true, failClosedErr, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := hookExitCode(tc.agentID, tc.failClosed, tc.err); got != tc.want {
				t.Fatalf("hookExitCode(%q, %v, %v) = %d，期望 %d", tc.agentID, tc.failClosed, tc.err, got, tc.want)
			}
		})
	}
}
