package helper

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/integration"
	"github.com/UzJu/Axivow/agent/internal/inventory"
	"github.com/UzJu/Axivow/agent/internal/judgebridge"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

type stubAdapter struct {
	id       adapter.ProductID
	decision string
}

func (s stubAdapter) Descriptor() adapter.Descriptor {
	id := s.id
	if id == "" {
		id = "claude-code"
	}
	return adapter.Descriptor{ID: id, Version: "test"}
}
func (stubAdapter) Capabilities(string) []adapter.Capability { return nil }
func (stubAdapter) Discover(context.Context, string, []string) inventory.Snapshot {
	return inventory.Snapshot{}
}
func (stubAdapter) InstanceID(string) string { return "inst-1" }
func (stubAdapter) Paths(string, string) integration.InstallPaths {
	return integration.InstallPaths{}
}
func (stubAdapter) Install(integration.InstallOptions) error     { return nil }
func (stubAdapter) Uninstall(integration.UninstallOptions) error { return nil }
func (s stubAdapter) HandleHook(stdin io.Reader, stdout io.Writer, _ runtime.PolicySource, _, _ string) error {
	_, _ = io.Copy(io.Discard, stdin)
	decision := s.decision
	if decision == "" {
		decision = `{"decision":"block"}`
	}
	_, err := stdout.Write([]byte(decision))
	return err
}

// stubNoHookAdapter implements the base contract but no HookHandler, mirroring
// Codex in this phase.
type stubNoHookAdapter struct{}

func (stubNoHookAdapter) Descriptor() adapter.Descriptor {
	return adapter.Descriptor{ID: "codex", Version: "test"}
}
func (stubNoHookAdapter) Capabilities(string) []adapter.Capability { return nil }
func (stubNoHookAdapter) Discover(context.Context, string, []string) inventory.Snapshot {
	return inventory.Snapshot{}
}
func (stubNoHookAdapter) InstanceID(string) string { return "inst-codex" }
func (stubNoHookAdapter) Paths(string, string) integration.InstallPaths {
	return integration.InstallPaths{}
}
func (stubNoHookAdapter) Install(integration.InstallOptions) error     { return nil }
func (stubNoHookAdapter) Uninstall(integration.UninstallOptions) error { return nil }

func startTestHelper(t *testing.T, opts Options) (*Server, string) {
	t.Helper()
	dir := t.TempDir()
	spool := filepath.Join(dir, "events.jsonl")
	if opts.Capability == "" {
		opts.Capability = "cap-1"
	}
	opts.Addr = "127.0.0.1:0"
	opts.PolicyPath = filepath.Join(dir, "policy.json")
	opts.SpoolPath = spool
	if opts.Adapter == nil {
		opts.Adapter = stubAdapter{}
	}
	srv, err := Start(opts)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = srv.Close() })
	statePath := StatePath(spool)
	if err := SaveState(statePath, State{URL: srv.URL(), Capability: srv.Capability()}); err != nil {
		t.Fatalf("SaveState: %v", err)
	}
	return srv, statePath
}

func TestEvaluateReturnsDecision(t *testing.T) {
	_, statePath := startTestHelper(t, Options{})
	out, err := Evaluate(statePath, "claude-code", []byte(`{"hook_event_name":"PreToolUse"}`), time.Second)
	if err != nil {
		t.Fatalf("Evaluate: %v", err)
	}
	if !strings.Contains(string(out), `"decision":"block"`) {
		t.Fatalf("decision = %s", out)
	}
}

func TestEvaluateRoutesByProduct(t *testing.T) {
	_, statePath := startTestHelper(t, Options{
		Adapter: stubAdapter{id: "claude-code"},
		Adapters: map[adapter.ProductID]integration.Adapter{
			"other": stubAdapter{id: "other", decision: `{"decision":"other"}`},
		},
	})
	out, err := Evaluate(statePath, "other", []byte(`{}`), time.Second)
	if err != nil {
		t.Fatalf("Evaluate: %v", err)
	}
	if !strings.Contains(string(out), `"other"`) {
		t.Fatalf("未路由到 other 产品，输出 = %s", out)
	}
	if _, err := Evaluate(statePath, "unknown", []byte(`{}`), time.Second); err == nil {
		t.Fatal("未知产品应返回错误")
	}
}

func TestEvaluateRejectsProductWithoutHookHandler(t *testing.T) {
	_, statePath := startTestHelper(t, Options{Adapter: stubNoHookAdapter{}})
	if _, err := Evaluate(statePath, "codex", []byte(`{}`), time.Second); err == nil {
		t.Fatal("没有 Hook 处理器的产品不应返回决策")
	}
}

func TestServerRejectsBadCapability(t *testing.T) {
	srv, _ := startTestHelper(t, Options{})
	req, _ := http.NewRequest(http.MethodPost, srv.URL()+"/v1/hook", strings.NewReader("{}"))
	req.Header.Set("x-axivow-capability", "wrong")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", resp.StatusCode)
	}
}

func TestServerRejectsOversizeBody(t *testing.T) {
	srv, _ := startTestHelper(t, Options{})
	body := strings.NewReader(strings.Repeat("a", int(MaxBodyBytes)+1))
	req, _ := http.NewRequest(http.MethodPost, srv.URL()+"/v1/hook", body)
	req.Header.Set("x-axivow-capability", "cap-1")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413", resp.StatusCode)
	}
}

// helper 已应答但明确拒绝（401/404/501/400）时返回类型化 StatusError：
// 调用方据此区分「明确拒绝」与「helper 不可用」，不得降级成本地重跑。
func TestEvaluateReturnsStatusErrorOnRejection(t *testing.T) {
	_, statePath := startTestHelper(t, Options{})
	state, err := LoadState(statePath)
	if err != nil {
		t.Fatal(err)
	}
	state.Capability = "wrong-capability"
	if err := SaveState(statePath, state); err != nil {
		t.Fatal(err)
	}
	_, err = Evaluate(statePath, "claude-code", []byte(`{}`), time.Second)
	var statusErr *StatusError
	if !errors.As(err, &statusErr) {
		t.Fatalf("err = %v，期望 *StatusError", err)
	}
	if statusErr.Code != http.StatusUnauthorized {
		t.Fatalf("code = %d，期望 401", statusErr.Code)
	}
}

func TestEvaluateReturnsStatusErrorForUnsupportedProduct(t *testing.T) {
	_, statePath := startTestHelper(t, Options{Adapter: stubNoHookAdapter{}})
	_, err := Evaluate(statePath, "codex", []byte(`{}`), time.Second)
	var statusErr *StatusError
	if !errors.As(err, &statusErr) {
		t.Fatalf("err = %v，期望 *StatusError", err)
	}
	if statusErr.Code != http.StatusNotImplemented {
		t.Fatalf("code = %d，期望 501", statusErr.Code)
	}
}

// helper 未就绪或传输失败不是 StatusError：只有这些情况才允许本地回退。
func TestEvaluateNotReadyIsNotStatusError(t *testing.T) {
	statePath := filepath.Join(t.TempDir(), "helper.json")
	if err := SaveState(statePath, State{Capability: "cap-1"}); err != nil {
		t.Fatal(err)
	}
	_, err := Evaluate(statePath, "claude-code", []byte(`{}`), time.Second)
	if err == nil {
		t.Fatal("helper 未就绪应返回错误")
	}
	var statusErr *StatusError
	if errors.As(err, &statusErr) {
		t.Fatalf("未就绪不应是 StatusError: %v", err)
	}
}

func TestRecordUnavailableWritesGap(t *testing.T) {
	dir := t.TempDir()
	spool := filepath.Join(dir, "events.jsonl")
	RecordUnavailable(spool, "claude-code", "test", "inst-1", os.ErrNotExist)
	data, err := os.ReadFile(spool)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "AxivowHelperUnavailable") {
		t.Fatalf("spool = %s", data)
	}
}

// kiloFixture reads a Kilo plugin envelope from the adapter's testdata. The
// helper package cannot import the adapter's test helpers, so the path is
// resolved relative to this package directory.
func kiloFixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "adapter", "kilocode", "testdata", "events", name))
	if err != nil {
		t.Fatalf("读取 Kilo 夹具 %s: %v", name, err)
	}
	return data
}

func postHookPath(t *testing.T, srv *Server, path string, body []byte) (int, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, srv.URL()+path, strings.NewReader(string(body)))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("x-axivow-capability", srv.Capability())
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, string(data)
}

func TestKiloHelperRoutesProductHeaderAndPath(t *testing.T) {
	home := startToolAuthorizeBridge(t, func(context.Context, judgebridge.AuthorizeRequest) (judgebridge.AuthorizeResponse, error) {
		return judgebridge.AuthorizeResponse{Effect: "allow"}, nil
	})
	srv, statePath := startTestHelper(t, Options{
		Home: home,
		Adapters: map[adapter.ProductID]integration.Adapter{
			"kilocode": integration.NewKiloCode(),
		},
	})
	fixture := kiloFixture(t, "tool_before.json")

	status, body := postHookPath(t, srv, "/v1/hook/kilocode", fixture)
	if status != http.StatusOK {
		t.Fatalf("路径路由 status = %d，响应 %s", status, body)
	}
	if !strings.Contains(body, `"decision":"allow"`) {
		t.Fatalf("路径路由未调用 Kilo adapter: %s", body)
	}

	// Evaluate 通过 x-axivow-agent-product 头路由。
	out, err := Evaluate(statePath, "kilocode", fixture, time.Second)
	if err != nil {
		t.Fatalf("Evaluate: %v", err)
	}
	if !strings.Contains(string(out), `"decision":"allow"`) {
		t.Fatalf("产品头路由未调用 Kilo adapter: %s", out)
	}
}

func TestKiloHelperRouteUnknownProductNotFound(t *testing.T) {
	srv, _ := startTestHelper(t, Options{
		Adapters: map[adapter.ProductID]integration.Adapter{
			"kilocode": integration.NewKiloCode(),
		},
	})
	status, _ := postHookPath(t, srv, "/v1/hook/unknown-product", []byte(`{}`))
	if status != http.StatusNotFound {
		t.Fatalf("未知产品 status = %d，期望 404", status)
	}
}

func TestKiloHelperRouteWithoutHookHandlerNotImplemented(t *testing.T) {
	srv, _ := startTestHelper(t, Options{
		Adapters: map[adapter.ProductID]integration.Adapter{
			"codex": stubNoHookAdapter{},
		},
	})
	status, _ := postHookPath(t, srv, "/v1/hook/codex", []byte(`{}`))
	if status != http.StatusNotImplemented {
		t.Fatalf("无 HookHandler 产品 status = %d，期望 501", status)
	}
}
