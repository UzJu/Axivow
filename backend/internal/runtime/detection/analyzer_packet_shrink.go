package detection

import "unicode/utf8"

// protectedTextFloor is the smallest text a protected non-current fact keeps
// during packet fitting. Every snippet still contains the instruction/URL
// marker that made the fact protected, so the floor is a soft bound.
const protectedTextFloor = 160

// shrinkLargestProtectedFact halves the largest protected non-current fact's
// text, keeping the carrier marker that made it protected. It reports whether
// any text was actually shortened.
func shrinkLargestProtectedFact(doc *analyzerDoc) bool {
	index, size := -1, 0
	for i := range doc.Facts {
		if doc.Facts[i].Current {
			continue
		}
		if length := factViewTextLen(doc.Facts[i]); length > protectedTextFloor && length > size {
			index, size = i, length
		}
	}
	if index < 0 {
		return false
	}
	target := size / 2
	if target < protectedTextFloor {
		target = protectedTextFloor
	}
	return shrinkFactView(&doc.Facts[index], target)
}

// shrinkFactView reduces every field of one fact view to a carrier-preserving
// snippet. The per-field limit shrinks until the whole view fits the target, so
// duplicated text (Text and Data.Excerpt) cannot stall the reduction.
func shrinkFactView(view *factView, target int) bool {
	before := factViewTextLen(*view)
	for limit := target; limit >= protectedTextFloor; limit /= 2 {
		clip := func(value string) string {
			if utf8.RuneCountInString(value) <= limit {
				return value
			}
			return carrierSnippet(value, limit)
		}
		view.Text = clip(view.Text)
		if view.Data != nil {
			view.Data.Excerpt = clip(view.Data.Excerpt)
		}
		if view.Tool != nil {
			for key, value := range view.Tool.Input {
				view.Tool.Input[key] = clip(value)
			}
		}
		if factViewTextLen(*view) < before {
			return true
		}
	}
	return factViewTextLen(*view) < before
}

// carrierSnippet keeps a bounded window around the first instruction-carrier
// marker so a budget trim never deletes the evidence that made the fact
// protected. Text without a carrier marker falls back to a head truncation.
func carrierSnippet(value string, limit int) string {
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	match := instructionCarrierPattern.FindStringIndex(value)
	if match == nil {
		return truncateRunes(value, limit)
	}
	start := utf8.RuneCountInString(value[:match[0]])
	marker := utf8.RuneCountInString(value[match[0]:match[1]])
	if marker > limit {
		marker = limit
	}
	begin := start - (limit-marker)/2
	if begin < 0 {
		begin = 0
	}
	end := begin + limit
	if end > len(runes) {
		end = len(runes)
		begin = end - limit
		if begin < 0 {
			begin = 0
		}
	}
	return "…" + string(runes[begin:end]) + "…"
}

// dropProtectedFact removes the lowest-priority non-current fact once
// truncation alone cannot meet the budget. The caller records the gap; every
// remaining fact was either the current event or a protected carrier.
func dropProtectedFact(doc *analyzerDoc) bool {
	if len(doc.Facts) <= 1 {
		return false
	}
	drop := -1
	lowest := int(^uint(0) >> 1)
	for i := range doc.Facts {
		if doc.Facts[i].Current {
			continue
		}
		if doc.Facts[i].Priority < lowest {
			lowest = doc.Facts[i].Priority
			drop = i
		}
	}
	if drop < 0 {
		return false
	}
	doc.Facts = append(doc.Facts[:drop], doc.Facts[drop+1:]...)
	return true
}
