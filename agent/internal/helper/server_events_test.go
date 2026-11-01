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

func (a *hookTestAdapter) HandleHook(stdin io.Reader, _ io.Writer, _ runtime.Policy, _, _ string) error {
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

func postBatch(t *testing.T, url, capability, product string, body string) (*http.Response, batchResponse) {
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
	var parsed batchResponse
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
