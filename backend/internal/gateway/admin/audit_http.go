package admin

import (
	"encoding/csv"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/UzJu/Axivow/backend/internal/gateway/audit"
	"github.com/UzJu/Axivow/backend/internal/gateway/persist"
)

// auditJSONRow is one exported audit row. Fields are emitted as CSV text.
var auditCSVHeader = []string{
	"event_id", "occurred_at", "kind", "decision", "action", "request_id",
	"app_id", "key_id", "model", "protocol", "provider", "route_id",
	"http_status", "latency_ms", "ttft_ms", "stream", "matched_rule_ids",
	"findings", "actor_type", "actor_name",
}

// parseAuditQuery reads the shared list/export filters. It returns an error
// code for invalid enum-like values instead of silently widening the query.
func parseAuditQuery(r *http.Request) (persist.AuditSearchFilter, string) {
	query := r.URL.Query()
	f := persist.AuditSearchFilter{
		Decision:   query.Get("decision"),
		RouteID:    strings.TrimSpace(query.Get("route_id")),
		Search:     strings.TrimSpace(query.Get("q")),
		HTTPStatus: strings.TrimSpace(query.Get("http_status")),
		From:       parseTimeOr(query.Get("from"), time.Time{}),
		To:         parseTimeOr(query.Get("to"), time.Time{}),
	}
	switch kind := query.Get("kind"); kind {
	case "", "all":
	case audit.KindRequest, audit.KindBodyRead, audit.KindManagement, audit.KindOther:
		f.Kind = kind
	default:
		return f, "invalid_kind"
	}
	if f.HTTPStatus != "" && !validHTTPStatusFilter(f.HTTPStatus) {
		return f, "invalid_http_status"
	}
	return f, ""
}

// validHTTPStatusFilter accepts an exact three-digit code (1xx–5xx) or a class
// filter such as "5xx".
func validHTTPStatusFilter(s string) bool {
	if len(s) != 3 || s[0] < '1' || s[0] > '5' {
		return false
	}
	if s[1] == 'x' && s[2] == 'x' {
		return true
	}
	return s[1] >= '0' && s[1] <= '9' && s[2] >= '0' && s[2] <= '9'
}

// handleAuditExport streams the full filtered audit scope as CSV, bounded by
// persist.MaxAuditExportRows. The console labels the export with the exact
// filtered total; truncation is reported through response headers rather than
// silently cutting rows.
func (s *Store) handleAuditExport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	filter, code := parseAuditQuery(r)
	if code != "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": code})
		return
	}
	var items []audit.Event
	var truncated bool
	if s.pg != nil {
		orgID, err := s.pg.orgID()
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		filter.OrganizationID = orgID
		filter.Limit = persist.MaxAuditExportRows
		filter.Offset = 0
		items, truncated, err = persist.QueryAuditEvents(r.Context(), s.pg.pool, filter)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
	} else {
		items = filterAuditFallback(s.inMemoryAudit(filter.Decision, filter.From, filter.To), filter)
		if len(items) > persist.MaxAuditExportRows {
			items = items[:persist.MaxAuditExportRows]
			truncated = true
		}
	}

	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Disposition",
		fmt.Sprintf(`attachment; filename="gateway-audit-%s.csv"`, time.Now().UTC().Format("20060102-150405")))
	w.Header().Set("X-Axivow-Export-Count", strconv.Itoa(len(items)))
	w.Header().Set("X-Axivow-Export-Truncated", strconv.FormatBool(truncated))
	// UTF-8 BOM keeps Chinese values readable in spreadsheet tools.
	_, _ = w.Write([]byte{0xEF, 0xBB, 0xBF})
	cw := csv.NewWriter(w)
	_ = cw.Write(auditCSVHeader)
	for _, ev := range items {
		_ = cw.Write(auditCSVRow(ev))
	}
	cw.Flush()
}

func auditCSVRow(ev audit.Event) []string {
	var matched []string
	for _, id := range ev.MatchedRuleIDs {
		matched = append(matched, csvSafe(id))
	}
	var findings []string
	for _, f := range ev.Findings {
		label := f.RuleID
		if label == "" {
			label = f.Detector
		}
		findings = append(findings, csvSafe(fmt.Sprintf("%s:%s:%d", label, f.Action, f.Count)))
	}
	status := ""
	if ev.HTTPStatus != 0 {
		status = strconv.Itoa(ev.HTTPStatus)
	}
	row := []string{
		ev.EventID, ev.OccurredAt.UTC().Format(time.RFC3339), audit.Classify(ev),
		ev.Decision, ev.Action, ev.RequestID, ev.AppID, ev.KeyID, ev.Model,
		ev.Protocol, ev.Provider, ev.RouteID, status,
		strconv.FormatInt(ev.LatencyMS, 10), strconv.FormatInt(ev.TTFTMS, 10),
		strconv.FormatBool(ev.Stream), strings.Join(matched, "|"),
		strings.Join(findings, "|"), ev.ActorType, ev.ActorName,
	}
	for i := range row {
		row[i] = csvSafe(row[i])
	}
	return row
}

// csvSafe neutralizes spreadsheet formula injection in exported values.
func csvSafe(value string) string {
	if value == "" {
		return value
	}
	switch value[0] {
	case '=', '+', '-', '@', '\t', '\r':
		return "'" + value
	}
	return value
}

// handleRelatedEvents lists audit events associated with one gateway request
// by its authoritative Request ID. The request's own event and derived events
// whose event_id embeds the id are included; a request without any audit row
// returns an empty list rather than a fabricated association.
func (s *Store) handleRelatedEvents(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	rest := strings.TrimPrefix(r.URL.Path, "/api/v1/gateway/requests/")
	id, ok := strings.CutSuffix(rest, "/events")
	if !ok || id == "" || strings.Contains(id, "/") {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not_found"})
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	if offset < 0 {
		offset = 0
	}
	filter := persist.AuditSearchFilter{RequestID: id, Limit: limit, Offset: offset}
	if s.pg != nil {
		orgID, err := s.pg.orgID()
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		filter.OrganizationID = orgID
		items, hasMore, err := persist.QueryAuditEvents(r.Context(), s.pg.pool, filter)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		total, err := persist.CountAuditEvents(r.Context(), s.pg.pool, filter)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"items": items, "has_more": hasMore, "total": total,
		})
		return
	}
	items := filterAuditFallback(s.inMemoryAudit("", time.Time{}, time.Time{}), filter)
	total := len(items)
	if offset > len(items) {
		offset = len(items)
	}
	end := offset + limit
	if end > len(items) {
		end = len(items)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items": items[offset:end], "has_more": end < total, "total": total,
	})
}

// inMemoryAudit returns the fallback ring newest-first. The ring is bounded at
// 200 entries, so fallback results describe only the retained recent window;
// PostgreSQL-backed deployments never take this path.
func (s *Store) inMemoryAudit(decision string, from, to time.Time) []audit.Event {
	return s.QueryAudit(decision, from, to, 200)
}

// filterAuditFallback applies the filters that the in-memory fallback cannot
// push into SQL.
func filterAuditFallback(items []audit.Event, f persist.AuditSearchFilter) []audit.Event {
	out := make([]audit.Event, 0, len(items))
	for _, ev := range items {
		if f.RouteID != "" && ev.RouteID != f.RouteID {
			continue
		}
		if f.Search != "" && !auditMatchesSearch(ev, f.Search) {
			continue
		}
		if f.Kind != "" && audit.Classify(ev) != f.Kind {
			continue
		}
		if !audit.MatchHTTPStatus(ev, f.HTTPStatus) {
			continue
		}
		if f.RequestID != "" && !auditMatchesRequest(ev, f.RequestID) {
			continue
		}
		out = append(out, ev)
	}
	return out
}

func auditMatchesSearch(ev audit.Event, search string) bool {
	needle := strings.ToLower(search)
	for _, value := range []string{ev.EventID, ev.AppID, ev.Model, ev.KeyID} {
		if strings.Contains(strings.ToLower(value), needle) {
			return true
		}
	}
	return false
}

// auditMatchesRequest mirrors the SQL association and the console's
// belongsToRequest: the exact request id, the request's own event, or a
// derived event id that embeds it between colons.
func auditMatchesRequest(ev audit.Event, requestID string) bool {
	if requestID == "" {
		return false
	}
	return ev.RequestID == requestID || ev.EventID == requestID ||
		strings.HasPrefix(ev.EventID, requestID+":") ||
		strings.Contains(ev.EventID, ":"+requestID+":")
}
