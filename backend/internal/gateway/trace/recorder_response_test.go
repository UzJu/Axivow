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

func TestResponseScanAnthropicOnlyTextDeltas(t *testing.T) {
	r := NewRecorder(time.Now())
	r.SetResponseScan(true)
	r.ObserveAnthropicEvent([]byte(`{"type":"content_block_delta","delta":{"type":"thinking_delta","thinking":"internal reasoning"}}`))
	r.ObserveAnthropicEvent([]byte(`{"type":"content_block_delta","delta":{"type":"text_delta","text":"answer 13800138000"}}`))
	r.ObserveAnthropicEvent([]byte(`{"type":"content_block_delta","delta":{"type":"input_json_delta","partial_json":"{}"}}`))
	text, _ := r.ResponseText()
	if text != "answer 13800138000" {
		t.Fatalf("thinking/input deltas must not be accumulated: %q", text)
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
