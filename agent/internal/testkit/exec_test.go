package testkit_test

import (
	"context"
	"errors"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/testkit"
)

func TestFakeExecReplaysResponses(t *testing.T) {
	fe := testkit.NewFakeExec()
	fe.Push(testkit.CommandResult{Stdout: []byte("one")})
	fe.PushErr("boom", testkit.ErrIOFailure)

	res := fe.Run(context.Background(), "nft", "add", "table", "inet", "axivow")
	if string(res.Stdout) != "one" || res.Err != nil {
		t.Fatalf("第一次响应 = %+v", res)
	}
	res = fe.Run(context.Background(), "pfctl", "-f", "/tmp/anchor")
	if string(res.Stderr) != "boom" || !errors.Is(res.Err, testkit.ErrIOFailure) {
		t.Fatalf("第二次响应 = %+v", res)
	}

	calls := fe.Calls()
	if len(calls) != 2 {
		t.Fatalf("Calls = %+v", calls)
	}
	if calls[0].Name != "nft" || len(calls[0].Args) != 4 || calls[0].Args[3] != "axivow" {
		t.Fatalf("第一次调用参数 = %+v", calls[0])
	}
	if calls[1].Name != "pfctl" || calls[1].Args[0] != "-f" {
		t.Fatalf("第二次调用参数 = %+v", calls[1])
	}
	if fe.Remaining() != 0 {
		t.Fatalf("Remaining = %d", fe.Remaining())
	}
}

func TestFakeExecNoResponse(t *testing.T) {
	fe := testkit.NewFakeExec()
	res := fe.Run(context.Background(), "systemctl", "restart", "axivow-agent")
	if !errors.Is(res.Err, testkit.ErrNoExecResponse) {
		t.Fatalf("空队列应返回 ErrNoExecResponse，实际 %v", res.Err)
	}
}

func TestOSExec(t *testing.T) {
	res := testkit.OSExec{}.Run(context.Background(), "go", "env", "GOVERSION")
	if res.Err != nil {
		t.Fatalf("OSExec: %v (%s)", res.Err, res.Stderr)
	}
	if len(res.Stdout) == 0 {
		t.Fatal("OSExec 未捕获 stdout")
	}
}
