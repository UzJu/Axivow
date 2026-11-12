package trace

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestResponseScanDisabledByDefault(t *testing.T) {
	r := NewRecorder(time.Now())
	r.ObserveOpenAIEvent([]byte(`{"choices":[{"delta":{"content":"secret"}}]}`))
	r.ObserveAnthropicEvent([]byte(`{"type":"content_block_delta","delta":{"type":"text_delta","text":"secret"}}`))
	if r.ResponseScanEnabled() {
		t.Fatal("response scan must default to off")
	}
	if text, truncated := r.ResponseText(); text != "" || truncated {
		t.Fatalf("text=%q truncated=%v", text, truncated)
	}
}

func TestResponseScanAccumulatesOpenAIDeltas(t *testing.T) {
	r := NewRecorder(time.Now())
	r.SetResponseScan(true)
	for _, part := range []string{"call 138", "0013", "8000"} {
		r.ObserveOpenAIEvent([]byte(`{"choices":[{"delta":{"content":"` + part + `"}}]}`))
	}
	text, truncated := r.ResponseText()
	if text != "call 13800138000" || truncated {
		t.Fatalf("text=%q truncated=%v", text, truncated)
	}
}

func TestResponseScanAccumulatesAnthropicThinkingAndToolArgs(t *testing.T) {
	r := NewRecorder(time.Now())
	r.SetResponseScan(true)
	r.ObserveAnthropicEvent([]byte(`{"type":"content_block_delta","delta":{"type":"thinking_delta","thinking":"internal 138"}}`))
	r.ObserveAnthropicEvent([]byte(`{"type":"content_block_delta","delta":{"type":"thinking_delta","thinking":"00138000"}}`))
	r.ObserveAnthropicEvent([]byte(`{"type":"content_block_delta","delta":{"type":"text_delta","text":"answer"}}`))
	r.ObserveAnthropicEvent([]byte(`{"type":"content_block_delta","delta":{"type":"input_json_delta","partial_json":"{\"q\":1}"}}`))
	text, truncated := r.ResponseText()
	want := `internal 13800138000answer{"q":1}`
	if text != want || truncated {
		t.Fatalf("text=%q truncated=%v, want %q", text, truncated, want)
	}
}

func TestInputJSONDeltaRecordsCoverageGap(t *testing.T) {
	r := NewRecorder(time.Now())
	for i := 0; i < 2; i++ {
		r.ObserveAnthropicEvent([]byte(`{"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"{\"phone\":"}}`))
	}
	if text, _ := r.ResponseText(); text != "" {
		t.Fatalf("tool fragments must not accumulate without response scanning: %q", text)
	}
	findings := r.ResponseFindings()
	if len(findings) != 1 {
		t.Fatalf("coverage gap must be recorded exactly once: %+v", findings)
	}
	gap := findings[0]
	if gap.RuleID != ToolArgumentsGapRuleID || gap.Action != ToolArgumentsGapAction ||
		gap.Detector != ToolArgumentsGapCategory || gap.FieldPath != ToolArgumentsFieldPath {
		t.Fatalf("gap = %+v", gap)
	}
	tr := r.Trace("id", "app", "200", time.Now())
	if len(tr.Findings) != 1 || tr.Findings[0].RuleID != ToolArgumentsGapRuleID {
		t.Fatalf("trace findings = %+v", tr.Findings)
	}
}

func TestResponseScanAccumulatesOpenAIToolArguments(t *testing.T) {
	r := NewRecorder(time.Now())
	r.SetResponseScan(true)
	r.ObserveOpenAIEvent([]byte(`{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{\"phone\":\"138"}}]}}]}`))
	r.ObserveOpenAIEvent([]byte(`{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"00138000\"}"}}]}}]}`))
	text, truncated := r.ResponseText()
	if text != `{"phone":"13800138000"}` || truncated {
		t.Fatalf("text=%q truncated=%v", text, truncated)
	}
}

// TestResponseScanAccumulatesOpenAILegacyText covers /v1/completions streams:
// model output arrives as choices[].text, and the deferred response scan must
// see it exactly like chat delta.content.
func TestResponseScanAccumulatesOpenAILegacyText(t *testing.T) {
	r := NewRecorder(time.Now())
	r.SetResponseScan(true)
	for _, part := range []string{"call 138", "0013", "8000"} {
		r.ObserveOpenAIEvent([]byte(`{"object":"text_completion","model":"m","choices":[{"text":"` + part + `","index":0}]}`))
	}
	// The terminal event carries an empty text and the usage report.
	r.ObserveOpenAIEvent([]byte(`{"choices":[{"text":"","index":0,"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":4}}`))
	text, truncated := r.ResponseText()
	if text != "call 13800138000" || truncated {
		t.Fatalf("text=%q truncated=%v", text, truncated)
	}
	if r.Tokens() != 7 {
		t.Fatalf("tokens = %d, want 7", r.Tokens())
	}
}

func TestResponseScanIgnoresLegacyTextWhenDisabled(t *testing.T) {
	r := NewRecorder(time.Now())
	r.ObserveOpenAIEvent([]byte(`{"choices":[{"text":"secret 13800138000","index":0}]}`))
	if text, truncated := r.ResponseText(); text != "" || truncated {
		t.Fatalf("text=%q truncated=%v; scan must default to off", text, truncated)
	}
}

// TestObserveOpenAIEventAccumulatesTextAndContent documents the compatibility
// path: if a malformed event carries both fields, both are accumulated (content
// first) so neither is silently dropped from the deferred scan.
func TestObserveOpenAIEventAccumulatesTextAndContent(t *testing.T) {
	r := NewRecorder(time.Now())
	r.SetResponseScan(true)
	r.ObserveOpenAIEvent([]byte(`{"choices":[{"delta":{"content":"A"},"text":"B","index":0}]}`))
	text, truncated := r.ResponseText()
	if text != "AB" || truncated {
		t.Fatalf("text=%q truncated=%v, want AB", text, truncated)
	}
}

func TestResponseScanTruncatesAtLimit(t *testing.T) {
	r := NewRecorder(time.Now())
	r.SetResponseScan(true)
	r.appendResponseText(strings.Repeat("a", MaxResponseScanBytes-2))
	r.appendResponseText("bcdef")
	text, truncated := r.ResponseText()
	if !truncated {
		t.Fatal("overflow must mark the response truncated")
	}
	if len(text) != MaxResponseScanBytes {
		t.Fatalf("text length = %d, want %d", len(text), MaxResponseScanBytes)
	}
	// No further accumulation after truncation.
	r.appendResponseText("more")
	if text, _ := r.ResponseText(); len(text) != MaxResponseScanBytes {
		t.Fatalf("text grew after truncation: %d", len(text))
	}
}

func TestResponseScanTruncationKeepsRuneBoundary(t *testing.T) {
	r := NewRecorder(time.Now())
	r.SetResponseScan(true)
	// "中" is 3 bytes; the limit lands inside the final rune.
	runes := strings.Repeat("中", MaxResponseScanBytes/3)
	r.appendResponseText(runes + "中")
	text, truncated := r.ResponseText()
	if !truncated {
		t.Fatal("expected truncation")
	}
	if !utf8.ValidString(text) {
		t.Fatalf("truncated text ends mid-rune (len=%d)", len(text))
	}
}

func TestAddResponseFindingsPreservesRequestFindings(t *testing.T) {
	r := NewRecorder(time.Now())
	r.SetFindings([]Finding{{RuleID: "req", Detector: "pii.phone", Action: "redact", Count: 1}})
	r.AddResponseFindings([]Finding{{RuleID: "resp", Detector: "pii.phone", Action: "alert", FieldPath: "$response", Count: 2}})
	tr := r.Trace("id", "app", "200", time.Now())
	if len(tr.Findings) != 2 {
		t.Fatalf("findings = %+v", tr.Findings)
	}
	if tr.Findings[0].RuleID != "req" || tr.Findings[1].RuleID != "resp" || tr.Findings[1].Count != 2 {
		t.Fatalf("findings = %+v", tr.Findings)
	}
	// A later SetFindings replaces only the request findings.
	r.SetFindings(nil)
	tr = r.Trace("id", "app", "200", time.Now())
	if len(tr.Findings) != 1 || tr.Findings[0].RuleID != "resp" {
		t.Fatalf("response findings must survive SetFindings: %+v", tr.Findings)
	}
}
