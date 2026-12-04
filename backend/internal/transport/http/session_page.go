package httptransport

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// --- Page-based session listing -------------------------------------------

const (
	sessionPageDefaultRange = 24 * time.Hour
	sessionPageMaxRange     = 30 * 24 * time.Hour
)

// requireRuntimeRead enforces the organization boundary and runtime:read at
// the handler as a second gate behind the router middleware.
func requireRuntimeRead(w http.ResponseWriter, r *http.Request) (principal, bool) {
	p, ok := principalFrom(r.Context())
	if !ok || p.User.OrganizationID == "" {
		writeError(w, r, http.StatusUnauthorized, "unauthenticated", "未认证")
		return principal{}, false
	}
	if !identity.HasPermission(p.User.Role, identity.PermRuntimeRead) {
		writeError(w, r, http.StatusForbidden, "forbidden", "缺少 runtime:read 权限")
		return principal{}, false
	}
	return p, true
}

// sessionPageStore resolves the optional page persistence capability. Stores
// without it answer 503 rather than pretending an empty page is a real result.
func (s *server) sessionPageStore(w http.ResponseWriter, r *http.Request) (runtime.SessionPageStore, bool) {
	if s.runtime == nil {
		writeError(w, r, http.StatusServiceUnavailable, "runtime_unavailable", "运行时服务未启用")
		return nil, false
	}
	store, ok := s.runtime.(runtime.SessionPageStore)
	if !ok {
		writeError(w, r, http.StatusServiceUnavailable, "unavailable", "会话分页服务不可用")
		return nil, false
	}
	return store, true
}

func parseSessionQueryTime(raw string) (time.Time, error) {
	t, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		return time.Time{}, err
	}
	return t.UTC(), nil
}

func validSessionStatus(status runtime.SessionStatus) bool {
	switch status {
	case "", runtime.SessionActive, runtime.SessionResumed, runtime.SessionEnded, runtime.SessionStale:
		return true
	default:
		return false
	}
}

// validSessionRisk limits the risk filter to the two contract values. Unknown
// values are rejected instead of silently widening the result.
func validSessionRisk(risk string) bool {
	switch risk {
	case "", "risk", "gap":
		return true
	default:
		return false
	}
}

// sessionQueryWindow resolves the inclusive activity window. Defaults are
// relative to the snapshot so a later page keeps the same window as page 1.
func sessionQueryWindow(w http.ResponseWriter, r *http.Request, asOf time.Time) (from, to time.Time, ok bool) {
	from = asOf.Add(-sessionPageDefaultRange)
	to = asOf
	if raw := r.URL.Query().Get("from"); raw != "" {
		parsed, err := parseSessionQueryTime(raw)
		if err != nil {
			writeError(w, r, http.StatusBadRequest, "invalid_range", "from 不是有效的 RFC3339 时间")
			return time.Time{}, time.Time{}, false
		}
		from = parsed
	}
	if raw := r.URL.Query().Get("to"); raw != "" {
		parsed, err := parseSessionQueryTime(raw)
		if err != nil {
			writeError(w, r, http.StatusBadRequest, "invalid_range", "to 不是有效的 RFC3339 时间")
			return time.Time{}, time.Time{}, false
		}
		to = parsed
	}
	if from.After(to) {
		writeError(w, r, http.StatusBadRequest, "invalid_range", "from 不能晚于 to")
		return time.Time{}, time.Time{}, false
	}
	if to.Sub(from) > sessionPageMaxRange {
		writeError(w, r, http.StatusBadRequest, "invalid_range", "查询时间范围不能超过 30 天")
		return time.Time{}, time.Time{}, false
	}
	return from, to, true
}

func parseSessionPageQuery(w http.ResponseWriter, r *http.Request) (runtime.SessionPageQuery, bool) {
	values := r.URL.Query()
	query := runtime.SessionPageQuery{
		Page:            1,
		PageSize:        runtime.DefaultSessionPageSize,
		EndpointID:      values.Get("endpoint_id"),
		OSUserID:        values.Get("os_user_id"),
		AgentProduct:    values.Get("agent_product"),
		AgentInstanceID: values.Get("agent_instance_id"),
		Status:          runtime.SessionStatus(values.Get("status")),
		Risk:            values.Get("risk"),
		Q:               strings.TrimSpace(values.Get("q")),
	}
	if raw := values.Get("page"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			writeError(w, r, http.StatusBadRequest, "invalid_page", "page 必须为从 1 开始的整数")
			return runtime.SessionPageQuery{}, false
		}
		if n > runtime.MaxSessionPage {
			writeError(w, r, http.StatusBadRequest, "page_out_of_range",
				fmt.Sprintf("最多浏览前 %d 页，请缩小时间范围或增加筛选", runtime.MaxSessionPage))
			return runtime.SessionPageQuery{}, false
		}
		query.Page = n
	}
	if raw := values.Get("page_size"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || !runtime.ValidSessionPageSize(n) {
			writeError(w, r, http.StatusBadRequest, "invalid_page_size", "page_size 只允许 20、50 或 100")
			return runtime.SessionPageQuery{}, false
		}
		query.PageSize = n
	}
	asOf := time.Now().UTC()
	if raw := values.Get("as_of"); raw != "" {
		parsed, err := parseSessionQueryTime(raw)
		if err != nil {
			writeError(w, r, http.StatusBadRequest, "invalid_as_of", "as_of 不是有效的 RFC3339 时间")
			return runtime.SessionPageQuery{}, false
		}
		asOf = parsed
	}
	from, to, ok := sessionQueryWindow(w, r, asOf)
	if !ok {
		return runtime.SessionPageQuery{}, false
	}
	if !validSessionStatus(query.Status) {
		writeError(w, r, http.StatusBadRequest, "invalid_status", "status 无效")
		return runtime.SessionPageQuery{}, false
	}
	if !validSessionRisk(query.Risk) {
		writeError(w, r, http.StatusBadRequest, "invalid_risk", "risk 只允许 risk 或 gap")
		return runtime.SessionPageQuery{}, false
	}
	switch values.Get("order") {
	case "", "recent":
	case "oldest":
		query.OrderOldest = true
	default:
		writeError(w, r, http.StatusBadRequest, "invalid_order", "order 只允许 recent 或 oldest")
		return runtime.SessionPageQuery{}, false
	}
	query.AsOf, query.From, query.To = asOf, from, to
	return query, true
}

func (s *server) handleListSessionPage(w http.ResponseWriter, r *http.Request) {
	p, ok := requireRuntimeRead(w, r)
	if !ok {
		return
	}
	store, ok := s.sessionPageStore(w, r)
	if !ok {
		return
	}
	query, ok := parseSessionPageQuery(w, r)
	if !ok {
		return
	}
	// Prompt text is only searchable with the same permission that gates the
	// title projection; otherwise q could reveal prompt contents.
	query.AllowPromptSearch = identity.HasPermission(p.User.Role, identity.PermRuntimeReadSensitive)
	result, err := store.ListSessionPage(r.Context(), p.User.OrganizationID, query)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询会话页失败")
		return
	}
	items := result.Items
	if items == nil {
		items = []runtime.SessionPageItem{}
	}
	for i := range items {
		items[i].ProfileID, items[i].Fidelity = runtime.SessionTraceProfile(items[i].AgentProduct)
	}
	if identity.HasPermission(p.User.Role, identity.PermRuntimeReadSensitive) {
		items = s.attachSessionPageTitles(r.Context(), p.User.OrganizationID, items)
	}
	actualPages := 1
	if result.Total > 0 {
		actualPages = (result.Total + query.PageSize - 1) / query.PageSize
	}
	pageCount := actualPages
	if pageCount > runtime.MaxSessionPage {
		pageCount = runtime.MaxSessionPage
	}
	effectivePage := result.Page
	if effectivePage < 1 {
		effectivePage = query.Page
	}
	writeJSON(w, http.StatusOK, runtime.SessionPage{
		Items:          items,
		Page:           effectivePage,
		PageSize:       query.PageSize,
		ApproxTotal:    result.Total,
		PageCount:      pageCount,
		MaxPage:        runtime.MaxSessionPage,
		Truncated:      actualPages > runtime.MaxSessionPage,
		CountPrecision: runtime.SessionCountPrecisionExact,
		AsOf:           query.AsOf,
		HasNewer:       result.HasNewer,
		QueryID:        newSessionQueryID(),
		ServerTime:     time.Now().UTC(),
		Range:          runtime.SessionPageRange{From: query.From, To: query.To},
	})
}

func parseSessionSummaryQuery(w http.ResponseWriter, r *http.Request) (runtime.SessionSummaryQuery, bool) {
	values := r.URL.Query()
	asOf := time.Now().UTC()
	from, to, ok := sessionQueryWindow(w, r, asOf)
	if !ok {
		return runtime.SessionSummaryQuery{}, false
	}
	query := runtime.SessionSummaryQuery{
		AsOf:         asOf,
		From:         from,
		To:           to,
		EndpointID:   values.Get("endpoint_id"),
		OSUserID:     values.Get("os_user_id"),
		AgentProduct: values.Get("agent_product"),
		Status:       runtime.SessionStatus(values.Get("status")),
		Risk:         values.Get("risk"),
		Q:            strings.TrimSpace(values.Get("q")),
	}
	if !validSessionStatus(query.Status) {
		writeError(w, r, http.StatusBadRequest, "invalid_status", "status 无效")
		return runtime.SessionSummaryQuery{}, false
	}
	if !validSessionRisk(query.Risk) {
		writeError(w, r, http.StatusBadRequest, "invalid_risk", "risk 只允许 risk 或 gap")
		return runtime.SessionSummaryQuery{}, false
	}
	return query, true
}

func (s *server) handleSessionSummary(w http.ResponseWriter, r *http.Request) {
	p, ok := requireRuntimeRead(w, r)
	if !ok {
		return
	}
	store, ok := s.sessionPageStore(w, r)
	if !ok {
		return
	}
	query, ok := parseSessionSummaryQuery(w, r)
	if !ok {
		return
	}
	query.AllowPromptSearch = identity.HasPermission(p.User.Role, identity.PermRuntimeReadSensitive)
	summary, err := store.SummarizeSessions(r.Context(), p.User.OrganizationID, query)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询会话摘要失败")
		return
	}
	// The persistence query uses exact COUNT aggregates; never present them as
	// approximate just because the field names say approx_.
	summary.AsOf = query.AsOf
	summary.CountPrecision = runtime.SessionCountPrecisionExact
	summary.QueryID = newSessionQueryID()
	writeJSON(w, http.StatusOK, summary)
}

func (s *server) handleNewSessionCount(w http.ResponseWriter, r *http.Request) {
	p, ok := requireRuntimeRead(w, r)
	if !ok {
		return
	}
	store, ok := s.sessionPageStore(w, r)
	if !ok {
		return
	}
	values := r.URL.Query()
	rawSince := values.Get("since")
	if rawSince == "" {
		writeError(w, r, http.StatusBadRequest, "invalid_since", "since 为必填参数")
		return
	}
	since, err := parseSessionQueryTime(rawSince)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_since", "since 不是有效的 RFC3339 时间")
		return
	}
	// Capture the upper bound before counting so the next poll can use it as
	// its since value without recounting or losing rows.
	until := time.Now().UTC()
	query := runtime.NewSessionQuery{
		Since:        since,
		Until:        until,
		EndpointID:   values.Get("endpoint_id"),
		OSUserID:     values.Get("os_user_id"),
		AgentProduct: values.Get("agent_product"),
	}
	count, err := store.CountNewSessions(r.Context(), p.User.OrganizationID, query)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "统计新会话失败")
		return
	}
	writeJSON(w, http.StatusOK, runtime.NewSessionCount{
		Count:      count,
		Since:      since,
		LatestAsOf: until,
	})
}

func newSessionQueryID() string {
	var raw [8]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 16)
	}
	return hex.EncodeToString(raw[:])
}

// attachSessionPageTitles projects first-prompt titles onto a bounded page.
// It is only called for runtime:read_sensitive callers; a failed projection
// leaves titles empty instead of failing the listing.
func (s *server) attachSessionPageTitles(ctx context.Context, orgID string, items []runtime.SessionPageItem) []runtime.SessionPageItem {
	if len(items) == 0 {
		return items
	}
	ids := make([]string, 0, len(items))
	for i := range items {
		ids = append(ids, items[i].ID)
	}
	titles, err := s.runtime.SessionTitles(ctx, orgID, ids)
	if err != nil {
		if s.logger != nil {
			s.logger.WarnContext(ctx, "project session page titles failed", "organization_id", orgID, "error", err)
		}
		return items
	}
	for i := range items {
		if title, ok := titles[items[i].ID]; ok {
			items[i].Title = title.Text
			at := title.PromptAt
			items[i].FirstPromptAt = &at
		}
	}
	return items
}
