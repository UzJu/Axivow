package proxy

import (
	"bytes"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/gateway/trace"
)

// legacyCompletionsEvent builds an OpenAI legacy /v1/completions SSE event whose
// first choice carries choices[].text instead of a chat delta.
func legacyCompletionsEvent(text, finish string) string {
	finishJSON := "null"
	if finish != "" {
		finishJSON = `"` + finish + `"`
	}
	return `data: {"id":"cmpl-1","object":"text_completion","created":1,"model":"m","choices":[{"index":0,"text":"` +
		text + `","logprobs":null,"finish_reason":` + finishJSON + `}]}` + "\n\n"
}

// TestLegacyCompletionsStreamRedactsSplitText proves choices[].text is scanned
// with the same cross-event holdback as chat delta.content: a phone number split
// over three events is still redacted, and the held tail is flushed in text
// shape before [DONE] so completions SDKs do not drop it.
func TestLegacyCompletionsStreamRedactsSplitText(t *testing.T) {
	in := legacyCompletionsEvent("138", "") +
		legacyCompletionsEvent("0013", "") +
		legacyCompletionsEvent("8000", "stop") +
		"data: [DONE]\n\n"
	out, err := io.ReadAll(OpenAISSERewriter(strings.NewReader(in), redactCompiled(t), 1<<20))
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	if strings.Contains(s, "13800138000") {
		t.Fatalf("legacy text leaked: %s", s)
	}
	if !strings.Contains(s, `"text":"[[PII_PHONE_CN]]"`) {
		t.Fatalf("held tail not flushed as legacy text: %s", s)
	}
	if strings.Contains(s, `"delta"`) {
		t.Fatalf("legacy stream must not receive chat-shaped flush events: %s", s)
	}
	if !strings.Contains(s, "[DONE]") {
		t.Fatalf("missing DONE: %s", s)
	}
	if strings.LastIndex(s, "[[PII_PHONE_CN]]") > strings.Index(s, "[DONE]") {
		t.Fatalf("flushed tail must precede [DONE]: %s", s)
	}
}

// TestLegacyCompletionsFastPathKeepsRawBytes verifies that a legacy event with
// no match is forwarded byte-for-byte (CRLF, spacing and key order included).
func TestLegacyCompletionsFastPathKeepsRawBytes(t *testing.T) {
	in := "data:{\"id\":\"cmpl-1\",\"choices\":[{\"index\":0,\"text\":\"hello there\"}]}\r\n\r\n" +
		"data:{\"id\":\"cmpl-1\",\"choices\":[{\"index\":0,\"text\":\"plain text\",\"finish_reason\":\"stop\"}]}\n\n" +
		"data: [DONE]\n\n"
	out, err := io.ReadAll(OpenAISSERewriter(strings.NewReader(in), instantCompiled(t), 1<<20))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out, []byte(in)) {
		t.Fatalf("fast path re-serialized unchanged legacy events:\ngot  %q\nwant %q", out, in)
	}
}

// TestLegacyCompletionsFastPathStillRedacts covers the matching branch: a
// matching legacy event is rebuilt with only the text field changed.
func TestLegacyCompletionsFastPathStillRedacts(t *testing.T) {
	in := legacyCompletionsEvent("mail me @home", "stop") + "data: [DONE]\n\n"
	out, err := io.ReadAll(OpenAISSERewriter(strings.NewReader(in), instantCompiled(t), 1<<20))
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	if strings.Contains(s, "@home") || !strings.Contains(s, "[[AT]]") {
		t.Fatalf("legacy text not redacted: %s", s)
	}
	if !strings.Contains(s, `"finish_reason":"stop"`) || !strings.Contains(s, `"id":"cmpl-1"`) {
		t.Fatalf("event fields lost: %s", s)
	}
	if !strings.Contains(s, "[DONE]") {
		t.Fatalf("missing DONE: %s", s)
	}
}

// TestLegacyCompletionsAlertVisibleAfterObserve mirrors the chat alert path: with
// alert/observe-only rules the stream is not rewritten, but choices[].text
// reaches the recorder so the deferred response scan can report the hit.
func TestLegacyCompletionsAlertVisibleAfterObserve(t *testing.T) {
	c := observeOnlyCompiled(t)
	rec := trace.NewRecorder(time.Now())
	rec.SetResponseScan(true)
	in := legacyCompletionsEvent("call 138", "") +
		legacyCompletionsEvent("00138000", "stop") +
		"data: [DONE]\n\n"
	out, err := io.ReadAll(OpenAISSERewriter(strings.NewReader(in), c, 1<<20, rec.ObserveOpenAIEvent))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out, []byte(in)) {
		t.Fatalf("alert-only rules must not rewrite the legacy stream: %q", out)
	}
	text, truncated := rec.ResponseText()
	if text != "call 13800138000" || truncated {
		t.Fatalf("accumulated text=%q truncated=%v", text, truncated)
	}
	hits := c.ScanText(text, "response")
	if len(hits) == 0 {
		t.Fatalf("alert rule must see the streamed legacy text: %q", text)
	}
	if got := c.EffectiveAction(hits[0].RuleID); got != "alert" {
		t.Fatalf("effective action = %q, want alert", got)
	}
	if !rec.Streaming() {
		t.Fatal("legacy stream must be recorded as streaming")
	}
}

// TestMixedDeltaAndTextRedactsBoth pins the explicit choice for a malformed
// event carrying both chat delta.content and legacy text: content goes through
// the streaming holdback, text is redacted statelessly, and both are redacted.
func TestMixedDeltaAndTextRedactsBoth(t *testing.T) {
	in := `data: {"id":"c1","choices":[{"index":0,"delta":{"content":"call 13800138000"},"text":"also 13800138000"}]}` + "\n\n" +
		"data: [DONE]\n\n"
	out, err := io.ReadAll(OpenAISSERewriter(strings.NewReader(in), redactCompiled(t), 1<<20))
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	if strings.Contains(s, "13800138000") {
		t.Fatalf("mixed event leaked a phone number: %s", s)
	}
	if strings.Count(s, "[[PII_PHONE_CN]]") < 2 {
		t.Fatalf("both content and text must be redacted: %s", s)
	}
	if !strings.Contains(s, "[DONE]") {
		t.Fatalf("missing DONE: %s", s)
	}
}

// TestLegacyCompletionsFinishEventKeepsBytes verifies an empty-text terminal
// event with no held match keeps its raw bytes and does not turn the chat path
// into a legacy flush.
func TestLegacyCompletionsFinishEventKeepsBytes(t *testing.T) {
	finish := legacyCompletionsEvent("", "stop")
	in := finish + "data: [DONE]\n\n"
	out, err := io.ReadAll(OpenAISSERewriter(strings.NewReader(in), instantCompiled(t), 1<<20))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out, []byte(in)) {
		t.Fatalf("terminal event changed:\ngot  %q\nwant %q", out, in)
	}
}
