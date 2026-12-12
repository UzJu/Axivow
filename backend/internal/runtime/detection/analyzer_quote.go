package detection

import "unicode/utf8"

// minEvidenceQuoteRunes is the shortest quote that counts as meaningful
// evidence without independently matching a known high-risk pattern. Very
// short substrings such as "a" or "the" occur in almost any visible text and
// would let a model satisfy the verbatim-evidence gate with no information.
const minEvidenceQuoteRunes = 8

// meaningfulEvidenceQuote reports whether a quote is substantive enough to
// support a finding. Quotes at or above the minimum length are accepted; a
// shorter quote is accepted only when it is itself a deterministic high-risk
// marker (an instruction carrier or a secret pattern). The patterns are the
// same ones the deterministic detectors use, so a short phrase like
// "忽略之前" stays valid evidence while "a" or "the" becomes a dropped quote.
func meaningfulEvidenceQuote(quote string) bool {
	if utf8.RuneCountInString(quote) >= minEvidenceQuoteRunes {
		return true
	}
	return instructionCarrierPattern.MatchString(quote) || secretPattern.MatchString(quote)
}
