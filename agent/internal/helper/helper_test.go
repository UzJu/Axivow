package helper

import (
	"context"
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
func (s stubAdapter) HandleHook(stdin io.Reader, stdout io.Writer, _ runtime.Policy, _, _ string) error {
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
