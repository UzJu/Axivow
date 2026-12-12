package helper

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/integration"
	"github.com/UzJu/Axivow/agent/internal/inventory"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

type testAdapter struct {
	id adapter.ProductID
}

func (a *testAdapter) Descriptor() adapter.Descriptor {
	return adapter.Descriptor{ID: a.id, DisplayName: string(a.id), Lifecycle: adapter.LifecyclePreview, Version: "0.1.0"}
}
func (*testAdapter) InstanceID(home string) string            { return "test-" + home }
func (*testAdapter) Capabilities(string) []adapter.Capability { return nil }
func (*testAdapter) Discover(context.Context, string, []string) inventory.Snapshot {
	return inventory.Snapshot{}
}
func (*testAdapter) Paths(string, string) integration.InstallPaths { return integration.InstallPaths{} }
func (*testAdapter) Install(integration.InstallOptions) error      { return nil }
func (*testAdapter) Uninstall(integration.UninstallOptions) error  { return nil }

type hookTestAdapter struct {
	testAdapter
	handled *[]string
}

func (a *hookTestAdapter) HandleHook(stdin io.Reader, _ io.Writer, _ runtime.PolicySource, _, _ string) error {
	data, err := io.ReadAll(stdin)
	if err != nil {
		return err
	}
	if strings.Contains(string(data), "bad") {
		return errors.New("bad event")
	}
	*a.handled = append(*a.handled, string(data))
	return nil
}

func startBatchHelper(t *testing.T, ad integration.Adapter) (*Server, string) {
	t.Helper()
	srv, err := Start(Options{
		Addr:       "127.0.0.1:0",
		Capability: "cap",
		Adapter:    ad,
		Adapters:   map[adapter.ProductID]integration.Adapter{ad.Descriptor().ID: ad},
		Home:       "/home/test",
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = srv.Close() })
	return srv, srv.URL()
}

func postBatch(t *testing.T, url, capability, product string, body string) (*http.Response, BatchResponse) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, url+"/v1/events/"+product, bytes.NewReader([]byte(body)))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-axivow-capability", capability)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST: %v", err)
	}
	t.Cleanup(func() { _ = resp.Body.Close() })
	var parsed BatchResponse
	_ = json.NewDecoder(resp.Body).Decode(&parsed)
	return resp, parsed
}

func TestBatchEventsAcceptsPartialFailure(t *testing.T) {
	handled := []string{}
	ad := &hookTestAdapter{testAdapter: testAdapter{id: "openclaw"}, handled: &handled}
	srv, url := startBatchHelper(t, ad)
	_ = srv
	body := `{"schema":"axivow.openclaw.bridge/v1","events":[{"ok":1},{"bad":true},{"ok":2}]}`
	resp, parsed := postBatch(t, url, "cap", "openclaw", body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	if parsed.Accepted != 2 || len(parsed.Rejected) != 1 || parsed.Rejected[0].Index != 1 {
		t.Fatalf("batch response = %+v", parsed)
	}
	if len(handled) != 2 {
		t.Fatalf("handled = %v", handled)
	}
}

func TestBatchEventsRejectsUnauthorized(t *testing.T) {
	handled := []string{}
	ad := &hookTestAdapter{testAdapter: testAdapter{id: "openclaw"}, handled: &handled}
	_, url := startBatchHelper(t, ad)
	resp, _ := postBatch(t, url, "wrong", "openclaw", `{"events":[{"ok":1}]}`)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d", resp.StatusCode)
	}
}

// 观察批次有独立的 2 MiB 上限：Hook CLI 会把超 1 MiB 的观察事件截断后转发，
// 单个截断事件仍可能超过同步 /v1/hook 的 1 MiB 上限，不能因此整批 413。
func TestBatchEventsAcceptsBatchAboveHookBodyLimit(t *testing.T) {
	handled := []string{}
	ad := &hookTestAdapter{testAdapter: testAdapter{id: "claude-code"}, handled: &handled}
	_, url := startBatchHelper(t, ad)
	big := strings.Repeat("x", int(MaxBodyBytes)+1024)
	event := `{"hook_event_name":"PostToolUse","session_id":"s1","tool_response":"` + big + `"}`
	body := `{"schema":"axivow.hook.events/v1","events":[` + event + `]}`
	if int64(len(body)) <= MaxBodyBytes {
		t.Fatalf("测试批次必须超过同步上限: %d", len(body))
	}
	if int64(len(body)) > MaxEventsBodyBytes {
		t.Fatalf("测试批次必须在观察上限内: %d", len(body))
	}
	resp, parsed := postBatch(t, url, "cap", "claude-code", body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d，期望 200", resp.StatusCode)
	}
	if parsed.Accepted != 1 || len(parsed.Rejected) != 0 {
		t.Fatalf("batch response = %+v", parsed)
	}
	if len(handled) != 1 {
		t.Fatalf("handled = %d", len(handled))
	}
}

func TestBatchEventsUnknownProduct(t *testing.T) {
	handled := []string{}
	ad := &hookTestAdapter{testAdapter: testAdapter{id: "openclaw"}, handled: &handled}
	_, url := startBatchHelper(t, ad)
	resp, _ := postBatch(t, url, "cap", "unknown", `{"events":[{"ok":1}]}`)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d", resp.StatusCode)
	}
}

func TestBatchEventsWithoutHookHandler(t *testing.T) {
	ad := &testAdapter{id: "openclaw"}
	_, url := startBatchHelper(t, ad)
	resp, _ := postBatch(t, url, "cap", "openclaw", `{"events":[{"ok":1}]}`)
	if resp.StatusCode != http.StatusNotImplemented {
		t.Fatalf("status = %d", resp.StatusCode)
	}
}

func TestBatchEventsTooMany(t *testing.T) {
	handled := []string{}
	ad := &hookTestAdapter{testAdapter: testAdapter{id: "openclaw"}, handled: &handled}
	_, url := startBatchHelper(t, ad)
	events := make([]string, MaxBatchEvents+1)
	for i := range events {
		events[i] = `{"ok":1}`
	}
	resp, _ := postBatch(t, url, "cap", "openclaw", `{"events":[`+strings.Join(events, ",")+`]}`)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d", resp.StatusCode)
	}
}

// TestPostEventsForwardsObservationBatch 覆盖 Hook 进程使用的批量客户端：
// 事件进入 /v1/events，返回值只统计接收/拒绝，不包含任何决策。
func TestPostEventsForwardsObservationBatch(t *testing.T) {
	handled := []string{}
	ad := &hookTestAdapter{testAdapter: testAdapter{id: "claude-code"}, handled: &handled}
	_, statePath := startTestHelper(t, Options{
		Adapter:  ad,
		Adapters: map[adapter.ProductID]integration.Adapter{"claude-code": ad},
	})
	resp, err := PostEvents(statePath, "claude-code", [][]byte{
		[]byte(`{"hook_event_name":"PostToolUse","session_id":"s1"}`),
	}, time.Second)
	if err != nil {
		t.Fatalf("PostEvents: %v", err)
	}
	if resp.Accepted != 1 || len(resp.Rejected) != 0 {
		t.Fatalf("batch response = %+v", resp)
	}
	if len(handled) != 1 || !strings.Contains(handled[0], "PostToolUse") {
		t.Fatalf("事件未进入 adapter: %v", handled)
	}
}

func TestPostEventsReportsRejectedIndex(t *testing.T) {
	handled := []string{}
	ad := &hookTestAdapter{testAdapter: testAdapter{id: "claude-code"}, handled: &handled}
	_, statePath := startTestHelper(t, Options{
		Adapter:  ad,
		Adapters: map[adapter.ProductID]integration.Adapter{"claude-code": ad},
	})
	resp, err := PostEvents(statePath, "claude-code", [][]byte{
		[]byte(`{"ok":1}`),
		[]byte(`{"bad":true}`),
	}, time.Second)
	if err != nil {
		t.Fatalf("PostEvents: %v", err)
	}
	if resp.Accepted != 1 || len(resp.Rejected) != 1 || resp.Rejected[0].Index != 1 {
		t.Fatalf("batch response = %+v", resp)
	}
}

// 无效 JSON 在客户端就被拒绝：这是载荷错误，不是 helper 不可用。
func TestPostEventsRejectsInvalidPayload(t *testing.T) {
	_, statePath := startTestHelper(t, Options{})
	_, err := PostEvents(statePath, "claude-code", [][]byte{[]byte("not json")}, time.Second)
	if !errors.Is(err, ErrInvalidBatchPayload) {
		t.Fatalf("err = %v，期望 ErrInvalidBatchPayload", err)
	}
	var statusErr *StatusError
	if errors.As(err, &statusErr) {
		t.Fatalf("载荷错误不应是 StatusError: %v", err)
	}
}

// helper 明确拒绝（非 200）时返回类型化 StatusError，调用方据此决定不回退。
func TestPostEventsReturnsStatusError(t *testing.T) {
	_, statePath := startTestHelper(t, Options{})
	state, err := LoadState(statePath)
	if err != nil {
		t.Fatal(err)
	}
	state.Capability = "wrong-capability"
	if err := SaveState(statePath, state); err != nil {
		t.Fatal(err)
	}
	_, err = PostEvents(statePath, "claude-code", [][]byte{[]byte(`{}`)}, time.Second)
	var statusErr *StatusError
	if !errors.As(err, &statusErr) || statusErr.Code != http.StatusUnauthorized {
		t.Fatalf("err = %v，期望 401 StatusError", err)
	}
}
