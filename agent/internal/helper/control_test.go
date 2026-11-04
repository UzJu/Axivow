package helper

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/integration"
)

func startControlHelper(t *testing.T) (*Server, string) {
	t.Helper()
	ad := &testAdapter{id: "deepseek-harness"}
	srv, err := Start(Options{
		Addr:       "127.0.0.1:0",
		Capability: "cap-control",
		Adapter:    ad,
		Adapters:   map[adapter.ProductID]integrationAdapter{ad.Descriptor().ID: ad},
		Home:       "/home/test",
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = srv.Close() })
	return srv, srv.URL()
}

// integrationAdapter is an alias to keep the map literal readable in this file.
type integrationAdapter = integration.Adapter

func controlDo(t *testing.T, method, url, body string) (int, []byte) {
	t.Helper()
	var reader io.Reader
	if body != "" {
		reader = bytes.NewReader([]byte(body))
	}
	req, err := http.NewRequest(method, url, reader)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("x-axivow-capability", "cap-control")
	req.Header.Set("x-axivow-agent-product", "deepseek-harness")
	if body != "" {
		req.Header.Set("content-type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, data
}

func TestControlQueueRequiresIdentityAndDeduplicates(t *testing.T) {
	srv, url := startControlHelper(t)
	_ = srv
	body := `{"command_id":"c1","action":"kill_session","session_id":"s1","run_id":"r1"}`
	status, data := controlDo(t, http.MethodPost, url+"/v1/control/deepseek-harness", body)
	if status != http.StatusAccepted {
		t.Fatalf("status=%d body=%s", status, data)
	}
	var first ControlCommand
	if err := json.Unmarshal(data, &first); err != nil {
		t.Fatal(err)
	}
	if first.Seq != 1 || first.CommandID != "c1" {
		t.Fatalf("command = %+v", first)
	}

	// 同 command_id 重投返回同一 seq，不重复入队。
	status, data = controlDo(t, http.MethodPost, url+"/v1/control/deepseek-harness", body)
	if status != http.StatusAccepted {
		t.Fatalf("duplicate status=%d body=%s", status, data)
	}
	var again ControlCommand
	_ = json.Unmarshal(data, &again)
	if again.Seq != first.Seq {
		t.Fatalf("duplicate seq = %d, want %d", again.Seq, first.Seq)
	}

	status, data = controlDo(t, http.MethodGet, url+"/v1/control/deepseek-harness?since=0", "")
	if status != http.StatusOK {
		t.Fatalf("poll status=%d body=%s", status, data)
	}
	var page struct {
		Commands []ControlCommand `json:"commands"`
		Next     int64            `json:"next"`
	}
	if err := json.Unmarshal(data, &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Commands) != 1 || page.Next != 1 {
		t.Fatalf("page = %+v", page)
	}

	// 游标之后为空。
	_, data = controlDo(t, http.MethodGet, url+"/v1/control/deepseek-harness?since=1", "")
	_ = json.Unmarshal(data, &page)
	if len(page.Commands) != 0 {
		t.Fatalf("commands after cursor = %+v", page.Commands)
	}
}

func TestControlQueueRejectsMalformedAndUnauthorized(t *testing.T) {
	_, url := startControlHelper(t)
	req, _ := http.NewRequest(http.MethodPost, url+"/v1/control/deepseek-harness", bytes.NewReader([]byte(`{}`)))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthorized status = %d", resp.StatusCode)
	}

	for _, body := range []string{
		`{"command_id":"c1","action":"kill_session","session_id":"s1"}`,
		`{"command_id":"c1","action":"reboot","session_id":"s1","run_id":"r1"}`,
		`{"action":"kill_session","session_id":"s1","run_id":"r1"}`,
	} {
		status, data := controlDo(t, http.MethodPost, url+"/v1/control/deepseek-harness", body)
		if status != http.StatusBadRequest {
			t.Fatalf("body %s status = %d (%s)", body, status, data)
		}
	}
}

func TestControlQueueExpiryAndBound(t *testing.T) {
	now := time.Unix(1000, 0)
	q := newControlQueue()
	q.now = func() time.Time { return now }
	cmd, err := q.push("deepseek-harness", controlRequest{
		CommandID: "c1", Action: controlActionKill, SessionID: "s1", RunID: "r1", TTLMS: 1000,
	})
	if err != nil {
		t.Fatal(err)
	}
	if cmd.Seq != 1 {
		t.Fatalf("seq = %d", cmd.Seq)
	}
	now = now.Add(2 * time.Second)
	if commands, _ := q.since("deepseek-harness", 0); len(commands) != 0 {
		t.Fatalf("expired command returned: %+v", commands)
	}

	for i := 0; i < controlMaxItems+10; i++ {
		_, _ = q.push("deepseek-harness", controlRequest{
			CommandID: "bulk-" + string(rune('a'+i%26)) + string(rune('a'+i/26)),
			Action:    controlActionKill, SessionID: "s1", RunID: "r1",
		})
	}
	q.mu.Lock()
	size := len(q.items)
	q.mu.Unlock()
	if size > controlMaxItems {
		t.Fatalf("queue size = %d, max %d", size, controlMaxItems)
	}
}
