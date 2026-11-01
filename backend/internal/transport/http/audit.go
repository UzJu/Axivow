package httptransport

import (
	"net/http"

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

func (s *server) handleListAudit(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	records, next, err := s.identity.ListAuditRecords(r.Context(), p.User.OrganizationID, r.URL.Query().Get("cursor"), parseLimit(r))
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询审计失败")
		return
	}
	if records == nil {
		records = []audit.Record{}
	}
	writeList(w, records, next)
}
