package proxy

import (
	"bytes"
	"io"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/dlp"
	"github.com/UzJu/Axivow/backend/internal/gateway/inspect"
)

// observeOnlyCompiled has response rules that can never modify the stream:
// alert and mode=observe redact. HasRedaction("response") must be false.
func observeOnlyCompiled(t *testing.T) *inspect.Compiled {
	t.Helper()
	c, err := inspect.Compile([]dlp.Detector{
		{Category: "pii.phone_cn", Name: "phone", Pattern: `\b1[3-9]\d{9}\b`, Validator: "phone_digits", Enabled: true},
	}, []inspect.Rule{
		{ID: "resp-alert", Detector: "pii.phone_cn", Direction: "response", Action: "alert"},
		{ID: "resp-observe", Detector: "pii.phone_cn", Direction: "response", Action: "redact", Mode: "observe"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if c.HasRedaction("response") {
		t.Fatal("fixture must not contain active redaction rules")
	}
	return c
}

// instantCompiled uses a single-byte pattern so the streaming detector keeps
// no holdback tail: Feed returns each delta verbatim unless it contains "@".
func instantCompiled(t *testing.T) *inspect.Compiled {
	t.Helper()
	c, err := inspect.Compile([]dlp.Detector{
		{Category: "test.at", Name: "at", Pattern: `@`, Enabled: true},
	}, []inspect.Rule{
		{ID: "resp-at", Detector: "test.at", Direction: "response", Action: "redact", Replacement: "[[AT]]"},
	})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

const openAIStreamFixture = "data:{\"id\":\"c1\",\"model\":\"gpt\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"call 13800138000\"},\"finish_reason\":null}]}\r\n\r\n" +
	"data: {\"id\":\"c1\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":7,\"completion_tokens\":9}}\n\n" +
	"data: [DONE]\n\n"

func TestOpenAINoRedactionPassesThroughByteIdentical(t *testing.T) {
	rc := OpenAISSERewriter(strings.NewReader(openAIStreamFixture), observeOnlyCompiled(t), 1<<20)
	if _, ok := rc.(*sseRewriter); ok {
		t.Fatal("observe-only rules must not build a rewriting reader")
	}
	if _, ok := rc.(*observeReader); ok {
		t.Fatal("without an observer the stream must not be parsed at all")
	}
	out, err := io.ReadAll(rc)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out, []byte(openAIStreamFixture)) {
		t.Fatalf("stream changed:\ngot  %q\nwant %q", out, openAIStreamFixture)
	}
}

func TestOpenAINilCompiledPassesThrough(t *testing.T) {
	rc := OpenAISSERewriter(strings.NewReader(openAIStreamFixture), nil, 1<<20)
	out, err := io.ReadAll(rc)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out, []byte(openAIStreamFixture)) {
		t.Fatalf("stream changed: %q", out)
	}
}

const anthropicStreamFixture = "event: message_start\r\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"m1\",\"model\":\"claude\",\"usage\":{\"input_tokens\":11}}}\r\n\r\n" +
	"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"13800138000\"}}\n\n" +
	"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"thinking_delta\",\"thinking\":\"plan 13800138000\"}}\n\n" +
	"event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":5}}\n\n" +
	"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"

func TestAnthropicNoRedactionPassesThroughByteIdentical(t *testing.T) {
	rc := AnthropicSSERewriter(strings.NewReader(anthropicStreamFixture), observeOnlyCompiled(t), 1<<20)
	if _, ok := rc.(*anthropicRewriter); ok {
		t.Fatal("observe-only rules must not build a rewriting reader")
	}
	out, err := io.ReadAll(rc)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out, []byte(anthropicStreamFixture)) {
		t.Fatalf("stream changed:\ngot  %q\nwant %q", out, anthropicStreamFixture)
	}
}

func TestObserveOnlyReaderReportsUsageAndModel(t *testing.T) {
	var openAI []string
	rc := OpenAISSERewriter(strings.NewReader(openAIStreamFixture), observeOnlyCompiled(t), 1<<20,
		func(data []byte) { openAI = append(openAI, string(data)) })
	if _, ok := rc.(*observeReader); !ok {
		t.Fatalf("observer must use observeReader, got %T", rc)
	}
	out, err := io.ReadAll(rc)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out, []byte(openAIStreamFixture)) {
		t.Fatalf("observer changed the stream: %q", out)
	}
	if len(openAI) != 2 {
		t.Fatalf("observed %d events, want 2 (one per JSON event, [DONE] excluded): %q", len(openAI), openAI)
	}
	if !strings.Contains(openAI[0], `"model":"gpt"`) {
		t.Fatalf("model not observed: %s", openAI[0])
	}
	if !strings.Contains(openAI[1], `"usage"`) || !strings.Contains(openAI[1], `"completion_tokens":9`) {
		t.Fatalf("usage not observed: %s", openAI[1])
	}

	var anthropic []string
	rc = AnthropicSSERewriter(strings.NewReader(anthropicStreamFixture), observeOnlyCompiled(t), 1<<20,
		func(data []byte) { anthropic = append(anthropic, string(data)) })
	out, err = io.ReadAll(rc)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out, []byte(anthropicStreamFixture)) {
		t.Fatalf("observer changed the anthropic stream: %q", out)
	}
	joined := strings.Join(anthropic, "\n")
	if !strings.Contains(joined, `"model":"claude"`) || !strings.Contains(joined, `"input_tokens":11`) {
		t.Fatalf("anthropic usage/model not observed: %q", anthropic)
	}
	if !strings.Contains(joined, `"output_tokens":5`) {
		t.Fatalf("anthropic output usage not observed: %q", anthropic)
	}
}

// TestOpenAIFastPathKeepsRawBytes verifies that with active redact rules but
// no match, every event is forwarded exactly as framed (CRLF, spacing and key
// order included) instead of being re-serialized through JSON maps.
func TestOpenAIFastPathKeepsRawBytes(t *testing.T) {
	in := "data:{\"id\":\"c1\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"hello there\"}}]}\r\n\r\n" +
		"data:{\"choices\":[{\"index\":0,\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"t\",\"function\":{\"name\":\"f\",\"arguments\":\"{\\\"q\\\":\\\"hi\\\"}\"}}]}}],\"id\":\"c1\"}\n\n" +
		"data:{\"id\":\"c1\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n" +
		"data: [DONE]\n\n"
	out, err := io.ReadAll(OpenAISSERewriter(strings.NewReader(in), instantCompiled(t), 1<<20))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out, []byte(in)) {
		t.Fatalf("fast path re-serialized unchanged events:\ngot  %q\nwant %q", out, in)
	}
}

// TestOpenAIFastPathStillRedacts covers the matching branch of the same code
// path: unchanged events keep their bytes, matching ones are rebuilt.
func TestOpenAIFastPathStillRedacts(t *testing.T) {
	in := "data:{\"id\":\"c1\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"mail me @home\"}}]}\n\n" +
		"data:{\"id\":\"c1\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"no match\"}}]}\n\n" +
		"data: [DONE]\n\n"
	out, err := io.ReadAll(OpenAISSERewriter(strings.NewReader(in), instantCompiled(t), 1<<20))
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	if strings.Contains(s, "@home") || !strings.Contains(s, "[[AT]]") {
		t.Fatalf("matching content not redacted: %s", s)
	}
	if !strings.Contains(s, "data:{\"id\":\"c1\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"no match\"}}]}\n\n") {
		t.Fatalf("unchanged event lost its raw bytes: %q", s)
	}
	if !strings.Contains(s, "data: [DONE]") {
		t.Fatalf("missing DONE: %s", s)
	}
}

// TestAnthropicFastPathKeepsRawBytes keeps text_delta and thinking_delta events
// without a match intact: both delta kinds are scanned, but a non-matching
// event is forwarded byte-for-byte.
func TestAnthropicFastPathKeepsRawBytes(t *testing.T) {
	in := "event: content_block_delta\r\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"hello\"}}\r\n\r\n" +
		"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"thinking_delta\",\"thinking\":\"plan step\"}}\n\n" +
		"event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":0}\n\n" +
		"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"
	out, err := io.ReadAll(AnthropicSSERewriter(strings.NewReader(in), instantCompiled(t), 1<<20))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out, []byte(in)) {
		t.Fatalf("fast path re-serialized unchanged events:\ngot  %q\nwant %q", out, in)
	}
}

func TestAnthropicFastPathStillRedacts(t *testing.T) {
	in := "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"mail @home\"}}\n\n" +
		"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"plain\"}}\n\n" +
		"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"
	out, err := io.ReadAll(AnthropicSSERewriter(strings.NewReader(in), instantCompiled(t), 1<<20))
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	if strings.Contains(s, "@home") || !strings.Contains(s, "[[AT]]") {
		t.Fatalf("text_delta not redacted: %s", s)
	}
	if !strings.Contains(s, "data: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"plain\"}}\n\n") {
		t.Fatalf("unchanged delta lost its raw bytes: %q", s)
	}
	if !strings.Contains(s, "event: message_stop") {
		t.Fatalf("missing message_stop: %s", s)
	}
}
