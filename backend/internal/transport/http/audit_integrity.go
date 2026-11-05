package httptransport

import "net/http"

// handleAuditIntegrity returns the latest in-process scheduled audit chain
// check. It never runs a verification itself and never writes to the ledger;
// the status is unknown after a restart rather than replaying stale history.
func (s *server) handleAuditIntegrity(w http.ResponseWriter, r *http.Request) {
	if s.auditIntegrity == nil {
		writeError(w, r, http.StatusServiceUnavailable, "audit_integrity_unavailable", "审计完整性巡检状态不可用")
		return
	}
	writeJSON(w, http.StatusOK, s.auditIntegrity.IntegrityStatus())
}
