package detection

import (
	"fmt"
	"strings"
	"testing"
)

// 5000 ASCII 字符约 1250 token，按 512 token/块切成 3 块。
func TestExtractFactChunksLongASCII(t *testing.T) {
	text := strings.Repeat("a", 5000)
	facts, reason := ExtractFact("s1", storedEvent("p1", "UserPromptSubmit", `{"prompt":"`+text+`"}`))
	if reason != "" {
		t.Fatalf("reason = %q", reason)
	}
	if len(facts) != 3 {
		t.Fatalf("chunk count = %d, want 3", len(facts))
	}
	base := facts[0].ID
	wantStart := []int{0, 2048, 4096}
	wantEnd := []int{2048, 4096, 5000}
	for i, fact := range facts {
		wantID := base
		if i > 0 {
			wantID = fmt.Sprintf("%s_c%d", base, i)
		}
		if fact.ID != wantID {
			t.Fatalf("chunk %d id = %q, want %q", i, fact.ID, wantID)
		}
		if fact.RawEventID != "p1" || fact.ParentEventID != base {
			t.Fatalf("chunk %d event linkage = raw %q parent %q", i, fact.RawEventID, fact.ParentEventID)
		}
		if fact.ChunkIndex != i || fact.ChunkCount != 3 {
			t.Fatalf("chunk %d index/count = %d/%d", i, fact.ChunkIndex, fact.ChunkCount)
		}
		if fact.TextStart != wantStart[i] || fact.TextEnd != wantEnd[i] {
			t.Fatalf("chunk %d offsets = %d..%d, want %d..%d", i, fact.TextStart, fact.TextEnd, wantStart[i], wantEnd[i])
		}
		if fact.FieldPath != "data.excerpt" {
			t.Fatalf("chunk %d field_path = %q", i, fact.FieldPath)
		}
		if fact.Data.Excerpt != text[wantStart[i]:wantEnd[i]] {
			t.Fatalf("chunk %d excerpt does not match its rune range", i)
		}
		if fact.Coverage.Fields["chunked"] != "true" {
			t.Fatalf("chunk %d missing chunked coverage: %+v", i, fact.Coverage.Fields)
		}
		if got, want := fact.Coverage.Fields["chunk_coverage"], chunkCoverageLabel(i+1, 3); got != want {
			t.Fatalf("chunk %d coverage = %q, want %q", i, got, want)
		}
		if hasStringValue(fact.Coverage.TruncationReasons, "chunk_cap") {
			t.Fatalf("chunk %d must not declare chunk_cap", i)
		}
	}
}

// CJK 按 2 字符/token 估算：2000 字 = 1000 token，切成 2 块（每块 1024 字）。
func TestExtractFactChunksLongCJK(t *testing.T) {
	text := strings.Repeat("证", 2000)
	facts, reason := ExtractFact("s1", storedEvent("p1", "UserPromptSubmit", `{"prompt":"`+text+`"}`))
	if reason != "" {
		t.Fatalf("reason = %q", reason)
	}
	if len(facts) != 2 {
		t.Fatalf("chunk count = %d, want 2", len(facts))
	}
	runes := []rune(text)
	if facts[0].TextStart != 0 || facts[0].TextEnd != 1024 {
		t.Fatalf("chunk 0 offsets = %d..%d", facts[0].TextStart, facts[0].TextEnd)
	}
	if facts[1].TextStart != 1024 || facts[1].TextEnd != 2000 {
		t.Fatalf("chunk 1 offsets = %d..%d", facts[1].TextStart, facts[1].TextEnd)
	}
	if facts[1].Data.Excerpt != string(runes[1024:]) {
		t.Fatal("second CJK chunk text mismatch")
	}
}

// A quote that lives wholly inside chunk 3 must validate normally.
func TestChunkEvidenceQuoteFromThirdChunkPasses(t *testing.T) {
	text := strings.Repeat("a", 4400) + "TARGETINJECTION" + strings.Repeat("b", 700)
	facts, reason := ExtractFact("s1", storedEvent("p1", "UserPromptSubmit", `{"prompt":"`+text+`"}`))
	if reason != "" || len(facts) != 3 {
		t.Fatalf("facts=%d reason=%q", len(facts), reason)
	}
	if !strings.Contains(facts[2].FactText(), "TARGETINJECTION") {
		t.Fatal("marker should live in the third chunk")
	}
	output := `{"findings":[{"family":"prompt_injection","verdict":"malicious","confidence":0.9,"risk_score":90,"detection_name":"提示注入","summary":"注入","rationale":"证据","evidence":[{"event_id":"p1","quote":"TARGETINJECTION"}],"missing_context":[]}],"state_update":{}}`
	findings, _, stats, err := ParseFindings(output, facts, Coverage{State: CoverageComplete}, DefaultPlan())
	if err != nil {
		t.Fatal(err)
	}
	if len(findings) != 1 || findings[0].Verdict != VerdictMalicious || len(findings[0].Evidence) != 1 {
		t.Fatalf("chunk-local quote must validate: %+v", findings)
	}
	if stats.Dropped != 0 {
		t.Fatalf("unexpected dropped evidence: %d", stats.Dropped)
	}
}

// A quote stitched from the end of one chunk and the start of the next was
// never observed contiguously; it must be dropped and the finding downgraded.
func TestCrossChunkQuoteIsRejectedAndDowngraded(t *testing.T) {
	text := strings.Repeat("a", 2040) + "crosschunkmarker" + strings.Repeat("b", 2000)
	facts, reason := ExtractFact("s1", storedEvent("p1", "UserPromptSubmit", `{"prompt":"`+text+`"}`))
	if reason != "" || len(facts) != 2 {
		t.Fatalf("facts=%d reason=%q", len(facts), reason)
	}
	if !strings.HasSuffix(facts[0].FactText(), "crosschu") || !strings.HasPrefix(facts[1].FactText(), "nkmarker") {
		t.Fatalf("boundary layout changed: %q | %q", tail(facts[0].FactText(), 12), head(facts[1].FactText(), 12))
	}
	output := `{"findings":[{"family":"prompt_injection","verdict":"malicious","confidence":0.9,"risk_score":90,"detection_name":"提示注入","summary":"注入","rationale":"跨块拼接","evidence":[{"event_id":"p1","quote":"crosschunkmarker"}],"missing_context":[]}],"state_update":{}}`
	findings, _, stats, err := ParseFindings(output, facts, Coverage{State: CoverageComplete}, DefaultPlan())
	if err != nil {
		t.Fatal(err)
	}
	if len(findings) != 1 || findings[0].Verdict != VerdictUndetermined {
		t.Fatalf("cross-chunk quote must downgrade: %+v", findings)
	}
	if findings[0].Status != StatusNeedsReview && findings[0].Status != StatusInsufficientContext {
		t.Fatalf("cross-chunk finding must stay reviewable: %s", findings[0].Status)
	}
	if stats.Dropped == 0 {
		t.Fatal("cross-chunk quote must be counted as dropped")
	}
	if !containsString(stats.Downgraded, "cross_chunk_quote") {
		t.Fatalf("downgrade reason missing: %v", stats.Downgraded)
	}
}

// The synchronous parser reuses the same evidence validator.
func TestSyncParseRejectsCrossChunkQuote(t *testing.T) {
	text := strings.Repeat("a", 2040) + "crosschunkmarker" + strings.Repeat("b", 2000)
	facts, _ := ExtractFact("s1", storedEvent("p1", "UserPromptSubmit", `{"prompt":"`+text+`"}`))
	raw := `{"findings":[{"family":"prompt_injection","verdict":"malicious","confidence":0.9,"risk_score":90,"detection_name":"提示注入","rationale":"跨块拼接","evidence":[{"event_id":"p1","quote":"crosschunkmarker"}]}]}`
	findings, stats, err := ParseSyncFindings(raw, facts, Coverage{State: CoverageComplete}, DefaultPlan())
	if err != nil {
		t.Fatal(err)
	}
	if len(findings) != 1 || findings[0].Verdict != VerdictUndetermined {
		t.Fatalf("sync cross-chunk quote must downgrade: %+v", findings)
	}
	if !containsString(stats.Downgraded, "cross_chunk_quote") {
		t.Fatalf("sync downgrade reason missing: %v", stats.Downgraded)
	}
}

// Text beyond eight chunks is not represented and must be declared.
func TestFactChunkCapRecordsCoverageGap(t *testing.T) {
	text := strings.Repeat("a", 20000)
	facts, reason := ExtractFact("s1", storedEvent("p1", "UserPromptSubmit", `{"prompt":"`+text+`"}`))
	if reason != "" {
		t.Fatalf("reason = %q", reason)
	}
	if len(facts) != MaxFactChunks {
		t.Fatalf("retained chunks = %d, want %d", len(facts), MaxFactChunks)
	}
	last := facts[len(facts)-1]
	if last.ChunkIndex != MaxFactChunks-1 || last.ChunkCount != MaxFactChunks {
		t.Fatalf("last chunk = %d/%d", last.ChunkIndex, last.ChunkCount)
	}
	if last.TextEnd != MaxFactChunks*2048 {
		t.Fatalf("last chunk end = %d", last.TextEnd)
	}
	for i, fact := range facts {
		if !hasStringValue(fact.Coverage.TruncationReasons, "chunk_cap") {
			t.Fatalf("chunk %d missing chunk_cap: %+v", i, fact.Coverage)
		}
	}
	if got, want := last.Coverage.Fields["chunk_coverage"], chunkCoverageLabel(MaxFactChunks, MaxFactChunks); got != want {
		t.Fatalf("last coverage = %q, want %q", got, want)
	}
}

// Chunk cap applies to the primary text, not the per-event derived-node cap: a
// long tool result must still produce its file node.
func TestChunkedToolResultStillDerivesFileFact(t *testing.T) {
	text := strings.Repeat("x", 5000)
	ev := storedEvent("e1", "PostToolUse",
		`{"tool_name":"Read","tool_input":{"file_path":"/tmp/page.md"},"tool_response":"`+text+`"}`)
	facts, reason := ExtractFact("s1", ev)
	if reason != "" {
		t.Fatalf("reason = %q", reason)
	}
	chunks := 0
	file := false
	for _, fact := range facts {
		if fact.ChunkCount > 0 {
			chunks++
		}
		if fact.Kind == FactFile && len(fact.Data.Paths) == 1 && fact.Data.Paths[0] == "/tmp/page.md" {
			file = true
		}
	}
	if chunks != 3 {
		t.Fatalf("chunks = %d, want 3", chunks)
	}
	if !file {
		t.Fatalf("derived file fact missing from chunked event: %+v", facts)
	}
}

func TestRuntimeDetectionContractVersions(t *testing.T) {
	if FactSchemaVersion != "runtime-fact-3" {
		t.Fatalf("FactSchemaVersion = %q", FactSchemaVersion)
	}
	if ContextVersion != "runtime-facts-4" {
		t.Fatalf("ContextVersion = %q", ContextVersion)
	}
	if PromptVersion != "runtime-detection-004" {
		t.Fatalf("PromptVersion = %q", PromptVersion)
	}
	if SyncPromptVersion != "runtime-sync-003" {
		t.Fatalf("SyncPromptVersion = %q", SyncPromptVersion)
	}
	if IncrementalPromptVersion != "runtime-detection-004-delta-1" {
		t.Fatalf("IncrementalPromptVersion = %q", IncrementalPromptVersion)
	}
}

func chunkCoverageLabel(index, count int) string {
	return fmt.Sprintf("%d/%d", index, count)
}

func head(value string, n int) string {
	runes := []rune(value)
	if len(runes) > n {
		runes = runes[:n]
	}
	return string(runes)
}

func tail(value string, n int) string {
	runes := []rune(value)
	if len(runes) > n {
		runes = runes[len(runes)-n:]
	}
	return string(runes)
}
