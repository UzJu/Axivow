// Package events records gateway DLP findings for the sensitive-events view.
package events

import (
	"sync"
	"time"
)

type Event struct {
	TraceID    string    `json:"trace_id"`
	Direction  string    `json:"direction"`
	AppID      string    `json:"app_id"`
	Model      string    `json:"model"`
	Categories []string  `json:"categories"`
	Decision   string    `json:"decision"`
	ObservedAt time.Time `json:"observed_at"`
}

type Store struct {
	mu     sync.RWMutex
	events []Event
}

func NewStore() *Store { return &Store{} }

// maxStoreSize bounds the in-memory fallback so a deployment without ingest
// cannot grow without limit.
const maxStoreSize = 2000

func (s *Store) Write(ev Event) {
	if ev.ObservedAt.IsZero() {
		ev.ObservedAt = time.Now()
	}
	s.mu.Lock()
	if len(s.events) >= maxStoreSize {
		s.events = s.events[1:]
	}
	s.events = append(s.events, ev)
	s.mu.Unlock()
}

func (s *Store) List(source string, limit int) []Event {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Event, 0, limit)
	for i := len(s.events) - 1; i >= 0 && len(out) < limit; i-- {
		out = append(out, s.events[i])
	}
	return out
}
