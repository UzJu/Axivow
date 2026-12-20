package helper

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/adapter/claudecode"
	"github.com/UzJu/Axivow/agent/internal/integration"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

func TestPostClaudeObservationProcessCarriesProcessIdentity(t *testing.T) {
	var got BatchRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/events" {
			t.Errorf("path = %s", r.URL.Path)
		}
		if r.Header.Get("x-axivow-capability") != "cap" {
			t.Errorf("capability = %q", r.Header.Get("x-axivow-capability"))
		}
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Errorf("decode: %v", err)
		}
		_, _ = w.Write([]byte(`{"accepted":1}`))
	}))
	defer srv.Close()
	statePath := filepath.Join(t.TempDir(), "helper.json")
	if err := SaveState(statePath, State{URL: srv.URL, Capability: "cap"}); err != nil {
		t.Fatal(err)
	}
	resp, err := PostClaudeObservationProcess(statePath, []byte(`{"hook_event_name":"SessionStart","session_id":"s1"}`), time.Second, 4242, 123456789)
	if err != nil || resp.Accepted != 1 {
		t.Fatalf("PostClaudeObservationProcess = %+v, %v", resp, err)
	}
	if got.LaunchPID != 4242 || got.LaunchStartedNS != 123456789 {
		t.Fatalf("launch process identity = pid %d started %d", got.LaunchPID, got.LaunchStartedNS)
	}
	if got.LaunchImage != nil {
		t.Fatalf("process request must not fabricate client image evidence: %+v", got.LaunchImage)
	}
}

func TestPostClaudeObservationKeepsLegacyImageField(t *testing.T) {
	var got BatchRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Errorf("decode: %v", err)
		}
		_, _ = w.Write([]byte(`{"accepted":1}`))
	}))
	defer srv.Close()
	statePath := filepath.Join(t.TempDir(), "helper.json")
	if err := SaveState(statePath, State{URL: srv.URL, Capability: "cap"}); err != nil {
		t.Fatal(err)
	}
	legacy := &runtime.LaunchImage{Path: "/fixture", InstanceID: "inst", Source: "claude-macos-proc-image", ObservedAt: time.Now().UTC(), SHA256: "abc", Size: 3}
	if _, err := PostClaudeObservation(statePath, []byte(`{"hook_event_name":"SessionStart","session_id":"s1"}`), time.Second, legacy); err != nil {
		t.Fatal(err)
	}
	if got.LaunchImage == nil || got.LaunchImage.InstanceID != "inst" || got.LaunchPID != 0 {
		t.Fatalf("legacy request = %+v", got)
	}
}

func TestBatchEventsLaunchCaptureHonorsRequestCancellation(t *testing.T) {
	ad := integration.NewClaudeCode()
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	srv := &Server{capability: "cap"}
	opts := Options{
		Capability: "cap",
		SpoolPath:  spool,
		Home:       "/home/test",
		Adapter:    ad,
		Adapters:   map[adapter.ProductID]integration.Adapter{"claude-code": ad},
	}
	started := make(chan struct{})
	deadlineRemaining := make(chan time.Duration, 1)
	original := observeClaudeLaunch
	observeClaudeLaunch = func(ctx context.Context, _ []byte, _ int, _ int64, _ *claudecode.LaunchImageCache) *runtime.LaunchImage {
		remaining := time.Duration(0)
		if deadline, ok := ctx.Deadline(); ok {
			remaining = time.Until(deadline)
		}
		deadlineRemaining <- remaining
		close(started)
		<-ctx.Done()
		return nil
	}
	defer func() { observeClaudeLaunch = original }()

	body := `{"schema":"axivow.hook.events/v1","events":[{"hook_event_name":"PostToolUse","session_id":"s-cancel"}],"launch_pid":4242}`
	req := httptest.NewRequest(http.MethodPost, "/v1/events/claude-code", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-axivow-capability", "cap")
	ctx, cancel := context.WithCancel(req.Context())
	defer cancel()
	req = req.WithContext(ctx)
	go func() {
		<-started
		cancel()
	}()
	recorder := httptest.NewRecorder()
	srv.handleEvents(recorder, req, opts)
	remaining := <-deadlineRemaining
	limit := claudecode.LaunchImageResolveTimeout - claudecode.LaunchImageHelperReserve + 200*time.Millisecond
	if remaining <= 0 || remaining > limit {
		t.Fatalf("helper launch deadline not bounded below client timeout: remaining=%v", remaining)
	}
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d", recorder.Code)
	}
	var parsed BatchResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &parsed); err != nil {
		t.Fatal(err)
	}
	if parsed.Accepted != 0 || len(parsed.Rejected) != 1 {
		t.Fatalf("canceled request should be rejected without writing: %+v", parsed)
	}
	records, _, err := runtime.ReadEventRecords(spool, 0)
	if err != nil || len(records) != 0 {
		t.Fatalf("canceled request wrote records: %+v err=%v", records, err)
	}
}

func TestBatchEventsAcceptsLaunchProcessField(t *testing.T) {
	ad := integration.NewClaudeCode()
	_, url := startBatchHelper(t, ad)
	body := `{"schema":"axivow.hook.events/v1","events":[{"hook_event_name":"SessionStart","session_id":"s1"}],"launch_pid":1,"launch_started_ns":42}`
	resp, parsed := postBatch(t, url, "cap", "claude-code", body)
	if resp.StatusCode != http.StatusOK || parsed.Accepted != 1 || len(parsed.Rejected) != 0 {
		t.Fatalf("status=%d response=%+v", resp.StatusCode, parsed)
	}
}
