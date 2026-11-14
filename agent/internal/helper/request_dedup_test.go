package helper

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/integration"
	"github.com/UzJu/Axivow/agent/internal/judgebridge"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// TestDuplicateRequestIDProducesSingleDecision 两次相同 request-id 的请求只处置
// 一次：spool 中恰好 1 条决策，但两次响应都仍是 deny。
func TestDuplicateRequestIDProducesSingleDecision(t *testing.T) {
	home := startToolAuthorizeBridge(t, func(context.Context, judgebridge.AuthorizeRequest) (judgebridge.AuthorizeResponse, error) {
		return judgebridge.AuthorizeResponse{Effect: "deny", ReasonCode: "high_risk"}, nil
	})
	ad := &hookTestAdapter{testAdapter: testAdapter{id: "claude-code"}, handled: new([]string)}
	srv, statePath := startTestHelper(t, Options{
		Home:     home,
		Adapter:  ad,
		Adapters: map[adapter.ProductID]integration.Adapter{"claude-code": ad},
	})
	payload := `{"hook_event_name":"PreToolUse","session_id":"s1","tool_name":"Bash","tool_input":{"command":"echo hi"}}`
	const requestID = "dedup-test-request-1"

	post := func() string {
		req := httptest.NewRequest(http.MethodPost, "/v1/hook", strings.NewReader(payload))
		req.Header.Set("x-axivow-capability", srv.Capability())
		req.Header.Set("x-axivow-request-id", requestID)
		rec := httptest.NewRecorder()
		srv.http.Handler.ServeHTTP(rec, req)
		return rec.Body.String()
	}
	first := post()
	second := post()
	if !deterministicOutputHeld([]byte(first)) || !deterministicOutputHeld([]byte(second)) {
		t.Fatalf("两次响应都必须是 deny: first=%s second=%s", first, second)
	}
	spool := filepath.Join(filepath.Dir(statePath), "events.jsonl")
	recs, _, err := runtime.ReadEventRecords(spool, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got := len(filterName(recs, "AxivowPolicyDecision")); got != 1 {
		t.Fatalf("同一 request-id 只允许 1 条决策，实际 %d", got)
	}
}

// TestKiloFallbackPassesNoHelper 固定插件契约：CLI 回退不再二次调用 helper。
func TestKiloFallbackPassesNoHelper(t *testing.T) {
	path := filepath.Join("..", "..", "mods", "kilocode", "plugin.js")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取插件失败: %v", err)
	}
	src := string(data)
	if !strings.Contains(src, `"--no-helper"`) {
		t.Fatal("Kilo fallback 必须带 --no-helper")
	}
	if !strings.Contains(src, `"x-axivow-request-id"`) {
		t.Fatal("Kilo 同步请求必须携带 x-axivow-request-id")
	}
}

// observationAdapter 写入一条固定 EventID 的观察事件，用于校验 decision 的
// target_event_id 与 observation 一致。
type observationAdapter struct {
	testAdapter
	eventID string
}

func (a *observationAdapter) HandleHook(stdin io.Reader, _ io.Writer, _ runtime.PolicySource, spoolPath, instanceID string) error {
	_, _ = io.Copy(io.Discard, stdin)
	return runtime.AppendEventRecord(spoolPath, runtime.EventRecord{
		EventID:         a.eventID,
		NativeEventName: "PreToolUse",
		AgentProduct:    "claude-code",
		NativeSessionID: "s1",
		AgentInstanceID: instanceID,
		Fields:          map[string]any{},
		ObservedAt:      time.Now().UTC(),
	})
}

func TestDecisionTargetMatchesObservationEventID(t *testing.T) {
	home := startToolAuthorizeBridge(t, func(context.Context, judgebridge.AuthorizeRequest) (judgebridge.AuthorizeResponse, error) {
		return judgebridge.AuthorizeResponse{Effect: "deny", ReasonCode: "high_risk"}, nil
	})
	ad := &observationAdapter{testAdapter: testAdapter{id: "claude-code"}, eventID: "evt-fixed-1"}
	srv, statePath := startTestHelper(t, Options{
		Home:     home,
		Adapter:  ad,
		Adapters: map[adapter.ProductID]integration.Adapter{"claude-code": ad},
	})
	req := httptest.NewRequest(http.MethodPost, "/v1/hook",
		strings.NewReader(`{"hook_event_name":"PreToolUse","session_id":"s1","tool_name":"Bash","tool_input":{"command":"echo hi"}}`))
	req.Header.Set("x-axivow-capability", srv.Capability())
	rec := httptest.NewRecorder()
	srv.http.Handler.ServeHTTP(rec, req)

	records, _, err := runtime.ReadEventRecords(filepath.Join(filepath.Dir(statePath), "events.jsonl"), 0)
	if err != nil {
		t.Fatal(err)
	}
	decision := filterName(records, "AxivowPolicyDecision")
	if len(decision) != 1 {
		t.Fatalf("期望 1 条决策，实际 %d: %+v", len(decision), records)
	}
	if got := decision[0].Fields["target_event_id"]; got != "evt-fixed-1" {
		t.Fatalf("target_event_id = %v，期望与 observation 一致", got)
	}
}
