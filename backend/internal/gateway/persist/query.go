package persist

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/UzJu/Axivow/backend/internal/gateway/audit"
	"github.com/UzJu/Axivow/backend/internal/gateway/trace"
)

// TraceFilter extends trace.Query with the control-plane search filters. The
// data-plane query never needs them, so they stay out of trace.Query.
type TraceFilter struct {
	trace.Query
	// Search is a case-insensitive substring matched against the trace id,
	// app_id, model and session_id. It is always sent as a bound parameter.
	Search string
	// Status narrows by trace outcome: "" keeps every status, "blocked"
	// matches the block label, and "error" matches any stored HTTP status that
	// is neither 2xx nor the blocked label.
	Status string
}

// Query returns newest-first traces using keyset pagination. When q.Cursor is
// set the scan is bounded by (started_at, id) < cursor instead of OFFSET, so
// deep pages stay cheap on the daily-partitioned table. Offset is still honored
// for older clients that have not switched to cursors.
func (p *Traces) Query(ctx context.Context, q trace.Query) (trace.Page, error) {
	return p.QueryFiltered(ctx, TraceFilter{Query: q})
}

// QueryFiltered is Query plus the console search filters. Search and status
// compose with the time window and keyset/offset paging, so has_more and
// next_cursor keep their meaning.
func (p *Traces) QueryFiltered(ctx context.Context, f TraceFilter) (trace.Page, error) {
	orgID, err := p.org.required()
	if err != nil {
		return trace.Page{}, err
	}
	q := f.Query
	limit := q.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}

	args := []any{orgID, q.From, q.To, q.AppID, q.Model}
	where := `organization_id = $1
  AND started_at >= $2 AND started_at <= $3
  AND ($4 = '' OR app_id = $4)
  AND ($5 = '' OR model = $5)`

	if f.Search != "" {
		args = append(args, ilikePattern(f.Search))
		n := len(args)
		where += fmt.Sprintf(` AND (id ILIKE $%d ESCAPE '\'
    OR app_id ILIKE $%d ESCAPE '\'
    OR model ILIKE $%d ESCAPE '\'
    OR session_id ILIKE $%d ESCAPE '\')`, n, n, n, n)
	}
	switch f.Status {
	case "":
	case "blocked":
		where += " AND status = 'blocked'"
	case "error":
		// The pipeline stores the HTTP status as decimal text or the literal
		// "blocked". An empty status means the row carried no outcome label and
		// is not counted as an error.
		where += ` AND status <> 'blocked' AND status <> '' AND status !~ '^2[0-9][0-9]$'`
	}

	if q.Cursor != "" {
		at, id, err := trace.DecodeCursor(q.Cursor)
		if err != nil {
			return trace.Page{}, err
		}
		args = append(args, at, id)
		where += fmt.Sprintf(" AND (started_at, id) < ($%d, $%d)", len(args)-1, len(args))
	}

	// Fetch one extra row to report has_more without a count(*) over 50M/day.
	args = append(args, limit+1)
	query := `SELECT id, session_id, app_id, model, status, started_at, latency_ms, ttft_ms, input_tokens, output_tokens, spans, findings
FROM gateway_traces
WHERE ` + where + `
ORDER BY started_at DESC, id DESC
LIMIT $` + fmt.Sprint(len(args))
	if q.Cursor == "" && q.Offset > 0 {
		args = append(args, q.Offset)
		query += fmt.Sprintf(" OFFSET $%d", len(args))
	}

	rows, err := p.pool.Query(ctx, query, args...)
	if err != nil {
		return trace.Page{}, err
	}
	defer rows.Close()
	items := make([]trace.Trace, 0, limit+1)
	for rows.Next() {
		var t trace.Trace
		var spans, findings []byte
		if err := rows.Scan(&t.ID, &t.SessionID, &t.AppID, &t.Model, &t.Status, &t.StartedAt,
			&t.LatencyMS, &t.TTFTMS, &t.InputTokens, &t.OutputTokens, &spans, &findings); err != nil {
			return trace.Page{}, err
		}
		_ = json.Unmarshal(spans, &t.Spans)
		_ = json.Unmarshal(findings, &t.Findings)
		items = append(items, t)
	}
	if err := rows.Err(); err != nil {
		return trace.Page{}, err
	}

	page := trace.Page{Items: items}
	if len(items) > limit {
		page.Items = items[:limit]
		page.HasMore = true
		last := page.Items[len(page.Items)-1]
		page.NextCursor = trace.EncodeCursor(last.StartedAt, last.ID)
	}
	return page, nil
}

// AuditSearchFilter narrows the gateway audit listing. Search is matched as a
// case-insensitive substring against event_id, app_id, model and key_id.
// RouteID is an exact match against the audited route id. Kind narrows by the
// record kind ("request", "body_read", "management", "other"; empty keeps
// every kind). HTTPStatus narrows by the stored response status, either an
// exact code ("504") or a class ("5xx"). RequestID associates rows with one
// gateway request: its request id, its own event id, or a derived event id
// embedding it. From and To are inclusive, matching the existing audit handler
// contract.
type AuditSearchFilter struct {
	OrganizationID string
	Decision       string
	RouteID        string
	Search         string
	Kind           string
	HTTPStatus     string
	RequestID      string
	From, To       time.Time
	Limit, Offset  int
}

// MaxAuditExportRows bounds one export request. The export handler fetches one
// extra row to report truncation.
const MaxAuditExportRows = 10000

// RowQuerier is the pgx subset used by filtered control-plane queries, so the
// admin transport can run them without exposing the concrete pool type.
type RowQuerier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// buildAuditWhere renders the shared WHERE clause and bound arguments for the
// audit list, export, counts and related-event queries. Every fragment stays
// parameterized; only literal filter values reach the SQL text.
func buildAuditWhere(f AuditSearchFilter) (string, []any) {
	args := []any{f.OrganizationID, f.Decision, f.RouteID}
	where := `organization_id = $1 AND ($2 = '' OR decision = $2) AND ($3 = '' OR payload->>'route_id' = $3)`
	if f.Search != "" {
		args = append(args, ilikePattern(f.Search))
		n := len(args)
		where += fmt.Sprintf(` AND (event_id ILIKE $%d ESCAPE '\'
    OR payload->>'app_id' ILIKE $%d ESCAPE '\'
    OR payload->>'model' ILIKE $%d ESCAPE '\'
    OR payload->>'key_id' ILIKE $%d ESCAPE '\')`, n, n, n, n)
	}
	if f.Kind != "" {
		args = append(args, f.Kind)
		where += fmt.Sprintf(" AND (%s) = $%d", auditKindSQL, len(args))
	}
	if f.HTTPStatus != "" {
		if len(f.HTTPStatus) == 3 && f.HTTPStatus[1:] == "xx" {
			args = append(args, f.HTTPStatus[:1])
			where += fmt.Sprintf(` AND payload->>'http_status' ~ '^[1-5][0-9][0-9]$'
    AND left(payload->>'http_status', 1) = $%d`, len(args))
		} else {
			args = append(args, f.HTTPStatus)
			where += fmt.Sprintf(" AND payload->>'http_status' = $%d", len(args))
		}
	}
	if f.RequestID != "" {
		args = append(args, f.RequestID)
		n := len(args)
		args = append(args, escapeLike(f.RequestID)+":%", "%:"+escapeLike(f.RequestID)+":%")
		where += fmt.Sprintf(` AND (payload->>'request_id' = $%d OR event_id = $%d
    OR event_id LIKE $%d ESCAPE '\' OR event_id LIKE $%d ESCAPE '\')`, n, n, n+1, n+2)
	}
	if !f.From.IsZero() {
		args = append(args, f.From)
		where += fmt.Sprintf(" AND occurred_at >= $%d", len(args))
	}
	if !f.To.IsZero() {
		args = append(args, f.To)
		where += fmt.Sprintf(" AND occurred_at <= $%d", len(args))
	}
	return where, args
}

// QueryAuditEvents returns newest-first gateway audit rows plus whether more
// rows exist beyond the requested page. Every statement stays scoped to
// OrganizationID; an unbound organization is rejected rather than read
// unfiltered.
func QueryAuditEvents(ctx context.Context, db RowQuerier, f AuditSearchFilter) ([]audit.Event, bool, error) {
	if f.OrganizationID == "" {
		return nil, false, ErrOrganizationNotSet
	}
	// Fetch one extra row so has_more needs no count(*) over the audit table.
	limit := f.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > MaxAuditExportRows {
		limit = MaxAuditExportRows
	}
	where, args := buildAuditWhere(f)
	args = append(args, limit+1)
	q := "SELECT payload FROM gateway_audit WHERE " + where +
		fmt.Sprintf(" ORDER BY occurred_at DESC LIMIT $%d", len(args))
	offset := f.Offset
	if offset < 0 {
		offset = 0
	}
	args = append(args, offset)
	q += fmt.Sprintf(" OFFSET $%d", len(args))
	rows, err := db.Query(ctx, q, args...)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	out := make([]audit.Event, 0, limit+1)
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return nil, false, err
		}
		var ev audit.Event
		if err := json.Unmarshal(raw, &ev); err != nil {
			continue
		}
		out = append(out, ev)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	hasMore := len(out) > limit
	if hasMore {
		out = out[:limit]
	}
	return out, hasMore, nil
}

// CountAuditEvents returns the exact number of rows matching f (including the
// kind filter), so the console can page and label exports by the real total.
func CountAuditEvents(ctx context.Context, db RowQuerier, f AuditSearchFilter) (int64, error) {
	if f.OrganizationID == "" {
		return 0, ErrOrganizationNotSet
	}
	where, args := buildAuditWhere(f)
	rows, err := db.Query(ctx, "SELECT count(*) FROM gateway_audit WHERE "+where, args...)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	var total int64
	if rows.Next() {
		if err := rows.Scan(&total); err != nil {
			return 0, err
		}
	}
	return total, rows.Err()
}

// CountAuditKinds returns the number of rows per record kind for f, ignoring
// its Kind so the console can show exact counts for every kind in the current
// search/decision/status/time scope.
func CountAuditKinds(ctx context.Context, db RowQuerier, f AuditSearchFilter) (map[string]int64, error) {
	if f.OrganizationID == "" {
		return nil, ErrOrganizationNotSet
	}
	f.Kind = ""
	where, args := buildAuditWhere(f)
	rows, err := db.Query(ctx, "SELECT ("+auditKindSQL+") AS kind, count(*) FROM gateway_audit WHERE "+
		where+" GROUP BY 1", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int64{
		audit.KindRequest:    0,
		audit.KindBodyRead:   0,
		audit.KindManagement: 0,
		audit.KindOther:      0,
	}
	for rows.Next() {
		var kind string
		var count int64
		if err := rows.Scan(&kind, &count); err != nil {
			return nil, err
		}
		out[kind] = count
	}
	return out, rows.Err()
}

// ilikePattern wraps s in % wildcards and escapes LIKE metacharacters so the
// caller's literal text is matched as a substring rather than as a pattern.
func ilikePattern(s string) string {
	return "%" + escapeLike(s) + "%"
}

// escapeLike escapes LIKE metacharacters for use with ESCAPE '\'.
func escapeLike(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(s)
}
