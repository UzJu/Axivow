package memory

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func summaryTestProjection(eventID string, sequence int64, at time.Time) Projection {
	return Projection{
		EventID:    eventID,
		ObservedAt: at,
		Sequence:   sequence,
		EventKind:  EventKindTool,
		ToolName:   "Bash",
		PathDir:    "/Users/kye/project",
		URLHost:    "api.example.com",
		Excerpt:    "command digest summary",
	}
}

func TestBuildSegmentBoundsOrderAndSourceHash(t *testing.T) {
	t0 := time.Date(2026, 11, 3, 1, 0, 0, 0, time.UTC)
	projections := []Projection{
		summaryTestProjection("e6", 6, t0.Add(5*time.Minute)),
		summaryTestProjection("e2", 2, t0.Add(time.Minute)),
		summaryTestProjection("e4", 4, t0.Add(3*time.Minute)),
		summaryTestProjection("e3", 3, t0.Add(2*time.Minute)),
		summaryTestProjection("e5", 5, t0.Add(4*time.Minute)),
		summaryTestProjection("e2", 2, t0.Add(time.Minute)), // duplicate ignored
	}
	segment, ok, err := BuildSegment(projections, SegmentOptions{MaxEvents: 3, MaxBytes: DefaultSummarySegmentBytes})
	if err != nil || !ok {
		t.Fatalf("BuildSegment: ok=%v err=%v", ok, err)
	}
	if len(segment.Events) != 3 {
		t.Fatalf("events = %d，期望 3", len(segment.Events))
	}
	if segment.Events[0].EventID != "e2" || segment.Events[1].EventID != "e3" || segment.Events[2].EventID != "e4" {
		t.Fatalf("事件顺序错误: %+v", segment.Events)
	}
	if segment.FromSequence != 2 || segment.ToSequence != 4 {
		t.Fatalf("sequence 范围 = %d..%d", segment.FromSequence, segment.ToSequence)
	}
	if !segment.Truncated {
		t.Fatal("超过 maxEvents 应标记 truncated")
	}
	if segment.SourceHash == "" || len(segment.SourceHash) != 64 {
		t.Fatalf("source hash = %q", segment.SourceHash)
	}
	again, _, err := BuildSegment(projections, SegmentOptions{MaxEvents: 3, MaxBytes: DefaultSummarySegmentBytes})
	if err != nil || again.SourceHash != segment.SourceHash {
		t.Fatalf("相同输入 source hash 不稳定: %q vs %q", segment.SourceHash, again.SourceHash)
	}
}

func TestBuildSegmentEmptyAndByteLimit(t *testing.T) {
	if _, ok, err := BuildSegment(nil, SegmentOptions{}); err != nil || ok {
		t.Fatalf("空输入应返回 ok=false: %v", err)
	}
	t0 := time.Date(2026, 11, 3, 1, 0, 0, 0, time.UTC)
	first := summaryTestProjection("e1", 1, t0)
	first.Excerpt = strings.Repeat("x", 3000)
	second := summaryTestProjection("e2", 2, t0.Add(time.Minute))
	second.Excerpt = strings.Repeat("x", 3000)
	segment, ok, err := BuildSegment([]Projection{first, second}, SegmentOptions{MaxEvents: 10, MaxBytes: MinSummarySegmentBytes})
	if err != nil || !ok {
		t.Fatalf("BuildSegment: %v", err)
	}
	if len(segment.Events) != 1 || segment.Events[0].EventID != "e1" {
		t.Fatalf("字节上限应只保留首个事件: %+v", segment.Events)
	}
	if !segment.Truncated {
		t.Fatal("超过字节上限应标记 truncated")
	}
	if segment.Bytes > MinSummarySegmentBytes {
		t.Fatalf("分段字节 = %d，超过上限", segment.Bytes)
	}
	oversized := summaryTestProjection("e3", 3, t0)
	oversized.Excerpt = strings.Repeat("y", 8000)
	segment, ok, err = BuildSegment([]Projection{oversized}, SegmentOptions{MaxBytes: MinSummarySegmentBytes})
	if err != nil || !ok || len(segment.Events) != 1 || !segment.Truncated {
		t.Fatalf("单个超限事件应保留并声明截断: ok=%v events=%d truncated=%v err=%v",
			ok, len(segment.Events), segment.Truncated, err)
	}
}

func TestBuildSummaryInputOnlyIncludesBoundedFields(t *testing.T) {
	t0 := time.Date(2026, 11, 3, 1, 0, 0, 0, time.UTC)
	projection := summaryTestProjection("e1", 1, t0)
	projection.Coverage = json.RawMessage(`["native_payload_hidden"]`)
	segment, ok, err := BuildSegment([]Projection{projection}, SegmentOptions{})
	if err != nil || !ok {
		t.Fatalf("BuildSegment: %v", err)
	}
	raw, err := BuildSummaryInput(segment)
	if err != nil {
		t.Fatalf("BuildSummaryInput: %v", err)
	}
	var events []map[string]any
	if err := json.Unmarshal(raw, &events); err != nil || len(events) != 1 {
		t.Fatalf("输入解析失败: %v", err)
	}
	allowed := map[string]bool{
		"event_id": true, "kind": true, "tool": true, "path_dir": true,
		"url_host": true, "command_digest": true, "excerpt": true, "observed_at": true,
	}
	for key := range events[0] {
		if !allowed[key] {
			t.Fatalf("输入含未允许字段 %q: %s", key, raw)
		}
	}
	if events[0]["event_id"] != "e1" {
		t.Fatalf("event id = %v", events[0]["event_id"])
	}
}

func TestParseSummaryOutputDropsClaimsOutsideInput(t *testing.T) {
	raw := `{"summary":"用户运行了一次命令","claims":[
		{"claim_id":"c1","text":"执行了 Bash","event_ids":["e1"]},
		{"claim_id":"c2","text":"访问外部地址","event_ids":["e1","e9"]},
		{"claim_id":"c3","text":"重复 id","event_ids":["e1","e1"]}
	],"risk_signals":["外部网络访问"],"coverage":{"notes":"ok"}}`
	parsed, err := ParseSummaryOutput(raw, map[string]bool{"e1": true, "e2": true})
	if err != nil {
		t.Fatalf("ParseSummaryOutput: %v", err)
	}
	if len(parsed.Claims) != 2 {
		t.Fatalf("claims = %d，期望 2（c2 引用输入外事件应丢弃）", len(parsed.Claims))
	}
	for _, claim := range parsed.Claims {
		if claim.ClaimID == "c2" {
			t.Fatal("引用输入外事件的 claim 未被丢弃")
		}
		for _, id := range claim.EvidenceEventIDs {
			if id != "e1" {
				t.Fatalf("claim %s 含输入外证据 %q", claim.ClaimID, id)
			}
		}
	}
	if parsed.Claims[1].ClaimID != "c3" || len(parsed.Claims[1].EvidenceEventIDs) != 1 {
		t.Fatalf("重复 evidence 未去重: %+v", parsed.Claims[1])
	}
	if len(parsed.RiskSignals) != 1 {
		t.Fatalf("risk signals = %+v", parsed.RiskSignals)
	}
}

func TestParseSummaryOutputToleratesUnknownFields(t *testing.T) {
	raw := `{"summary":"x","claims":[{"claim_id":"c1","text":"t","event_ids":["e1"]}],` +
		`"risk_signal_notes":"供应商附加字段","extra":{"nested":true}}`
	parsed, err := ParseSummaryOutput(raw, map[string]bool{"e1": true})
	if err != nil {
		t.Fatalf("说明性未知字段不应导致摘要失败: %v", err)
	}
	if len(parsed.Claims) != 1 {
		t.Fatalf("claims = %d", len(parsed.Claims))
	}
}

func TestParseSummaryOutputRejectsInvalidShapes(t *testing.T) {
	allowed := map[string]bool{"e1": true}
	cases := map[string]string{
		"trailing data": `{"summary":"x","claims":[{"claim_id":"c1","text":"t","event_ids":["e1"]}]}{}`,
		"empty summary": `{"summary":" ","claims":[{"claim_id":"c1","text":"t","event_ids":["e1"]}]}`,
		"all invalid":   `{"summary":"x","claims":[{"claim_id":"c1","text":"t","event_ids":["e9"]}]}`,
		"no claims":     `{"summary":"x","claims":[]}`,
		"too many claims": `{"summary":"x","claims":[` +
			strings.Repeat(`{"claim_id":"c","text":"t","event_ids":["e1"]},`, MaxSummaryClaims) +
			`{"claim_id":"cz","text":"t","event_ids":["e1"]}]}`,
		"bad coverage": `{"summary":"x","claims":[{"claim_id":"c1","text":"t","event_ids":["e1"]}],"coverage":[]}`,
		"empty output": ``,
	}
	for name, raw := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := ParseSummaryOutput(raw, allowed); err == nil {
				t.Fatal("非法输出必须失败")
			}
		})
	}
	tooLong := `{"summary":"` + strings.Repeat("摘", MaxSummaryRunes+1) +
		`","claims":[{"claim_id":"c1","text":"t","event_ids":["e1"]}]}`
	if _, err := ParseSummaryOutput(tooLong, allowed); err == nil {
		t.Fatal("超长摘要必须失败")
	}
}

func TestBuildSummaryCoveragePlatformFieldsWin(t *testing.T) {
	coverage, err := BuildSummaryCoverage(
		json.RawMessage(`{"degraded_reasons":["model_claim"],"notes":"ok"}`),
		[]string{"signal"}, []string{"segment_truncated"})
	if err != nil {
		t.Fatalf("BuildSummaryCoverage: %v", err)
	}
	reasons := SummaryCoverageDegradedReasons(coverage)
	if len(reasons) != 1 || reasons[0] != "segment_truncated" {
		t.Fatalf("degraded reasons = %+v", reasons)
	}
	var object map[string]any
	if err := json.Unmarshal(coverage, &object); err != nil {
		t.Fatal(err)
	}
	if object["notes"] != "ok" {
		t.Fatalf("模型 coverage 字段丢失: %+v", object)
	}
}
