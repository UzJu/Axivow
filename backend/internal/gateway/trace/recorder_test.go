package trace

import (
	"context"
	"testing"
	"time"
)

func TestRecorderCapturesTTFTAndUsage(t *testing.T) {
	start := time.Now()
	r := NewRecorder(start)
	ctx := WithRecorder(context.Background(), r)
	if got, ok := RecorderFromContext(ctx); !ok || got != r {
		t.Fatal("recorder not found in context")
	}
	r.SetModel("gpt")
	r.ObserveOpenAIEvent([]byte(`{"model":"gpt","usage":{"prompt_tokens":3,"completion_tokens":0}}`))
	time.Sleep(3 * time.Millisecond)
	r.ObserveOpenAIEvent([]byte(`{"model":"gpt","choices":[{"delta":{"content":"hi"}}]}`))
	r.ObserveOpenAIEvent([]byte(`{"choices":[{"delta":{}}],"usage":{"prompt_tokens":3,"completion_tokens":4}}`))
	tr := r.Trace("id", "app", "200", time.Now())
	if tr.Model != "gpt" || tr.InputTokens != 3 || tr.OutputTokens != 4 {
		t.Fatalf("trace = %+v", tr)
	}
	if tr.TTFTMS < 2 || tr.TTFTMS > 100 {
		t.Fatalf("ttft = %d", tr.TTFTMS)
	}
}

func TestRecorderAnthropicUsageMerge(t *testing.T) {
	r := NewRecorder(time.Now())
	r.ObserveAnthropicEvent([]byte(`{"type":"message_start","message":{"model":"claude","usage":{"input_tokens":11}}}`))
	r.ObserveAnthropicEvent([]byte(`{"type":"message_delta","usage":{"output_tokens":5}}`))
	tr := r.Trace("id", "", "200", time.Now())
	if tr.Model != "claude" || tr.InputTokens != 11 || tr.OutputTokens != 5 {
		t.Fatalf("trace = %+v", tr)
	}
}
