package conversation

import (
	"context"
	"sort"
	"strconv"
	"time"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// SessionSiblingReader resolves every internal agent_sessions row that belongs
// to one native session. Hook and Mods fragments of the same client session
// differ only by os_user_id/agent_instance_id, so reading one internal session
// alone shows just a slice of the conversation. The store scopes the lookup by
// organization and endpoint and never returns synthetic sessions.
type SessionSiblingReader interface {
	SessionSiblings(ctx context.Context, orgID, sessionID string) ([]runtime.Session, error)
}

// Window is one merged conversation event window.
type Window struct {
	Events []runtime.StoredEvent
	// SessionIDs lists the requested session first, then merged siblings.
	SessionIDs []string
	// MergedFragments counts sibling fragments merged beyond the requested one.
	MergedFragments int
	// WindowFull reports that at least one read hit the event cap, so more
	// events may exist past the window.
	WindowFull bool
}

// LoadWindow reads the event window for a session and every non-synthetic
// sibling sharing its native session id, then merges and dedupes the streams by
// (observed_at, sequence, event_id). Both conversation endpoints share this
// path so a Hook fragment and a Mods fragment render as one conversation.
func LoadWindow(ctx context.Context, store runtime.Store, orgID string, primary runtime.Session, afterObservedAt time.Time, afterSequence int64, limit int) (Window, error) {
	if limit <= 0 {
		limit = MaxWindowEvents
	}
	if limit > MaxWindowEvents {
		limit = MaxWindowEvents
	}
	sessions := []runtime.Session{primary}
	// Synthetic sessions are Backend-constructed scopes, not endpoint sessions;
	// merging them by native id would mix unrelated evidence.
	if primary.SessionIDSource != "synthetic" && primary.NativeSessionID != "" {
		if reader, ok := store.(SessionSiblingReader); ok {
			siblings, err := reader.SessionSiblings(ctx, orgID, primary.ID)
			if err != nil {
				return Window{}, err
			}
			sessions = mergeSiblings(primary, siblings)
		}
	}

	window := Window{SessionIDs: make([]string, 0, len(sessions))}
	var streams [][]runtime.StoredEvent
	for _, session := range sessions {
		window.SessionIDs = append(window.SessionIDs, session.ID)
		events, err := store.SessionEventsAfter(ctx, orgID, session.ID, afterObservedAt, afterSequence, limit)
		if err != nil {
			return Window{}, err
		}
		if len(events) >= limit {
			window.WindowFull = true
		}
		streams = append(streams, events)
	}
	window.MergedFragments = len(window.SessionIDs) - 1
	if window.MergedFragments < 0 {
		window.MergedFragments = 0
	}
	merged := mergeEventStreams(streams)
	if len(merged) > limit {
		merged = merged[:limit]
		window.WindowFull = true
	}
	window.Events = merged
	if window.SessionIDs == nil {
		window.SessionIDs = []string{}
	}
	return window, nil
}

// mergeSiblings puts the requested session first and appends every distinct
// sibling in store order.
func mergeSiblings(primary runtime.Session, siblings []runtime.Session) []runtime.Session {
	out := []runtime.Session{primary}
	seen := map[string]bool{primary.ID: true}
	for _, sibling := range siblings {
		if sibling.ID == "" || seen[sibling.ID] {
			continue
		}
		seen[sibling.ID] = true
		out = append(out, sibling)
	}
	return out
}

// mergeEventStreams dedupes and sorts event windows from several sessions.
func mergeEventStreams(streams [][]runtime.StoredEvent) []runtime.StoredEvent {
	total := 0
	for _, stream := range streams {
		total += len(stream)
	}
	out := make([]runtime.StoredEvent, 0, total)
	seen := make(map[string]bool, total)
	for _, stream := range streams {
		for _, event := range stream {
			key := strconv.FormatInt(event.ObservedAt.UTC().UnixNano(), 10) + "|" +
				strconv.FormatInt(event.Sequence, 10) + "|" + event.EventID
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, event)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].ObservedAt.Equal(out[j].ObservedAt) {
			return out[i].ObservedAt.Before(out[j].ObservedAt)
		}
		if out[i].Sequence != out[j].Sequence {
			return out[i].Sequence < out[j].Sequence
		}
		return out[i].EventID < out[j].EventID
	})
	return out
}
