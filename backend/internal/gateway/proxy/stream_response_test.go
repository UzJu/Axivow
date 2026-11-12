package proxy

import (
	"bytes"
	"encoding/json"
	"io"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/dlp"
	"github.com/UzJu/Axivow/backend/internal/gateway/inspect"
	"github.com/UzJu/Axivow/backend/internal/gateway/stream"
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

// openAIToolArgsEvent builds a chat SSE event carrying one tool_call fragment
// for the given tool_call index.
func openAIToolArgsEvent(index int, args string) string {
	return `data: {"id":"c1","choices":[{"index":0,"delta":{"tool_calls":[{"index":` +
		strconv.Itoa(index) + `,"function":{"arguments":` + quote(args) + `}}]},"finish_reason":null}]}` + "\n\n"
}

// collectOpenAIEvents parses rewritten SSE output into events, dropping the
// [DONE] sentinel. It also asserts every data payload is valid JSON.
func collectOpenAIEvents(t *testing.T, out []byte) []map[string]json.RawMessage {
	t.Helper()
	fr := stream.NewFramer(bytes.NewReader(out), 1<<20)
	var events []map[string]json.RawMessage
	for {
		ev, err := fr.Next()
		if err == io.EOF {
			return events
		}
		if err != nil {
			t.Fatalf("parse rewritten stream: %v", err)
		}
		if string(bytes.TrimSpace(ev.Data)) == "[DONE]" {
			continue
		}
		var m map[string]json.RawMessage
		if err := json.Unmarshal(ev.Data, &m); err != nil {
			t.Fatalf("rewritten event is not valid JSON: %v: %s", err, ev.Data)
		}
		events = append(events, m)
	}
}

// assembleToolArgs concatenates choices[0].delta.tool_calls[].function.arguments
// across events, keyed by tool_call index, as a client would.
func assembleToolArgs(t *testing.T, events []map[string]json.RawMessage) map[int]string {
	t.Helper()
	args := map[int]string{}
	for _, ev := range events {
		rawChoices, ok := ev["choices"]
		if !ok {
			continue
		}
		var choices []struct {
			Delta struct {
				ToolCalls []struct {
					Index    int `json:"index"`
					Function struct {
						Arguments string `json:"arguments"`
					} `json:"function"`
				} `json:"tool_calls"`
			} `json:"delta"`
		}
		if err := json.Unmarshal(rawChoices, &choices); err != nil || len(choices) == 0 {
			continue
		}
		for _, tc := range choices[0].Delta.ToolCalls {
			args[tc.Index] += tc.Function.Arguments
		}
	}
	return args
}

// TestStreamRedactsToolArgsSplitAcrossFragments pins the per-index holdback: a
// phone number split over three arguments fragments is still redacted, the held
// tail is flushed before the finish/[DONE] events, and the arguments a client
// reassembles are intact and parse as JSON.
func TestStreamRedactsToolArgsSplitAcrossFragments(t *testing.T) {
	in := openAIToolArgsEvent(0, `{"phone":"138`) +
		openAIToolArgsEvent(0, `0013`) +
		openAIToolArgsEvent(0, `8000"}`) +
		`data: {"id":"c1","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}` + "\n\n" +
		"data: [DONE]\n\n"
	out, err := io.ReadAll(OpenAISSERewriter(strings.NewReader(in), redactCompiled(t), 1<<20))
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	if strings.Contains(s, "13800138000") {
		t.Fatalf("split tool arguments leaked: %s", s)
	}
	if !strings.Contains(s, `"finish_reason":"tool_calls"`) || !strings.Contains(s, "[DONE]") {
		t.Fatalf("terminal events lost: %s", s)
	}
	args := assembleToolArgs(t, collectOpenAIEvents(t, out))
	got := args[0]
	want := `{"phone":"[[PII_PHONE_CN]]"}`
	if got != want {
		t.Fatalf("reassembled arguments = %q, want %q", got, want)
	}
	if !json.Valid([]byte(got)) {
		t.Fatalf("reassembled arguments are not valid JSON: %q", got)
	}
	if idx, done := strings.Index(s, "[[PII_PHONE_CN]]"), strings.Index(s, "[DONE]"); idx < 0 || idx > done {
		t.Fatalf("held tail must be flushed before [DONE]: %s", s)
	}
}

// TestStreamRedactsToolArgsSplitSecret covers the same holdback with a
// secret-shaped value split across fragments.
func TestStreamRedactsToolArgsSplitSecret(t *testing.T) {
	c, err := inspect.Compile([]dlp.Detector{
		{Category: "secret.api_key", Name: "key", Pattern: `sk-[A-Za-z0-9]{8}`, Enabled: true},
	}, []inspect.Rule{{ID: "r1", Detector: "secret.api_key", Direction: "response", Action: "redact"}})
	if err != nil {
		t.Fatal(err)
	}
	in := openAIToolArgsEvent(0, `{"key":"sk-abc`) +
		openAIToolArgsEvent(0, `d12`) +
		openAIToolArgsEvent(0, `34"}`) +
		"data: [DONE]\n\n"
	out, err := io.ReadAll(OpenAISSERewriter(strings.NewReader(in), c, 1<<20))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "sk-abcd1234") {
		t.Fatalf("split secret leaked: %s", out)
	}
	got := assembleToolArgs(t, collectOpenAIEvents(t, out))[0]
	want := `{"key":"[[SECRET_API_KEY]]"}`
	if got != want {
		t.Fatalf("reassembled arguments = %q, want %q", got, want)
	}
	if !json.Valid([]byte(got)) {
		t.Fatalf("reassembled arguments are not valid JSON: %q", got)
	}
}

// TestStreamToolArgsIndexesIsolated interleaves two tool_call indexes whose
// fragments alternate. Each index keeps its own holdback buffer, so neither
// leaks a value into the other and both reassemble correctly.
func TestStreamToolArgsIndexesIsolated(t *testing.T) {
	in := openAIToolArgsEvent(0, `{"a":"138`) +
		openAIToolArgsEvent(1, `{"b":"hello"}`) +
		openAIToolArgsEvent(0, `00138000","x":1}`) +
		`data: {"id":"c1","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}` + "\n\n" +
		"data: [DONE]\n\n"
	out, err := io.ReadAll(OpenAISSERewriter(strings.NewReader(in), redactCompiled(t), 1<<20))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "13800138000") {
		t.Fatalf("interleaved tool arguments leaked: %s", out)
	}
	args := assembleToolArgs(t, collectOpenAIEvents(t, out))
	if got, want := args[0], `{"a":"[[PII_PHONE_CN]]","x":1}`; got != want {
		t.Fatalf("index 0 arguments = %q, want %q", got, want)
	}
	if got, want := args[1], `{"b":"hello"}`; got != want {
		t.Fatalf("index 1 arguments = %q, want %q", got, want)
	}
	for idx, got := range args {
		if !json.Valid([]byte(got)) {
			t.Fatalf("index %d arguments are not valid JSON: %q", idx, got)
		}
	}
}

// TestStreamToolArgsNoMatchKeepsRawBytes verifies the fast path: with a detector
// that holds no tail, non-matching tool_calls events are forwarded exactly as
// framed, CRLF and spacing included.
func TestStreamToolArgsNoMatchKeepsRawBytes(t *testing.T) {
	in := "data:{\"id\":\"c1\",\"choices\":[{\"index\":0,\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"t\",\"function\":{\"name\":\"f\",\"arguments\":\"{\\\"q\\\":\\\"hi\\\"}\"}}]},\"finish_reason\":null}]}\r\n\r\n" +
		"data:{\"choices\":[{\"index\":0,\"delta\":{\"tool_calls\":[{\"index\":1,\"function\":{\"arguments\":\"plain text\"}}]},\"finish_reason\":null}],\"id\":\"c1\"}\n\n" +
		"data:{\"id\":\"c1\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"tool_calls\"}]}\n\n" +
		"data: [DONE]\n\n"
	out, err := io.ReadAll(OpenAISSERewriter(strings.NewReader(in), instantCompiled(t), 1<<20))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out, []byte(in)) {
		t.Fatalf("non-matching tool_calls events were re-serialized:\ngot  %q\nwant %q", out, in)
	}
}
