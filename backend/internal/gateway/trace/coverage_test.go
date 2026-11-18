package trace

import (
	"sync"
	"testing"
	"time"
)

func TestResponseRulesActiveSnapshot(t *testing.T) {
	rec := NewRecorder(time.Now())
	if rec.ResponseRulesActive() {
		t.Fatal("new recorder must report no active response rules")
	}
	rec.SetResponseRulesActive(true)
	if !rec.ResponseRulesActive() {
		t.Fatal("response rules state was not recorded")
	}
	rec.SetResponseRulesActive(false)
	if rec.ResponseRulesActive() {
		t.Fatal("response rules state was not cleared")
	}
}

func TestCoverageGapMarkersDedupe(t *testing.T) {
	rec := NewRecorder(time.Now())
	rec.MarkResponseContentTypeGap()
	rec.MarkResponseContentTypeGap()
	rec.MarkResponsesStreamGap()
	rec.MarkResponsesStreamGap()

	f := rec.ResponseFindings()
	if len(f) != 2 {
		t.Fatalf("findings = %+v, want 2", f)
	}
	byRule := map[string]Finding{}
	for _, item := range f {
		byRule[item.RuleID] = item
	}
	contentType, ok := byRule[ResponseContentTypeGapRuleID]
	if !ok {
		t.Fatalf("missing %s in %+v", ResponseContentTypeGapRuleID, f)
	}
	if contentType.Detector != CoverageGapCategory || contentType.Action != CoverageGapAction ||
		contentType.FieldPath != ResponseContentTypeGapFieldPath || contentType.Count != 1 {
		t.Fatalf("content-type finding = %+v", contentType)
	}
	stream, ok := byRule[ResponsesStreamGapRuleID]
	if !ok {
		t.Fatalf("missing %s in %+v", ResponsesStreamGapRuleID, f)
	}
	if stream.FieldPath != ResponsesStreamGapFieldPath || stream.Action != CoverageGapAction {
		t.Fatalf("stream finding = %+v", stream)
	}
}

func TestCoverageGapMarkersConcurrent(t *testing.T) {
	rec := NewRecorder(time.Now())
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(2)
		go func() { defer wg.Done(); rec.MarkResponseContentTypeGap() }()
		go func() { defer wg.Done(); rec.MarkResponsesStreamGap() }()
	}
	wg.Wait()

	if f := rec.ResponseFindings(); len(f) != 2 {
		t.Fatalf("concurrent marking produced %d findings: %+v", len(f), f)
	}
}

// Responses events on a non-standard path are still recognised by their
// top-level type; chat/completions events carry no such type and must not be
// marked.
func TestObserveOpenAIEventResponseTypeFallback(t *testing.T) {
	rec := NewRecorder(time.Now())
	rec.ObserveOpenAIEvent([]byte(`{"type":"response.output_text.delta","delta":"hi"}`))
	found := false
	for _, f := range rec.ResponseFindings() {
		if f.RuleID == ResponsesStreamGapRuleID {
			found = true
		}
	}
	if !found {
		t.Fatalf("Responses event type was not marked: %+v", rec.ResponseFindings())
	}

	chat := NewRecorder(time.Now())
	chat.ObserveOpenAIEvent([]byte(`{"choices":[{"delta":{"content":"hi"}}]}`))
	if f := chat.ResponseFindings(); len(f) != 0 {
		t.Fatalf("chat event must not be marked: %+v", f)
	}
}
func TestCoverageGapMarkersKeepRequestFindings(t *testing.T) {
	rec := NewRecorder(time.Now())
	rec.SetFindings([]Finding{{RuleID: "r1", Detector: "pii.phone_cn", Action: "block", FieldPath: "$request", Count: 1}})
	rec.MarkResponseContentTypeGap()

	rec.mu.Lock()
	requestFindings := append([]Finding(nil), rec.findings...)
	rec.mu.Unlock()
	if len(requestFindings) != 1 || requestFindings[0].RuleID != "r1" {
		t.Fatalf("request findings changed: %+v", requestFindings)
	}
	if got := rec.ResponseFindings(); len(got) != 1 || got[0].RuleID != ResponseContentTypeGapRuleID {
		t.Fatalf("response findings = %+v", got)
	}
}
