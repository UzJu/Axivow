package proxy

import (
	"io"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/dlp"
	"github.com/UzJu/Axivow/backend/internal/gateway/inspect"
	"github.com/UzJu/Axivow/backend/internal/gateway/trace"
)

func redactCompiled(t *testing.T) *inspect.Compiled {
	t.Helper()
	c, err := inspect.Compile([]dlp.Detector{
		{Category: "pii.phone_cn", Name: "phone", Pattern: `\b1[3-9]\d{9}\b`, Validator: "phone_digits", Enabled: true},
	}, []inspect.Rule{{ID: "r1", Detector: "pii.phone_cn", Direction: "response", Action: "redact"}})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestStreamRedaction(t *testing.T) {
	in := strings.Join([]string{
		`data: {"id":"c1","model":"m","choices":[{"index":0,"delta":{"content":"138"},"finish_reason":null}]}` + "\n\n",
		`data: {"id":"c1","model":"m","choices":[{"index":0,"delta":{"content":"0013"},"finish_reason":null}]}` + "\n\n",
		`data: {"id":"c1","model":"m","choices":[{"index":0,"delta":{"content":"8000"},"finish_reason":null}]}` + "\n\n",
		`data: {"id":"c1","model":"m","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}` + "\n\n",
		"data: [DONE]\n\n",
	}, "")
	out, err := io.ReadAll(OpenAISSERewriter(strings.NewReader(in), redactCompiled(t), 1<<20))
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	if strings.Contains(s, "13800138000") {
		t.Fatalf("leaked: %s", s)
	}
	if !strings.Contains(s, "[[PII_PHONE_CN]]") {
		t.Fatalf("not redacted: %s", s)
	}
	if !strings.Contains(s, "[DONE]") {
		t.Fatalf("missing DONE: %s", s)
	}
	if !strings.Contains(s, `"finish_reason":"stop"`) {
		t.Fatalf("lost finish_reason: %s", s)
	}
	if !strings.Contains(s, `"id":"c1"`) {
		t.Fatalf("lost id: %s", s)
	}
}

func TestStreamPreservesToolCalls(t *testing.T) {
	in := `data: {"id":"c1","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"t","function":{"name":"f","arguments":"{}"}}]},"finish_reason":null}]}` + "\n\n" +
		`data: [DONE]` + "\n\n"
	out, err := io.ReadAll(OpenAISSERewriter(strings.NewReader(in), redactCompiled(t), 1<<20))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), `"tool_calls"`) {
		t.Fatalf("tool_calls lost: %s", out)
	}
}

func TestStreamRedactsToolCallArguments(t *testing.T) {
	in := `data: {"id":"c1","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"t1","function":{"name":"lookup","arguments":"{\"phone\":\"13800138000\"}"}}]},"finish_reason":null}]}` + "\n\n" +
		`data: [DONE]` + "\n\n"
	out, err := io.ReadAll(OpenAISSERewriter(strings.NewReader(in), redactCompiled(t), 1<<20))
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	if strings.Contains(s, "13800138000") {
		t.Fatalf("tool arguments leaked: %s", s)
	}
	if !strings.Contains(s, "[[PII_PHONE_CN]]") {
		t.Fatalf("tool arguments not redacted: %s", s)
	}
}

// TestOpenAIToolArgsAlertVisibleAfterObserve proves that with alert rules the
// streamed tool arguments reach the recorder for the deferred response scan, so
// the hit can be surfaced as a response finding instead of being dropped.
func TestOpenAIToolArgsAlertVisibleAfterObserve(t *testing.T) {
	c := observeOnlyCompiled(t)
	rec := trace.NewRecorder(time.Now())
	rec.SetResponseScan(true)
	in := `data: {"id":"c1","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"name":"lookup","arguments":"{\"phone\":\"138"}}]}}]}` + "\n\n" +
		`data: {"id":"c1","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"00138000\"}"}}]}}]}` + "\n\n" +
		"data: [DONE]\n\n"
	out, err := io.ReadAll(OpenAISSERewriter(strings.NewReader(in), c, 1<<20, rec.ObserveOpenAIEvent))
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != in {
		t.Fatalf("alert-only rules must not rewrite the stream: %q", out)
	}
	text, _ := rec.ResponseText()
	hits := c.ScanText(text, "response")
	if len(hits) == 0 {
		t.Fatalf("alert rule must see the streamed tool arguments: %q", text)
	}
	if got := c.EffectiveAction(hits[0].RuleID); got != "alert" {
		t.Fatalf("effective action = %q, want alert", got)
	}
}
