package trace

import (
	"testing"
	"time"
)

var (
	openAIEvent    = []byte(`{"id":"c1","object":"chat.completion.chunk","model":"gpt-4o-mini","choices":[{"index":0,"delta":{"content":"hello"},"finish_reason":null}],"usage":{"prompt_tokens":7,"completion_tokens":9}}`)
	anthropicEvent = []byte(`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"hello"},"usage":{"input_tokens":7,"output_tokens":9}}`)
	jsonResponse   = []byte(`{"id":"r1","model":"gpt-4o-mini","choices":[{"message":{"role":"assistant","content":"hello"}}],"usage":{"prompt_tokens":7,"completion_tokens":9}}`)
)

// BenchmarkRecorderObserveOpenAIEvent 度量流式响应每个 delta 的观察开销。
func BenchmarkRecorderObserveOpenAIEvent(b *testing.B) {
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		r := NewRecorder(time.Now())
		r.ObserveOpenAIEvent(openAIEvent)
	}
}

// BenchmarkRecorderObserveAnthropicEvent 度量 Anthropic 流式事件观察开销。
func BenchmarkRecorderObserveAnthropicEvent(b *testing.B) {
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		r := NewRecorder(time.Now())
		r.ObserveAnthropicEvent(anthropicEvent)
	}
}

// BenchmarkRecorderObserveJSON 度量非流式响应体的元数据解析开销。
func BenchmarkRecorderObserveJSON(b *testing.B) {
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		r := NewRecorder(time.Now())
		r.ObserveJSON(jsonResponse)
	}
}

// BenchmarkRecorderAccessors 度量并发读取（状态汇总）时的锁开销基准。
func BenchmarkRecorderAccessors(b *testing.B) {
	r := NewRecorder(time.Now())
	r.ObserveOpenAIEvent(openAIEvent)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		r.Model()
		r.Tokens()
		r.TTFT()
		r.Streaming()
		r.Trace("id", "app", "200", time.Now())
	}
}
