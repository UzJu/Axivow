package conversation

import (
	"sort"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// Project derives one conversation page from an ascending event window.
// Pagination is turn-aligned: NextCursor is the last included event, so the
// next request resumes at the first event of the following turn.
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
	sort.SliceStable(events, func(i, j int) bool {
		if events[i].ObservedAt.Equal(events[j].ObservedAt) {
			return events[i].Sequence < events[j].Sequence
		}
		return events[i].ObservedAt.Before(events[j].ObservedAt)
	})

	profiles := runtime.ProfilesFor(opts.Product)
	parsed := parseEvents(events, profiles, opts.Sensitive)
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
	items, byteTruncated := builder.build()
	result.Items = items
	result.Coverage = coverageFor(items)
	result.Truncated = byteTruncated || (cut < 0 && opts.WindowFull)
	return result
}
