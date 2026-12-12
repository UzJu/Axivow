package detection

import (
	"fmt"
)

const (
	// FactChunkTokenBudget is the per-chunk budget in estimated tokens. The
	// estimate is approximate on purpose: it must stay deterministic and cheap,
	// not reproduce a provider tokenizer.
	FactChunkTokenBudget = 512
	// MaxFactChunks bounds one fact's chunks. Text beyond the eighth chunk is
	// not represented and must be declared as a coverage gap (chunk_cap).
	MaxFactChunks = 8

	// chunkTokenUnitsPerToken scales fractional token weights to integers:
	// ASCII = 1 unit (4 chars/token), CJK/fullwidth = 2 units (2 chars/token),
	// other non-ASCII = 4 units (1 char/token).
	chunkTokenUnitsPerToken = 4
)

// textChunk is one non-overlapping rune range of the original text.
type textChunk struct {
	text  string
	start int // rune offset in the original text
	end   int
}

func isWideTokenRune(r rune) bool {
	switch {
	case r >= 0x1100 && r <= 0x11FF: // Hangul Jamo
		return true
	case r >= 0x2E80 && r <= 0x303F: // CJK radicals, Kangxi, CJK punctuation
		return true
	case r >= 0x3040 && r <= 0x30FF: // Hiragana, Katakana
		return true
	case r >= 0x3400 && r <= 0x4DBF: // CJK Extension A
		return true
	case r >= 0x4E00 && r <= 0x9FFF: // CJK Unified Ideographs
		return true
	case r >= 0xAC00 && r <= 0xD7AF: // Hangul syllables
		return true
	case r >= 0xF900 && r <= 0xFAFF: // CJK compatibility ideographs
		return true
	case r >= 0xFF00 && r <= 0xFFEF: // fullwidth/halfwidth forms
		return true
	case r >= 0x20000 && r <= 0x2FA1F: // CJK Extension B-F and compatibility supplement
		return true
	default:
		return false
	}
}

// runeTokenUnits returns the weighted token cost of one rune in quarter-token
// units. ASCII text is roughly 4 characters per token, CJK/fullwidth roughly 2,
// and other non-ASCII roughly 1.
func runeTokenUnits(r rune) int {
	if r < 128 {
		return 1
	}
	if isWideTokenRune(r) {
		return 2
	}
	return chunkTokenUnitsPerToken
}

// estimateTokenCount is the bounded token estimate used for chunk sizing.
func estimateTokenCount(text string) int {
	units := 0
	for _, r := range text {
		units += runeTokenUnits(r)
	}
	return (units + chunkTokenUnitsPerToken - 1) / chunkTokenUnitsPerToken
}

// splitTextChunks divides text into non-overlapping rune ranges whose estimated
// cost does not exceed FactChunkTokenBudget. capped reports that more than
// MaxFactChunks chunks would be needed, so the tail is not represented.
func splitTextChunks(text string) (chunks []textChunk, capped bool) {
	budget := FactChunkTokenBudget * chunkTokenUnitsPerToken
	startByte, startRune, runeIndex, units := 0, 0, 0, 0
	for byteIndex, r := range text {
		weight := runeTokenUnits(r)
		if units > 0 && units+weight > budget {
			if len(chunks) >= MaxFactChunks {
				return chunks, true
			}
			chunks = append(chunks, textChunk{text: text[startByte:byteIndex], start: startRune, end: runeIndex})
			startByte, startRune, units = byteIndex, runeIndex, 0
		}
		units += weight
		runeIndex++
	}
	if runeIndex > startRune {
		if len(chunks) >= MaxFactChunks {
			return chunks, true
		}
		chunks = append(chunks, textChunk{text: text[startByte:], start: startRune, end: runeIndex})
	}
	return chunks, false
}

// chunkFactText turns one primary text field into one or more facts. A text
// within budget stays a single fact. A longer text is split into
// non-overlapping chunks that keep the base fact ID for chunk 0 and
// <baseID>_c<i> for later chunks. Text beyond MaxFactChunks is dropped and
// declared as chunk_cap on every retained chunk.
func chunkFactText(fact Fact, text, fieldPath string) []Fact {
	chunks, capped := splitTextChunks(text)
	if len(chunks) == 0 {
		fact.Data.Excerpt = boundText(text, 0)
		return []Fact{fact}
	}
	if len(chunks) == 1 && !capped {
		fact.Data.Excerpt = boundText(chunks[0].text, 0)
		return []Fact{fact}
	}
	out := make([]Fact, 0, len(chunks))
	for index, chunk := range chunks {
		item := fact
		if index > 0 {
			item.ID = fmt.Sprintf("%s_c%d", fact.ID, index)
		}
		item.ParentEventID = fact.ID
		item.ChunkIndex = index
		item.ChunkCount = len(chunks)
		item.TextStart = chunk.start
		item.TextEnd = chunk.end
		item.FieldPath = fieldPath
		item.Data.Excerpt = boundText(chunk.text, 0)
		item.Coverage = cloneCoverage(fact.Coverage)
		if item.Coverage.Fields == nil {
			item.Coverage.Fields = map[string]string{}
		}
		item.Coverage.Fields["chunked"] = "true"
		item.Coverage.Fields["chunk_coverage"] = fmt.Sprintf("%d/%d", index+1, len(chunks))
		if capped {
			item.Coverage.TruncationReasons = appendUniqueString(item.Coverage.TruncationReasons, "chunk_cap")
		}
		out = append(out, item)
	}
	return out
}

// cloneCoverage copies the mutable slices/maps so chunk facts never share
// coverage state with the base fact or with each other.
func cloneCoverage(coverage Coverage) Coverage {
	out := coverage
	out.Missing = append([]string(nil), coverage.Missing...)
	out.TruncationReasons = append([]string(nil), coverage.TruncationReasons...)
	if coverage.Fields != nil {
		out.Fields = make(map[string]string, len(coverage.Fields)+2)
		for key, value := range coverage.Fields {
			out.Fields[key] = value
		}
	}
	return out
}

// resetFactChunkFields clears chunk metadata on facts derived from a chunk.
// The derived node is its own structural fact, not a chunk of the base text.
func resetFactChunkFields(fact *Fact) {
	fact.ParentEventID = ""
	fact.ChunkIndex = 0
	fact.ChunkCount = 0
	fact.TextStart = 0
	fact.TextEnd = 0
	fact.FieldPath = ""
	if fact.Coverage.Fields != nil {
		delete(fact.Coverage.Fields, "chunked")
		delete(fact.Coverage.Fields, "chunk_coverage")
	}
	reasons := fact.Coverage.TruncationReasons[:0]
	for _, reason := range fact.Coverage.TruncationReasons {
		if reason != "chunk_cap" {
			reasons = append(reasons, reason)
		}
	}
	fact.Coverage.TruncationReasons = reasons
}

// isChunkContinuation reports a chunk after the first one. Derived semantic
// state (goals/constraints) is built from the first chunk only so chunking does
// not multiply prompt claims.
func isChunkContinuation(fact Fact) bool {
	return fact.ChunkCount > 1 && fact.ChunkIndex > 0
}
