// Package helper implements the per-user Agent Helper. The machine service owns
// the device token and network; the helper runs as the logged-in user, reads
// the shared policy cache, evaluates synchronous hook decisions and appends
// events to that user's spool. It never holds a Backend credential.
package helper

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	agentruntime "github.com/UzJu/Axivow/agent/internal/runtime"
)

// State is the loopback endpoint and per-user capability written by a running
// helper so the short-lived Hook process can find it.
type State struct {
	URL        string `json:"url"`
	Capability string `json:"capability"`
}

// StatePath returns the helper state file for a user config whose event spool
// is <dir>/events.jsonl.
func StatePath(eventSpoolPath string) string {
	return filepath.Join(filepath.Dir(eventSpoolPath), "helper.json")
}

// NewCapability returns a 32-byte random hex capability.
func NewCapability() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// LoadState reads an existing helper state. Missing or malformed state is an
// error: the caller then falls back to local evaluation.
func LoadState(path string) (State, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return State{}, err
	}
	var s State
	if err := json.Unmarshal(data, &s); err != nil {
		return State{}, err
	}
	if err := ValidateState(s); err != nil {
		return State{}, err
	}
	return s, nil
}

// LoadOrCreateState reuses the capability across helper restarts so a hook that
// caches nothing still authenticates after the helper rebinds its port.
func LoadOrCreateState(path string) (State, error) {
	if s, err := LoadState(path); err == nil {
		return s, nil
	}
	capability, err := NewCapability()
	if err != nil {
		return State{}, err
	}
	s := State{URL: "", Capability: capability}
	if err := SaveState(path, s); err != nil {
		return State{}, err
	}
	return s, nil
}

// SaveState writes the state atomically with 0600 permissions.
func SaveState(path string, s State) error {
	if err := ValidateState(s); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".helper-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

// ValidateState rejects non-loopback URLs: the helper is a local IPC endpoint.
func ValidateState(s State) error {
	if strings.TrimSpace(s.Capability) == "" {
		return errors.New("helper capability 为空")
	}
	if s.URL == "" {
		return nil // 尚未启动，允许写入 capability
	}
	if !strings.HasPrefix(s.URL, "http://127.0.0.1:") && !strings.HasPrefix(s.URL, "http://[::1]:") {
		return fmt.Errorf("helper URL 必须是 loopback: %q", s.URL)
	}
	return nil
}

// RecordUnavailable appends a coverage-gap event when the Hook had to fall back
// to local evaluation because the helper was unreachable.
func RecordUnavailable(spoolPath, product, adapterVersion, instanceID string, cause error) {
	if spoolPath == "" || cause == nil {
		return
	}
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	rec := agentruntime.EventRecord{
		EventID:         hex.EncodeToString(b),
		NativeEventName: "AxivowHelperUnavailable",
		AgentProduct:    product,
		AdapterVersion:  adapterVersion,
		Surface:         "cli",
		AgentInstanceID: instanceID,
		Fields: map[string]any{
			"reason": "helper_unavailable",
			"error":  cause.Error(),
		},
		ObservedAt: time.Now().UTC(),
	}
	_ = agentruntime.AppendEventRecord(spoolPath, rec)
}

// StatusError reports a non-200 helper response. The helper answered, so this
// is an explicit rejection (unknown product, product without a synchronous
// hook, invalid payload, missing capability) — not an unavailable helper.
// Callers must distinguish it from transport errors with errors.As: only a
// transport failure or an unready helper may fall back to local evaluation.
type StatusError struct {
	Code int
	Body string
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("helper 返回 %d: %s", e.Code, e.Body)
}

// Evaluate sends one raw hook payload to the user's helper for the named
// product and returns the native decision bytes. The timeout is deliberately
// short: hook latency must never dominate the AI client's own budget.
func Evaluate(statePath string, product adapter.ProductID, payload []byte, timeout time.Duration) ([]byte, error) {
	state, err := readyState(statePath)
	if err != nil {
		return nil, err
	}
	return postHelper(state, "/v1/hook", product, payload, timeout, int(timeout/time.Millisecond))
}

// EvaluateBudget sends one hook payload with an explicit budget. The HTTP
// timeout is slightly larger than the helper's deadline so the helper's own
// decision wins over a transport timeout, while WaitMS is forwarded as
// x-axivow-budget-ms so the helper bounds authorization/judgment inside it.
func EvaluateBudget(statePath string, product adapter.ProductID, payload []byte, b Budget) ([]byte, error) {
	state, err := readyState(statePath)
	if err != nil {
		return nil, err
	}
	return postHelper(state, "/v1/hook", product, payload, b.WaitDuration()+25*time.Millisecond, b.WaitMS)
}

// ErrInvalidBatchPayload reports a client-side envelope error: at least one
// observation payload was not valid JSON, so the batch was never sent. Callers
// must not record this as an unavailable helper.
var ErrInvalidBatchPayload = errors.New("观察事件不是有效 JSON")

// PostEvents forwards observation envelopes to the helper's batch endpoint
// (/v1/events) and returns its accepted/rejected summary. The response carries
// no decision: observation events must never be turned into a client decision.
// A non-200 response is a *StatusError, exactly like Evaluate.
func PostEvents(statePath string, product adapter.ProductID, payloads [][]byte, timeout time.Duration) (BatchResponse, error) {
	return postEvents(statePath, product, payloads, timeout, nil, 0, 0)
}

// PostClaudeObservation forwards one native event and its local image evidence.
func PostClaudeObservation(statePath string, payload []byte, timeout time.Duration, launch *agentruntime.LaunchImage) (BatchResponse, error) {
	return postEvents(statePath, "claude-code", [][]byte{payload}, timeout, launch, 0, 0)
}

// PostClaudeObservationProcess forwards one native event with the identity of
// the short-lived Hook process. The helper re-verifies the live process and
// reuses its cached digest; the PID alone is never treated as image evidence.
func PostClaudeObservationProcess(statePath string, payload []byte, timeout time.Duration, pid int, startedNS int64) (BatchResponse, error) {
	return postEvents(statePath, "claude-code", [][]byte{payload}, timeout, nil, pid, startedNS)
}

func postEvents(statePath string, product adapter.ProductID, payloads [][]byte, timeout time.Duration, launch *agentruntime.LaunchImage, pid int, startedNS int64) (BatchResponse, error) {
	if len(payloads) == 0 {
		return BatchResponse{}, nil
	}
	if len(payloads) > MaxBatchEvents {
		return BatchResponse{}, fmt.Errorf("观察事件数量 %d 超过上限 %d", len(payloads), MaxBatchEvents)
	}
	events := make([]json.RawMessage, len(payloads))
	for i, payload := range payloads {
		// json.RawMessage must hold valid JSON; validate here so a malformed
		// event is reported as a payload error instead of a helper failure.
		if !json.Valid(payload) {
			return BatchResponse{}, fmt.Errorf("%w（第 %d 个事件）", ErrInvalidBatchPayload, i)
		}
		events[i] = json.RawMessage(payload)
	}
	state, err := readyState(statePath)
	if err != nil {
		return BatchResponse{}, err
	}
	body, err := json.Marshal(BatchRequest{Schema: "axivow.hook.events/v1", Events: events, LaunchImage: launch, LaunchPID: pid, LaunchStartedNS: startedNS})
	if err != nil {
		return BatchResponse{}, err
	}
	data, err := postHelper(state, "/v1/events", product, body, timeout, 0)
	if err != nil {
		return BatchResponse{}, err
	}
	var parsed BatchResponse
	if err := json.Unmarshal(data, &parsed); err != nil {
		return BatchResponse{}, fmt.Errorf("helper 批量响应无效: %w", err)
	}
	return parsed, nil
}

// readyState loads the helper state and rejects a helper that has not bound
// its loopback endpoint yet.
func readyState(statePath string) (State, error) {
	state, err := LoadState(statePath)
	if err != nil {
		return State{}, err
	}
	if state.URL == "" {
		return State{}, errors.New("helper 尚未就绪")
	}
	return state, nil
}

// postHelper sends one authenticated POST to the helper and returns the body
// for a 200 response. Any other status is an explicit rejection. budgetMS > 0
// forwards the caller's WaitMS so the helper can bound its own synchronous
// calls inside the same window.
func postHelper(state State, path string, product adapter.ProductID, payload []byte, timeout time.Duration, budgetMS int) ([]byte, error) {
	client := &http.Client{Timeout: timeout}
	req, err := http.NewRequest(http.MethodPost, state.URL+path, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-axivow-capability", state.Capability)
	if product != "" {
		req.Header.Set("x-axivow-agent-product", string(product))
	}
	if budgetMS > 0 {
		req.Header.Set("x-axivow-budget-ms", strconv.Itoa(budgetMS))
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, &StatusError{Code: resp.StatusCode, Body: strings.TrimSpace(string(body))}
	}
	return body, nil
}
