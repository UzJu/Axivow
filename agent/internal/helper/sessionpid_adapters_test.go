package helper

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/integration"
	"github.com/UzJu/Axivow/agent/internal/platform"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

const pidAdapterSession = "pid-adapter-session"

// pidRecordingAdapter simulates adapters that record their own hook process
// PID inside HandleHook (cursor/qoder/workbuddy/hermes). It must be suppressed
// when the handler runs inside the helper process.
type pidRecordingAdapter struct {
	testAdapter
}

func (a *pidRecordingAdapter) HandleHook(stdin io.Reader, _ io.Writer, _ runtime.PolicySource, spoolPath, _ string) error {
	if _, err := io.ReadAll(stdin); err != nil {
		return err
	}
	_ = runtime.RecordSessionPID(spoolPath, pidAdapterSession, string(a.id), os.Getpid(), runtime.PIDKindHook)
	return nil
}

func pidProcessTable(hookPID, clientPID int, clientName string) []platform.Process {
	return []platform.Process{
		{PID: hookPID, PPID: clientPID, Name: "axivow-agent", Executable: "/bin/axivow-agent"},
		{PID: clientPID, PPID: 1, Name: clientName, Executable: "/bin/" + clientName},
	}
}

func TestHelperHookSuppressesAdapterPIDWriteForOtherAdapters(t *testing.T) {
	const hookPID, clientPID = 610001, 610002
	ad := &pidRecordingAdapter{testAdapter: testAdapter{id: "cursor"}}
	_, statePath := startTestHelper(t, Options{Adapter: ad})
	spool := filepath.Join(filepath.Dir(statePath), "events.jsonl")

	var calls int32
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	restoreEnum := runtime.SetSessionProcessEnumeratorForTest(func() ([]platform.Process, error) {
		atomic.AddInt32(&calls, 1)
		select {
		case started <- struct{}{}:
		default:
		}
		<-release
		return pidProcessTable(hookPID, clientPID, "cursor"), nil
	})
	defer restoreEnum()
	defer close(release)

	if err := runtime.RecordHookSessionPID(spool, pidAdapterSession, "cursor", hookPID); err != nil {
		t.Fatal(err)
	}
	payload := []byte(fmt.Sprintf(`{"hook_event_name":"PreToolUse","session_id":%q}`, pidAdapterSession))
	done := make(chan error, 1)
	go func() {
		_, err := Evaluate(statePath, "cursor", payload, 3*time.Second)
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Evaluate: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("hook response blocked by adapter-side PID enumeration")
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("background PID resolution did not start")
	}
	release <- struct{}{}
	waitNoResolving(t, "cursor|"+pidAdapterSession)
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("enumerations = %d, want 1", got)
	}
	rec, err := runtime.LoadSessionPID(filepath.Dir(spool), pidAdapterSession)
	if err != nil {
		t.Fatal(err)
	}
	if rec.HookPID != hookPID || rec.HookProcessPID() != hookPID {
		t.Fatalf("hook PID = %d, want original %d (helper PID must not overwrite)", rec.HookPID, hookPID)
	}
	if rec.ClientPID != clientPID || rec.EffectivePIDKind() != runtime.PIDKindClient {
		t.Fatalf("resolved record = %+v", rec)
	}
}

// Cursor conversation_id-only 事件经 /v1/hook 端到端：hook 预记录、helper
// envelope 解析与 adapter NativeSessionID 必须使用同一个会话 ID，并解析出
// 正确的 cursor 客户端 PID。
func TestHelperHookCursorConversationIDResolvesClientPID(t *testing.T) {
	const conversationID = "cursor-conv-only-1"
	const hookPID, clientPID = 620001, 620002
	ad := integration.NewCursor()
	_, statePath := startTestHelper(t, Options{Adapter: ad})
	spool := filepath.Join(filepath.Dir(statePath), "events.jsonl")
	payload := []byte(fmt.Sprintf(`{"hook_event_name":"beforeSubmitPrompt","conversation_id":%q,"cursor_version":"3.2.16","prompt":"hello"}`, conversationID))
	sessionID, source := SessionIDForPayload(payload, "cursor")
	if sessionID != conversationID || source != "conversation_id" {
		t.Fatalf("SessionIDForPayload = (%q, %q)", sessionID, source)
	}
	var calls int32
	restoreEnum := runtime.SetSessionProcessEnumeratorForTest(func() ([]platform.Process, error) {
		atomic.AddInt32(&calls, 1)
		return pidProcessTable(hookPID, clientPID, "cursor"), nil
	})
	defer restoreEnum()
	if err := runtime.RecordHookSessionPID(spool, sessionID, "cursor", hookPID); err != nil {
		t.Fatal(err)
	}
	if _, err := Evaluate(statePath, "cursor", payload, 3*time.Second); err != nil {
		t.Fatalf("Evaluate: %v", err)
	}
	waitNoResolving(t, "cursor|"+conversationID)
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("enumerations = %d, want 1", got)
	}
	rec, err := runtime.LoadSessionPID(filepath.Dir(spool), conversationID)
	if err != nil {
		t.Fatalf("LoadSessionPID: %v", err)
	}
	if rec.HookPID != hookPID || rec.ClientPID != clientPID || rec.EffectivePIDKind() != runtime.PIDKindClient {
		t.Fatalf("resolved record = %+v", rec)
	}
	records, _, err := runtime.ReadEventRecords(spool, 0)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, item := range records {
		if item.NativeEventName == "beforeSubmitPrompt" {
			found = item.NativeSessionID == conversationID
		}
	}
	if !found {
		t.Fatalf("未找到 conversation_id 归档的 Cursor 事件: %+v", records)
	}
}

func TestHelperEventsCursorConversationIDResolvesClientPID(t *testing.T) {
	const conversationID = "cursor-conv-only-events"
	const hookPID, clientPID = 620011, 620012
	ad := integration.NewCursor()
	_, statePath := startTestHelper(t, Options{Adapter: ad})
	spool := filepath.Join(filepath.Dir(statePath), "events.jsonl")
	payload := []byte(fmt.Sprintf(`{"hook_event_name":"postToolUse","conversation_id":%q,"cursor_version":"3.2.16","tool_name":"Shell","tool_use_id":"call-1"}`, conversationID))
	sessionID, _ := SessionIDForPayload(payload, "cursor")
	var calls int32
	restoreEnum := runtime.SetSessionProcessEnumeratorForTest(func() ([]platform.Process, error) {
		atomic.AddInt32(&calls, 1)
		return pidProcessTable(hookPID, clientPID, "cursor"), nil
	})
	defer restoreEnum()
	if err := runtime.RecordHookSessionPID(spool, sessionID, "cursor", hookPID); err != nil {
		t.Fatal(err)
	}
	resp, err := PostEvents(statePath, "cursor", [][]byte{payload}, 3*time.Second)
	if err != nil || resp.Accepted != 1 || len(resp.Rejected) != 0 {
		t.Fatalf("PostEvents = %+v, %v", resp, err)
	}
	waitNoResolving(t, "cursor|"+conversationID)
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("enumerations = %d, want 1", got)
	}
	rec, err := runtime.LoadSessionPID(filepath.Dir(spool), conversationID)
	if err != nil {
		t.Fatal(err)
	}
	if rec.HookPID != hookPID || rec.ClientPID != clientPID || rec.EffectivePIDKind() != runtime.PIDKindClient {
		t.Fatalf("resolved record = %+v", rec)
	}
}

// The batch observation endpoint must suppress adapter-side PID writes too,
// then resolve the client in the background from the hook-written PID.
func TestHelperEventsSuppressAdapterPIDWrite(t *testing.T) {
	const hookPID, clientPID = 610011, 610012
	ad := &pidRecordingAdapter{testAdapter: testAdapter{id: "qoder"}}
	dir := t.TempDir()
	spool := filepath.Join(dir, "events.jsonl")
	srv, err := Start(Options{
		Addr:       "127.0.0.1:0",
		Capability: "cap",
		Adapter:    ad,
		Adapters:   map[adapter.ProductID]integration.Adapter{ad.Descriptor().ID: ad},
		Home:       "/home/test",
		SpoolPath:  spool,
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = srv.Close() })

	var calls int32
	restoreEnum := runtime.SetSessionProcessEnumeratorForTest(func() ([]platform.Process, error) {
		atomic.AddInt32(&calls, 1)
		return pidProcessTable(hookPID, clientPID, "qoder"), nil
	})
	defer restoreEnum()

	if err := runtime.RecordHookSessionPID(spool, pidAdapterSession, "qoder", hookPID); err != nil {
		t.Fatal(err)
	}
	payload := []byte(fmt.Sprintf(`{"hook_event_name":"PostToolUse","session_id":%q}`, pidAdapterSession))
	body, err := json.Marshal(map[string]any{"schema": "axivow.hook.events/v1", "events": []json.RawMessage{payload}})
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodPost, srv.URL()+"/v1/events/qoder", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-axivow-capability", "cap")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST: %v", err)
	}
	var batchResp BatchResponse
	_ = json.NewDecoder(resp.Body).Decode(&batchResp)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || batchResp.Accepted != 1 || len(batchResp.Rejected) != 0 {
		t.Fatalf("status=%d resp=%+v", resp.StatusCode, batchResp)
	}
	waitNoResolving(t, "qoder|"+pidAdapterSession)
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("enumerations = %d, want 1", got)
	}
	rec, err := runtime.LoadSessionPID(filepath.Dir(spool), pidAdapterSession)
	if err != nil {
		t.Fatal(err)
	}
	if rec.HookPID != hookPID {
		t.Fatalf("hook PID = %d, want original %d (helper PID must not overwrite)", rec.HookPID, hookPID)
	}
	if rec.ClientPID != clientPID || rec.EffectivePIDKind() != runtime.PIDKindClient {
		t.Fatalf("resolved record = %+v", rec)
	}
}
