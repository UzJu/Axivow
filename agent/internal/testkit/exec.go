package testkit

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strings"
	"sync"
)

// CommandResult 是一次命令执行的捕获结果。
type CommandResult struct {
	Stdout []byte
	Stderr []byte
	Err    error
}

// Exec 是 Agent 平台层命令执行的窄接口。生产实现为 OSExec。
type Exec interface {
	Run(ctx context.Context, name string, args ...string) CommandResult
}

// Call 是一次命令调用记录。
type Call struct {
	Name string
	Args []string
}

// ErrNoExecResponse 表示 FakeExec 没有可用的预置响应。
var ErrNoExecResponse = errors.New("testkit: FakeExec has no queued response")

// FakeExec 按顺序返回预置响应，并记录全部调用参数。
type FakeExec struct {
	mu        sync.Mutex
	calls     []Call
	responses []CommandResult
}

// NewFakeExec 创建空 FakeExec。
func NewFakeExec() *FakeExec { return &FakeExec{} }

// Push 追加一条响应。
func (f *FakeExec) Push(res CommandResult) {
	f.mu.Lock()
	defer f.mu.Unlock()
	res.Stdout = append([]byte(nil), res.Stdout...)
	res.Stderr = append([]byte(nil), res.Stderr...)
	f.responses = append(f.responses, res)
}

// PushOK 追加一条成功响应。
func (f *FakeExec) PushOK(stdout string) {
	f.Push(CommandResult{Stdout: []byte(stdout)})
}

// PushErr 追加一条失败响应。
func (f *FakeExec) PushErr(stderr string, err error) {
	f.Push(CommandResult{Stderr: []byte(stderr), Err: err})
}

// Calls 返回按顺序记录的调用。
func (f *FakeExec) Calls() []Call {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]Call, len(f.calls))
	for i, c := range f.calls {
		out[i] = Call{Name: c.Name, Args: append([]string(nil), c.Args...)}
	}
	return out
}

// Remaining 返回尚未消费的响应数。
func (f *FakeExec) Remaining() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.responses)
}

// Run 记录调用并返回下一条预置响应。
func (f *FakeExec) Run(_ context.Context, name string, args ...string) CommandResult {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, Call{Name: name, Args: append([]string(nil), args...)})
	if len(f.responses) == 0 {
		return CommandResult{Err: fmt.Errorf("%w: %s %s", ErrNoExecResponse, name, strings.Join(args, " "))}
	}
	res := f.responses[0]
	f.responses = f.responses[1:]
	return res
}

// OSExec 用 os/exec 执行真实命令。
type OSExec struct{}

// Run 执行命令并捕获 stdout/stderr。
func (OSExec) Run(ctx context.Context, name string, args ...string) CommandResult {
	if ctx == nil {
		ctx = context.Background()
	}
	cmd := exec.CommandContext(ctx, name, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	return CommandResult{Stdout: stdout.Bytes(), Stderr: stderr.Bytes(), Err: err}
}

// mergeEnv 在继承 os.Environ() 的同时叠加 overrides，返回确定顺序的 env。
// 同名键以 overrides 为准。
func mergeEnv(overrides map[string]string) []string {
	if len(overrides) == 0 {
		return nil
	}
	merged := map[string]string{}
	for _, kv := range os.Environ() {
		if k, v, ok := strings.Cut(kv, "="); ok {
			merged[k] = v
		}
	}
	for k, v := range overrides {
		merged[k] = v
	}
	keys := make([]string, 0, len(merged))
	for k := range merged {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		out = append(out, k+"="+merged[k])
	}
	return out
}

// 编译期断言。
var (
	_ Exec = (*FakeExec)(nil)
	_ Exec = OSExec{}
)
