package conversation

import (
	"sort"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// Project derives one conversation page from an ascending event window.
// Pagination is turn-aligned: NextCursor is the last included event, so the
// next request resumes at the first event of the following turn. When the page
// byte budget cuts inside a turn, NextCursor still points at the last included
// event so the remaining tail is readable instead of silently lost.
func Project(opts Options) Result {
	result := Result{
		SessionID: opts.SessionID,
		Items:     []Item{},
		Coverage:  Coverage{},
	}
	limit := opts.TurnLimit
	if limit <= 0 {
		limit = DefaultTurnLimit
	}
	if limit > MaxTurnLimit {
		limit = MaxTurnLimit
	}

	events := append([]runtime.StoredEvent(nil), opts.Events...)
	// The merged window can interleave sibling sessions; (observed_at, sequence,
	// event_id) keeps the timeline deterministic when two fragments carry the
	// same timeline position.
	sort.SliceStable(events, func(i, j int) bool {
		if !events[i].ObservedAt.Equal(events[j].ObservedAt) {
			return events[i].ObservedAt.Before(events[j].ObservedAt)
		}
		if events[i].Sequence != events[j].Sequence {
			return events[i].Sequence < events[j].Sequence
		}
		return events[i].EventID < events[j].EventID
	})

	profiles := runtime.ProfilesFor(opts.Product)
	parsed := parseEvents(events, profiles, opts.Sensitive)
	applyOpenClawUserFallback(parsed, opts.Product, opts.WindowFull)
	dropped := droppedDuplicateUsers(parsed, profiles, events)
	turns, skip, cut := assignTurns(parsed, dropped, limit)
	end := len(parsed)
	if cut >= 0 {
		end = cut
	}
	if cut > 0 {
		last := parsed[cut-1].event
		result.NextCursor = EncodeCursor(last.ObservedAt, last.Sequence)
	}

	builder := itemBuilder{
		parsed:    parsed,
		end:       end,
		turns:     turns,
		skip:      skip,
		sensitive: opts.Sensitive,
	}
	items, pageCut := builder.build()
	result.Items = items
	result.Coverage = coverageFor(items)
	result.Truncated = pageCut.truncated || (cut < 0 && opts.WindowFull)

	if pageCut.truncated && pageCut.firstExcluded > 0 {
		// Resume before the first excluded item; items whose events extend past
		// the cut were already moved off this page so the next page re-projects
		// them whole instead of splitting one reply across pages.
		last := parsed[pageCut.firstExcluded-1].event
		result.NextCursor = EncodeCursor(last.ObservedAt, last.Sequence)
	} else if cut < 0 && opts.WindowFull && len(parsed) > 0 {
		// The event window itself was full; the last event is a valid resume
		// point, otherwise the tail beyond the window would be unreachable.
		last := parsed[len(parsed)-1].event
		result.NextCursor = EncodeCursor(last.ObservedAt, last.Sequence)
	}
	return result
}
