package httptransport

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/UzJu/Axivow/backend/internal/audit"
)

// recordAudit appends a scrubbed audit record for the authenticated caller.
// It is best-effort: an audit write failure never fails the originating
// request, but is logged by the caller when relevant.
func (s *server) recordAudit(r *http.Request, action, targetType, targetID, result string, diff map[string]any) {
	p, ok := principalFrom(r.Context())
	if !ok || s.identity == nil {
		return
	}
	_ = s.identity.AppendAudit(r.Context(), p.User.OrganizationID, audit.Record{
		ActorID:    p.User.ID,
		ActorType:  "user",
		Action:     action,
		TargetType: targetType,
		TargetID:   targetID,
		RequestID:  requestIDFrom(r.Context()),
		Result:     result,
		Diff:       diff,
	})
}

// auditListResponse is the audit ledger payload. Summary covers the time
// range only and is sent on the first page so "load more" stays cheap.
type auditListResponse struct {
	Items      []audit.Record `json:"items"`
	NextCursor *string        `json:"next_cursor"`
	Summary    *audit.Summary `json:"summary,omitempty"`
}

func (s *server) handleListAudit(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	filter, err := parseAuditFilter(r)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	records, next, err := s.identity.ListAuditRecords(r.Context(), p.User.OrganizationID, filter)
	if err != nil {
		if errors.Is(err, audit.ErrInvalidCursor) {
			writeError(w, r, http.StatusBadRequest, "invalid_cursor", "分页游标无效")
			return
		}
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询审计失败")
		return
	}
	if records == nil {
		records = []audit.Record{}
	}
	resp := auditListResponse{Items: records}
	if next != "" {
		resp.NextCursor = &next
	}
	if filter.Cursor == "" {
		summary, err := s.identity.SummarizeAudit(r.Context(), p.User.OrganizationID, filter.Since, filter.Until)
		if err != nil {
			writeError(w, r, http.StatusInternalServerError, "internal_error", "汇总审计失败")
			return
		}
		resp.Summary = &summary
	}
	writeJSON(w, http.StatusOK, resp)
}

func parseAuditFilter(r *http.Request) (audit.Filter, error) {
	q := r.URL.Query()
	filter := audit.Filter{
		Cursor:     q.Get("cursor"),
		Limit:      parseLimit(r),
		ActorID:    strings.TrimSpace(q.Get("actor_id")),
		Action:     strings.TrimSpace(q.Get("action")),
		TargetType: strings.TrimSpace(q.Get("target_type")),
		Outcome:    strings.TrimSpace(q.Get("outcome")),
	}
	switch filter.Outcome {
	case "", audit.OutcomeSuccess, audit.OutcomeRequested, audit.OutcomeUnavailable, audit.OutcomeFailed:
	default:
		return filter, errors.New("outcome 需要为 success、requested、unavailable 或 failed")
	}
	if raw := q.Get("since"); raw != "" {
		since, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			return filter, errors.New("since 需要 RFC 3339 时间")
		}
		filter.Since = &since
	}
	if raw := q.Get("until"); raw != "" {
		until, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			return filter, errors.New("until 需要 RFC 3339 时间")
		}
		filter.Until = &until
	}
	if filter.Since != nil && filter.Until != nil && !filter.Until.After(*filter.Since) {
		return filter, errors.New("until 必须晚于 since")
	}
	return filter, nil
}
