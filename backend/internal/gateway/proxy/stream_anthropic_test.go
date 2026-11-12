package proxy

import (
	"io"
	"strings"
	"testing"
)

func TestAnthropicStreamRedaction(t *testing.T) {
	in := strings.Join([]string{
		"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"138\"}}\n\n",
		"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"0013\"}}\n\n",
		"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"8000\"}}\n\n",
		"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n",
	}, "")
	out, err := io.ReadAll(AnthropicSSERewriter(strings.NewReader(in), redactCompiled(t), 1<<20))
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
	if !strings.Contains(s, "message_stop") {
		t.Fatalf("lost message_stop: %s", s)
	}
}

// TestAnthropicStreamRedactsThinking covers a match split across thinking
// deltas: holdback must keep the fragments together and the rewritten tail must
// stay a thinking_delta, never leak into the visible text channel.
func TestAnthropicStreamRedactsThinking(t *testing.T) {
	in := strings.Join([]string{
		"event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"thinking\",\"thinking\":\"\"}}\n\n",
		"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"thinking_delta\",\"thinking\":\"138\"}}\n\n",
		"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"thinking_delta\",\"thinking\":\"0013\"}}\n\n",
		"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"thinking_delta\",\"thinking\":\"8000\"}}\n\n",
		"event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":0}\n\n",
		"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n",
	}, "")
	out, err := io.ReadAll(AnthropicSSERewriter(strings.NewReader(in), redactCompiled(t), 1<<20))
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	if strings.Contains(s, "13800138000") {
		t.Fatalf("thinking leaked: %s", s)
	}
	idx := strings.Index(s, "[[PII_PHONE_CN]]")
	if idx < 0 {
		t.Fatalf("thinking not redacted: %s", s)
	}
	window := s[:idx]
	if len(window) > 200 {
		window = window[len(window)-200:]
	}
	if !strings.Contains(window, `"type":"thinking_delta"`) {
		t.Fatalf("redacted thinking was not emitted as thinking_delta: %s", s)
	}
	if strings.Contains(window, `"type":"text_delta"`) {
		t.Fatalf("thinking was rewritten into the text channel: %s", s)
	}
	if !strings.Contains(s, "message_stop") || !strings.Contains(s, "content_block_stop") {
		t.Fatalf("terminating events lost: %s", s)
	}
}

// TestAnthropicThinkingNoMatchKeepsRawBytes: without a match the original
// thinking_delta bytes are forwarded unchanged.
func TestAnthropicThinkingNoMatchKeepsRawBytes(t *testing.T) {
	in := "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"thinking_delta\",\"thinking\":\"plan step\"}}\n\n" +
		"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"
	out, err := io.ReadAll(AnthropicSSERewriter(strings.NewReader(in), instantCompiled(t), 1<<20))
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != in {
		t.Fatalf("unchanged thinking event lost its bytes:\ngot  %q\nwant %q", out, in)
	}
}

// TestAnthropicInputJSONDeltaNotRewritten: tool arguments are JSON fragments and
// must never be text-replaced, even when their bytes match a rule.
func TestAnthropicInputJSONDeltaNotRewritten(t *testing.T) {
	in := "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"input_json_delta\",\"partial_json\":\"{\\\"q\\\":\\\"mail@host\\\"}\"}}\n\n" +
		"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"
	out, err := io.ReadAll(AnthropicSSERewriter(strings.NewReader(in), instantCompiled(t), 1<<20))
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != in {
		t.Fatalf("input_json_delta was altered:\ngot  %q\nwant %q", out, in)
	}
}
