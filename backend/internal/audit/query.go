package audit

import (
	"errors"
	"time"
)

// ErrInvalidCursor reports a malformed pagination cursor supplied by a caller.
var ErrInvalidCursor = errors.New("audit: invalid cursor")

// Result outcomes shown on read surfaces. The stored Result string is left
// untouched: a dispatched action ("requested") is not a success, and a missing
// sample ("no_sample") is not a failure with evidence.
const (
	OutcomeSuccess     = "success"
	OutcomeRequested   = "requested"
	OutcomeUnavailable = "unavailable"
	OutcomeFailed      = "failed"
)

// OutcomeForResult maps a stored result code to its presentation outcome.
func OutcomeForResult(result string) string {
	switch result {
	case "success":
		return OutcomeSuccess
	case "requested":
		return OutcomeRequested
	case "no_sample":
		return OutcomeUnavailable
	default:
		return OutcomeFailed
	}
}

// Outcome classifies the record's stored result.
func (r Record) Outcome() string {
	return OutcomeForResult(r.Result)
}

// Filter narrows an audit listing. Action matches the exact action or any
// action in that dot-separated domain ("user" matches "user.create").
// Since is inclusive and Until is exclusive.
type Filter struct {
	Cursor     string
	Limit      int
	ActorID    string
	Action     string
	TargetType string
	Outcome    string
	Since      *time.Time
	Until      *time.Time
}

// ActorSummary is one operator's activity inside the summary time range.
type ActorSummary struct {
	ActorID       string `json:"actor_id"`
	ActorName     string `json:"actor_name"`
	ActorUsername string `json:"actor_username"`
	Count         int    `json:"count"`
}

// Summary is the per-operator overview of the time range. It deliberately
// ignores list filters other than time so the console can show "who operated"
// next to a filtered ledger.
type Summary struct {
	Total    int            `json:"total"`
	Actors   []ActorSummary `json:"actors"`
	Outcomes map[string]int `json:"outcomes"`
}
