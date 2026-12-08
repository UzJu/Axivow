package audit

import (
	"strconv"
	"strings"
)

// Record kinds split the gateway audit stream into real data-plane requests,
// sensitive body reads and control-plane management actions. The console uses
// the same classification, and persist/audit_kind.go mirrors it in SQL; keep
// all three in sync when a new action or event_id prefix is introduced.
const (
	KindRequest    = "request"
	KindBodyRead   = "body_read"
	KindManagement = "management"
	KindOther      = "other"
)

// Classify returns the record kind of an audit event.
//
// A data-plane request is identified by its server-generated request id being
// also its event id; the request's model, HTTP status or findings may be
// missing without changing that. Body reads and management actions carry a
// dedicated action or an event id prefix.
func Classify(ev Event) string {
	action := strings.ToLower(ev.Action)
	switch {
	case action == "request_log_read" || action == "trace_content_read":
		return KindBodyRead
	case strings.HasPrefix(action, "gateway."):
		return KindManagement
	case strings.HasPrefix(ev.EventID, "trace-content:"),
		strings.HasPrefix(ev.EventID, "reqlog:"):
		return KindBodyRead
	case strings.HasPrefix(ev.EventID, "gateway."):
		return KindManagement
	case ev.RequestID != "" && ev.RequestID == ev.EventID:
		return KindRequest
	case action == "request_logged":
		return KindRequest
	case ev.Action == "" && (ev.Model != "" || ev.Protocol != "" ||
		ev.HTTPStatus != 0 || len(ev.Findings) > 0):
		return KindRequest
	}
	return KindOther
}

// MatchHTTPStatus reports whether ev satisfies an HTTP status filter. filter is
// empty (any), an exact code ("504") or a class ("5xx"). Events without a
// stored status never match a non-empty filter.
func MatchHTTPStatus(ev Event, filter string) bool {
	if filter == "" {
		return true
	}
	if ev.HTTPStatus == 0 {
		return false
	}
	status := strconv.Itoa(ev.HTTPStatus)
	if strings.HasSuffix(filter, "xx") {
		return strings.HasPrefix(status, filter[:1]) && len(status) == 3
	}
	return status == filter
}
