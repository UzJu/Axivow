package runtime

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestProjectEventsStripsCapturedOriginals(t *testing.T) {
	normalized := json.RawMessage(`{
		"prompt": "contact alice@example.com",
		"_axivow_dlp": {
			"categories": ["pii.email"],
			"detections": [
				{"category": "pii.email", "field": "prompt", "count": 1, "original": "alice@example.com", "truncated": false, "spans": [{"start": 0, "end": 5}]}
			],
			"scrubbed": true,
			"applied": false
		}
	}`)
	events := []StoredEvent{{EventID: "evt-1", Normalized: normalized}}

	for _, sensitive := range []bool{false, true} {
		out := ProjectEvents(events, sensitive)
		if len(out) != 1 {
			t.Fatalf("events = %d", len(out))
		}
		var parsed map[string]any
		if err := json.Unmarshal(out[0].Normalized, &parsed); err != nil {
			t.Fatalf("normalized 不是合法 JSON: %v", err)
		}
		meta, ok := parsed["_axivow_dlp"].(map[string]any)
		if !ok {
			t.Fatalf("sensitive=%v 时应保留 DLP 元数据: %s", sensitive, out[0].Normalized)
		}
		detections, ok := meta["detections"].([]any)
		if !ok || len(detections) != 1 {
			t.Fatalf("sensitive=%v 时 detections 异常: %v", sensitive, meta["detections"])
		}
		item, _ := detections[0].(map[string]any)
		if _, exists := item["original"]; exists {
			t.Fatalf("sensitive=%v 时原文泄露: %v", sensitive, item)
		}
		if _, exists := item["truncated"]; exists {
			t.Fatalf("sensitive=%v 时截断标记应一并移除: %v", sensitive, item)
		}
		if item["category"] != "pii.email" {
			t.Fatalf("sensitive=%v 时分类信息应保留: %v", sensitive, item)
		}
		// spans 是脱敏元数据，不属于原文样本，不能被一并移除。
		spans, ok := item["spans"].([]any)
		if !ok || len(spans) != 1 {
			t.Fatalf("sensitive=%v 时应保留 spans: %v", sensitive, item["spans"])
		}
	}
}

func TestProjectEventsDropsBrokenDLPMetadata(t *testing.T) {
	normalized := json.RawMessage(`{"prompt":"x","_axivow_dlp":{"detections":"not-an-array","original":"leak"}}`)
	out := ProjectEvents([]StoredEvent{{Normalized: normalized}}, true)
	if strings.Contains(string(out[0].Normalized), "leak") {
		t.Fatalf("损坏的元数据应被移除: %s", out[0].Normalized)
	}
}
