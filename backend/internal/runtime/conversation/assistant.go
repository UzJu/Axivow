package conversation

import (
	"sort"
	"time"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// assistantGroup collects streaming deltas for one message. Deltas are merged
// by message_id and message_index; a final message is authoritative because it
// is the complete reply the client actually rendered.
type assistantGroup struct {
	anchor      int
	turnID      string
	messageID   string
	eventIDs    []string
	chunks      []deltaChunk
	seenIndex   map[int]bool
	finalText   string
	finalSource string
	// finalPriority ranks the event family that supplied finalText so a Hook
	// Stop body wins over a Mods answer for the same turn and equal bodies are
	// not projected twice.
	finalPriority int
	stopped       bool
	denied        bool
	redacted      bool
	truncated     bool
	source        string
	observedAt    time.Time
	hasMessages   bool
}

type deltaChunk struct {
	index    int
	hasIndex bool
	order    int
	text     string
}

func (b *itemBuilder) assistantItems() []orderedItem {
	groups := map[string]*assistantGroup{}
	turnGroups := map[string][]string{}
	for i := 0; i < b.end; i++ {
		p := b.parsed[i]
		switch p.messageRole {
		case runtime.MessageRoleAssistantDelta:
			text, messageID, index, hasIndex, final, _ := assistantChunk(p, b.sensitive)
			key := b.turns[i] + "\x00" + messageID
			group := groups[key]
			if group == nil {
				group = &assistantGroup{
					anchor: i, turnID: b.turns[i], messageID: messageID,
					seenIndex: map[int]bool{}, observedAt: p.event.ObservedAt,
					source: SourceNormalized,
				}
				groups[key] = group
				turnGroups[b.turns[i]] = append(turnGroups[b.turns[i]], key)
			}
			group.eventIDs = append(group.eventIDs, p.event.EventID)
			group.hasMessages = true
			if !b.sensitive {
				group.denied = true
			}
			if hasDLPMarker(p.fields) {
				group.redacted = true
			}
			if flag, ok := directField(p.fields, "text_delta_truncated"); ok {
				if truncated, valid := flag.(bool); valid && truncated {
					group.truncated = true
				}
			}
			if text != "" && !group.stopped {
				if hasIndex && group.seenIndex[index] {
					// Retransmitted chunk for an index already merged.
				} else {
					if hasIndex {
						group.seenIndex[index] = true
					}
					last := len(group.chunks) - 1
					if !hasIndex && last >= 0 && group.chunks[last].text == text {
						// Duplicate adjacent chunk without an index.
					} else {
						group.chunks = append(group.chunks, deltaChunk{index: index, hasIndex: hasIndex, order: i, text: text})
						if deltaUsesNativePayload(p) {
							group.source = SourceNativePayload
						}
					}
				}
			}
			if final {
				group.stopped = true
			}
		case runtime.MessageRoleAssistantFinal:
			// The final body may live in normalized fields (Hook Stop), the
			// scrubbed native payload (classic Stop fallback) or a Mods answer.
			// Its presence is metadata that tells every caller an assistant reply
			// exists (so non-sensitive viewers see permission_denied, not blank).
			final := assistantFinal(p, b.sensitive)
			group := b.turnGroup(groups, turnGroups, p, final.hasBody)
			if group == nil {
				continue
			}
			group.eventIDs = append(group.eventIDs, p.event.EventID)
			if !b.sensitive {
				group.denied = true
			}
			if final.hasBody {
				// Highest-priority family per turn wins; an identical body from
				// the other family is a duplicate and contributes no second item.
				if group.finalText == "" || final.priority > group.finalPriority {
					group.finalText = final.text
					group.finalSource = final.source
					group.finalPriority = final.priority
					if hasDLPMarker(p.fields) {
						group.redacted = true
					}
				}
			}
			if group.observedAt.IsZero() {
				group.observedAt = p.event.ObservedAt
			}
		}
	}
	keys := make([]string, 0, len(groups))
	for key := range groups {
		keys = append(keys, key)
	}
	sort.SliceStable(keys, func(i, j int) bool { return groups[keys[i]].anchor < groups[keys[j]].anchor })

	out := make([]orderedItem, 0, len(keys))
	for _, key := range keys {
		group := groups[key]
		if !group.hasMessages && group.finalText == "" && !group.denied {
			continue
		}
		if group.turnID == "" && !group.hasMessages {
			continue
		}
		out = append(out, orderedItem{order: group.anchor, item: b.assistantItem(group)})
	}
	return out
}

// turnGroup returns the assistant group a final event belongs to. The last
// group opened in the same turn is the target; a final-only reply opens one.
func (b *itemBuilder) turnGroup(groups map[string]*assistantGroup, turnGroups map[string][]string, p parsedEvent, hasFinalText bool) *assistantGroup {
	turnID := b.turns[p.index]
	keys := turnGroups[turnID]
	if len(keys) > 0 {
		return groups[keys[len(keys)-1]]
	}
	if !hasFinalText && b.sensitive {
		return nil
	}
	key := turnID + "\x00"
	group := &assistantGroup{
		anchor: p.index, turnID: turnID, seenIndex: map[int]bool{},
		observedAt: p.event.ObservedAt, source: SourceNormalized, denied: !b.sensitive,
	}
	groups[key] = group
	turnGroups[turnID] = append(turnGroups[turnID], key)
	return group
}

func (b *itemBuilder) assistantItem(group *assistantGroup) Item {
	sort.SliceStable(group.chunks, func(i, j int) bool {
		left, right := group.chunks[i], group.chunks[j]
		if left.hasIndex && right.hasIndex {
			if left.index != right.index {
				return left.index < right.index
			}
		}
		return left.order < right.order
	})
	parts := make([]string, 0, len(group.chunks))
	for _, chunk := range group.chunks {
		parts = append(parts, chunk.text)
	}
	text := joinDelta(parts)
	source := group.source
	if group.finalText != "" {
		text = group.finalText
		if group.finalSource != "" {
			source = group.finalSource
		}
	}
	state := TextObserved
	switch {
	case group.denied:
		text = ""
		state = TextPermissionDenied
	case text == "":
		state = TextNotObserved
	case group.redacted:
		state = TextRedacted
	case group.truncated && group.finalText == "":
		// A complete final message supersedes truncated streaming deltas.
		state = TextTruncated
	}
	text, cut := boundText(text, MaxItemBytes)
	if cut {
		state = TextTruncated
	}
	attrs := map[string]any{}
	if group.messageID != "" {
		attrs["message_id"] = group.messageID
	}
	id := "assistant:" + group.messageID
	if group.messageID == "" {
		id = "assistant:" + firstEventID(group)
	}
	return Item{
		ID:         id,
		Kind:       KindAssistantMessage,
		TurnID:     group.turnID,
		Actor:      ActorAssistant,
		ObservedAt: group.observedAt,
		Text:       text,
		TextState:  state,
		Source:     source,
		EventIDs:   uniqueStrings(group.eventIDs),
		Attrs:      attrsOrNil(attrs),
	}
}

func firstEventID(group *assistantGroup) string {
	if len(group.eventIDs) > 0 {
		return group.eventIDs[0]
	}
	return "unknown"
}

func deltaUsesNativePayload(p parsedEvent) bool {
	if value, ok := directField(p.fields, "text_delta"); ok {
		return asText(value) == ""
	}
	return true
}
