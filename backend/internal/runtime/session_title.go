package runtime

import "strings"

// sessionTitleMaxRunes bounds the projected session title. The title is only a
// locator in listings; the full prompt stays behind the sensitivity projection.
const sessionTitleMaxRunes = 80

// SummarizePrompt collapses whitespace and bounds a prompt to a listing title.
// The input is the already DLP-scrubbed stored prompt; this helper does not
// read native payloads or any other event body.
func SummarizePrompt(prompt string) string {
	collapsed := strings.Join(strings.Fields(prompt), " ")
	if collapsed == "" {
		return ""
	}
	runes := []rune(collapsed)
	if len(runes) <= sessionTitleMaxRunes {
		return collapsed
	}
	return string(runes[:sessionTitleMaxRunes-1]) + "…"
}
