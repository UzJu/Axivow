package runtime

import (
	"context"
	"time"
)

// Page-based session listing bounds. The page number is 1-based and capped so
// a caller cannot force an unbounded scan through repeated page requests.
const (
	DefaultSessionPageSize = 20
	MaxSessionPage         = 200
)

// Count precision values reported by the page and summary responses. They must
// describe how the number was produced, not how precise the UI wishes it were.
const (
	SessionCountPrecisionExact  = "exact"
	SessionCountPrecisionApprox = "approx"
)

// ValidSessionPageSize reports whether n is one of the contract page sizes.
func ValidSessionPageSize(n int) bool {
	switch n {
	case 20, 50, 100:
		return true
	default:
		return false
	}
}

// SessionPageQuery is a fixed-snapshot, page-based session query. AsOf is the
// snapshot upper bound: only sessions whose activity is at or before AsOf are
// visible, so later sessions cannot shift an existing page.
type SessionPageQuery struct {
	Page            int
	PageSize        int
	AsOf            time.Time
	From            time.Time
	To              time.Time
	EndpointID      string
	OSUserID        string
	AgentProduct    string
	AgentInstanceID string
	Status          SessionStatus
	// Risk filters on runtime risk ("risk") or coverage gaps ("gap"). Empty
	// means no risk filter.
	Risk string
	// AllowPromptSearch gates the q search over stored prompt text. It is set
	// by the transport layer from runtime:read_sensitive.
	AllowPromptSearch bool
	OrderOldest       bool
	Q                 string
}

// SessionSummaryQuery shares the listing filters but has no page bounds.
type SessionSummaryQuery struct {
	AsOf         time.Time
	From         time.Time
	To           time.Time
	EndpointID   string
	OSUserID     string
	AgentProduct string
	Status       SessionStatus
	Risk         string
	// AllowPromptSearch gates the q search over stored prompt text. It is set
	// by the transport layer from runtime:read_sensitive.
	AllowPromptSearch bool
	Q                 string
}

// NewSessionQuery counts sessions started after Since and no later than Until.
type NewSessionQuery struct {
	Since        time.Time
	Until        time.Time
	EndpointID   string
	OSUserID     string
	AgentProduct string
}

// SessionPageItem is the session listing row. It mirrors the OpenAPI
// SessionPageItem schema: the Session contract fields plus listing aggregates.
type SessionPageItem struct {
	ID              string        `json:"id"`
	EndpointID      string        `json:"endpoint_id"`
	OSUserID        string        `json:"os_user_id"`
	AgentInstanceID string        `json:"agent_instance_id"`
	AgentProduct    string        `json:"agent_product"`
	NativeSessionID string        `json:"native_session_id"`
	SessionIDSource string        `json:"session_id_source"`
	Status          SessionStatus `json:"status"`
	Cwd             string        `json:"cwd"`
	TranscriptPath  string        `json:"transcript_path"`
	ParentSessionID *string       `json:"parent_session_id"`
	StartedAt       time.Time     `json:"started_at"`
	EndedAt         *time.Time    `json:"ended_at"`
	LastEventAt     *time.Time    `json:"last_event_at"`
	// Title is a query-time projection of the first prompt event. It is only
	// attached when the caller holds runtime:read_sensitive.
	Title         string     `json:"title,omitempty"`
	FirstPromptAt *time.Time `json:"first_prompt_at,omitempty"`

	Hostname string `json:"hostname"`
	// EndpointOwner is the organization-recorded device owner. Nil means the
	// endpoint has no registered owner; it is not an Axivow login.
	EndpointOwner    *EndpointOwner `json:"endpoint_owner"`
	RiskCount        int            `json:"risk_count"`
	BlockedCount     int            `json:"blocked_count"`
	CoverageGapCount int            `json:"coverage_gap_count"`
	ProfileID        string         `json:"profile_id,omitempty"`
	Fidelity         string         `json:"fidelity,omitempty"`
	// Trust stays unknown until the platform has a defensible trust signal.
	Trust string `json:"trust,omitempty"`
}

// SessionPageResult is the storage result before transport adds request
// metadata (query id, server time). Total is an exact count under the same
// filters and snapshot. Page is the effective 1-based page after clamping to
// the actual page count.
type SessionPageResult struct {
	Items    []SessionPageItem
	Total    int
	Page     int
	HasNewer bool
}

// SessionPageRange echoes the inclusive activity window used by the query.
type SessionPageRange struct {
	From time.Time `json:"from"`
	To   time.Time `json:"to"`
}

// SessionPage is the GET /api/v1/sessions/page response.
type SessionPage struct {
	Items          []SessionPageItem `json:"items"`
	Page           int               `json:"page"`
	PageSize       int               `json:"page_size"`
	ApproxTotal    int               `json:"approx_total"`
	PageCount      int               `json:"page_count"`
	MaxPage        int               `json:"max_page"`
	Truncated      bool              `json:"truncated"`
	CountPrecision string            `json:"count_precision"`
	AsOf           time.Time         `json:"as_of"`
	HasNewer       bool              `json:"has_newer"`
	QueryID        string            `json:"query_id"`
	ServerTime     time.Time         `json:"server_time"`
	Range          SessionPageRange  `json:"range"`
}

// SessionSummary is the GET /api/v1/sessions/summary response. The counts are
// exact and therefore report count_precision=exact.
type SessionSummary struct {
	ApproxTotal        int       `json:"approx_total"`
	ApproxActive       int       `json:"approx_active"`
	ApproxEnded        int       `json:"approx_ended"`
	ApproxRisky        int       `json:"approx_risky"`
	ApproxCoverageGaps int       `json:"approx_coverage_gaps"`
	OnlineEndpoints    int       `json:"online_endpoints"`
	TotalEndpoints     int       `json:"total_endpoints"`
	AsOf               time.Time `json:"as_of"`
	CountPrecision     string    `json:"count_precision"`
	QueryID            string    `json:"query_id,omitempty"`
	// EndpointCounts groups the same filtered snapshot by endpoint so terminal
	// views show exact per-terminal counts instead of a single page's rows.
	EndpointCounts []SessionEndpointCount `json:"endpoint_counts"`
}

// SessionEndpointCount is one endpoint's slice of the filtered snapshot.
type SessionEndpointCount struct {
	EndpointID         string `json:"endpoint_id"`
	ApproxTotal        int    `json:"approx_total"`
	ApproxActive       int    `json:"approx_active"`
	ApproxEnded        int    `json:"approx_ended"`
	ApproxRisky        int    `json:"approx_risky"`
	ApproxCoverageGaps int    `json:"approx_coverage_gaps"`
}

// NewSessionCount is the GET /api/v1/sessions/new-count response. It never
// returns rows.
type NewSessionCount struct {
	Count      int       `json:"count"`
	Since      time.Time `json:"since"`
	LatestAsOf time.Time `json:"latest_as_of"`
}

// SessionPageStore is the optional persistence capability for the page-based
// session listing. It stays separate from Store so unrelated implementations
// keep compiling; handlers report unavailable instead of faking data.
type SessionPageStore interface {
	ListSessionPage(ctx context.Context, orgID string, query SessionPageQuery) (SessionPageResult, error)
	SummarizeSessions(ctx context.Context, orgID string, query SessionSummaryQuery) (SessionSummary, error)
	CountNewSessions(ctx context.Context, orgID string, query NewSessionQuery) (int, error)
}

// SessionTraceProfile returns the trace profile for a product only when the
// product has exactly one registered profile. Products with multiple profiles
// have no single listing-level fidelity; the session workspace reports the
// interval profile it actually used instead of guessing here.
func SessionTraceProfile(product string) (profileID, fidelity string) {
	profiles := ProfilesFor(product)
	if len(profiles) != 1 {
		return "", ""
	}
	return profiles[0].ID, profiles[0].Fidelity
}
