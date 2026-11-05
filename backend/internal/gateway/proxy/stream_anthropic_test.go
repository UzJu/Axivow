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
